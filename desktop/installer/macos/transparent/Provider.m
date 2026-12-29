// Developer ID system extension. The core and the provider share the exact
// same Go matcher, but unselected flows never leave this process.
#import <Foundation/Foundation.h>
#import <NetworkExtension/NetworkExtension.h>
#import <Network/Network.h>
#import <bsm/libbsm.h>
#import <libproc.h>
#import <netdb.h>
#import "hbflow.h"

static NSError *HBFlowError(void) {
    return [NSError errorWithDomain:NSPOSIXErrorDomain code:ECONNABORTED userInfo:nil];
}

// Modern SDKs deliver a C endpoint, which may be either an address
// endpoint or a host endpoint containing a numeric address.
static __attribute__((unused)) NWHostEndpoint *HBEndpoint(nw_endpoint_t endpoint) {
    if (!endpoint) return nil;
    if (nw_endpoint_get_type(endpoint) == nw_endpoint_type_address) {
        const struct sockaddr *address = nw_endpoint_get_address(endpoint);
        char ip[NI_MAXHOST], port[NI_MAXSERV];
        if (!address || getnameinfo(address, address->sa_len, ip, sizeof(ip), port, sizeof(port), NI_NUMERICHOST | NI_NUMERICSERV)) return nil;
        return [NWHostEndpoint endpointWithHostname:@(ip) port:@(port)];
    }
    if (nw_endpoint_get_type(endpoint) != nw_endpoint_type_host) return nil;
    const char *host = nw_endpoint_get_hostname(endpoint);
    return host ? [NWHostEndpoint endpointWithHostname:@(host) port:@(nw_endpoint_get_port(endpoint)).stringValue] : nil;
}

typedef void (^HBCallback)(int, NSData *, NWHostEndpoint *);
static void *HBRetain(HBCallback block) { return (__bridge_retained void *)[block copy]; }

// Every C callback consumes exactly one retained block. Copy the bytes while
// Go still owns them. Application reads and writes have independent backpressure.
void HBDeliver(void *callback, int status, void *bytes, int length, const char *ip, int port) {
    @autoreleasepool {
        HBCallback block = CFBridgingRelease(callback);
        NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)length];
        NWHostEndpoint *peer = ip ? [NWHostEndpoint endpointWithHostname:@(ip) port:@(port).stringValue] : nil;
        dispatch_async(dispatch_get_main_queue(), ^{ block(status, data, peer); });
    }
}

@interface HBRelay : NSObject
@property(strong) NEAppProxyFlow *flow;
@property uint64_t handle;
@property BOOL udp, readClosed, writeClosed;
@property(copy) void (^finished)(HBRelay *);
- (void)start;
- (void)finish:(NSError *)error;
@end

@implementation HBRelay

- (void)finish:(NSError *)error {
    if (!self.handle) return;
    HBFlowClose(self.handle);
    self.handle = 0;
    if (!self.readClosed) [self.flow closeReadWithError:error];
    if (!self.writeClosed) [self.flow closeWriteWithError:error];
    self.flow = nil;
    self.finished(self);
    self.finished = nil;
}

- (void)start {
    // A half-closed TCP flow can have no pending core read. Notify the native
    // side independently when a policy change revokes it.
    HBWatchFlow(self.handle, HBRetain(^(int status, NSData *unused, NWHostEndpoint *peer) {
        if (self.handle) [self finish:HBFlowError()];
    }));
    HBConnect(self.handle, HBRetain(^(int status, NSData *unused, NWHostEndpoint *peer) {
        if (!self.handle) return;
        if (status) { [self finish:HBFlowError()]; return; }
        [self.flow openWithLocalEndpoint:nil completionHandler:^(NSError *error) {
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!self.handle) return;
                if (error) { [self finish:error]; return; }
                [self receiveFromCore];
                if (self.udp) [self readDatagrams]; else [self readTCP];
            });
        }];
    }));
}

- (void)receiveFromCore {
    HBRead(self.handle, self.udp, HBRetain(^(int status, NSData *data, NWHostEndpoint *peer) {
        if (!self.handle) return;
        if (status == 1 && !self.udp) {
            [self.flow closeWriteWithError:nil];
            self.writeClosed = YES;
            if (self.readClosed) [self finish:nil];
            return;
        }
        if (status || (self.udp && !peer)) { [self finish:HBFlowError()]; return; }
        void (^written)(NSError *) = ^(NSError *error) {
            dispatch_async(dispatch_get_main_queue(), ^{
                if (error) [self finish:error];
                else if (self.handle) [self receiveFromCore];
            });
        };
        if (self.udp) {
            [(NEAppProxyUDPFlow *)self.flow writeDatagrams:@[data] sentByEndpoints:@[peer] completionHandler:written];
        } else {
            [(NEAppProxyTCPFlow *)self.flow writeData:data withCompletionHandler:written];
        }
    }));
}

