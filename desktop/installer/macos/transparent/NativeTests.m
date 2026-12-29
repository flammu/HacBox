// Compile the exact native sources with the system extension entry point
// disabled. No manager, system extension request, or VPN connection is used.
#define HB_PROVIDER_TEST 1
#import "Host.m"
#import "Provider.m"

#define CHECK(condition) do { if (!(condition)) { fprintf(stderr,"Native check failed at line %d\n",__LINE__); return 1; } } while (0)

int main(void) {
    @autoreleasepool {
        CHECK(!HBTrustedCaller(NO));
        CHECK(!HBTrustedCaller(YES));
        CHECK(HBComponentState(HBExtensionAbsent, NO, NO) == 3);
        CHECK(HBComponentState(HBExtensionAbsent, YES, YES) == 4);
        CHECK(HBComponentState(HBExtensionInactive, YES, YES) == 4);
        CHECK(HBComponentState(HBExtensionReady, NO, NO) == 4);
        CHECK(HBComponentState(HBExtensionReady, YES, NO) == 4);
        CHECK(HBComponentState(HBExtensionReady, YES, YES) == 0);
        NETunnelProviderProtocol *profile = [NETunnelProviderProtocol new];
        profile.providerBundleIdentifier = HBExtensionID;
        CHECK(!HBManagedProtocol(profile));
        profile.providerConfiguration = @{@"HacBoxProfile":HBProfile};
        CHECK(HBManagedProtocol(profile));
        profile.providerBundleIdentifier = @"com.example.other";
        CHECK(!HBManagedProtocol(profile));

        NWHostEndpoint *v6 = HBEndpoint(nw_endpoint_create_host("2001:db8::123", "9443"));
        CHECK([v6.hostname isEqual:@"2001:db8::123"] && v6.port.intValue == 9443);

        // A malformed private command must fail before any attempt to dial.
        __block BOOL rejected = NO;
        __block BOOL reply = NO;
        char invalid = '{';
        uint64_t handle = HBPrepare(&invalid, 1, HBRetain(^(int status, NSData *data, NWHostEndpoint *peer){
            rejected = status < 0;
        }));
        CHECK(handle == 0);
        CHECK(HBAdmit(0, 123, 501, "/example", 0, "192.0.2.1", 443, NULL, 0, 0, NULL) == 0);

        // The native callback copies both its payload and IPv6 endpoint
        // before Go releases a transient buffer.
        char buffer[] = "abc";
        HBDeliver(HBRetain(^(int status, NSData *data, NWHostEndpoint *peer){
            reply = !status && [data isEqual:[NSData dataWithBytes:"abc" length:3]]
                && [peer.hostname isEqual:@"2001:db8::10"] && peer.port.intValue == 8443;
        }), 0, buffer, 3, "2001:db8::10", 8443);
        buffer[0] = 'z';
        CHECK(HBWait(2, ^BOOL{ return rejected && reply; }));
        puts("HacBox transparent proxy native checks passed");
        return 0;
    }
}
