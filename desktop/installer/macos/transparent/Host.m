// Linked into the signed HacBox app. Each invocation owns exactly one
// operation. No network settings are changed by status or by normal GUI launch.
#import <AppKit/AppKit.h>
#import <NetworkExtension/NetworkExtension.h>
#import <Security/Security.h>
#import <SystemExtensions/SystemExtensions.h>
#import <libproc.h>
#import <poll.h>
#import <sys/stat.h>
#import <unistd.h>

static NSString *const HBAppID = @"com.hacrubin.hacbox";
static NSString *const HBExtensionID = @"com.hacrubin.hacbox.transparent";
static NSString *const HBEntitlement = @"app-proxy-provider-systemextension";
static NSString *const HBOptions = @"HacBoxSession";
static NSString *const HBProfile = @"com.hacrubin.hacbox.selected-apps";

static NSString *HBText(NSString *en, NSString *zh) {
    return [NSLocale.preferredLanguages.firstObject hasPrefix:@"zh"] ? zh : en;
}

static int HBFail(NSString *message, NSError *error) {
    if (error) message = [message stringByAppendingFormat:@" (%@)", error.localizedDescription];
    fprintf(stderr, "%s\n", message.UTF8String);
    return 1;
}

// Bound each asynchronous operation while pumping the main queue required by
// SystemExtensions and NetworkExtension. Nothing here runs on the GUI process.
static BOOL HBWait(NSTimeInterval seconds, BOOL (^finished)(void)) {
    NSTimeInterval end = NSProcessInfo.processInfo.systemUptime + seconds;
    while (!finished()) {
        if (NSProcessInfo.processInfo.systemUptime >= end) return NO;
        @autoreleasepool { CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.05, true); }
    }
    return YES;
}

static BOOL HBValid(SecCodeRef code, NSString *identifier, NSString *team) {
    NSString *criteria = [NSString stringWithFormat:
        @"anchor apple generic and certificate leaf[subject.OU] = \"%@\" and identifier \"%@\"", team, identifier];
    SecRequirementRef req = NULL;
    if (SecRequirementCreateWithString((__bridge CFStringRef)criteria, kSecCSDefaultFlags, &req) != errSecSuccess) return NO;
    BOOL valid = SecCodeCheckValidity(code, kSecCSDefaultFlags, req) == errSecSuccess;
    CFRelease(req);
    return valid;
}

// Reject URL/open requests, shells, a foreign app and a copied or unsigned
// helper. Installation requires both this check and a separate user prompt.
static BOOL HBTrustedCaller(BOOL fromCore) {
    if ([NSProcessInfo.processInfo.environment[@"HACBOX_ISOLATED_DESKTOP"] isEqual:@"1"]) return NO;
    NSBundle *app = NSBundle.mainBundle;
    if (![app.bundleIdentifier isEqual:HBAppID] || geteuid() == 0) return NO;
    NSString *name = fromCore ? @"hacbox-core" : @"HacBox";
    NSString *expected = [app.executablePath.stringByDeletingLastPathComponent stringByAppendingPathComponent:name];
    pid_t pid = getppid();
    char path[PROC_PIDPATHINFO_MAXSIZE];
    if (pid <= 1 || proc_pidpath(pid, path, sizeof(path)) <= 0 || strcmp(path, expected.fileSystemRepresentation)) return NO;

    SecCodeRef own = NULL;
    CFDictionaryRef info = NULL;
    if (SecCodeCopySelf(kSecCSDefaultFlags, &own) != errSecSuccess) return NO;
    OSStatus rc = SecCodeCopySigningInformation((SecStaticCodeRef)own, kSecCSSigningInformation, &info);
    NSDictionary *signing = CFBridgingRelease(info);
    NSString *team = signing[(__bridge NSString *)kSecCodeInfoTeamIdentifier];
    NSDictionary *ent = signing[(__bridge NSString *)kSecCodeInfoEntitlementsDict];
    BOOL valid = rc == errSecSuccess && team.length && HBValid(own, HBAppID, team)
        && [ent[@"com.apple.developer.system-extension.install"] boolValue]
        && [ent[@"com.apple.developer.networking.networkextension"] containsObject:HBEntitlement];
    CFRelease(own);
    if (!valid) return NO;

    SecCodeRef parent = NULL;
    NSDictionary *attrs = @{(__bridge NSString *)kSecGuestAttributePid: @(pid)};
    if (SecCodeCopyGuestWithAttributes(NULL, (__bridge CFDictionaryRef)attrs, kSecCSDefaultFlags, &parent) != errSecSuccess)
        return NO;
    valid = HBValid(parent, fromCore ? @"com.hacrubin.hacbox.core" : HBAppID, team);
    CFRelease(parent);
    return valid && getppid() == pid;
}

