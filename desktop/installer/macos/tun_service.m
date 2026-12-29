// Called by HacBox's command dispatcher before GUI / single-instance startup.
// Only the containing application can manage its embedded SMAppService.
#import <ServiceManagement/ServiceManagement.h>
#import "../../../core-daemon/internal/mactun/signing_darwin.h"
#include <unistd.h>

static BOOL trustedCaller(NSString *bundle, NSString *team) {
    if (geteuid() == 0 || getppid() <= 1 || !team) return NO;
    NSString *text = HBPeerRequirement(team, HB_TUN_CORE_ID, [bundle stringByAppendingPathComponent:HB_TUN_CORE]);
    if (!text) return NO;
    SecRequirementRef req = HBCreateRequirement(text);
    if (!req) return NO;
    SecCodeRef parent = NULL;
    NSDictionary *attrs = @{(__bridge NSString *)kSecGuestAttributePid: @(getppid())};
    BOOL valid = SecCodeCopyGuestWithAttributes(NULL, (__bridge CFDictionaryRef)attrs, kSecCSDefaultFlags, &parent) == errSecSuccess &&
                 SecCodeCheckValidity(parent, kSecCSDefaultFlags, req) == errSecSuccess;
    if (parent) CFRelease(parent);
    CFRelease(req);
    return valid;
}

static BOOL removeHelper(SMAppService *service) API_AVAILABLE(macos(13.0)) {
    // The synchronous unregister call can return before launchd reaps the
    // process. Only the completion callback makes immediate re-install safe.
    dispatch_semaphore_t done = dispatch_semaphore_create(0);
    __block NSError *problem = nil;
    [service unregisterWithCompletionHandler:^(NSError *error) {
        problem = error;
        dispatch_semaphore_signal(done);
    }];
    if (dispatch_semaphore_wait(done, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC))) {
        fprintf(stderr, "Timed out waiting for the old TUN helper to stop.\n");
        return NO;
    }
    if (problem) fprintf(stderr, "Cannot unregister TUN helper: %s\n", problem.localizedDescription.UTF8String);
    return !problem;
}

int hacbox_mac_tun_service(const char *operation) {
    @autoreleasepool {
        if (!operation || [[[NSProcessInfo processInfo] environment][@"HACBOX_ISOLATED_DESKTOP"] isEqualToString:@"1"]) return 2;
        BOOL install = strcmp(operation, "install") == 0;
        BOOL uninstall = strcmp(operation, "uninstall") == 0;
        if (!install && !uninstall && strcmp(operation, "status") != 0) return 2;
        if (@available(macOS 13, *)) {
            NSString *team = HBSigningTeam(HB_TUN_APP_ID);
            NSString *bundle = [NSBundle mainBundle].bundlePath;
            if (!trustedCaller(bundle, team)) {
                fprintf(stderr, "HacBox TUN requires a matching signed application and core.\n");
                return 1;
            }
            SMAppService *service = [SMAppService daemonServiceWithPlistName:HB_TUN_PLIST];
            NSError *error = nil;
            if (install) {
                if (!HBPeerRequirement(team, HB_TUN_HELPER_ID, [bundle stringByAppendingPathComponent:HB_TUN_HELPER]) ||
                    !HBPeerRequirement(team, HB_TUN_APP_ID, bundle)) {
                    fprintf(stderr, "HacBox TUN helper or application signature is invalid.\n");
                    return 1;
                }
                // An explicit repair/upgrade of an enabled service must retire
                // the old launchd job before registering the new executable.
                if (service.status == SMAppServiceStatusEnabled && !removeHelper(service)) return 1;
                if (service.status != SMAppServiceStatusRequiresApproval &&
                    ![service registerAndReturnError:&error] && service.status != SMAppServiceStatusRequiresApproval) {
                    fprintf(stderr, "Cannot register TUN helper: %s\n", error.localizedDescription.UTF8String);
                    return 1;
                }
                if (service.status == SMAppServiceStatusRequiresApproval) [SMAppService openSystemSettingsLoginItems];
            } else if (uninstall && service.status != SMAppServiceStatusNotRegistered &&
                       !removeHelper(service)) {
                return 1;
            }
            printf("%ld\n", (long)service.status);
            fflush(stdout);
            return 0;
        }
        fprintf(stderr, "macOS 13 or later is required for the HacBox TUN helper.\n");
        return 1;
    }
}
