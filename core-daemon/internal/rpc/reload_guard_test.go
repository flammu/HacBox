package rpc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

func TestDeleteTimedOutPreservesSelectedAndSkipsReloadInPolicyMode(t *testing.T) {
	s, _, first, second := newPolicySelectionServer(t, "")
	third, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID:   first.GroupID,
		Name:      "Dead-3",
		Protocol:  model.ProtocolSOCKS5,
		Config:    model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1083},
		LatencyMs: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Mark active selected profile first as latency=0 too: DeleteTimedOutProfiles MUST protect it!
	first.LatencyMs = 0
	second.LatencyMs = 45
	third.LatencyMs = 0
	if _, err := s.store.SaveProfile(first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.SaveProfile(second); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.SaveProfile(third); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.SelectedProfileId = first.ID
		st.SelectedGroupId = first.GroupID
		st.PolicyGroupsEnabled = true
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	genBefore := s.runtimeGen
	raw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
	res, err := s.dispatch("profiles/deleteTimedOut", raw)
	if err != nil {
		t.Fatalf("profiles/deleteTimedOut failed: %v", err)
	}
	out := res.(map[string]any)
	if removed, _ := out["removed"].(int); removed != 1 {
		t.Fatalf("expected 1 timed-out inactive node removed (selected preserved), got %d", removed)
	}
	if _, ok := s.store.GetProfile(first.ID); !ok {
		t.Fatal("selected active profile with LatencyMs==0 was wrongly deleted")
	}
	if _, ok := s.store.GetProfile(third.ID); ok {
		t.Fatal("inactive timed-out profile was not deleted")
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("deleting inactive timed-out node restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}
	snap := s.stateSnapshot()
	for _, g := range snap.RuntimeGroups {
		if slices.Contains(g.All, topology.NodeTag(third.ID)) {
			t.Fatalf("deleted node %s leaked as ghost card in runtimeGroups: %+v", topology.NodeTag(third.ID), g.All)
		}
	}
}

func TestDeduplicateAndDeleteInactiveSkipReloadInPolicyAndSmartModes(t *testing.T) {
	t.Run("policy_mode_dedup_and_delete_inactive_no_reload", func(t *testing.T) {
		s, _, first, second := newPolicySelectionServer(t, "")
		dup, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:   first.GroupID,
			Name:      "Dup-Of-Second",
			Protocol:  second.Protocol,
			Config:    second.Config,
			LatencyMs: 90,
		})
		if err != nil {
			t.Fatal(err)
		}
		second.LatencyMs = 20
		if _, err := s.store.SaveProfile(second); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		defer s.stopCore()

		genBefore := s.runtimeGen
		raw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
		if _, err := s.dispatch("profiles/deduplicate", raw); err != nil {
			t.Fatalf("profiles/deduplicate failed: %v", err)
		}
		if _, ok := s.store.GetProfile(dup.ID); ok {
			t.Fatal("duplicate profile was not deleted")
		}
		if s.runtimeGen != genBefore {
			t.Fatalf("deduplicating inactive duplicate restarted core: gen %d -> %d", genBefore, s.runtimeGen)
		}

		delRaw, _ := json.Marshal(map[string]int64{"profileId": second.ID})
		if _, err := s.dispatch("profile/delete", delRaw); err != nil {
			t.Fatalf("profile/delete failed: %v", err)
		}
		if s.runtimeGen != genBefore {
			t.Fatalf("deleting inactive profile restarted core: gen %d -> %d", genBefore, s.runtimeGen)
		}
	})

	t.Run("smart_mode_live_prune_without_restart", func(t *testing.T) {
		s, _, first, second := newPolicySelectionServer(t, "")
		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
			st.PolicyGroupsEnabled = false
			st.SmartMode.Enabled = true
			st.UrlTestUrl = "http://127.0.0.1:1/"
		}); err != nil {
			t.Fatal(err)
		}
		selRaw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
		if _, err := s.dispatch("smart/select", selRaw); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		defer s.stopCore()

		genBefore := s.runtimeGen
		delRaw, _ := json.Marshal(map[string]int64{"profileId": second.ID})
		if _, err := s.dispatch("profile/delete", delRaw); err != nil {
			t.Fatal(err)
		}
		if s.runtimeGen != genBefore {
			t.Fatalf("deleting non-last Smart candidate restarted core: gen %d -> %d", genBefore, s.runtimeGen)
		}
		groups := s.engine.OutboundGroups()
		if len(groups) != 1 || len(groups[0].All) != 1 || groups[0].All[0] != topology.NodeTag(first.ID) {
			t.Fatalf("Smart pool was not live-pruned: %+v", groups)
		}
	})
}