static BOOL HBConfirm(BOOL install) {
    [NSApplication sharedApplication];
    [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    [NSApp activateIgnoringOtherApps:YES];
    NSAlert *ask = [[NSAlert alloc] init];
    ask.messageText = install
        ? HBText(@"Allow HacBox to install its Network Extension?", @"允许 HacBox 安装网络扩展吗？")
        : HBText(@"Remove the HacBox Network Extension?", @"移除 HacBox 网络扩展吗？");
    ask.informativeText = install
        ? HBText(@"macOS will ask you to approve the extension and its network configuration. When transparent proxy is on, only TCP and UDP connections from the apps you select are forwarded to the local HacBox core. You can remove this extension in HacBox settings.",
                 @"macOS 将请求批准网络扩展和网络配置。启用透明代理后，仅将你选中的应用的 TCP 和 UDP 连接转发到本机 HacBox 核心。你可以随时在 HacBox 设置中移除扩展。")
        : HBText(@"This stops HacBox transparent proxy and removes its network configuration. Other VPN configurations are left unchanged.",
                 @"这会停止 HacBox 透明代理并移除其网络配置。其他 VPN 配置保持不变。");
    [ask addButtonWithTitle:HBText(@"Cancel", @"取消")];
    [ask addButtonWithTitle:install ? HBText(@"Install", @"安装") : HBText(@"Remove", @"移除")];
    return [ask runModal] == NSAlertSecondButtonReturn;
}

@interface HBExtensionRequest : NSObject <OSSystemExtensionRequestDelegate>
@property BOOL completed, installed, approved, restart;
@property(strong) NSError *error;
@end

@implementation HBExtensionRequest
- (OSSystemExtensionReplacementAction)request:(OSSystemExtensionRequest *)request
                actionForReplacingExtension:(OSSystemExtensionProperties *)old
                              withExtension:(OSSystemExtensionProperties *)next {
    return [old.bundleIdentifier isEqual:HBExtensionID] && [next.bundleIdentifier isEqual:HBExtensionID]
        ? OSSystemExtensionReplacementActionReplace : OSSystemExtensionReplacementActionCancel;
}
- (void)requestNeedsUserApproval:(OSSystemExtensionRequest *)request {
    fprintf(stderr, "%s\n", HBText(@"Approve HacBox in System Settings to continue.", @"请在系统设置中批准 HacBox 网络扩展。").UTF8String);
}
- (void)request:(OSSystemExtensionRequest *)request didFinishWithResult:(OSSystemExtensionRequestResult)result {
    self.restart = result != OSSystemExtensionRequestCompleted;
    self.completed = YES;
}
- (void)request:(OSSystemExtensionRequest *)request didFailWithError:(NSError *)error {
    self.error = error;
    self.completed = YES;
}
- (void)request:(OSSystemExtensionRequest *)request foundProperties:(NSArray<OSSystemExtensionProperties *> *)properties {
    NSString *version = [NSBundle.mainBundle objectForInfoDictionaryKey:@"CFBundleVersion"];
    NSString *release = [NSBundle.mainBundle objectForInfoDictionaryKey:@"CFBundleShortVersionString"];
    for (OSSystemExtensionProperties *p in properties) {
        if (![p.bundleIdentifier isEqual:HBExtensionID]) continue;
        self.installed = YES;
        if ([p.bundleVersion isEqual:version]
            && [p.bundleShortVersion isEqual:release] && p.isEnabled && !p.isAwaitingUserApproval && !p.isUninstalling) self.approved = YES;
    }
    self.completed = YES;
}
@end

// Keep in sync with macStatusFromExit in status_darwin.go.
enum { HBExtensionReady = 0, HBExtensionAbsent = 3, HBExtensionInactive = 4 };

static int HBComponentState(int extension, BOOL hasConfiguration, BOOL enabled) {
    if (extension == HBExtensionReady && hasConfiguration && enabled) return HBExtensionReady;
    // A revoked extension may leave a removable HacBox configuration.
    return hasConfiguration || extension != HBExtensionAbsent ? HBExtensionInactive : HBExtensionAbsent;
}

static int HBExtension(NSString *action) {
    dispatch_queue_t queue = dispatch_get_main_queue();
    BOOL check = [action isEqual:@"status"], remove = [action isEqual:@"uninstall"];
    OSSystemExtensionRequest *request = check
        ? [OSSystemExtensionRequest propertiesRequestForExtension:HBExtensionID queue:queue]
        : remove ? [OSSystemExtensionRequest deactivationRequestForExtension:HBExtensionID queue:queue]
                 : [OSSystemExtensionRequest activationRequestForExtension:HBExtensionID queue:queue];
    HBExtensionRequest *delegate = [HBExtensionRequest new];
    request.delegate = delegate;
    [OSSystemExtensionManager.sharedManager submitRequest:request];
    BOOL done = HBWait(check ? 1.5 : 160, ^BOOL{ return delegate.completed; });
    if (check) {
        if (done && delegate.approved) return HBExtensionReady;
        return delegate.installed ? HBExtensionInactive : HBExtensionAbsent;
    }
    if (!done) return HBFail(HBText(@"Approval timed out. Check System Settings and retry.", @"批准超时，请检查系统设置后重试。"), nil);
    if (delegate.restart) return HBFail(HBText(@"macOS requires a restart to finish this change.", @"macOS 需要重新启动才能完成更改。"), nil);
    if (remove && delegate.error.code == OSSystemExtensionErrorExtensionNotFound) return 0;
    return delegate.error ? HBFail(HBText(@"Network Extension request failed.", @"网络扩展请求失败。"), delegate.error) : 0;
}

static BOOL HBManagedProtocol(NEVPNProtocol *configuration) {
    if (![configuration isKindOfClass:NETunnelProviderProtocol.class]) return NO;
    NETunnelProviderProtocol *protocol = (NETunnelProviderProtocol *)configuration;
    return [protocol.providerBundleIdentifier isEqual:HBExtensionID]
        && [protocol.providerConfiguration[@"HacBoxProfile"] isEqual:HBProfile];
}

static BOOL HBLoad(NETransparentProxyManager **output, NSTimeInterval timeout) {
    __block BOOL done = NO;
    __block NSError *failure;
    __block NETransparentProxyManager *ours;
    [NETransparentProxyManager loadAllFromPreferencesWithCompletionHandler:^(NSArray<NETransparentProxyManager *> *all, NSError *error) {
        failure = error;
        for (NETransparentProxyManager *manager in all) {
            if (HBManagedProtocol(manager.protocolConfiguration)) {
                ours = manager;
                break;
            }
        }
        done = YES;
    }];
    if (!HBWait(timeout, ^BOOL{ return done; }) || failure) {
        HBFail(HBText(@"Could not read the HacBox network configuration.", @"无法读取 HacBox 网络配置。"), failure);
        return NO;
    }
    *output = ours;
    return YES;
}

static BOOL HBStop(NEVPNConnection *connection) {
    if (connection.status == NEVPNStatusDisconnected || connection.status == NEVPNStatusInvalid) return YES;
    [connection stopVPNTunnel];
    return HBWait(3, ^BOOL{ return connection.status == NEVPNStatusDisconnected || connection.status == NEVPNStatusInvalid; });
}

static int HBConfigure(NETransparentProxyManager *manager, BOOL install) {
    if (!install && !manager) return 0;
    if (manager && !HBStop(manager.connection)) return HBFail(@"HacBox Network Extension is still stopping.", nil);
    __block BOOL done = NO;
    __block NSError *failure;
    void (^completion)(NSError *) = ^(NSError *error){ failure = error; done = YES; };
    if (install) {
        manager = manager ?: [NETransparentProxyManager new];
        NETunnelProviderProtocol *protocol = [NETunnelProviderProtocol new];
        protocol.providerBundleIdentifier = HBExtensionID;
        protocol.providerConfiguration = @{@"HacBoxProfile": HBProfile};
        protocol.serverAddress = @"127.0.0.1";
        manager.protocolConfiguration = protocol;
        manager.localizedDescription = @"HacBox Transparent Proxy";
        manager.enabled = YES;
        manager.onDemandEnabled = NO;
        [manager saveToPreferencesWithCompletionHandler:completion];
    } else {
        [manager removeFromPreferencesWithCompletionHandler:completion];
    }
    if (!HBWait(60, ^BOOL{ return done; }) || failure)
        return HBFail(HBText(@"Could not change the HacBox network configuration.", @"无法更改 HacBox 网络配置。"), failure);
    return 0;
}

static int HBRun(NETransparentProxyManager *manager) {
    struct stat st;
    char line[4096];
    if (fstat(STDIN_FILENO, &st) || !S_ISFIFO(st.st_mode) || !fgets(line, sizeof(line), stdin) || !strchr(line, '\n'))
        return HBFail(@"Missing HacBox session pipe.", nil);
    NSData *data = [NSData dataWithBytes:line length:strlen(line)];
    NSDictionary *session = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    pid_t owner = getppid();
    if (![session isKindOfClass:NSDictionary.class] ||
        ![session[@"pid"] isEqual:@(owner)] || ![session[@"uid"] isEqual:@(geteuid())] ||
        ![session[@"token"] isKindOfClass:NSString.class] || ![session[@"socket"] isKindOfClass:NSString.class] ||
        ![session[@"socket"] hasPrefix:@"/private/tmp/hacbox-ne-"] ||
        lstat([session[@"socket"] fileSystemRepresentation], &st) || !S_ISSOCK(st.st_mode) ||
        st.st_uid != geteuid() || (st.st_mode & 077) != 0)
        return HBFail(@"Invalid HacBox session.", nil);

    NEVPNConnection *connection = manager.connection;
    if (connection.status != NEVPNStatusDisconnected)
        return HBFail(HBText(@"The HacBox Network Extension is busy or unavailable.", @"HacBox 网络扩展正在使用或不可用。"), nil);
    NSDictionary *options = @{HBOptions:data};
    NSError *error = nil;
    BOOL started = [connection isKindOfClass:NETunnelProviderSession.class]
        ? [(NETunnelProviderSession *)connection startTunnelWithOptions:options andReturnError:&error]
        : [connection startVPNTunnelWithOptions:options andReturnError:&error];
    if (!started) return HBFail(HBText(@"Cannot start the HacBox Network Extension.", @"无法启动 HacBox 网络扩展。"), error);

    // The pipe remains open for the life of this generation. EOF also fires
    // on a daemon crash. Never stop an unrelated or pre-existing connection.
    struct pollfd pipe = { .fd = STDIN_FILENO, .events = POLLIN };
    BOOL connected = NO, failed = NO;
    NSTimeInterval deadline = NSProcessInfo.processInfo.systemUptime + 20;
    while (getppid() == owner) {
        @autoreleasepool {
            int result = poll(&pipe, 1, 0);
            if (result > 0 || (result < 0 && errno != EINTR)) break;
            if (!connected && connection.status == NEVPNStatusConnected) {
                uint8_t ready = 1;
                if (write(STDOUT_FILENO, &ready, sizeof(ready)) != sizeof(ready)) { failed = YES; break; }
                connected = YES;
            }
            if (connection.status == NEVPNStatusInvalid ||
                (connected && connection.status == NEVPNStatusDisconnected) ||
                (!connected && NSProcessInfo.processInfo.systemUptime > deadline)) {
                failed = YES;
                break;
            }
            CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.2, false);
        }
    }
    if (!HBStop(connection)) return HBFail(@"HacBox Network Extension did not stop in time.", nil);
    return failed ? HBFail(HBText(@"The HacBox Network Extension disconnected.", @"HacBox 网络扩展已断开。"), nil) : 0;
}

