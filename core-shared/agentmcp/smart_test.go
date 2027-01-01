package agentmcp

import (
	"encoding/json"
	"testing"
)

func TestSmartToolContract(t *testing.T) {
	if len(catalog()) != 10 || Required("agent/smart/get") != Read {
		t.Fatal("smart read contract")
	}
	for _, action := range []string{"set", "select", "probe", "reset"} {
		if Required("agent/smart/"+action) != Control {
			t.Fatal(action)
		}
	}
	for _, raw := range []string{
		`{}`, `{"groupId":1,"dryRun":true}`, `{"enabled":null}`, `{"strategy":"bad"}`, `{"latencyWeight":101}`,
		`{"stickyTtlSec":0}`, `{"toleranceMs":-1}`, `{"probeIntervalSec":59}`, `{"priorityRules":"[:3"}`,
		`{"priorityRules":"a:NaN"}`, `{"priorityRules":"bad"}`, `{"excludedNodeNames":[3]}`, `{"excludedNodeNames":["   "]}`,
		`{"active":true}`, `{"enabled":true,"dryrun":true}`, `{"enabled":true,"enabled":false}`,
	} {
		if ValidSmartParams("agent/smart/set", json.RawMessage(raw)) {
			t.Error("accepted", raw)
		}
	}
	for _, raw := range []string{`{"enabled":false,"groupId":0}`, `{"priorityRules":"^us:1.5;hk:2","stickySession":false,"toleranceMs":0,"probeIntervalSec":60}`,
		`{"excludedNodeNames":[],"priorityRules":"","excludeRegex":""}`} {
		if !ValidSmartParams("agent/smart/set", json.RawMessage(raw)) {
			t.Error("rejected", raw)
		}
	}
	if ValidSmartParams("agent/smart/select", []byte(`{"groupId":0}`)) || ValidSmartParams("agent/smart/get", []byte(`{"enabled":true}`)) {
		t.Fatal("action boundary")
	}
}

func TestRegexLabelPreservesRE2AndRedactsSecrets(t *testing.T) {
	for _, safe := range []string{
		"", `(?i)HK|JP`, `(?:HK|SG|US)`, `HK-\d+`, `\[IEPL\]`, `\.jp$`,
		`(?i)HK-IPLC:2;JP-\d+:0.8`, `^US.*?(?:01|02)$`,
	} {
		if got := RegexLabel(safe); got != safe {
			t.Errorf("RegexLabel(%q) = %q, want unchanged", safe, got)
		}
	}
	for _, secret := range []string{
		"https://example.invalid/credential",
		"^/home/fixture/local$", "^C:/fixture/location", `^C:\Users\fixture`, "(?i)^/var/run",
		"foo?token=secret",
		`C:\Users\alice\secret`,
		`\\server\share`,
		"/etc/passwd",
		"password=12345",
		"bearer abcdef",
		"user@example.com",
		"550e8400-e29b-41d4-a716-446655440000",
		"AbCdEf1234567890GhIjKl1234567890",
	} {
		if got := RegexLabel(secret); got != "[redacted]" {
			t.Errorf("RegexLabel(%q) = %q, want [redacted]", secret, got)
		}
	}
	// End-to-end HTTP wire scrub must preserve safe RE2 fields while redacting secrets and tokens.
	secrets := Secrets{BearerToken: "hb_mcp_secret_token_value"}
	scrubbed := scrub(map[string]any{
		"effective": map[string]any{
			"includeRegex":  `(?i)HK|JP`,
			"excludeRegex":  `\[info\]|\d+GB`,
			"priorityRules": `(?i)HK-\d+:1.5`,
		},
		"leak": map[string]any{
			"includeRegex":  "https://example.invalid/x",
			"excludeRegex":  "prefix_" + secrets.BearerToken,
			"priorityRules": `foo?token=bar`,
		},
	}, secrets).(map[string]any)
	eff := scrubbed["effective"].(map[string]any)
	if eff["includeRegex"] != `(?i)HK|JP` || eff["excludeRegex"] != `\[info\]|\d+GB` || eff["priorityRules"] != `(?i)HK-\d+:1.5` {
		t.Fatalf("scrub corrupted valid RE2 fields: %+v", eff)
	}
	leak := scrubbed["leak"].(map[string]any)
	for _, k := range []string{"includeRegex", "excludeRegex", "priorityRules"} {
		if leak[k] != "[redacted]" {
			t.Fatalf("scrub failed to redact %s: %v", k, leak[k])
		}
	}
}