func TestPolicyHiddenAndNonPrimaryReorderSkipReload(t *testing.T) {
	s, primary, first, _ := newPolicySelectionServer(t, "")
	secondPG, err := s.store.SavePolicyGroup(model.PolicyGroup{
		Tag:             "Streaming",
		Type:            "selector",
		IncludeAllNodes: true,
		OrderIndex:      1,
	})
	if err != nil {
		t.Fatal(err)
	}
	thirdPG, err := s.store.SavePolicyGroup(model.PolicyGroup{
		Tag:             "AI",
		Type:            "selector",
		IncludeAllNodes: true,
		OrderIndex:      2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.SelectedProfileId = first.ID
		st.PolicyGroupsEnabled = true
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	genBefore := s.runtimeGen
	// 1. Toggling UI-only `hidden` on an existing policy group MUST NOT restart core.
	secondPG.Hidden = true
	saveRaw, _ := json.Marshal(map[string]any{"group": secondPG})
	if _, err := s.dispatch("policy/save", saveRaw); err != nil {
		t.Fatalf("policy/save hidden failed: %v", err)
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("hidden-only policy/save restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}

	// 2. Reordering non-primary groups [primary, third, second] keeps primary intact -> MUST NOT restart core!
	reorderNonPrimary, _ := json.Marshal(map[string]any{"ids": []int64{primary.ID, thirdPG.ID, secondPG.ID}})
	if _, err := s.dispatch("policy/reorder", reorderNonPrimary); err != nil {
		t.Fatalf("policy/reorder non-primary failed: %v", err)
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("non-primary policy/reorder restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}

	// 3. Promoting thirdPG to index 0 changes PrimaryTag -> MUST restart core!
	reorderPrimary, _ := json.Marshal(map[string]any{"ids": []int64{thirdPG.ID, primary.ID, secondPG.ID}})
	if _, err := s.dispatch("policy/reorder", reorderPrimary); err != nil {
		t.Fatalf("policy/reorder primary failed: %v", err)
	}
	if s.runtimeGen != genBefore+1 {
		t.Fatalf("primary-changing policy/reorder did not reload core: gen %d -> %d", genBefore, s.runtimeGen)
	}
}

func TestSettingsUpdateNoOpControllerSmartDirectAndHideTimeoutSkipReload(t *testing.T) {
	s, _, _, _ := newPolicySelectionServer(t, "")
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "DIRECT"
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
		st.ExternalController.Enabled = false
		st.ExternalController.Native.Enabled = false
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	genBefore := s.runtimeGen

	// 1. Editing disabled controller fields (port/secret/panelUrl) MUST NOT reload core.
	st := s.store.Settings()
	st.ExternalController.Port = 19090
	st.ExternalController.Secret = "disabled-secret-1234"
	st.ExternalController.PanelURL = "https://board.example/ui"
	st.ExternalController.Native.Port = 19091
	st.ExternalController.Native.Secret = "disabled-native-1234"
	raw, _ := json.Marshal(map[string]any{"settings": st, "fields": []string{"externalController"}, "reloadIfRunning": true})
	if _, err := s.dispatch("settings/update", raw); err != nil {
		t.Fatalf("disabled controller settings/update failed: %v", err)
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("editing disabled controller fields restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}

	// 2. Editing Smart settings in DIRECT mode MUST NOT reload core.
	st = s.store.Settings()
	st.SmartMode.Strategy = "low_latency"
	st.SmartMode.ToleranceMs = 80
	raw, _ = json.Marshal(map[string]any{"settings": st, "fields": []string{"smartMode"}, "reloadIfRunning": true})
	if _, err := s.dispatch("settings/update", raw); err != nil {
		t.Fatalf("smart settings/update in DIRECT mode failed: %v", err)
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("editing Smart settings in DIRECT mode restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}

	// 3. Toggling hideTimeoutNodes persists via field projection & MUST NOT reload core.
	st = s.store.Settings()
	st.HideTimeoutNodes = true
	raw, _ = json.Marshal(map[string]any{"settings": st, "fields": []string{"hideTimeoutNodes"}, "reloadIfRunning": false})
	if _, err := s.dispatch("settings/update", raw); err != nil {
		t.Fatalf("hideTimeoutNodes settings/update failed: %v", err)
	}
	if !s.store.Settings().HideTimeoutNodes {
		t.Fatal("hideTimeoutNodes did not persist via field projection")
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("toggling hideTimeoutNodes restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}

	// 4. Editing Tailscale while disabled with reloadIfRunning=true MUST NOT reload core.
	st = s.store.Settings()
	st.Tailscale.Hostname = "test-disabled-host"
	raw, _ = json.Marshal(map[string]any{"settings": st, "fields": []string{"tailscale"}, "reloadIfRunning": true})
	if _, err := s.dispatch("settings/update", raw); err != nil {
		t.Fatalf("disabled tailscale settings/update failed: %v", err)
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("editing disabled tailscale restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}
}

func TestPanelURLPathOnlySkipsReloadWhenClashEnabled(t *testing.T) {
	s, _, _, _ := newPolicySelectionServer(t, "")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "DIRECT"
		st.ExternalController.Enabled = true
		st.ExternalController.Host = "127.0.0.1"
		st.ExternalController.Port = port
		st.ExternalController.Secret = "clash-secret-123456"
		st.ExternalController.PanelURL = "https://d.metacubex.one/"
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	genBefore := s.runtimeGen
	st := s.store.Settings()
	st.ExternalController.PanelURL = "https://d.metacubex.one/ui"
	raw, _ := json.Marshal(map[string]any{"settings": st, "fields": []string{"externalController"}, "reloadIfRunning": true})
	if _, err := s.dispatch("settings/update", raw); err != nil {
		t.Fatalf("same-origin PanelURL edit failed: %v", err)
	}
	if s.runtimeGen != genBefore {
		t.Fatalf("same-origin PanelURL edit restarted core: gen %d -> %d", genBefore, s.runtimeGen)
	}
}

func TestDeleteInactiveMemberInURLTestAndFallbackReloadsRunningCore(t *testing.T) {
	for _, groupType := range []string{topology.GroupTypeURLTest, topology.GroupTypeFallback} {
		t.Run(groupType, func(t *testing.T) {
			s, _, first, second := newPolicySelectionServer(t, "")
			third, err := s.store.SaveProfile(model.ProxyProfile{
				GroupID:   first.GroupID,
				Name:      "Auto-Member-3",
				Protocol:  model.ProtocolSOCKS5,
				Config:    model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1085},
				LatencyMs: 0,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.store.SavePolicyGroup(model.PolicyGroup{
				Tag:             "AutoPool",
				Type:            groupType,
				IncludeAllNodes: true,
				OrderIndex:      1,
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.startCore(); err != nil {
				t.Fatal(err)
			}
			defer s.stopCore()

			// Delete a member that is NOT currently selected/resolved, but IS inside AutoPool (urltest/fallback).
			// The core MUST reload so sing-box drops the deleted node from the live auto group.
			targetID := third.ID
			for _, g := range s.engine.OutboundGroups() {
				if g.Tag == "AutoPool" && (g.Selected == topology.NodeTag(targetID) || g.Resolved == topology.NodeTag(targetID)) {
					targetID = second.ID
				}
			}

			genBefore := s.runtimeGen
			delRaw, _ := json.Marshal(map[string]int64{"profileId": targetID})
			if _, err := s.dispatch("profile/delete", delRaw); err != nil {
				t.Fatalf("profile/delete failed: %v", err)
			}
			if s.runtimeGen <= genBefore {
				t.Fatalf("deleting member %d of live %s group skipped reload (gen stayed %d)", targetID, groupType, genBefore)
			}
			for _, g := range s.engine.OutboundGroups() {
				if g.Tag == "AutoPool" && slices.Contains(g.All, topology.NodeTag(targetID)) {
					t.Fatalf("deleted tag %s remained in live %s group %+v", topology.NodeTag(targetID), groupType, g.All)
				}
			}
		})
	}
}

func TestProfileSaveMovingOutOfActiveSmartGroupReloadsCore(t *testing.T) {
	s, _, first, second := newPolicySelectionServer(t, "")
	otherGroup, err := s.store.CreateGroup(model.ProxyGroup{Name: "OtherGroup", Type: model.GroupManual})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
		st.UrlTestUrl = "http://127.0.0.1:1/"
	}); err != nil {
		t.Fatal(err)
	}
	selRaw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
	if _, err := s.dispatch("smart/select", selRaw); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	genBefore := s.runtimeGen
	moved := second
	moved.GroupID = otherGroup.ID
	raw, _ := json.Marshal(moved)
	if _, err := s.dispatch("profile/save", raw); err != nil {
		t.Fatalf("profile/save move failed: %v", err)
	}
	if s.runtimeGen <= genBefore {
		t.Fatalf("moving profile out of active Smart group skipped reload (gen stayed %d)", genBefore)
	}
	for _, g := range s.engine.OutboundGroups() {
		if g.Type == "smart" && slices.Contains(g.All, topology.NodeTag(second.ID)) {
			t.Fatalf("moved profile %s remained in live Smart pool: %+v", topology.NodeTag(second.ID), g.All)
		}
	}
}

func TestSmartSelectChecksNodeProtocolWithConfigFallback(t *testing.T) {
	s := newTestRPCServer(t)
	s.state = model.StateStopped
	g, err := s.store.CreateGroup(model.ProxyGroup{Name: "SmartProto", Type: model.GroupManual})
	if err != nil {
		t.Fatal(err)
	}
	// Profile 1 has outer Protocol=CUSTOM (ineligible for Smart) even though Config.Protocol is SOCKS5.
	customOuter, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID:  g.ID,
		Name:     "Outer-Custom",
		Protocol: model.ProtocolCustom,
		Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1081},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Profile 2 has outer Protocol empty and Config.Protocol=SOCKS5 (eligible via fallback).
	fallbackProto, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID: g.ID,
		Name:    "Fallback-SOCKS5",
		Config:  model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1082},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.SmartMode.Enabled = true
		st.SelectedGroupId = g.ID
		st.SelectedProfileId = customOuter.ID
	}); err != nil {
		t.Fatal(err)
	}

	selRaw, _ := json.Marshal(map[string]int64{"groupId": g.ID})
	if _, err := s.dispatch("smart/select", selRaw); err != nil {
		t.Fatalf("smart/select failed: %v", err)
	}
	if got := s.store.Settings().SelectedProfileId; got != fallbackProto.ID {
		t.Fatalf("smart/select chose fallback profile %d, want %d (must skip outer Protocol=CUSTOM and accept Config.Protocol fallback)", got, fallbackProto.ID)
	}
}

func TestDeleteIdleSelectorMemberReloadsWhenClashControllerEnabled(t *testing.T) {
	s, pg, first, second := newPolicySelectionServer(t, "")
	otherGroup, err := s.store.CreateGroup(model.ProxyGroup{Name: "UnrelatedSub", Type: model.GroupManual})
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := s.store.SaveProfile(model.ProxyProfile{
		GroupID:  otherGroup.ID,
		Name:     "Unrelated-Node",
		Protocol: model.ProtocolSOCKS5,
		Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1099},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Scope the manual selector strictly to first's group so `unrelated` is not in the live selector.
	pg.IncludeAllNodes = false
	pg.SourceGroupIds = []int64{first.GroupID}
	pg.Selected = topology.NodeTag(first.ID)
	if _, err := s.store.SavePolicyGroup(pg); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	clashPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	const clashSecret = "clash-delete-guard-secret"

	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "RULE"
		st.PolicyGroupsEnabled = true
		st.SelectedProfileId = first.ID
		st.SelectedGroupId = first.GroupID
		st.ExternalController.Enabled = true
		st.ExternalController.Host = "127.0.0.1"
		st.ExternalController.Port = clashPort
		st.ExternalController.Secret = clashSecret
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()

	// Deleting a profile outside any live selector must still skip reload.
	genBeforeUnrelated := s.runtimeGen
	delUnrelated, _ := json.Marshal(map[string]int64{"profileId": unrelated.ID})
	if _, err := s.dispatch("profile/delete", delUnrelated); err != nil {
		t.Fatalf("profile/delete unrelated failed: %v", err)
	}
	if s.runtimeGen != genBeforeUnrelated {
		t.Fatalf("deleting unrelated group node with Clash enabled restarted core: gen %d -> %d", genBeforeUnrelated, s.runtimeGen)
	}

	// Deleting an idle member of the live manual selector MUST reload when Clash API is enabled
	// so external Clash dashboards neither list nor can PUT-select the deleted node.
	genBefore := s.runtimeGen
	delRaw, _ := json.Marshal(map[string]int64{"profileId": second.ID})
	if _, err := s.dispatch("profile/delete", delRaw); err != nil {
		t.Fatalf("profile/delete idle selector member failed: %v", err)
	}
	if s.runtimeGen <= genBefore {
		t.Fatalf("deleting idle selector member with ExternalController enabled skipped reload (gen stayed %d)", genBefore)
	}
	deletedTag := topology.NodeTag(second.ID)
	for _, g := range s.engine.OutboundGroups() {
		if g.Tag == pg.Tag && slices.Contains(g.All, deletedTag) {
			t.Fatalf("deleted tag %s remained in live selector %q: %+v", deletedTag, pg.Tag, g.All)
		}
	}

	// Confirm the live Clash API HTTP endpoint rejects selecting the deleted node.
	client := &http.Client{Timeout: 3 * time.Second}
	putBody, _ := json.Marshal(map[string]string{"name": deletedTag})
	req, err := http.NewRequest(http.MethodPut, fmt.Sprintf("http://127.0.0.1:%d/proxies/%s", clashPort, pg.Tag), bytes.NewReader(putBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clashSecret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Clash API PUT /proxies/%s failed: %v", pg.Tag, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		t.Fatalf("Clash API allowed selecting deleted node %s (HTTP %d)", deletedTag, resp.StatusCode)
	}
}

func TestProfileSaveCrossGroupSmartDetourHopAndStaleSelectedGroupReload(t *testing.T) {
	t.Run("smart_cross_group_detour_and_chain_hops", func(t *testing.T) {
		s, _, first, _ := newPolicySelectionServer(t, "")
		otherGroup, err := s.store.CreateGroup(model.ProxyGroup{Name: "RelayGroup", Type: model.GroupManual})
		if err != nil {
			t.Fatal(err)
		}
		hopC, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  otherGroup.ID,
			Name:     "Relay-Hop-C",
			Protocol: model.ProtocolSOCKS5,
			Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1091},
		})
		if err != nil {
			t.Fatal(err)
		}
		relayB, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  otherGroup.ID,
			Name:     "Relay-B",
			Protocol: model.ProtocolSOCKS5,
			Config: model.ProxyConfig{
				Protocol:   model.ProtocolSOCKS5,
				Server:     "127.0.0.1",
				ServerPort: 1092,
				DetourRef:  fmt.Sprintf("node:%d", hopC.ID),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		chainHop, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  otherGroup.ID,
			Name:     "Chain-Hop-G2",
			Protocol: model.ProtocolSOCKS5,
			Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1093},
		})
		if err != nil {
			t.Fatal(err)
		}
		unrelated, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  otherGroup.ID,
			Name:     "Unrelated-G2",
			Protocol: model.ProtocolSOCKS5,
			Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1094},
		})
		if err != nil {
			t.Fatal(err)
		}
		// Non-selected Smart candidate A in G1 detours through relayB -> hopC in G2.
		if _, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  first.GroupID,
			Name:     "Smart-Cand-Detour",
			Protocol: model.ProtocolSOCKS5,
			Config: model.ProxyConfig{
				Protocol:   model.ProtocolSOCKS5,
				Server:     "127.0.0.1",
				ServerPort: 1095,
				DetourRef:  fmt.Sprintf("node:%d", relayB.ID),
			},
		}); err != nil {
			t.Fatal(err)
		}
		// Non-selected Smart CHAIN candidate in G1 references chainHop in G2 via ChainHops.
		if _, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  first.GroupID,
			Name:     "Smart-Cand-Chain",
			Protocol: model.ProtocolChain,
			Config: model.ProxyConfig{
				Protocol:  model.ProtocolChain,
				ChainHops: []string{fmt.Sprintf("node:%d", chainHop.ID), fmt.Sprintf("node:%d", first.ID)},
			},
		}); err != nil {
			t.Fatal(err)
		}

		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
			st.OutboundMode = "RULE"
			st.PolicyGroupsEnabled = false
			st.SelectedProfileId = first.ID
			st.SelectedGroupId = first.GroupID
			st.SmartMode.Enabled = true
			st.UrlTestUrl = "http://127.0.0.1:1/"
		}); err != nil {
			t.Fatal(err)
		}
		selRaw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
		if _, err := s.dispatch("smart/select", selRaw); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		defer s.stopCore()

		// 1. Editing unrelated node in G2 must NOT reload core.
		gen0 := s.runtimeGen
		unrelated.Config.ServerPort = 1194
		raw, _ := json.Marshal(unrelated)
		if _, err := s.dispatch("profile/save", raw); err != nil {
			t.Fatalf("profile/save unrelated failed: %v", err)
		}
		if s.runtimeGen != gen0 {
			t.Fatalf("unrelated G2 edit restarted Smart core: gen %d -> %d", gen0, s.runtimeGen)
		}

		// 2. Editing direct cross-group detour relayB must reload core.
		gen1 := s.runtimeGen
		relayB.Config.ServerPort = 1192
		raw, _ = json.Marshal(relayB)
		if _, err := s.dispatch("profile/save", raw); err != nil {
			t.Fatalf("profile/save relayB failed: %v", err)
		}
		if s.runtimeGen <= gen1 {
			t.Fatalf("editing Smart candidate cross-group DetourRef relayB skipped reload (gen stayed %d)", gen1)
		}

		// 3. Editing transitive 2-hop cross-group relay hopC must reload core.
		gen2 := s.runtimeGen
		hopC.Config.ServerPort = 1191
		raw, _ = json.Marshal(hopC)
		if _, err := s.dispatch("profile/save", raw); err != nil {
			t.Fatalf("profile/save hopC failed: %v", err)
		}
		if s.runtimeGen <= gen2 {
			t.Fatalf("editing Smart candidate transitive hopC skipped reload (gen stayed %d)", gen2)
		}

		// 4. Editing cross-group ChainHops relay chainHop must reload core.
		gen3 := s.runtimeGen
		chainHop.Config.ServerPort = 1193
		raw, _ = json.Marshal(chainHop)
		if _, err := s.dispatch("profile/save", raw); err != nil {
			t.Fatalf("profile/save chainHop failed: %v", err)
		}
		if s.runtimeGen <= gen3 {
			t.Fatalf("editing Smart CHAIN candidate cross-group ChainHops skipped reload (gen stayed %d)", gen3)
		}
	})

	t.Run("rule_chain_uses_active_routing_group_when_selected_group_stale", func(t *testing.T) {
		s, _, first, _ := newPolicySelectionServer(t, "")
		otherGroup, err := s.store.CreateGroup(model.ProxyGroup{Name: "StaleGroup", Type: model.GroupManual})
		if err != nil {
			t.Fatal(err)
		}
		rp, err := s.store.SaveRoutingProfile(model.RoutingProfile{
			ID:              "group-bound-rp",
			Name:            "GroupBound",
			DefaultOutbound: "proxy",
		}, false)
		if err != nil {
			t.Fatal(err)
		}
		g1, ok := s.store.GetGroup(first.GroupID)
		if !ok {
			t.Fatal("missing first group")
		}
		g1.RoutingProfileID = rp.ID
		if _, err := s.store.UpdateGroup(g1); err != nil {
			t.Fatal(err)
		}
		hop, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  otherGroup.ID,
			Name:     "Rule-Chain-Hop",
			Protocol: model.ProtocolSOCKS5,
			Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1096},
		})
		if err != nil {
			t.Fatal(err)
		}
		ruleNode, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  otherGroup.ID,
			Name:     "Rule-Target-Node",
			Protocol: model.ProtocolSOCKS5,
			Config: model.ProxyConfig{
				Protocol:   model.ProtocolSOCKS5,
				Server:     "127.0.0.1",
				ServerPort: 1097,
				DetourRef:  fmt.Sprintf("node:%d", hop.ID),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.SaveRule(model.RoutingRule{
			Name:      "ChainRule",
			Enabled:   true,
			Domains:   "chain.example.test",
			Outbound:  fmt.Sprintf("node:%d", ruleNode.ID),
			ProfileID: rp.ID,
		}); err != nil {
			t.Fatal(err)
		}
		st := s.store.Settings()
		st.OutboundMode = "RULE"
		st.PolicyGroupsEnabled = false
		st.SelectedProfileId = first.ID
		// Deliberately set stale SelectedGroupId != first.GroupID; activeRoutingGroupIDFromStore resolves first.GroupID.
		st.SelectedGroupId = otherGroup.ID
		if !s.activeChainUsesProfile(s.store, st, hop.ID) {
			t.Fatal("activeChainUsesProfile missed hop via activeRoutingGroupIDFromStore when SelectedGroupId was stale")
		}
	})
}

