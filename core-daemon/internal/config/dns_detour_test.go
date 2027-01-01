package config

import (
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"testing"
)

func TestRemoteResolverAndPrivateIP(t *testing.T) {
	remote := parseDnsServer("https://dns.example/dns-query", "dns-remote", "proxy", "dns-local")
	if remote["domain_resolver"] != nil || remote["detour"] != "proxy" {
		t.Fatal(remote)
	}
	local := parseDnsServer("https://dns.example/dns-query", "dns-direct", "", "dns-local")
	if local["domain_resolver"] != "dns-local" {
		t.Fatal(local)
	}
	rules := BuildRouteRules(model.RoutingRule{RuleSets: "geoip-private", Outbound: "direct", Enabled: true}, nil)
	if len(rules) != 1 || rules[0].(map[string]any)["ip_is_private"] != true {
		t.Fatal(rules)
	}
}

func TestInvertPrivateAndFileUseOneMatcher(t *testing.T) {
	for _, domain := range []string{"", "host.example"} {
		rules := BuildRouteRules(model.RoutingRule{RuleSets: "geoip-private,geoip-cn", Domains: domain, Invert: true, Outbound: "direct", Enabled: true}, map[string]bool{"geoip-cn": true})
		if len(rules) != 1 {
			t.Fatal(rules)
		}
		m := rules[0].(map[string]any)
		tags, _ := m["rule_set"].([]string)
		if m["ip_is_private"] != true || m["invert"] != true || len(tags) != 1 || tags[0] != "geoip-cn" || (m["domain"] != nil) != (domain != "") {
			t.Fatal(m)
		}
	}
}

func TestLocalSuffixModes(t *testing.T) {
	for _, mode := range []string{"RULE", "DIRECT", "GLOBAL"} {
		st := model.DefaultAppSettings()
		st.OutboundMode = mode
		st.LocalDnsDomainSuffixes = "intranet.example"
		dns := buildDnsObjectWithDetour(st, nil, mode != "DIRECT", false, nil, nil, false, false, "")
		got := false
		rules, _ := dns["rules"].([]any)
		for _, raw := range rules {
			r := raw.(map[string]any)
			if r["domain_suffix"] != nil && r["server"] == "dns-local" {
				got = true
			}
		}
		if got != (mode != "GLOBAL") {
			t.Fatal(mode, got)
		}
	}
}
