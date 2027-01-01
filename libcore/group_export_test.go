package libcore

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hacrubin/hacbox/core-shared/subscription"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

func TestGroupYamlMobileBridge(t *testing.T) {
	const input = `{
 "profiles":[
   {"id":7,"groupId":9,"name":"demo","config":{"protocol":"SOCKS5","server":"demo.invalid","serverPort":1080}},
   {"id":8,"groupId":9,"name":"custom","config":{"protocol":"CUSTOM"}}
 ],
 "policyGroups":[{"tag":"Pick","type":"selector","memberRefs":["node:7","direct"]}],
 "rules":[{"name":"demo","enabled":true,"domains":"example.invalid","outbound":"pg:Pick"}],
 "finalOutbound":"pg:Pick"
 }`
	raw, err := ExportGroupYamlJson(input)
	var result subscription.ExportResult
	if err != nil || json.Unmarshal([]byte(raw), &result) != nil || result.Exported != 1 || result.Skipped != 1 {
		t.Fatal("invalid mobile export result")
	}
	got, err := ParseGroupNodesJson(result.Content)
	var nodes []subscription.ParsedProxy
	if err != nil || json.Unmarshal([]byte(got), &nodes) != nil || len(nodes) != 1 || nodes[0].Name != "demo" || nodes[0].Config.ServerPort != 1080 {
		t.Fatal("node-only mobile import failed")
	}
	got, err = ParseFullSubscriptionJson(result.Content)
	var bundle subscription.ParsedBundle
	if err != nil || json.Unmarshal([]byte(got), &bundle) != nil || !bundle.ValidatedByCore || len(bundle.PolicyGroups) != 1 || len(bundle.Rules) != 1 || bundle.FinalOutbound != "Pick" {
		t.Fatal("full mobile import failed")
	}
	if _, err := ExportGroupYamlJson("{}"); err == nil {
		t.Fatal("missing profiles accepted")
	}
	if got, err := ParseGroupNodesJson("socks5://demo.invalid:1080"); err != nil || got != "[]" {
		t.Fatal("missing plain link fallback")
	}
	if _, err := ParseGroupNodesJson(strings.Repeat(" ", (16<<20)+1)); err == nil {
		t.Fatal("oversized mobile import accepted")
	}
}

func TestGroupNodesMobileDetour(t *testing.T) {
	const input = `proxies:
  - {name: exit, type: socks5, server: exit.invalid, port: 1080}
  - {name: front, type: socks5, server: front.invalid, port: 1080, dialer-proxy: exit}
`
	got, err := ParseGroupNodesJson(input)
	var nodes []subscription.ParsedProxy
	if err != nil || json.Unmarshal([]byte(got), &nodes) != nil || len(nodes) != 2 || nodes[1].DialerProxyIndex == nil || *nodes[1].DialerProxyIndex != 0 {
		t.Fatal("missing zero-based upstream reference")
	}
	if _, err := ParseGroupNodesJson(strings.Replace(input, "dialer-proxy: exit", "dialer-proxy: missing", 1)); err == nil {
		t.Fatal("node import silently discarded upstream")
	}
}

