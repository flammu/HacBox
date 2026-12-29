// Shared by the signed core, the LaunchDaemon, and the app's SMAppService entry point.
#pragma once
#import <Foundation/Foundation.h>
#import <Security/Security.h>

#define HB_TUN_LABEL "com.hacrubin.hacbox.tun"
#define HB_TUN_APP_ID @"com.hacrubin.hacbox"
#define HB_TUN_CORE_ID @"com.hacrubin.hacbox.core"
#define HB_TUN_HELPER_ID @HB_TUN_LABEL
#define HB_TUN_PLIST @HB_TUN_LABEL ".plist"
#define HB_TUN_HELPER @"Contents/Library/LaunchServices/hacbox-tun-helper"
#define HB_TUN_CORE @"Contents/MacOS/hacbox-core"

static inline NSString *HBRequirement(NSString *team, NSString *identifier) {
    // Accept a Developer ID Application identity, never a self-issued/ad-hoc identity.
    return [NSString stringWithFormat:
        @"anchor apple generic and identifier \"%@\" and "
         "certificate 1[field.1.2.840.113635.100.6.2.6] exists and "
         "certificate leaf[field.1.2.840.113635.100.6.1.13] exists and "
         "certificate leaf[subject.OU] = \"%@\"", identifier, team];
}

static inline SecRequirementRef HBCreateRequirement(NSString *text) {
    SecRequirementRef result = NULL;
    SecRequirementCreateWithString((__bridge CFStringRef)text, kSecCSDefaultFlags, &result);
    return result;
}

static inline NSString *HBSigningTeam(NSString *expectedIdentifier) {
    SecCodeRef selfCode = NULL;
    CFDictionaryRef info = NULL;
    if (SecCodeCopySelf(kSecCSDefaultFlags, &selfCode) != errSecSuccess) return nil;
    NSString *team = nil;
    if (SecCodeCopySigningInformation((SecStaticCodeRef)selfCode, kSecCSSigningInformation, &info) == errSecSuccess) {
        NSString *value = [(__bridge NSDictionary *)info objectForKey:(__bridge NSString *)kSecCodeInfoTeamIdentifier];
        NSCharacterSet *chars = [NSCharacterSet characterSetWithCharactersInString:@"0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"];
        if (value.length == 10 && [value rangeOfCharacterFromSet:chars.invertedSet].location == NSNotFound) {
            SecRequirementRef req = HBCreateRequirement(HBRequirement(value, expectedIdentifier));
            if (req) {
                if (SecCodeCheckValidity(selfCode, kSecCSDefaultFlags, req) == errSecSuccess) {
                    team = [NSString stringWithString:value];
                }
                CFRelease(req);
            }
        }
        CFRelease(info);
    }
    CFRelease(selfCode);
    return team;
}

// Bind the peer to the actual signed binary in this installation, including
// its code directory hash. A helper left running across an upgrade must fail
// the handshake so the app can explicitly re-register the updated service.
static inline NSString *HBPeerRequirement(NSString *team, NSString *identifier, NSString *path) {
    if (!team || !path) return nil;
    SecStaticCodeRef code = NULL;
    if (SecStaticCodeCreateWithPath((__bridge CFURLRef)[NSURL fileURLWithPath:path], kSecCSDefaultFlags, &code) != errSecSuccess) return nil;
    NSString *text = HBRequirement(team, identifier);
    SecRequirementRef req = HBCreateRequirement(text);
    CFDictionaryRef info = NULL;
    NSString *result = nil;
    if (req && SecStaticCodeCheckValidity(code, kSecCSStrictValidate, req) == errSecSuccess &&
        SecCodeCopySigningInformation(code, kSecCSDefaultFlags, &info) == errSecSuccess) {
        NSData *hash = [(__bridge NSDictionary *)info objectForKey:(__bridge NSString *)kSecCodeInfoUnique];
        if (hash.length == 20) {
            const unsigned char *bytes = hash.bytes;
            NSMutableString *hex = [NSMutableString stringWithCapacity:40];
            for (NSUInteger i = 0; i < hash.length; i++) [hex appendFormat:@"%02x", bytes[i]];
            result = [NSString stringWithFormat:@"%@ and cdhash H\"%@\"", text, hex];
        }
        CFRelease(info);
    }
    if (req) CFRelease(req);
    CFRelease(code);
    return result;
}
