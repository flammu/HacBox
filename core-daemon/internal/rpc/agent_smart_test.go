package rpc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/agent"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

func TestAgentSmartSettingsSelectionRollback(t *testing.T) {
	s, _, one, two := newPolicySelectionServer(t, "")
	type args = map[string]any
	call := func(method string, p args, code int) args {
		t.Helper()
		b, _ := json.Marshal(p)
		v, e := s.agentRequest(nil, "agent/"+method, b)
		if e != nil {
			if code != e.Code || strings.Contains(e.Message, "sensitive") {
				t.Fatalf("%s got %d want %d", method, e.Code, code)
			}
			return nil
		}
		if code != 0 {
			t.Fatalf("%s expected %d", method, code)
		}
		return v.(args)
	}
	id := one.GroupID
	sel := args{"groupId": id}
	call("smart/select", sel, -32602)
	call("smart/get", args{"groupId": 999999}, -32602)
	call("smart/set", args{"groupId": 999999, "enabled": true}, -32602)
	for _, patch := range []args{{}, {"includeRegex": "[sensitive"}, {"excludeRegex": "["}, {"strategy": "custom", "latencyWeight": 0, "stabilityWeight": 0, "throughputWeight": 0}} {
		call("smart/set", patch, -32602)
	}
	call("smart/set", args{"enabled": true, "dryRun": true}, 0)
	if s.store.Settings().SmartMode.Enabled || len(s.history().IDs()) != 0 {
		t.Fatal("preview persisted")
	}
	call("smart/set", args{"enabled": true, "stickySession": false, "strategy": "stability"}, 0)
	call("smart/select", sel, -32602)
	mode := func(m string) {
		t.Helper()
		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) { st.OutboundMode = m; st.PolicyGroupsEnabled = false }); err != nil {
			t.Fatal(err)
		}
	}
	mode("DIRECT")
	call("smart/select", sel, -32602)
	mode("GLOBAL")
	before := s.store.Settings()
	edit := call("smart/set", args{"groupId": id, "excludedNodeNames": []string{one.Name, two.Name}, "toleranceMs": 0}, 0)
	if edit["wouldReload"] != false || edit["canUndo"] != true {
		t.Fatal("inactive group write")
	}
	call("smart/select", sel, -32005)
	get := call("smart/get", sel, 0)
	if get["candidateCount"] != 0 || get["groupOverride"] != true || get["effective"].(args)["stickySession"] != false {
		t.Fatal("bad group override")
	}
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) { st.SniffEnabled = !before.SniffEnabled }); err != nil {
		t.Fatal(err)
	}
	call("rollback/apply", args{"snapshotId": edit["snapshotId"]}, 0)
	if s.store.Settings().SniffEnabled == before.SniffEnabled {
		t.Fatal("Smart undo replaced unrelated settings")
	}
	if !s.store.Settings().SmartMode.Equal(before.SmartMode) {
		t.Fatal("left stale group override")
	}
	call("smart/set", args{"groupId": id, "excludedNodeNames": []string{one.Name}}, 0)
	call("smart/select", args{"groupId": id, "dryRun": true}, 0)
	if s.store.Settings().SmartMode.Active {
		t.Fatal("preview selected smart")
	}
	save := call("smart/select", sel, 0)
	current := s.store.Settings()
	if current.SelectedProfileId != two.ID || !current.SmartMode.Active || current.SelectedGroupId != id {
		t.Fatal("wrong fallback")
	}
	call("smart/set", args{"groupId": id, "excludeRegex": ".*"}, -32005)
	if !current.SmartMode.Equal(s.store.Settings().SmartMode) {
		t.Fatal("empty candidate committed")
	}
	call("smart/set", args{"groupId": id, "excludedNodeNames": []string{}}, 0)
	if call("smart/get", sel, 0)["candidateCount"] != 2 {
		t.Fatal("array clear failed")
	}
	for _, op := range []string{"smart/probe", "smart/reset"} {
		call(op, args{"dryRun": true}, -32012)
	}
	call("rollback/apply", args{"snapshotId": save["snapshotId"]}, 0)
	restored := s.store.Settings()
	if restored.SmartMode.Active || restored.SelectedProfileId != before.SelectedProfileId || restored.SelectedGroupId != before.SelectedGroupId {
		t.Fatal("selection rollback")
	}
	if get := call("smart/get", sel, 0); get["candidateCount"] != 2 {
		t.Fatal("selection undo reverted a later exclusion change")
	}
	// Explicitly narrow the pool again for the last-candidate deletion below.
	call("smart/set", args{"groupId": id, "excludedNodeNames": []string{one.Name}}, 0)
	call("smart/select", sel, 0)
	call("nodes/select", args{"id": formatID(one.ID)}, 0)
	if s.store.Settings().SmartMode.Active {
		t.Fatal("ordinary selection retained Smart")
	}
	call("smart/select", sel, 0)
	call("settings/update", args{"settings": args{"policyGroupsEnabled": true}}, 0)
	if s.store.Settings().SmartMode.Active {
		t.Fatal("policy selection retained Smart")
	}
	mode("GLOBAL")
	call("smart/select", sel, 0)
	call("nodes/delete", args{"id": formatID(two.ID)}, 0)
	if s.store.Settings().SmartMode.Active {
		t.Fatal("last eligible node deleted but Smart stayed active")
	}
}

