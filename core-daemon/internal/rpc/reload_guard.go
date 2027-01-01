package rpc

import (
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/store"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

func parseNodeRefID(raw string) (int64, bool) {
	trimmed := strings.TrimSpace(raw)
	if id, ok := topology.ParseProfileIDFromTag(trimmed); ok {
		return id, true
	}
	low := strings.ToLower(trimmed)
	if rest, ok := strings.CutPrefix(low, "node:"); ok {
		id, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		return id, err == nil && id > 0
	}
	return 0, false
}

func diffDeletedProfileIDs(before, after []model.ProxyProfile) map[int64]bool {
	present := make(map[int64]bool, len(after))
	for _, p := range after {
		present[p.ID] = true
	}
	deleted := make(map[int64]bool)
	for _, p := range before {
		if !present[p.ID] {
			deleted[p.ID] = true
		}
	}
	return deleted
}

func policyScopeRoutingSignature(groups []model.PolicyGroup) (string, string, map[string]string) {
	if len(groups) == 0 {
		return "", "", nil
	}
	sorted := slices.Clone(groups)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].OrderIndex != sorted[j].OrderIndex {
			return sorted[i].OrderIndex < sorted[j].OrderIndex
		}
		return sorted[i].ID < sorted[j].ID
	})
	inputs := make([]topology.PolicyGroupInput, len(sorted))
	selections := make(map[string]string, len(sorted))
	for i, g := range sorted {
		inputs[i] = topology.PolicyGroupInput{Tag: g.Tag}
		selections[g.Tag] = g.Selected
	}
	return sorted[0].Tag, topology.DefaultFinalTag(inputs), selections
}

// filteredRuntimeGroups hides deleted non-active profile tags from runtime group
// snapshots so deleting inactive/timed-out nodes without restarting sing-box
// never leaves ghost "node_<id>" cards in Policy Group UIs.
func (s *Server) filteredRuntimeGroups(groups []model.OutboundGroupSnapshot, profiles []model.ProxyProfile) []model.OutboundGroupSnapshot {
	if len(groups) == 0 {
		return groups
	}
	if profiles == nil {
		if s.store == nil {
			return groups
		}
		profiles = s.store.Profiles()
	}
	existing := make(map[int64]bool, len(profiles))
	for _, p := range profiles {
		existing[p.ID] = true
	}
	out := make([]model.OutboundGroupSnapshot, len(groups))
	for i, g := range groups {
		gCopy := g
		var dropped map[string]bool
		if len(g.All) > 0 {
			filteredAll := make([]string, 0, len(g.All))
			for _, tag := range g.All {
				if pid, ok := topology.ParseProfileIDFromTag(tag); ok && !existing[pid] &&
					tag != g.Selected && tag != g.Resolved && !slices.Contains(g.Chain, tag) {
					if dropped == nil {
						dropped = make(map[string]bool)
					}
					dropped[tag] = true
					continue
				}
				filteredAll = append(filteredAll, tag)
			}
			if len(dropped) > 0 {
				gCopy.All = filteredAll
			}
		}
		if len(dropped) > 0 && len(g.Delays) > 0 {
			nextDelays := make(map[string]int, len(g.Delays))
			for k, v := range g.Delays {
				if !dropped[k] {
					nextDelays[k] = v
				}
			}
			gCopy.Delays = nextDelays
		}
		out[i] = gCopy
	}
	return out
}

// A node used by a detour or chain may not itself be selected.
func (s *Server) activeChainUsesProfile(staged *store.Store, st model.AppSettings, id int64) bool {
	if strings.EqualFold(st.OutboundMode, "DIRECT") {
		return false
	}
	profiles := staged.Profiles()
	byID := make(map[int64]model.ProxyProfile, len(profiles))
	for _, p := range profiles {
		byID[p.ID] = p
	}
	target := map[int64]bool{id: true}
	if profileClosureIntersects(byID, st.SelectedProfileId, target) {
		return true
	}
	if s.activeProfileID > 0 && profileClosureIntersects(byID, s.activeProfileID, target) {
		return true
	}
	if smartCfg := st.SmartMode.ForGroup(st.SmartMode.ActiveGroupID, st.PolicyGroupsEnabled); smartCfg != nil {
		eligible, err := smartCfg.CandidateFilter()
		if err != nil {
			return true
		}
		for _, p := range profiles {
			proto := strings.TrimSpace(string(p.Protocol))
			if proto == "" {
				proto = strings.TrimSpace(string(p.Config.Protocol))
			}
			if p.GroupID != smartCfg.ActiveGroupID || !eligible(p.Name, proto) {
				continue
			}
			if profileClosureIntersects(byID, p.ID, target) {
				return true
			}
		}
	}
	if !strings.EqualFold(st.OutboundMode, "RULE") {
		return false
	}
	group, _ := staged.GetGroup(s.activeRoutingGroupIDFromStore(staged, st))
	rules, rp := store.ResolveRouting(group, staged.Rules(), staged.RoutingProfiles(), st.PolicyGroupsEnabled, st.ActiveRoutingProfileID)
	if root, ok := parseNodeRefID(rp.DefaultOutbound); ok && profileClosureIntersects(byID, root, target) {
		return true
	}
	for _, r := range rules {
		if root, ok := parseNodeRefID(r.Outbound); ok && r.Enabled && profileClosureIntersects(byID, root, target) {
			return true
		}
	}
	return false
}