// Only the read-only status operation uses HBExtensionAbsent or HBExtensionInactive.
int hacbox_transparent_main(const char *command) {
    @autoreleasepool {
        NSString *action = command ? [NSString stringWithUTF8String:command] : nil;
        BOOL install = [action isEqual:@"install"], remove = [action isEqual:@"uninstall"];
        BOOL status = [action isEqual:@"status"], run = [action isEqual:@"run"];
        if ((!status && !run && !install && !remove) || !HBTrustedCaller(status || run)) {
            HBFail(HBText(@"Use the signed HacBox app with Network Extension support.", @"请使用已签名且包含网络扩展的 HacBox 客户端。"), nil);
            return 2;
        }
        if (![NSBundle.mainBundle.bundlePath hasPrefix:@"/Applications/"]) {
            if (status) return HBExtensionAbsent;
            return HBFail(HBText(@"Move HacBox to Applications before using the Network Extension.", @"请先将 HacBox 移到“应用程序”文件夹再使用网络扩展。"), nil);
        }
        if ((install || remove) && !HBConfirm(install)) return HBFail(HBText(@"Cancelled.", @"操作已取消。"), nil);
        if (install && HBExtension(action)) return 1;
        int extension = (run || status) ? HBExtension(@"status") : HBExtensionAbsent;
        if (run && extension != HBExtensionReady) {
            return HBFail(HBText(@"Approve the HacBox Network Extension in System Settings.", @"请在系统设置中批准 HacBox 网络扩展。"), nil);
        }
        NETransparentProxyManager *manager = nil;
        if (!HBLoad(&manager, status ? 1.5 : 8)) {
            if (!status) return 1;
            return HBComponentState(extension, NO, NO);
        }
        if (status) return HBComponentState(extension, manager != nil, manager.enabled);
        if (install || remove) {
            if (HBConfigure(manager, install)) return 1;
            if (remove) return HBExtension(action);
            if (!HBLoad(&manager, 8)) return 1;
        }
        if (!manager.enabled) {
            return HBFail(HBText(@"Approve HacBox network configuration first.", @"请先批准 HacBox 网络配置。"), nil);
        }
        return run ? HBRun(manager) : 0;
    }
}