- (void)readTCP {
    [(NEAppProxyTCPFlow *)self.flow readDataWithCompletionHandler:^(NSData *data, NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!self.handle) return;
            if (error) { [self finish:error]; return; }
            BOOL eof = data.length == 0;
            HBWrite(self.handle, (void *)data.bytes, (int)data.length, NULL, 0, HBRetain(^(int status, NSData *unused, NWHostEndpoint *peer) {
                if (!self.handle) return;
                if (status) { [self finish:HBFlowError()]; return; }
                if (!eof) { [self readTCP]; return; }
                [self.flow closeReadWithError:nil];
                self.readClosed = YES;
                if (self.writeClosed) [self finish:nil];
            }));
        });
    }];
}

- (void)readDatagrams {
    [(NEAppProxyUDPFlow *)self.flow readDatagramsWithCompletionHandler:^(NSArray<NSData *> *data, NSArray<NWEndpoint *> *peers, NSError *error) {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (!self.handle) return;
            if (error || data.count == 0) { [self finish:error]; return; }
            if (peers.count != data.count) { [self finish:HBFlowError()]; return; }
            [self sendBatch:data peers:peers index:0];
        });
    }];
}

- (void)sendBatch:(NSArray<NSData *> *)data peers:(NSArray<NWEndpoint *> *)peers index:(NSUInteger)i {
    if (i == data.count) { [self readDatagrams]; return; }
    if (![peers[i] isKindOfClass:NWHostEndpoint.class]) { [self finish:HBFlowError()]; return; }
    NWHostEndpoint *remote = (NWHostEndpoint *)peers[i];
    HBWrite(self.handle, (void *)data[i].bytes, (int)data[i].length, (char *)remote.hostname.UTF8String, remote.port.intValue,
        HBRetain(^(int status, NSData *unused, NWHostEndpoint *peer) {
            if (!self.handle) return;
            if (status) [self finish:HBFlowError()];
            else [self sendBatch:data peers:peers index:i + 1];
        }));
}
@end

@interface HBTransparentProvider : NETransparentProxyProvider
@property(atomic) uint64_t generation;
@property(strong) NSMutableSet<HBRelay *> *relays;
@end

@implementation HBTransparentProvider

- (void)shutdown {
    uint64_t previous = self.generation;
    self.generation = 0;
    HBStopProvider(previous);
    for (HBRelay *relay in self.relays.allObjects) [relay finish:HBFlowError()];
    self.relays = nil;
}

- (void)startProxyWithOptions:(NSDictionary<NSString *, id> *)options completionHandler:(void (^)(NSError *))complete {
    NSData *session = options[@"HacBoxSession"];
    if (![session isKindOfClass:NSData.class] || !session.length || session.length > 4096) {
        complete(HBFlowError());
        return;
    }
    dispatch_async(dispatch_get_main_queue(), ^{
        [self shutdown];
        self.relays = [NSMutableSet new];
        __block uint64_t generation;
        generation = HBPrepare((void *)session.bytes, (int)session.length, HBRetain(^(int status, NSData *unused, NWHostEndpoint *peer) {
            if (self.generation != generation) { complete(HBFlowError()); return; }
            if (status) { [self shutdown]; complete(HBFlowError()); return; }
            NETransparentProxyNetworkSettings *settings = [[NETransparentProxyNetworkSettings alloc] initWithTunnelRemoteAddress:@"127.0.0.1"];
            settings.includedNetworkRules = @[
                [[NENetworkRule alloc] initWithRemoteNetwork:nil remotePrefix:0 localNetwork:nil localPrefix:0
                    protocol:NENetworkRuleProtocolTCP direction:NETrafficDirectionOutbound],
                [[NENetworkRule alloc] initWithRemoteNetwork:nil remotePrefix:0 localNetwork:nil localPrefix:0
                    protocol:NENetworkRuleProtocolUDP direction:NETrafficDirectionOutbound]
            ];
            __weak HBTransparentProvider *owner = self;
            [self setTunnelNetworkSettings:settings completionHandler:^(NSError *error) {
                dispatch_async(dispatch_get_main_queue(), ^{
                    HBTransparentProvider *self = owner;
                    if (!self || self.generation != generation) { complete(HBFlowError()); return; }
                    if (error) { [self shutdown]; complete(error); return; }
                    HBReady(generation, HBRetain(^(int result, NSData *ignored, NWHostEndpoint *endpoint) {
                        if (self.generation != generation) return;
                        [self shutdown];
                        [self cancelProxyWithError:HBFlowError()];
                    }));
                    complete(nil);
                });
            }];
        }));
        self.generation = generation;
    });
}