func TestDeleteReloadsForFullConfigFinalOutboundAndRuleChainHop(t *testing.T) {
	t.Run("full_config_final_outbound_delete_and_deleteTimedOut", func(t *testing.T) {
		for _, method := range []string{"profile/delete", "profiles/deleteTimedOut"} {
			t.Run(method, func(t *testing.T) {
				s, _, first, second := newPolicySelectionServer(t, "")
				g, ok := s.store.GetGroup(first.GroupID)
				if !ok {
					t.Fatal("missing group")
				}
				g.ImportMode = "FULL_CONFIG"
				if _, err := s.store.UpdateGroup(g); err != nil {
					t.Fatal(err)
				}
				// Mark second timed-out so profiles/deleteTimedOut targets it while first stays selected.
				second.LatencyMs = 0
				if _, err := s.store.SaveProfile(second); err != nil {
					t.Fatal(err)
				}
				ownedPG := model.PolicyGroup{
					Tag:             "Proxy",
					Type:            topology.GroupTypeSelector,
					Selected:        topology.NodeTag(first.ID),
					MemberRefs:      []string{fmt.Sprintf("node:%d", first.ID)},
					IncludeAllNodes: false,
					OriginGroupId:   g.ID,
				}
				if err := s.store.ReplaceSubscriptionFullConfig(
					g.ID,
					[]model.PolicyGroup{ownedPG},
					nil,
					"",
					fmt.Sprintf("node:%d", second.ID),
				); err != nil {
					t.Fatal(err)
				}
				if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
					st.OutboundMode = "RULE"
					st.PolicyGroupsEnabled = true
					st.SelectedProfileId = first.ID
					st.SelectedGroupId = g.ID
				}); err != nil {
					t.Fatal(err)
				}
				if err := s.startCore(); err != nil {
					t.Fatal(err)
				}
				defer s.stopCore()

				genBefore := s.runtimeGen
				var raw []byte
				if method == "profile/delete" {
					raw, _ = json.Marshal(map[string]int64{"profileId": second.ID})
				} else {
					raw, _ = json.Marshal(map[string]int64{"groupId": g.ID})
				}
				if _, err := s.dispatch(method, raw); err != nil {
					t.Fatalf("%s failed: %v", method, err)
				}
				if s.runtimeGen <= genBefore {
					t.Fatalf("%s deleting FULL_CONFIG FinalOutbound node skipped reload (gen stayed %d)", method, genBefore)
				}
				gotGrp, _ := s.store.GetGroup(g.ID)
				if gotGrp.FinalOutbound != "block" {
					t.Fatalf("expected FinalOutbound rewritten to block, got %q", gotGrp.FinalOutbound)
				}
				if strings.Contains(s.activeConfigJSON, topology.NodeTag(second.ID)) {
					t.Fatalf("deleted FinalOutbound node %s remained in active runtime config", topology.NodeTag(second.ID))
				}
			})
		}
	})

	t.Run("rule_targeted_chain_hop_delete_rejected_by_reload_guard", func(t *testing.T) {
		s, _, first, second := newPolicySelectionServer(t, "")
		hop, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:  first.GroupID,
			Name:     "Rule-Hop",
			Protocol: model.ProtocolSOCKS5,
			Config:   model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1098},
		})
		if err != nil {
			t.Fatal(err)
		}
		second.Config.DetourRef = fmt.Sprintf("node:%d", hop.ID)
		if _, err := s.store.SaveProfile(second); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.SaveRule(model.RoutingRule{
			Name:      "DirectToChain",
			Enabled:   true,
			Domains:   "rule-chain.example.test",
			Outbound:  fmt.Sprintf("node:%d", second.ID),
			ProfileID: model.DefaultRoutingProfileID,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
			st.OutboundMode = "RULE"
			st.PolicyGroupsEnabled = false
			st.SelectedProfileId = first.ID
			st.SelectedGroupId = first.GroupID
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		defer s.stopCore()

		// Deleting a detour hop of an enabled RULE target must enter the reload/validation
		// path (not silently skip reload), rejecting the broken chain and rolling back.
		delRaw, _ := json.Marshal(map[string]int64{"profileId": hop.ID})
		if _, err := s.dispatch("profile/delete", delRaw); err == nil || !strings.Contains(err.Error(), "detour") {
			t.Fatalf("expected detour validation error when deleting RULE chain hop, got: %v", err)
		}
		if _, ok := s.store.GetProfile(hop.ID); !ok {
			t.Fatal("failed rule chain hop delete was not rolled back")
		}
	})

	t.Run("rule_targeted_chain_hop_deduplicate_reloads", func(t *testing.T) {
		s, _, first, second := newPolicySelectionServer(t, "")
		hopKeep, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:   first.GroupID,
			Name:      "Rule-Hop-Keep",
			Protocol:  model.ProtocolSOCKS5,
			Config:    model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1098},
			LatencyMs: 20,
		})
		if err != nil {
			t.Fatal(err)
		}
		hopDup, err := s.store.SaveProfile(model.ProxyProfile{
			GroupID:   first.GroupID,
			Name:      "Rule-Hop-Dup",
			Protocol:  model.ProtocolSOCKS5,
			Config:    model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1098},
			LatencyMs: 90,
		})
		if err != nil {
			t.Fatal(err)
		}
		second.Config.DetourRef = fmt.Sprintf("node:%d", hopDup.ID)
		if _, err := s.store.SaveProfile(second); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.SaveRule(model.RoutingRule{
			Name:      "DirectToChain",
			Enabled:   true,
			Domains:   "rule-chain-dedup.example.test",
			Outbound:  fmt.Sprintf("node:%d", second.ID),
			ProfileID: model.DefaultRoutingProfileID,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
			st.OutboundMode = "RULE"
			st.PolicyGroupsEnabled = false
			st.SelectedProfileId = first.ID
			st.SelectedGroupId = first.GroupID
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		defer s.stopCore()

		genBefore := s.runtimeGen
		dedupRaw, _ := json.Marshal(map[string]int64{"groupId": first.GroupID})
		if _, err := s.dispatch("profiles/deduplicate", dedupRaw); err != nil {
			t.Fatalf("profiles/deduplicate failed: %v", err)
		}
		if s.runtimeGen <= genBefore {
			t.Fatalf("deduplicating detour hop %d of enabled RULE target node:%d skipped reload (gen stayed %d)", hopDup.ID, second.ID, genBefore)
		}
		if strings.Contains(s.activeConfigJSON, topology.NodeTag(hopDup.ID)) {
			t.Fatalf("deleted duplicate hop %s remained in active config", topology.NodeTag(hopDup.ID))
		}
		if !strings.Contains(s.activeConfigJSON, topology.NodeTag(hopKeep.ID)) {
			t.Fatalf("remapped kept hop %s missing from active config", topology.NodeTag(hopKeep.ID))
		}
	})
}

func TestProfileRenamePreservesPolicyConnections(t *testing.T) {
	s, _, first, _ := newPolicySelectionServer(t, "")
	if err := s.startCore(); err != nil {
		t.Fatal(err)
	}
	defer s.stopCore()
	gen := s.runtimeGen
	tag := topology.NodeTag(first.ID)
	if s.activeProfiles.Names[tag] != first.Name {
		t.Fatal("missing compiled label with Clash disabled")
	}
	first.Name = "renamed"
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.dispatch("profile/save", raw); err != nil {
		t.Fatal(err)
	}
	if s.runtimeGen != gen || s.activeProfiles.Names[tag] != first.Name {
		t.Fatal("renaming a node restarted the core or left a stale label")
	}
	if status := s.currentStatus(); status.ActiveProfileId != first.ID || status.ActiveProfileName != first.Name {
		t.Fatal("status still reports the previous active profile after rename")
	}
	next := s.activeProfiles
	next.Names = map[string]string{tag: "different"}
	if s.sameRuntimeProfiles(next, true) {
		t.Fatal("Clash API requires its aliases to be rebuilt")
	}
}
