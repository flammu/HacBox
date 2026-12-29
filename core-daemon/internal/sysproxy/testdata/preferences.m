// Use a private preferences session and stub both OS writes. The first
// publication fails after the commit, then succeeds on a fresh attempt.
#import <SystemConfiguration/SystemConfiguration.h>
static int commits, applications;
#define SCPreferencesCommitChanges(prefs) (++commits > 0)
#define SCPreferencesApplyChanges(prefs) (++applications > 1)
#include "../native_darwin.m"
#include <assert.h>

static NSDictionary *proxySettings(SCPreferencesRef prefs) {
    NSDictionary *services = (NSDictionary *)SCPreferencesGetValue(prefs, CFSTR("NetworkServices"));
    return services[@"test-id"][@"Proxies"];
}

int main(int argc, const char **argv) {
    @autoreleasepool {
        assert(argc == 2);
        NSString *file = [NSString stringWithUTF8String:argv[1]];
        assert(file.isAbsolutePath && ![[NSFileManager defaultManager] fileExistsAtPath:file]);
        SCPreferencesRef prefs = SCPreferencesCreate(NULL, CFSTR("HacBoxTests"), (CFStringRef)file);
        assert(prefs);
        NSDictionary *before = @{@"HTTPEnable": @0, @"ExceptionsList": @[@"local.example"],
                                 @"ProxyAutoConfigURLString": @"https://example.invalid/proxy.pac",
                                 @"FTPEnable": @1};
        NSDictionary *services = @{@"test-id": @{
            @"Interface": @{@"DeviceName": @"en0", @"Hardware": @"Ethernet", @"Type": @"Ethernet"},
            @"Proxies": before
        }};
        assert(SCPreferencesSetValue(prefs, CFSTR("NetworkServices"), (CFDictionaryRef)services));
        NSDictionary *from = project(before);
        assert(from.count == 2);
        NSDictionary *to = @{@"HTTPEnable": @1, @"HTTPProxy": @"127.0.0.1", @"HTTPPort": @2080};
        NSDictionary *changes = @{@"test-id": @{@"from": from, @"to": to}};
        assert(stageChanges(prefs, changes) == 0);
        NSDictionary *live = proxySettings(prefs);
        assert([project(live) isEqual:to]);
        assert([live[@"FTPEnable"] isEqual:@1]);
        assert([live[@"ProxyAutoConfigURLString"] isEqual:before[@"ProxyAutoConfigURLString"]]);
        assert(stageChanges(prefs, changes) == 1); // stale snapshot, no second write
        NSDictionary *restore = @{@"test-id": @{@"from": to, @"to": from}};
        assert(publishChanges(prefs, restore) != 0);
        assert(commits == 1 && applications == 1);
        assert([proxySettings(prefs) isEqual:before]);
        assert(publishChanges(prefs, @{}) == 0);
        assert(commits == 1 && applications == 2);
        assert([proxySettings(prefs) isEqual:before]);
        CFRelease(prefs);
    }
    return 0;
}
