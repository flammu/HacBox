//go:build cgo

#import "signing_darwin.h"
#import <xpc/xpc.h>
#include <unistd.h>

@interface HBTunClient : NSObject
@property(nonatomic, strong) xpc_connection_t connection;
@property(atomic) BOOL alive;
@property(nonatomic, copy) NSData *coreHash;
@property(nonatomic, copy) NSData *helperHash;
@end
@implementation HBTunClient
@end

static NSString *HBBundle(void) {
    NSString *dir = [NSBundle mainBundle].executablePath.stringByResolvingSymlinksInPath.stringByDeletingLastPathComponent;
    NSString *bundle = dir.stringByDeletingLastPathComponent.stringByDeletingLastPathComponent;
    if (![dir isEqualToString:[bundle stringByAppendingPathComponent:@"Contents/MacOS"]]) return nil;
    return bundle;
}

// Check for replacement of the installed app without repeatedly validating
// every signed resource. The initial trust decision always uses Security's
// full Developer ID requirement and XPC revalidates every peer message.
static NSData *codeHash(NSString *path) {
    SecStaticCodeRef code = NULL;
    if (path) {
        if (SecStaticCodeCreateWithPath((__bridge CFURLRef)[NSURL fileURLWithPath:path], kSecCSDefaultFlags, &code) != errSecSuccess) return nil;
    } else {
        SecCodeRef running = NULL;
        if (SecCodeCopySelf(kSecCSDefaultFlags, &running) != errSecSuccess) return nil;
        code = (SecStaticCodeRef)running;
    }
    CFDictionaryRef info = NULL;
    NSData *hash = nil;
    if (SecCodeCopySigningInformation(code, kSecCSDefaultFlags, &info) == errSecSuccess) {
        hash = [(__bridge NSDictionary *)info objectForKey:(__bridge NSString *)kSecCodeInfoUnique];
        CFRelease(info);
    }
    CFRelease(code);
    return hash;
}

bool hb_tun_current(void *opaque) {
    @autoreleasepool {
        HBTunClient *client = (__bridge HBTunClient *)opaque;
        NSString *bundle = HBBundle();
        return bundle && [client.coreHash isEqualToData:codeHash([bundle stringByAppendingPathComponent:HB_TUN_CORE])] &&
            [client.helperHash isEqualToData:codeHash([bundle stringByAppendingPathComponent:HB_TUN_HELPER])];
    }
}

bool hb_tun_supported(void) {
    @autoreleasepool {
        if (geteuid() == 0 || getuid() != geteuid()) return false;
        NSString *team = HBSigningTeam(HB_TUN_CORE_ID);
        NSString *bundle = HBBundle();
        if (!team || !bundle) return false;
        NSString *plist = [bundle stringByAppendingPathComponent:@"Contents/Library/LaunchDaemons/" HB_TUN_PLIST];
        return [[NSFileManager defaultManager] fileExistsAtPath:plist] &&
            HBPeerRequirement(team, HB_TUN_APP_ID, bundle) != nil &&
            HBPeerRequirement(team, HB_TUN_HELPER_ID, [bundle stringByAppendingPathComponent:HB_TUN_HELPER]) != nil;
    }
}

void *hb_tun_connect(void) {
    @autoreleasepool {
        NSString *requirement = HBPeerRequirement(HBSigningTeam(HB_TUN_CORE_ID), HB_TUN_HELPER_ID,
            [HBBundle() stringByAppendingPathComponent:HB_TUN_HELPER]);
        if (!requirement) return NULL;
        HBTunClient *client = [HBTunClient new];
        client.coreHash = codeHash(nil);
        client.helperHash = codeHash([HBBundle() stringByAppendingPathComponent:HB_TUN_HELPER]);
        if (!hb_tun_current((__bridge void *)client)) return NULL;
        xpc_connection_t peer = xpc_connection_create_mach_service(HB_TUN_LABEL, NULL, XPC_CONNECTION_MACH_SERVICE_PRIVILEGED);
        if (!peer) return NULL;
        if (xpc_connection_set_peer_code_signing_requirement(peer, requirement.UTF8String)) {
            xpc_connection_cancel(peer);
            return NULL;
        }
        client.connection = peer;
        client.alive = YES;
        __weak HBTunClient *weakClient = client;
        xpc_connection_set_event_handler(peer, ^(xpc_object_t event) {
            if (xpc_get_type(event) == XPC_TYPE_ERROR) weakClient.alive = NO;
        });
        xpc_connection_resume(peer);
        return (__bridge_retained void *)client;
    }
}

bool hb_tun_alive(void *opaque) {
    return ((__bridge HBTunClient *)opaque).alive;
}

char *hb_tun_call(void *opaque, int version, int op, const void *data, size_t length, int *fd) {
    @autoreleasepool {
        HBTunClient *client = (__bridge HBTunClient *)opaque;
        if (!client.alive) return strdup("TUN helper disconnected");
        xpc_object_t request = xpc_dictionary_create_empty();
        xpc_dictionary_set_int64(request, "version", version);
        xpc_dictionary_set_int64(request, "operation", op);
        if (length) xpc_dictionary_set_data(request, "config", data, length);
        dispatch_semaphore_t done = dispatch_semaphore_create(0);
        __block xpc_object_t reply = nil;
        xpc_connection_send_message_with_reply(client.connection, request, NULL, ^(xpc_object_t result) {
            reply = result;
            dispatch_semaphore_signal(done);
        });
        if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC))) {
            client.alive = NO;
            return strdup("TUN helper timed out");
        }
        if (xpc_get_type(reply) != XPC_TYPE_DICTIONARY || xpc_connection_get_euid(client.connection) != 0) {
            client.alive = NO;
            return strdup("TUN helper connection or signature validation failed");
        }
        const char *error = xpc_dictionary_get_string(reply, "error");
        if (error) return strdup(error);
        if (xpc_dictionary_get_int64(reply, "version") != version ||
            xpc_dictionary_get_int64(reply, "operation") != op) return strdup("incompatible TUN helper");
        if (length) *fd = xpc_dictionary_dup_fd(reply, "tunnel");
        return NULL;
    }
}

void hb_tun_disconnect(void *opaque) {
    @autoreleasepool {
        HBTunClient *client = (__bridge_transfer HBTunClient *)opaque;
        xpc_connection_cancel(client.connection);
    }
}