- (void)stopProxyWithReason:(NEProviderStopReason)reason completionHandler:(void (^)(void))complete {
    dispatch_async(dispatch_get_main_queue(), ^{ [self shutdown]; complete(); });
}

- (BOOL)accept:(NEAppProxyFlow *)flow remote:(NWEndpoint *)endpoint {
    uint64_t generation = self.generation;
    if (!generation || ![endpoint isKindOfClass:NWHostEndpoint.class]) return NO;
    // An audit token binds the PID to its incarnation. Never fall back to a
    // process name supplied by an app or a PID lookup after that PID was reused.
    NSData *source = flow.metaData.sourceAppAuditToken;
    audit_token_t token;
    if (source.length != sizeof(token)) return NO;
    [source getBytes:&token length:sizeof(token)];
    pid_t pid = audit_token_to_pid(token);
    uid_t uid = audit_token_to_euid(token);
    char path[PROC_PIDPATHINFO_MAXSIZE];
    if (pid <= 1 || !uid || proc_pidpath_audittoken(&token, path, sizeof(path)) <= 0) return NO;
    BOOL udp = [flow isKindOfClass:NEAppProxyUDPFlow.class];
    NWHostEndpoint *remote = (NWHostEndpoint *)endpoint;
    NWEndpoint *local = nil;
    if (udp) {
#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 150000
        if (@available(macOS 15.0, *)) local = HBEndpoint(((NEAppProxyUDPFlow *)flow).localFlowEndpoint);
        else
#endif
            local = ((NEAppProxyUDPFlow *)flow).localEndpoint;
    }
    NWHostEndpoint *src = [local isKindOfClass:NWHostEndpoint.class] ? (NWHostEndpoint *)local : nil;
    nw_interface_t interface = flow.networkInterface;
    uint64_t handle = HBAdmit(generation, pid, uid, path, udp,
        (char *)remote.hostname.UTF8String, remote.port.intValue,
        (char *)src.hostname.UTF8String, src.port.intValue, interface ? nw_interface_get_index(interface) : 0,
        (char *)flow.remoteHostname.UTF8String);
    if (!handle) return NO; // NETransparentProxyProvider returns the flow to the OS.
    dispatch_async(dispatch_get_main_queue(), ^{
        if (self.generation != generation) {
            HBFlowClose(handle);
            [flow closeReadWithError:HBFlowError()];
            [flow closeWriteWithError:HBFlowError()];
            return;
        }
        HBRelay *relay = [HBRelay new];
        relay.flow = flow;
        relay.handle = handle;
        relay.udp = udp;
        __weak HBTransparentProvider *provider = self;
        relay.finished = ^(HBRelay *completed){ [provider.relays removeObject:completed]; };
        [self.relays addObject:relay];
        [relay start];
    });
    return YES;
}

- (BOOL)handleNewFlow:(NEAppProxyFlow *)flow {
    if (![flow isKindOfClass:NEAppProxyTCPFlow.class]) return NO;
#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 150000
    if (@available(macOS 15.0, *)) return [self accept:flow remote:HBEndpoint(((NEAppProxyTCPFlow *)flow).remoteFlowEndpoint)];
#endif
    return [self accept:flow remote:((NEAppProxyTCPFlow *)flow).remoteEndpoint];
}

- (BOOL)handleNewUDPFlow:(NEAppProxyUDPFlow *)flow initialRemoteEndpoint:(NWEndpoint *)remote {
    return [self accept:flow remote:remote];
}

#if __MAC_OS_X_VERSION_MAX_ALLOWED >= 150000
- (BOOL)handleNewUDPFlow:(NEAppProxyUDPFlow *)flow initialRemoteFlowEndpoint:(nw_endpoint_t)remote API_AVAILABLE(macos(15.0)) {
    return [self accept:flow remote:HBEndpoint(remote)];
}
#endif
@end

#ifndef HB_PROVIDER_TEST
int main(void) {
    @autoreleasepool {
        [NEProvider startSystemExtensionMode];
        dispatch_main();
    }
}
#endif