func TestAgentSmartLeafAndConfigRedaction(t *testing.T) {
	s, _, p, _ := newPolicySelectionServer(t, "")
	p.Name = "https://sensitive.invalid/example"
	st := s.store.Settings()
	st.PolicyGroupsEnabled = false
	st.OutboundMode = "GLOBAL"
	st.SmartMode.Enabled, st.SmartMode.Active, st.SmartMode.ActiveGroupID = true, true, p.GroupID
	st.SmartMode.ExcludedNodeNames = []string{p.Name}
	snap := model.StateSnapshot{Settings: st, Profiles: []model.ProxyProfile{p}, Groups: s.store.Groups(), RuntimeGroups: []model.OutboundGroupSnapshot{{Type: "smart", Tag: "proxy", Resolved: topology.NodeTag(p.ID), DelayMs: 31}}}
	snap.Status.State = model.StateRunning
	view, err := agent.SmartView(snap, p.GroupID)
	if err != nil || view["resolvedNodeId"] != p.ID || view["resolvedNodeName"] != "[redacted]" || view["delayMs"] != 31 {
		t.Fatal("leaf")
	}
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "sensitive") {
		t.Fatal("unredacted name")
	}
	snap.Status.State = model.StateStopped
	if agent.SmartStatus(snap)["running"] != false || agent.SmartStatus(snap)["resolvedNodeId"] != int64(0) {
		t.Fatal("stale leaf")
	}
}

