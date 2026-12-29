#import "../../../core-daemon/internal/mactun/signing_darwin.h"
#include <unistd.h>

// Only the signed GUI may hand a verified update to its own signed helper.
int hacbox_can_update(void) {
    @autoreleasepool {
        if (geteuid() == 0) return 0;
        NSString *team = HBSigningTeam(HB_TUN_APP_ID);
        NSString *app = NSBundle.mainBundle.bundlePath;
        NSString *helper = [app stringByAppendingPathComponent:@"Contents/MacOS/hacbox-update"];
        return team && HBPeerRequirement(team, @"com.hacrubin.hacbox.update", helper) != nil;
    }
}
