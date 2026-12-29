//go:build darwin && cgo

#import "../../internal/mactun/signing_darwin.h"
#import <libproc.h>
#import <unistd.h>

// Keep the install destination bound to our own signed bundle and to the
// exact process initiating the update. A JSON plan never names the target.
int HBUpdateTrust(const char *path, const char *version, int current) {
    @autoreleasepool {
        NSString *team = HBSigningTeam(@"com.hacrubin.hacbox.update");
        if (!team || geteuid() == 0) return 0;
        NSString *app = [NSString stringWithUTF8String:path];
        if (!app) return 0;
        NSString *plist = [app stringByAppendingPathComponent:@"Contents/Info.plist"];
        NSDictionary *info = [NSDictionary dictionaryWithContentsOfFile:plist];
        if (![info[@"CFBundleIdentifier"] isEqual:HB_TUN_APP_ID] ||
            ![info[@"CFBundleExecutable"] isEqual:@"HacBox"]) return 0;
        if (!current && ![info[@"HacBoxVersion"] isEqual:[NSString stringWithUTF8String:version]]) return 0;
        if (current) {
            char parent[PROC_PIDPATHINFO_MAXSIZE];
            pid_t pid = getppid();
            if (pid <= 1 || proc_pidpath(pid, parent, sizeof(parent)) <= 0) return 0;
            NSString *expected = [app stringByAppendingPathComponent:@"Contents/MacOS/HacBox"];
            if (![[NSString stringWithUTF8String:parent] isEqualToString:expected]) return 0;
            NSString *text = HBPeerRequirement(team, HB_TUN_APP_ID, app);
            if (!text) return 0;
            SecRequirementRef req = HBCreateRequirement(text);
            SecCodeRef caller = NULL;
            NSDictionary *attrs = @{(__bridge NSString *)kSecGuestAttributePid: @(pid)};
            BOOL trusted = req && SecCodeCopyGuestWithAttributes(NULL, (__bridge CFDictionaryRef)attrs,
                kSecCSDefaultFlags, &caller) == errSecSuccess &&
                SecCodeCheckValidity(caller, kSecCSDefaultFlags, req) == errSecSuccess;
            if (caller) CFRelease(caller);
            if (req) CFRelease(req);
            return trusted;
        }
        SecStaticCodeRef code = NULL;
        if (SecStaticCodeCreateWithPath((__bridge CFURLRef)[NSURL fileURLWithPath:app],
                kSecCSDefaultFlags, &code) != errSecSuccess) return 0;
        SecRequirementRef req = HBCreateRequirement(HBRequirement(team, HB_TUN_APP_ID));
        BOOL valid = req && SecStaticCodeCheckValidity(code,
            kSecCSStrictValidate | kSecCSCheckAllArchitectures | kSecCSCheckNestedCode, req) == errSecSuccess;
        if (req) CFRelease(req);
        CFRelease(code);
        return valid;
    }
}