func TestAgentSmartDefaultGroupCandidatesRegexAndInterval(t *testing.T) {
	s, _, one, two := newPolicySelectionServer(t, "")
	if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.OutboundMode = "GLOBAL"
		st.SelectedGroupId = one.GroupID
		st.SelectedProfileId = one.ID
	}); err != nil {
		t.Fatal(err)
	}
	type args = map[string]any
	call := func(method string, p args, code int) args {
		t.Helper()
		b, _ := json.Marshal(p)
		v, e := s.agentRequest(nil, "agent/"+method, b)
		if e != nil {
			if code != e.Code {
				t.Fatalf("%s got %d want %d (%s)", method, e.Code, code, e.Message)
			}
			return nil
		}
		if code != 0 {
			t.Fatalf("%s expected %d", method, code)
		}
		return v.(args)
	}
	id := one.GroupID
	call("smart/set", args{
		"enabled": true, "includeRegex": `(?i)(?:US|JP)-\d+`, "excludeRegex": `\[info\]`,
		"priorityRules": `(?i)JP-\d+:1.5`,
	}, 0)
	// P2: excludedNodeNames must be trimmed and deduplicated on Desktop too.
	call("smart/set", args{
		"groupId": id, "excludedNodeNames": []string{"  " + one.Name + "  ", one.Name},
	}, 0)
	groupView := call("smart/get", args{"groupId": id}, 0)
	if groupView["candidateCount"] != 1 || groupView["groupOverride"] != true || groupView["candidateGroupOverride"] != true {
		t.Fatalf("unexpected group view: %+v", groupView)
	}
	eff := groupView["effective"].(args)
	if eff["includeRegex"] != `(?i)(?:US|JP)-\d+` || eff["excludeRegex"] != `\[info\]` || eff["priorityRules"] != `(?i)JP-\d+:1.5` {
		t.Fatalf("valid RE2 fields redacted: %+v", eff)
	}
	if excluded := eff["excludedNodeNames"].([]string); len(excluded) != 1 || excluded[0] != one.Name {
		t.Fatalf("excludedNodeNames not trimmed/deduped: %#v", excluded)
	}
	// P1: omitted groupId (0) shows global defaults in effective, while evaluating
	// candidateIds against candidateGroupId's actual effective override.
	globalView := call("smart/get", args{}, 0)
	if globalView["groupOverride"] != false || globalView["candidateGroupId"] != id || globalView["candidateGroupOverride"] != true {
		t.Fatalf("unexpected global view metadata: %+v", globalView)
	}
	if globalView["candidateCount"] != 1 {
		t.Fatalf("global smart-get ignored group override for candidates: %+v", globalView)
	}
	candIDs := globalView["candidateIds"].([]int64)
	if len(candIDs) != 1 || candIDs[0] != two.ID {
		t.Fatalf("global smart-get wrong candidateIds: %v want [%d]", candIDs, two.ID)
	}
	// P2: Desktop settings/update RPC enforces probeIntervalSec >= 60.
	bad := s.store.Settings()
	bad.SmartMode.Enabled = true
	bad.SmartMode.ProbeIntervalSec = 30
	rawBad, _ := json.Marshal(args{"fields": []string{"smartMode"}, "settings": bad})
	if _, err := s.dispatch("settings/update", rawBad); err == nil {
		t.Fatal("settings/update accepted base probeIntervalSec < 60")
	}
	badOv := s.store.Settings()
	badOv.SmartMode.Enabled = true
	badOv.SmartMode.ProbeIntervalSec = 60
	badOv.SmartMode.GroupOverrides = map[string]topology.SmartGroupConfig{
		formatID(id): {Strategy: "balanced", ProbeIntervalSec: 15},
	}
	rawBadOv, _ := json.Marshal(args{"fields": []string{"smartMode"}, "settings": badOv})
	if _, err := s.dispatch("settings/update", rawBadOv); err == nil {
		t.Fatal("settings/update accepted group override probeIntervalSec < 60")
	}
	good := s.store.Settings()
	good.SmartMode.Enabled = true
	good.SmartMode.ProbeIntervalSec = 60
	rawGood, _ := json.Marshal(args{"fields": []string{"smartMode"}, "settings": good})
	if _, err := s.dispatch("settings/update", rawGood); err != nil {
		t.Fatalf("settings/update rejected probeIntervalSec == 60: %v", err)
	}
}