func profileClosureIntersects(byID map[int64]model.ProxyProfile, rootID int64, targets map[int64]bool) bool {
	if rootID <= 0 {
		return false
	}
	if targets[rootID] {
		return true
	}
	visited := map[int64]bool{rootID: true}
	queue := []int64{rootID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		p, ok := byID[cur]
		if !ok {
			continue
		}
		checkRef := func(ref string) bool {
			id, ok := parseNodeRefID(ref)
			if !ok {
				return false
			}
			if targets[id] {
				return true
			}
			if !visited[id] {
				visited[id] = true
				queue = append(queue, id)
			}
			return false
		}
		if checkRef(p.Config.DetourRef) {
			return true
		}
		for _, hop := range p.Config.ChainHops {
			if checkRef(hop) {
				return true
			}
		}
	}
	return false
}

type deleteReloadBaseline struct {
	prevSt                model.AppSettings
	beforeProfiles        []model.ProxyProfile
	beforeActiveSub       int64
	beforeGroup           model.ProxyGroup
	beforeHasGroup        bool
	beforePGs             []model.PolicyGroup
	beforeRules           []model.RoutingRule
	beforeRoutingProfiles []model.RoutingProfile
}

func (s *Server) captureDeleteReloadBaselineLocked(staged *store.Store) deleteReloadBaseline {
	prevSt := staged.Settings()
	beforeActiveSub := s.activeRoutingGroupIDFromStore(staged, prevSt)
	beforeGroup, beforeHasGroup := staged.GetGroup(beforeActiveSub)
	beforePGs, _ := staged.EffectivePolicyGroupsForSub(beforeActiveSub)
	return deleteReloadBaseline{
		prevSt:                prevSt,
		beforeProfiles:        staged.Profiles(),
		beforeActiveSub:       beforeActiveSub,
		beforeGroup:           beforeGroup,
		beforeHasGroup:        beforeHasGroup,
		beforePGs:             beforePGs,
		beforeRules:           staged.Rules(),
		beforeRoutingProfiles: staged.RoutingProfiles(),
	}
}

