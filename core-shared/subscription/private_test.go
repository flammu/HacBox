package subscription

import "testing"

func TestPrivateGeoIPUsesIPMatcher(t *testing.T) {
	for _, kind := range []string{"LAN", "PRIVATE"} {
		bundle, err := ParseFullConfig("proxies:\n  - {name: test, type: http, server: test.example, port: 1080}\nrules:\n  - GEOIP," + kind + ",DIRECT\n  - RULE-SET,custom,PROXY\n  - MATCH,PROXY\n")
		if err != nil {
			t.Fatal(err)
		}
		if len(bundle.Rules) != 1 || bundle.Rules[0].RuleSets != "geoip-private" || len(bundle.Warnings) == 0 {
			t.Fatalf("rules=%+v warnings=%d", bundle.Rules, len(bundle.Warnings))
		}
	}
}

func TestCommonClashSetsBeforeCNDirect(t *testing.T) {
	b, err := ParseFullConfig(`proxies:
  - {name: exit, type: http, server: relay.example, port: 8080}
rules:
  - RULE-SET,external-ads,REJECT
  - GEOIP,US,exit
  - GEOIP,TELEGRAM,exit
  - GEOSITE,youtube,exit
  - IP-ASN,64512,exit
  - SRC-IP-CIDR,192.0.2.0/24,exit
  - GEOIP,CN,DIRECT
  - MATCH,exit`)
	if err != nil {
		t.Fatal(err)
	}
	if err = FinalizeFullBundle(b, nil); err != nil {
		t.Fatal(err)
	}
	if len(b.Warnings) == 0 || b.FinalOutbound != "exit" || len(b.Rules) != 2 || b.Rules[0].SourceIpCidrs != "192.0.2.0/24" || b.Rules[1].RuleSets != "geoip-cn" || b.Rules[1].Outbound != "DIRECT" {
		t.Fatal(b.Rules, b.Warnings)
	}
}

func TestUnknownMatcherCannotBecomeDirect(t *testing.T) {
	for _, rule := range []string{"UNKNOWN,foo,exit", "NETWORK,invalid,REJECT", "DOMAIN-REGEX,[,exit", "RULE-SET,external,REJECT"} {
		b, err := ParseFullConfig("proxies:\n  - {name: exit, type: http, server: relay.example, port: 8080}\nrules:\n  - " + rule + "\n  - FINAL,DIRECT\n")
		if err != nil {
			t.Fatal(err)
		}
		if FinalizeFullBundle(b, nil) == nil && b.FinalOutbound == "DIRECT" {
			t.Fatal(rule, "fell through to direct")
		}
	}
}

func TestExternalSetChecksEffectiveDefault(t *testing.T) {
	for _, tc := range []struct {
		members string
		fail    bool
	}{
		{"DIRECT, exit", true}, {"exit, DIRECT", false},
		{"missing, DIRECT, exit", true}, {"missing, exit, DIRECT", false},
		{"missing, PASS, exit", true}, {"REJECT, DIRECT, exit", false},
	} {
		b, err := ParseFullConfig(`proxies:
  - {name: exit, type: http, server: relay.example, port: 8080}
proxy-groups:
  - {name: defaultGroup, type: select, proxies: [nested]}
  - {name: nested, type: select, proxies: [` + tc.members + `]}
rules:
  - RULE-SET,external,REJECT
  - GEOIP,CN,DIRECT
  - MATCH,defaultGroup`)
		if err != nil {
			t.Fatal(err)
		}
		if err = FinalizeFullBundle(b, nil); (err != nil) != tc.fail {
			t.Errorf("default %s: error=%v", tc.members, err)
		}
	}
}

func TestExternalSetWaitsForProviderBeforeCheckingFirstMember(t *testing.T) {
	b, err := ParseFullConfig(`proxy-providers:
  pool: {type: http, url: https://provider.example/nodes.yaml}
proxy-groups:
  - {name: Main, type: select, proxies: [remote, DIRECT], use: [pool]}
rules:
  - RULE-SET,external,exit
  - MATCH,Main`)
	if err != nil {
		t.Fatal(err)
	}
	if MergeProviderProxies(b, b.ProxyProviders[0], `proxies:
  - {name: remote, type: http, server: relay.example, port: 8080}`) != 1 {
		t.Fatal("failed to merge fixture")
	}
	if err := FinalizeFullBundle(b, nil); err != nil {
		t.Fatal(err)
	}
}