func TestSmartUndoPreservesLaterGroupAndSelection(t *testing.T) {
	s, _, one, _ := newPolicySelectionServer(t, "")
	b, err := s.store.CreateGroup(model.ProxyGroup{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	node := one
	node.ID, node.GroupID, node.Name = 0, b.ID, "other"
	node, err = s.store.SaveProfile(node)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.store.UpdateSettings(func(st *model.AppSettings) {
		st.PolicyGroupsEnabled = false
		st.OutboundMode = "GLOBAL"
		st.SmartMode.Enabled = true
	})
	if err != nil {
		t.Fatal(err)
	}
	type args = map[string]any
	call := func(method string, p args) args {
		t.Helper()
		raw, _ := json.Marshal(p)
		result, e := s.agentRequest(nil, "agent/"+method, raw)
		if e != nil {
			t.Fatalf("%s failed: %d", method, e.Code)
		}
		return result.(args)
	}
	old := call("smart/set", args{"groupId": one.GroupID, "toleranceMs": 38})
	editB := call("smart/set", args{"groupId": b.ID, "toleranceMs": 229})
	call("smart/select", args{"groupId": b.ID})
	undo := func(receipt args) args { return call("rollback/apply", args{"snapshotId": receipt["snapshotId"]}) }
	redo := undo(old)
	st := s.store.Settings()
	if !st.SmartMode.Active || st.SelectedProfileId != node.ID || st.SelectedGroupId != b.ID || st.SmartMode.EffectiveForGroup(b.ID).ToleranceMs != 229 {
		t.Fatal("undo replaced a later group edit or selection")
	}
	if _, ok := st.SmartMode.GroupOverrides[formatID(one.GroupID)]; ok {
		t.Fatal("new override survived undo")
	}
	// Removing B's override would leave no eligible node when Smart resumes.
	excludeB := call("smart/set", args{"excludeRegex": "^other$"})
	call("mode/set", args{"mode": "DIRECT"})
	drop, _ := json.Marshal(args{"snapshotId": editB["snapshotId"]})
	if _, e := s.agentRequest(nil, "agent/rollback/apply", drop); e == nil {
		t.Fatal("undo left the paused Smart group without a candidate")
	}
	paused := s.store.Settings()
	if paused.SelectedProfileId != node.ID || paused.SmartMode.EffectiveForGroup(b.ID).ToleranceMs != 229 {
		t.Fatal("rejected undo changed the paused selection")
	}
	undo(excludeB)
	call("mode/set", args{"mode": "GLOBAL"})
	undo(redo)
	if s.store.Settings().SmartMode.EffectiveForGroup(one.GroupID).ToleranceMs != 38 {
		t.Fatal("redo failed")
	}
	first := call("smart/set", args{"groupId": b.ID, "toleranceMs": 23})
	call("smart/set", args{"groupId": b.ID, "stickySession": false})
	undo(first)
	eff := s.store.Settings().SmartMode.EffectiveForGroup(b.ID)
	if eff.ToleranceMs != 229 || eff.StickySession {
		t.Fatal("unrelated field changed during undo")
	}
	count := len(s.history().IDs())
	for _, receipt := range []args{
		call("smart/set", args{"enabled": true}),
		call("smart/select", args{"groupId": b.ID}),
	} {
		if receipt["canUndo"] != false || receipt["snapshotId"] != nil || receipt["wouldReload"] != false || len(s.history().IDs()) != count {
			t.Fatal("no-op created an undo record")
		}
	}
	stale := call("smart/set", args{"groupId": b.ID, "toleranceMs": 57})
	call("smart/set", args{"groupId": b.ID, "toleranceMs": 70})
	raw, _ := json.Marshal(args{"snapshotId": stale["snapshotId"]})
	if _, e := s.agentRequest(nil, "agent/rollback/apply", raw); e == nil || s.store.Settings().SmartMode.EffectiveForGroup(b.ID).ToleranceMs != 70 {
		t.Fatal("stale undo overwrote newer value")
	}
}

func TestSmartLegacyIntervalsAndEffectiveReload(t *testing.T) {
	s, _, one, _ := newPolicySelectionServer(t, "")
	id := one.GroupID
	other, err := s.store.CreateGroup(model.ProxyGroup{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "GLOBAL"
		st.PolicyGroupsEnabled = false
		cfg := topology.DefaultSmartConfig()
		cfg.ProbeIntervalSec = 30
		cfg.GroupOverrides = map[string]topology.SmartGroupConfig{formatID(other.ID): {ProbeIntervalSec: 15, ToleranceMs: 19, Strategy: "balanced"}}
		st.SmartMode = cfg
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.SmartMode.ProbeIntervalSec != 60 || st.SmartMode.EffectiveForGroup(other.ID).ProbeIntervalSec != 60 || st.SmartMode.EffectiveForGroup(other.ID).ToleranceMs != 19 {
		t.Fatal("legacy interval normalization changed unrelated fields or skipped an override")
	}
	st.SmartMode.Enabled = true
	st.SmartMode.GroupOverrides[formatID(id)] = smartGroup(st.SmartMode)
	raw, _ := json.Marshal(map[string]any{"fields": []string{"smartMode"}, "settings": st, "reloadIfRunning": true})
	if _, err := s.dispatch("settings/update", raw); err != nil {
		t.Fatal(err)
	}
	st.SmartMode.Active, st.SmartMode.ActiveGroupID = true, id
	next := st
	next.SmartMode = st.SmartMode.Clone()
	next.SmartMode.ToleranceMs++
	delete(next.SmartMode.GroupOverrides, formatID(other.ID))
	if smartRuntimeChanged(st, next) {
		t.Fatal("inactive override or shadowed default required reload")
	}
	delete(next.SmartMode.GroupOverrides, formatID(id))
	if !smartRuntimeChanged(st, next) {
		t.Fatal("new active default did not reload")
	}
	next.SmartMode = st.SmartMode.Clone()
	next.SmartMode.Enabled, next.SmartMode.Active = false, false
	if !smartRuntimeChanged(st, next) {
		t.Fatal("disabling Smart did not reload")
	}
}