// deletedProfilesAffectRunningCoreLocked determines whether deleting deletedIDs
// requires tearing down and restarting the running sing-box core, or whether
// live Smart candidate pruning / deferred history cleanup keeps active
// connections uninterrupted.
func (s *Server) deletedProfilesAffectRunningCoreLocked(
	base deleteReloadBaseline,
	staged *store.Store,
	deletedIDs map[int64]bool,
) (needReload bool, smartPrune []string, clearDelays []string) {
	prevSt := base.prevSt
	beforeProfiles := base.beforeProfiles
	beforeActiveSub := base.beforeActiveSub
	beforePGs := base.beforePGs
	if len(deletedIDs) == 0 || s.state != model.StateRunning || s.engine == nil || !s.engine.IsRunning() {
		return false, nil, nil
	}
	nextSt := staged.Settings()
	if strings.EqualFold(prevSt.OutboundMode, "DIRECT") && strings.EqualFold(nextSt.OutboundMode, "DIRECT") {
		return false, nil, nil
	}
	nextProfiles := staged.Profiles()
	if len(nextProfiles) == 0 {
		return false, nil, nil
	}

	beforeByID := make(map[int64]model.ProxyProfile, len(beforeProfiles))
	for _, p := range beforeProfiles {
		beforeByID[p.ID] = p
	}
	deletedTags := make([]string, 0, len(deletedIDs))
	for id := range deletedIDs {
		deletedTags = append(deletedTags, topology.NodeTag(id))
	}

	// Any override change or explicit node:<id> reference in override/rules/final requires reload.
	if prevSt.OverrideJson != nextSt.OverrideJson {
		return true, nil, nil
	}
	if strings.TrimSpace(prevSt.OverrideJson) != "" {
		lowOv := strings.ToLower(prevSt.OverrideJson)
		for id := range deletedIDs {
			token := "node:" + strconv.FormatInt(id, 10)
			if strings.Contains(lowOv, token) {
				return true, nil, nil
			}
		}
	}
	if base.beforeHasGroup {
		if pid, isNode := parseNodeRefID(base.beforeGroup.FinalOutbound); isNode && profileClosureIntersects(beforeByID, pid, deletedIDs) {
			return true, nil, nil
		}
	}
	if strings.EqualFold(prevSt.OutboundMode, "RULE") {
		rules, rp := store.ResolveRouting(base.beforeGroup, base.beforeRules, base.beforeRoutingProfiles, prevSt.PolicyGroupsEnabled, prevSt.ActiveRoutingProfileID)
		if pid, isNode := parseNodeRefID(rp.DefaultOutbound); isNode && profileClosureIntersects(beforeByID, pid, deletedIDs) {
			return true, nil, nil
		}
		for _, r := range rules {
			if !r.Enabled {
				continue
			}
			if pid, isNode := parseNodeRefID(r.Outbound); isNode && profileClosureIntersects(beforeByID, pid, deletedIDs) {
				return true, nil, nil
			}
		}
	}

	// Smart mode: exit/switch requires reload; deleting remaining non-last candidates prunes live.
	if prevSt.SmartMode.Active || nextSt.SmartMode.Active {
		if prevSt.SmartMode.Active != nextSt.SmartMode.Active || prevSt.SmartMode.ActiveGroupID != nextSt.SmartMode.ActiveGroupID {
			return true, nil, nil
		}
		eligible, err := nextSt.SmartMode.EffectiveForGroup(nextSt.SmartMode.ActiveGroupID).CandidateFilter()
		if err != nil {
			return true, nil, nil
		}
		for _, p := range nextProfiles {
			proto := strings.TrimSpace(string(p.Protocol))
			if proto == "" {
				proto = strings.TrimSpace(string(p.Config.Protocol))
			}
			if p.GroupID != nextSt.SmartMode.ActiveGroupID || !eligible(p.Name, proto) {
				continue
			}
			if profileClosureIntersects(beforeByID, p.ID, deletedIDs) {
				return true, nil, nil
			}
		}
		for _, g := range s.engine.OutboundGroups() {
			if g.Type != "smart" {
				continue
			}
			inPool := make(map[string]bool, len(g.All))
			for _, tag := range g.All {
				inPool[tag] = true
			}
			var prune []string
			for _, tag := range deletedTags {
				if inPool[tag] {
					prune = append(prune, tag)
				}
			}
			if len(prune) > 0 && (prevSt.ExternalController.Enabled || s.activeController.Enabled || len(prune) >= len(g.All)) {
				return true, nil, nil
			}
			return false, prune, nil
		}
		return false, nil, nil
	}

	// Single-node mode: reload only if active/selected node or its chain/detour hops were deleted.
	if !prevSt.PolicyGroupsEnabled && !nextSt.PolicyGroupsEnabled {
		if deletedIDs[prevSt.SelectedProfileId] ||
			deletedIDs[s.activeProfileID] ||
			nextSt.SelectedProfileId != prevSt.SelectedProfileId ||
			profileClosureIntersects(beforeByID, prevSt.SelectedProfileId, deletedIDs) ||
			profileClosureIntersects(beforeByID, s.activeProfileID, deletedIDs) {
			return true, nil, nil
		}
		return false, nil, nil
	}

	// Policy Group mode: reload only if mode/scope/selections changed or any active group leaf/hop was deleted.
	if prevSt.PolicyGroupsEnabled != nextSt.PolicyGroupsEnabled {
		return true, nil, nil
	}
	afterActiveSub := s.activeRoutingGroupIDFromStore(staged, nextSt)
	if beforeActiveSub != afterActiveSub {
		return true, nil, nil
	}
	afterPGs, _ := staged.EffectivePolicyGroupsForSub(afterActiveSub)
	beforePrimary, beforeFinal, beforeSel := policyScopeRoutingSignature(beforePGs)
	afterPrimary, afterFinal, afterSel := policyScopeRoutingSignature(afterPGs)
	if beforePrimary != afterPrimary || beforeFinal != afterFinal || !maps.Equal(beforeSel, afterSel) {
		return true, nil, nil
	}
	activeIDs := make(map[int64]bool)
	if s.activeProfileID > 0 {
		activeIDs[s.activeProfileID] = true
	}
	for _, g := range s.engine.OutboundGroups() {
		if pid, ok := parseNodeRefID(g.Selected); ok {
			activeIDs[pid] = true
		}
		if pid, ok := parseNodeRefID(g.Resolved); ok {
			activeIDs[pid] = true
		}
		for _, tag := range g.Chain {
			if pid, ok := parseNodeRefID(tag); ok {
				activeIDs[pid] = true
			}
		}
		// Automatic groups (urltest/fallback) can probe and auto-select any member
		// at any time, and external Clash API dashboards can inspect or select any
		// live selector member directly; deleting a member requires reloading so
		// sing-box drops it.
		if prevSt.ExternalController.Enabled || s.activeController.Enabled ||
			strings.EqualFold(g.Type, topology.GroupTypeURLTest) ||
			strings.EqualFold(g.Type, topology.GroupTypeFallback) {
			for _, tag := range g.All {
				if pid, ok := parseNodeRefID(tag); ok {
					activeIDs[pid] = true
				}
			}
		}
	}
	for id := range activeIDs {
		if profileClosureIntersects(beforeByID, id, deletedIDs) {
			return true, nil, nil
		}
	}
	return false, nil, deletedTags
}

func (s *Server) applyDeferredNodeDeletionsLocked(smartPrune, clearDelays []string) {
	if len(smartPrune) > 0 {
		if !s.engine.RemoveSmartCandidates(smartPrune) {
			_, _ = s.reloadCoreIfRunningIfChangedLocked()
			return
		}
	}
	if len(clearDelays) > 0 {
		s.engine.ClearOutboundDelays(clearDelays)
	}
}
