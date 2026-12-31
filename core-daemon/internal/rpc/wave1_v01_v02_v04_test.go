package rpc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/agent"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/store"
)

func TestV01GroupSaveUpgradeAutoEnablesPolicyGroups(t *testing.T) {
	clashYAML := `
proxies:
  - name: "Node-A"
    type: vless
    server: node-a.example
    port: 443
    uuid: 11111111-2222-3333-4444-555555555555
proxy-groups:
  - name: "Proxy"
    type: select
    proxies:
      - "Node-A"
      - DIRECT
rules:
  - MATCH,Proxy
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(clashYAML))
	}))
	defer srv.Close()

	s := newTestRPCServer(t)
	grp, err := s.store.CreateGroup(model.ProxyGroup{
		Name:            "TestSub",
		Type:            model.GroupSubscription,
		SubscriptionUrl: srv.URL,
		ImportMode:      "NODES_ONLY",
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if s.store.Settings().PolicyGroupsEnabled {
		t.Fatal("expected PolicyGroupsEnabled=false initially")
	}

	// Upgrade NODES_ONLY -> FULL_CONFIG via group/save.
	upgraded := grp
	upgraded.ImportMode = "FULL_CONFIG"
	raw, _ := json.Marshal(upgraded)
	if _, err := s.dispatch("group/save", raw); err != nil {
		t.Fatalf("group/save upgrade: %v", err)
	}
	if !s.store.Settings().PolicyGroupsEnabled {
		t.Fatal("expected PolicyGroupsEnabled=true after upgrading subscription NODES_ONLY -> FULL_CONFIG with policy groups")
	}
}

func TestV02InfoNodeSkippingAndFallbackSelection(t *testing.T) {
	makeProfile := func(id int64, name, server string) model.ProxyProfile {
		cfg := model.DefaultProxyConfig()
		cfg.Protocol = model.ProtocolVLESS
		cfg.Server = server
		cfg.ServerPort = 443
		cfg.UUID = "11111111-2222-3333-4444-555555555555"
		return model.ProxyProfile{
			ID:        id,
			GroupID:   1,
			Name:      name,
			Protocol:  model.ProtocolVLESS,
			Config:    cfg,
			LatencyMs: -1,
		}
	}

	profiles := []model.ProxyProfile{
		makeProfile(1, "Info-Loopback-v4", "127.0.0.1"),
		makeProfile(2, "Info-Loopback-Zero", "0.0.0.0"),
		makeProfile(3, "Info-Loopback-v6", "::1"),
		makeProfile(4, "Info-Localhost", "localhost"),
		makeProfile(5, "Info-Placeholder", "example.com"),
		makeProfile(6, "最新网址", "a.example"),
		makeProfile(7, "官方群组", "b.example"),
		makeProfile(8, "每月重置流量", "c.example"),
		makeProfile(9, "Real-Node-HK", "hk.example"),
	}

	picked, ok := store.PickDefaultProfile(profiles, 0)
	if !ok {
		t.Fatal("expected PickDefaultProfile to succeed")
	}
	if picked.ID != 9 {
		t.Fatalf("expected PickDefaultProfile to skip loopback/info rows and pick ID=9, got ID=%d (%s)", picked.ID, picked.Name)
	}

	// Verify DeleteProfile fallback (firstProfileIDLocked) also picks non-info node instead of Profiles[0].
	s := newTestRPCServer(t)
	g, err := s.store.CreateGroup(model.ProxyGroup{Name: "Sub", Type: model.GroupManual})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	pInfo := makeProfile(0, "Dummy Row", "127.0.0.1")
	pInfo.GroupID = g.ID
	pReal := makeProfile(0, "Real Node", "real.example")
	pReal.GroupID = g.ID
	pSel := makeProfile(0, "Selected Node", "sel.example")
	pSel.GroupID = g.ID

	savedInfo, err := s.store.SaveProfile(pInfo)
	if err != nil {
		t.Fatalf("SaveProfile info: %v", err)
	}
	savedReal, err := s.store.SaveProfile(pReal)
	if err != nil {
		t.Fatalf("SaveProfile real: %v", err)
	}
	savedSel, err := s.store.SaveProfile(pSel)
	if err != nil {
		t.Fatalf("SaveProfile sel: %v", err)
	}
	_, _ = s.store.UpdateSettings(func(st *model.AppSettings) {
		st.SelectedProfileId = savedSel.ID
		st.SelectedGroupId = g.ID
	})
	if err := s.store.DeleteProfile(savedSel.ID); err != nil {
		t.Fatalf("DeleteProfile: %v", err)
	}
	if got := s.store.Settings().SelectedProfileId; got != savedReal.ID {
		t.Fatalf("expected fallback SelectedProfileId=%d (skipping info node %d), got %d", savedReal.ID, savedInfo.ID, got)
	}
}

func TestV04RuleSaveValidatesOutboundTargetsForAllEnabledRules(t *testing.T) {
	s := newTestRPCServer(t)
	gSub, err := s.store.CreateGroup(model.ProxyGroup{Name: "FullSub", Type: model.GroupSubscription, ImportMode: "FULL_CONFIG"})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	cfg := model.DefaultProxyConfig()
	cfg.Server = "edge.example"
	cfg.UUID = "11111111-2222-3333-4444-555555555555"
	savedProf, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID:  gSub.ID,
		Name:     "Edge",
		Protocol: model.ProtocolVLESS,
		Config:   cfg,
	})
	if err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	if _, err := s.store.SavePolicyGroup(model.PolicyGroup{
		Tag:             "GlobalPG",
		Type:            "selector",
		OriginGroupId:   0,
		IncludeAllNodes: true,
	}); err != nil {
		t.Fatalf("SavePolicyGroup global: %v", err)
	}
	if _, err := s.store.SavePolicyGroup(model.PolicyGroup{
		Tag:             "SubPG",
		Type:            "selector",
		OriginGroupId:   gSub.ID,
		IncludeAllNodes: true,
	}); err != nil {
		t.Fatalf("SavePolicyGroup sub: %v", err)
	}

	dispatchRule := func(r model.RoutingRule) error {
		raw, _ := json.Marshal(r)
		_, err := s.dispatch("rule/save", raw)
		return err
	}

	// 1. Missing pg: target rejected for non-quick enabled rule.
	if err := dispatchRule(model.RoutingRule{
		Name:           "BadPG",
		Enabled:        true,
		DomainSuffixes: "bad.example",
		Outbound:       "pg:NonExistent",
		OriginGroupId:  0,
	}); err == nil {
		t.Fatal("expected error saving enabled rule targeting missing pg:NonExistent")
	}

	// 2. Cross-scope pg: target rejected (global rule referencing SubPG).
	if err := dispatchRule(model.RoutingRule{
		Name:           "CrossScopePG",
		Enabled:        true,
		DomainSuffixes: "cross.example",
		Outbound:       "pg:SubPG",
		OriginGroupId:  0,
	}); err == nil {
		t.Fatal("expected error saving global rule targeting subscription-scoped pg:SubPG")
	}

	// 3. Valid in-scope pg: target succeeds (both global and subscription-scoped).
	if err := dispatchRule(model.RoutingRule{
		Name:           "GoodGlobalPG",
		Enabled:        true,
		DomainSuffixes: "good-global.example",
		Outbound:       "pg:GlobalPG",
		OriginGroupId:  0,
	}); err != nil {
		t.Fatalf("expected valid global pg:GlobalPG rule to succeed: %v", err)
	}
	if err := dispatchRule(model.RoutingRule{
		Name:           "GoodSubPG",
		Enabled:        true,
		DomainSuffixes: "good-sub.example",
		Outbound:       "pg:SubPG",
		OriginGroupId:  gSub.ID,
	}); err != nil {
		t.Fatalf("expected valid sub pg:SubPG rule to succeed: %v", err)
	}

	// 4. Missing or invalid node: target rejected; existing node: target accepted.
	if err := dispatchRule(model.RoutingRule{
		Name:           "BadNode",
		Enabled:        true,
		DomainSuffixes: "badnode.example",
		Outbound:       "node:999999",
	}); err == nil {
		t.Fatal("expected error saving enabled rule targeting missing node:999999")
	}
	if err := dispatchRule(model.RoutingRule{
		Name:           "InvalidNode",
		Enabled:        true,
		DomainSuffixes: "invalidnode.example",
		Outbound:       "node:abc",
	}); err == nil {
		t.Fatal("expected error saving enabled rule targeting malformed node:abc")
	}
	if err := dispatchRule(model.RoutingRule{
		Name:           "GoodNode",
		Enabled:        true,
		DomainSuffixes: "goodnode.example",
		Outbound:       "node:" + formatID(savedProf.ID),
	}); err != nil {
		t.Fatalf("expected valid node:%d rule to succeed: %v", savedProf.ID, err)
	}
}

func TestSettingsUpdateAndAgentCoreLogLevel(t *testing.T) {
	s := newTestRPCServer(t)

	// Field-projected update via RPC settings/update.
	patchRaw, _ := json.Marshal(map[string]any{
		"settings": map[string]any{"coreLogLevel": "disabled"},
		"fields":   []string{"coreLogLevel"},
	})
	if _, err := s.dispatch("settings/update", patchRaw); err != nil {
		t.Fatalf("settings/update(coreLogLevel=disabled): %v", err)
	}
	if got := s.store.Settings().CoreLogLevel; got != "disabled" {
		t.Fatalf("CoreLogLevel = %q, want disabled", got)
	}

	// Legacy bulk update omitting coreLogLevel must preserve existing value instead of resetting to info.
	legacySettings := s.store.Settings()
	legacySettings.CoreLogLevel = ""
	bulkRaw, _ := json.Marshal(map[string]any{
		"settings": legacySettings,
	})
	if _, err := s.dispatch("settings/update", bulkRaw); err != nil {
		t.Fatalf("bulk settings/update: %v", err)
	}
	if got := s.store.Settings().CoreLogLevel; got != "disabled" {
		t.Fatalf("bulk settings/update clobbered CoreLogLevel: got %q, want disabled", got)
	}

	// Agent PatchSettings & RedactSettings support coreLogLevel and reject invalid values.
	next, err := agent.PatchSettings(s.store.Settings(), map[string]json.RawMessage{
		"coreLogLevel": json.RawMessage(`"warning"`),
	})
	if err != nil {
		t.Fatalf("agent.PatchSettings(warning): %v", err)
	}
	if next.CoreLogLevel != "warn" {
		t.Fatalf("agent normalized CoreLogLevel = %q, want warn", next.CoreLogLevel)
	}
	if _, err := agent.PatchSettings(next, map[string]json.RawMessage{
		"coreLogLevel": json.RawMessage(`"bogus"`),
	}); err == nil {
		t.Fatal("expected agent.PatchSettings to reject bogus coreLogLevel")
	}
	redacted := agent.RedactSettings(next)
	if redacted["coreLogLevel"] != "warn" {
		t.Fatalf("RedactSettings coreLogLevel = %v, want warn", redacted["coreLogLevel"])
	}
}