func TestShadowTLSMobileImportRefreshAndProbe(t *testing.T) {
	for _, address := range []string{"", `"server":"inner.example","server_port":8388,`} {
		doc := `{"outbounds":[
    {"type":"shadowsocks","tag":"inner",` + address + `"method":"aes-128-gcm","password":"test","detour":"outer"},
    {"type":"shadowtls","tag":"outer","version":3,"password":"test","server":"127.0.0.1","server_port":443,"tls":{"enabled":true,"server_name":"edge.example"}},
    {"type":"selector","tag":"pick","outbounds":["inner"]}
  ]}`
		raw, err := ParseGroupNodesJson(doc)
		if err != nil {
			t.Fatal(err)
		}
		var nodes []subscription.ParsedProxy
		if err = json.Unmarshal([]byte(raw), &nodes); err != nil {
			t.Fatal(err)
		}
		var cached string
		for _, mode := range []string{"nodes", "full", "refresh"} {
			if mode != "nodes" {
				if mode == "refresh" {
					doc = strings.Replace(doc, "443", "8443", 1)
				}
				full, err := ParseFullSubscriptionWithCacheJson(doc, 0, "", cached)
				if err != nil {
					t.Fatal(err)
				}
				var b subscription.ParsedBundle
				if err = json.Unmarshal([]byte(full), &b); err != nil || !b.ValidatedByCore {
					t.Fatal("invalid mobile bundle")
				}
				nodes = b.Proxies
			}
			if len(nodes) != 2 || nodes[0].DialerProxyIndex == nil || *nodes[0].DialerProxyIndex != 1 {
				t.Fatal("lost forward reference")
			}
			if mode == "refresh" && nodes[1].Config.ServerPort != 8443 {
				t.Fatal("stale cached shell")
			}
			nodes[0].Config.DetourRef = "node:42"
			profiles := []topology.ProfileInput{{ID: 41, GroupID: 1, Name: "inner", Config: nodes[0].Config}, {ID: 42, GroupID: 1, Name: "outer", Config: nodes[1].Config}}
			cache, _ := json.Marshal(profiles)
			cached = string(cache)
			req, _ := json.Marshal(topology.CompileRequest{ActiveProfileID: 41, ActiveGroupID: 1, Profiles: profiles, OutboundMode: "RULE", PolicyGroupsEnabled: mode != "nodes", PolicyGroups: []topology.PolicyGroupInput{{Tag: "pick", Type: "selector", IncludeAllNodes: true}}})
			for _, probe := range []bool{false, true} {
				var compiled string
				if probe {
					compiled, err = CompileUrlTestTopologyJson(string(req), 41, "probe")
				} else {
					compiled, err = CompileTopologyJson(string(req))
				}
				if err != nil {
					t.Fatal(err)
				}
				var result topology.CompileResult
				if err = json.Unmarshal([]byte(compiled), &result); err != nil {
					t.Fatal(err)
				}
				var inner, outer map[string]any
				for _, ob := range result.Outbounds {
					switch ob["type"] {
					case "shadowtls":
						outer = ob
					case "shadowsocks":
						inner = ob
					case "selector":
						if len(ob["outbounds"].([]any)) != 1 {
							t.Fatal("shadow transport automatically added to selector")
						}
					}
				}
				if inner == nil || outer == nil || inner["detour"] != outer["tag"] {
					t.Fatal("missing compiled chain")
				}
				root, _ := json.Marshal(map[string]any{"outbounds": result.Outbounds, "route": map[string]any{"final": result.PrimaryTag}})
				if err = CheckConfig(string(root)); err != nil {
					t.Fatalf("%s probe=%v: %v", mode, probe, err)
				}
			}
		}
	}
}

func TestSmartCandidateIDsMobileBridge(t *testing.T) {
	const nodes = `[
        {"id":10,"protocol":"HTTP","name":"US one"},
        {"id":2,"protocol":"SOCKS5","name":"US 剩余流量"},
        {"id":3,"protocol":"SHADOWTLS","name":"US transport"},
        {"id":4,"protocol":"CUSTOM","name":"US custom"},
        {"id":5,"protocol":"SOCKS5","name":"US exclude"},
        {"id":6,"protocol":"HTTP","name":"HK"},
        {"id":7,"protocol":"SHADOWSOCKS","name":"US two"}
    ]`
	ids, err := SmartCandidateIDsJSON(`{"excludeInfoNodes":true,"includeRegex":"^US","excludeRegex":"exclude"}`, nodes)
	if err != nil || ids != "[10,7]" {
		t.Fatalf("unexpected candidate order or filter: %q %v", ids, err)
	}
	if _, err := SmartCandidateIDsJSON(`{"includeRegex":"["}`, "[]"); err == nil {
		t.Fatal("invalid regex accepted without a running core")
	}
	ids, err = SmartCandidateIDsJSON(`{"includeRegex":"^unmatched"}`, nodes)
	if err != nil || ids != "[]" {
		t.Fatalf("empty result must be a JSON array: %q %v", ids, err)
	}
	// Regression: an active group override embedded in the payload must never
	// overwrite the caller-resolved top-level filter or mask an invalid regex.
	ids, err = SmartCandidateIDsJSON(
		`{"activeGroupId":1,"includeRegex":"^HK","groupOverrides":{"1":{"includeRegex":"^US"}}}`,
		nodes,
	)
	if err != nil || ids != "[6]" {
		t.Fatalf("activeGroupId override leaked into resolved filter: %q %v", ids, err)
	}
	if _, err := SmartCandidateIDsJSON(
		`{"activeGroupId":1,"includeRegex":"[","groupOverrides":{"1":{"includeRegex":"^US"}}}`,
		"[]",
	); err == nil {
		t.Fatal("invalid top-level regex masked by activeGroupId override")
	}
}
