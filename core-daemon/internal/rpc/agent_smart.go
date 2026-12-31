package rpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hacrubin/hacbox/core-daemon/internal/agent"
	"github.com/hacrubin/hacbox/core-daemon/internal/config"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/store"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

// Shared with the desktop UI. Validate the actual Smart outbound before store
// normalization can turn an empty candidate pool into an ordinary selection.
func selectSmartGroup(view *store.Store, st model.AppSettings, id int64) error {
	if !st.SmartMode.Enabled || st.PolicyGroupsEnabled || strings.EqualFold(st.OutboundMode, "DIRECT") || id <= 0 {
		return agent.ErrInvalid
	}
	if _, ok := view.GetGroup(id); !ok {
		return agent.ErrInvalid
	}
	st.SmartMode.Active, st.SmartMode.ActiveGroupID = true, id
	return commitSmartGroup(view, st)
}

func smartFallback(view *store.Store, st model.AppSettings) (int64, error) {
	id := st.SmartMode.ActiveGroupID
	eligible, err := st.SmartMode.EffectiveForGroup(id).CandidateFilter()
	if err != nil {
		return 0, agent.ErrInvalid
	}
	profiles := view.Profiles()
	var fallback int64
	for _, p := range profiles {
		proto := strings.TrimSpace(string(p.Protocol))
		if proto == "" {
			proto = strings.TrimSpace(string(p.Config.Protocol))
		}
		if p.GroupID != id || p.ID <= 0 || !eligible(p.Name, proto) {
			continue
		}
		if fallback == 0 || p.ID == st.LastProfileByGroup[id] {
			fallback = p.ID
		}
		if p.ID == st.SelectedProfileId {
			fallback = p.ID
			break
		}
	}
	if fallback == 0 {
		return 0, agent.ErrConfig
	}
	_, err = topology.Compile(topology.CompileRequest{
		ActiveGroupID: id, ActiveProfileID: fallback, Smart: &st.SmartMode,
		Profiles:        config.TopologyProfiles(profiles),
		AllPolicyGroups: config.TopologyPolicyGroups(view.PolicyGroups()),
	})
	if err != nil {
		return 0, agent.ErrConfig
	}
	return fallback, nil
}

func commitSmartGroup(view *store.Store, st model.AppSettings) error {
	fallback, err := smartFallback(view, st)
	if err != nil {
		return err
	}

	_, err = view.UpdateSettings(func(next *model.AppSettings) {
		next.SelectedProfileId, next.SelectedGroupId = fallback, st.SmartMode.ActiveGroupID
		next.SmartMode = st.SmartMode
	})
	return err
}

func smartGroup(c topology.SmartCompileConfig) topology.SmartGroupConfig {
	return topology.SmartGroupConfig{
		Strategy: c.Strategy, LatencyWeight: c.LatencyWeight, StabilityWeight: c.StabilityWeight, ThroughputWeight: c.ThroughputWeight,
		StickySession: c.StickySession, StickyTTLSec: c.StickyTTLSec, ToleranceMs: c.ToleranceMs, FastFailover: c.FastFailover,
		ProbeIntervalSec: c.ProbeIntervalSec, ExcludeInfoNodes: c.ExcludeInfoNodes, IncludeRegex: c.IncludeRegex,
		ExcludeRegex: c.ExcludeRegex, ExcludedNodeNames: c.ExcludedNodeNames, PriorityRules: c.PriorityRules,
	}
}

func cleanExcludedNodeNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	out := make([]string, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

func patchAgentSmart(view *store.Store, st model.AppSettings, p agentParams) error {
	if p.GroupID > 0 {
		if _, ok := view.GetGroup(p.GroupID); !ok {
			return agent.ErrInvalid
		}
	}
	cfg := st.SmartMode.Clone()
	// Only smart-set's allowlisted fields reach here. Decode over the current
	// effective settings to preserve omitted fields and explicit false, 0 or [].
	eff := cfg.EffectiveForGroup(p.GroupID)
	if json.Unmarshal(p.raw, &eff) != nil {
		return agent.ErrInvalid
	}
	eff.ExcludedNodeNames = cleanExcludedNodeNames(eff.ExcludedNodeNames)
	if eff.Strategy == "custom" && eff.LatencyWeight+eff.StabilityWeight+eff.ThroughputWeight <= 0 {
		return agent.ErrInvalid
	}
	if _, err := eff.CandidateFilter(); err != nil {
		return agent.ErrInvalid
	}
	if p.GroupID == 0 {
		cfg = eff
	} else {
		if cfg.GroupOverrides == nil {
			cfg.GroupOverrides = make(map[string]topology.SmartGroupConfig)
		}
		cfg.GroupOverrides[formatID(p.GroupID)] = smartGroup(eff)
		cfg.Enabled = eff.Enabled
	}
	if !cfg.Enabled {
		cfg.Active, cfg.ActiveGroupID = false, 0
	}
	st.SmartMode = cfg
	_, overridden := cfg.GroupOverrides[formatID(cfg.ActiveGroupID)]
	if cfg.Active && (p.GroupID == cfg.ActiveGroupID || p.GroupID == 0 && !overridden) {
		return commitSmartGroup(view, st)
	}
	_, err := view.UpdateSettings(func(next *model.AppSettings) { next.SmartMode = cfg })
	return err
}

var errSmartUnchanged = errors.New("smart settings unchanged")

// A selection is one routing decision. Restoring only the group or only the
// fallback node could leave the two pointing at different subscriptions.
type smartSelection struct {
	Profile     int64
	Group       int64
	Active      bool
	ActiveGroup int64
}

type smartFields map[string]json.RawMessage

type agentSmartSnapshot struct {
	GroupID int64       `json:"groupId"`
	Before  smartFields `json:"before"`
	After   smartFields `json:"after"`
}

// Use the persisted field names for patches. A missing override is distinct
// from an override that happens to match the global defaults.
func smartSettingsFields(st model.AppSettings, id int64) (smartFields, error) {
	mode := st.SmartMode
	cfg, ok := mode.GroupOverrides[formatID(id)]
	if id == 0 {
		cfg, ok = smartGroup(mode), true
	}
	fields := smartFields{}
	if ok {
		data, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		// excludedNodeNames is omitted on disk when empty.
		if fields["excludedNodeNames"] == nil {
			fields["excludedNodeNames"] = json.RawMessage("[]")
		}
	}
	fields["enabled"], _ = json.Marshal(mode.Enabled)
	fields["selection"], _ = json.Marshal(smartSelection{st.SelectedProfileId, st.SelectedGroupId, mode.Active, mode.ActiveGroupID})
	return fields, nil
}

func (snap *agentSmartSnapshot) capture(after model.AppSettings) error {
	fields, err := smartSettingsFields(after, snap.GroupID)
	if err != nil {
		return err
	}
	for key, old := range snap.Before {
		if bytes.Equal(old, fields[key]) {
			delete(fields, key)
			delete(snap.Before, key)
		}
	}
	snap.After = fields
	if len(snap.Before)+len(snap.After) == 0 {
		return errSmartUnchanged
	}
	return nil
}

func (snap agentSmartSnapshot) restore(view *store.Store) error {
	// Old whole-mode snapshots have no post-image to detect intervening edits.
	if snap.Before == nil || snap.After == nil {
		return agent.ErrConfig
	}
	id := snap.GroupID
	current := view.Settings()
	st := current
	st.SmartMode = current.SmartMode.Clone()
	fields, err := smartSettingsFields(st, id)
	if err != nil {
		return err
	}
	for key, expected := range snap.After {
		if !bytes.Equal(fields[key], expected) {
			return agent.ErrConfig
		}
		delete(fields, key)
	}
	for key, value := range snap.Before {
		if _, exists := fields[key]; exists {
			return agent.ErrConfig
		}
		fields[key] = value
	}
	var sel smartSelection
	mode := &st.SmartMode
	if json.Unmarshal(fields["selection"], &sel) != nil || json.Unmarshal(fields["enabled"], &mode.Enabled) != nil {
		return agent.ErrConfig
	}
	delete(fields, "selection")
	delete(fields, "enabled")
	if sel.Profile > 0 {
		node, ok := view.GetProfile(sel.Profile)
		if !ok || node.GroupID != sel.Group {
			return agent.ErrConfig
		}
	}
	st.SelectedProfileId, st.SelectedGroupId = sel.Profile, sel.Group
	mode.Active, mode.ActiveGroupID = sel.Active, sel.ActiveGroup
	if id > 0 && len(fields) == 0 {
		delete(mode.GroupOverrides, formatID(id))
	} else {
		raw, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		if id == 0 {
			if json.Unmarshal(raw, mode) != nil {
				return agent.ErrConfig
			}
		} else {
			if _, ok := view.GetGroup(id); !ok {
				return agent.ErrConfig
			}
			var cfg topology.SmartGroupConfig
			if json.Unmarshal(raw, &cfg) != nil {
				return agent.ErrConfig
			}
			if mode.GroupOverrides == nil {
				mode.GroupOverrides = make(map[string]topology.SmartGroupConfig)
			}
			mode.GroupOverrides[formatID(id)] = cfg
		}
		eff := mode.EffectiveForGroup(id)
		if eff.Strategy == "custom" && eff.LatencyWeight+eff.StabilityWeight+eff.ThroughputWeight <= 0 {
			return agent.ErrConfig
		}
	}
	if mode.Active {
		if mode.ForGroup(sel.Group, st.PolicyGroupsEnabled) == nil {
			return agent.ErrConfig
		}
		if smartSelectionOrPoolChanged(current, st) {
			// Undo must not silently replace a later selection, even in DIRECT mode.
			fallback, err := smartFallback(view, st)
			if err != nil || fallback != sel.Profile {
				return agent.ErrConfig
			}
		}
	}
	_, err = view.UpdateSettings(func(next *model.AppSettings) { *next = st })
	return err
}

func smartRuntimeChanged(before, after model.AppSettings) bool {
	return !strings.EqualFold(after.OutboundMode, "DIRECT") && !after.PolicyGroupsEnabled && smartSelectionOrPoolChanged(before, after)
}

func smartSelectionOrPoolChanged(before, after model.AppSettings) bool {
	if before.SelectedProfileId != after.SelectedProfileId || before.SelectedGroupId != after.SelectedGroupId {
		return true
	}
	a, b := before.SmartMode, after.SmartMode
	if a.Active != b.Active || a.ActiveGroupID != b.ActiveGroupID {
		return true
	}
	return b.Active && !smartGroup(a.EffectiveForGroup(a.ActiveGroupID)).Equal(smartGroup(b.EffectiveForGroup(b.ActiveGroupID)))
}
