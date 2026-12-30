package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/userfile"
)

const (
	trafficMaxRetainDays  = 90
	hourlyMaxRetainDays   = 7
	maxDomainsRetainDaily = 120
)

type trafficCounters struct {
	ProcessPath string `json:"processPath,omitempty"`
	ProxyUp     int64  `json:"proxyUp,omitempty"`
	ProxyDown   int64  `json:"proxyDown,omitempty"`
	DirectUp    int64  `json:"directUp,omitempty"`
	DirectDown  int64  `json:"directDown,omitempty"`
}

func (c *trafficCounters) add(pu, pd, du, dd int64) {
	if pu > 0 {
		c.ProxyUp += pu
	}
	if pd > 0 {
		c.ProxyDown += pd
	}
	if du > 0 {
		c.DirectUp += du
	}
	if dd > 0 {
		c.DirectDown += dd
	}
}

func (c trafficCounters) total() int64 {
	return c.ProxyUp + c.ProxyDown + c.DirectUp + c.DirectDown
}

type persistedTrafficData struct {
	Version         int                                         `json:"version"`
	DailyApps       map[string]map[string]*trafficCounters      `json:"dailyApps"`
	DailyNodes      map[string]map[int64]model.NodeTrafficTotal `json:"dailyNodes,omitempty"`
	DailyDomains    map[string]map[string]*trafficCounters      `json:"dailyDomains,omitempty"`
	Hourly          map[string][24]trafficCounters              `json:"hourly"`
	NextTombstoneID int64                                       `json:"nextTombstoneId,omitempty"`
}

// NodeMeta captures a profile's display name and protocol for traffic snapshots.
type NodeMeta struct {
	Name     string
	Protocol string
}

// NodeMetaFromProfile extracts normalized display metadata from a profile.
func NodeMetaFromProfile(p model.ProxyProfile) NodeMeta {
	proto := strings.TrimSpace(string(p.Protocol))
	if proto == "" {
		proto = strings.TrimSpace(string(p.Config.Protocol))
	}
	return NodeMeta{
		Name:     strings.TrimSpace(p.Name),
		Protocol: strings.ToUpper(proto),
	}
}

// NodeMetaMap indexes positive profile IDs to their normalized display metadata.
func NodeMetaMap(profiles []model.ProxyProfile) map[int64]NodeMeta {
	if len(profiles) == 0 {
		return nil
	}
	out := make(map[int64]NodeMeta, len(profiles))
	for _, p := range profiles {
		if p.ID <= 0 {
			continue
		}
		out[p.ID] = NodeMetaFromProfile(p)
	}
	return out
}

func mergeNodeMeta(dst *model.NodeTrafficTotal, fallback model.NodeTrafficTotal) {
	if dst.ProfileName == "" && fallback.ProfileName != "" {
		dst.ProfileName = fallback.ProfileName
	}
	if dst.Protocol == "" && fallback.Protocol != "" {
		dst.Protocol = fallback.Protocol
	}
}

func applyLiveNodeMeta(dst *model.NodeTrafficTotal, meta NodeMeta, overwrite bool) bool {
	changed := false
	if meta.Name != "" && (overwrite || dst.ProfileName == "") && dst.ProfileName != meta.Name {
		dst.ProfileName = meta.Name
		changed = true
	}
	if meta.Protocol != "" && (overwrite || dst.Protocol == "") && dst.Protocol != meta.Protocol {
		dst.Protocol = meta.Protocol
		changed = true
	}
	return changed
}

// TrafficStore persists 90-day daily per-app traffic and 7-day hourly buckets in
// a dedicated hacbox-traffic.json file so frequent traffic flushes never bloat hacbox-state.json.
type TrafficStore struct {
	mu            sync.Mutex
	writeMu       sync.Mutex
	filePath      string
	loadErr       error
	data          persistedTrafficData
	dirty         bool
	dataGen       uint64
	redirects     map[int64]int64
	tombstoneMeta map[int64]NodeMeta
	profileLookup func(int64) (NodeMeta, bool)
}

func OpenTrafficStore(dataDir string) *TrafficStore {
	_ = os.MkdirAll(dataDir, 0o755)
	fp := filepath.Join(dataDir, "hacbox-traffic.json")
	ts := &TrafficStore{
		filePath: fp,
		data: persistedTrafficData{
			Version:      1,
			DailyApps:    make(map[string]map[string]*trafficCounters),
			DailyDomains: make(map[string]map[string]*trafficCounters),
			Hourly:       make(map[string][24]trafficCounters),
		},
	}
	raw, err := os.ReadFile(fp)
	if err != nil && !os.IsNotExist(err) {
		// A non-elevated launch must not overwrite unreadable history.
		ts.loadErr = err
		return ts
	}
	if len(raw) > 0 {
		var loaded persistedTrafficData
		if err := json.Unmarshal(raw, &loaded); err == nil && loaded.Version > 0 {
			if loaded.DailyApps == nil {
				loaded.DailyApps = make(map[string]map[string]*trafficCounters)
			}
			if loaded.DailyDomains == nil {
				loaded.DailyDomains = make(map[string]map[string]*trafficCounters)
			}
			if loaded.Hourly == nil {
				loaded.Hourly = make(map[string][24]trafficCounters)
			}
			ts.data = loaded
		}
	}
	return ts
}

func formatDayKey(t time.Time) string {
	return t.Local().Format("2006-01-02")
}

// SetProfileLookup configures a live profile lookup used when recording node
// traffic deltas. The callback is always invoked outside TrafficStore.mu.
func (s *TrafficStore) SetProfileLookup(fn func(int64) (NodeMeta, bool)) {
	s.mu.Lock()
	s.profileLookup = fn
	s.mu.Unlock()
}

// BackfillNodeMetadata lazily fills missing (ProfileName, Protocol) snapshots
// on existing positive node rows from the current live profiles without
// overwriting already-captured snapshots or touching negative tombstones.
func (s *TrafficStore) BackfillNodeMetadata(profiles []model.ProxyProfile) bool {
	metaByID := NodeMetaMap(profiles)
	if len(metaByID) == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, nodes := range s.data.DailyNodes {
		for id, row := range nodes {
			if id <= 0 {
				continue
			}
			meta, ok := metaByID[id]
			if !ok {
				continue
			}
			if applyLiveNodeMeta(&row, meta, false) {
				nodes[id] = row
				changed = true
			}
		}
	}
	if changed {
		s.dirty = true
		s.dataGen++
	}
	return changed
}

// Scan existing history once per batch, including when a subscription is removed.
func (s *TrafficStore) archiveDestinationsLocked(toArchive []int64, beforeMeta map[int64]NodeMeta) map[int64]int64 {
	if len(toArchive) == 0 {
		return nil
	}
	candidate := s.data.NextTombstoneID
	if candidate >= 0 {
		candidate = -1
	}
	for _, nodes := range s.data.DailyNodes {
		for id := range nodes {
			if id <= candidate {
				candidate = id - 1
			}
		}
	}
	for _, target := range s.redirects {
		if target <= candidate {
			candidate = target - 1
		}
	}
	sort.Slice(toArchive, func(i, j int) bool { return toArchive[i] < toArchive[j] })

	archiveMap := make(map[int64]int64, len(toArchive))
	for _, id := range toArchive {
		tombID := candidate
		candidate--
		archiveMap[id] = tombID
		meta := beforeMeta[id]
		if meta.Name == "" || meta.Protocol == "" {
			if prev, ok := s.latestNodeMetaLocked(id); ok {
				if meta.Name == "" {
					meta.Name = prev.Name
				}
				if meta.Protocol == "" {
					meta.Protocol = prev.Protocol
				}
			}
		}
		s.rememberTombstoneMetaLocked(tombID, meta)
	}
	s.data.NextTombstoneID = candidate
	return archiveMap
}

func (s *TrafficStore) latestNodeMetaLocked(id int64) (NodeMeta, bool) {
	var bestNameDay, bestProtoDay string
	var meta NodeMeta
	for day, nodes := range s.data.DailyNodes {
		row, ok := nodes[id]
		if !ok {
			continue
		}
		if row.ProfileName != "" && (bestNameDay == "" || day > bestNameDay) {
			bestNameDay = day
			meta.Name = row.ProfileName
		}
		if row.Protocol != "" && (bestProtoDay == "" || day > bestProtoDay) {
			bestProtoDay = day
			meta.Protocol = row.Protocol
		}
	}
	return meta, meta.Name != "" || meta.Protocol != ""
}

func (s *TrafficStore) rememberTombstoneMetaLocked(tombID int64, meta NodeMeta) {
	if tombID >= 0 || (meta.Name == "" && meta.Protocol == "") {
		return
	}
	if s.tombstoneMeta == nil {
		s.tombstoneMeta = make(map[int64]NodeMeta)
	}
	s.tombstoneMeta[tombID] = meta
}

// A live connection may report its first bytes after its profile was removed.
// Keep an in-memory destination for those deltas even when no daily row exists.
func (s *TrafficStore) priorNodeIDsLocked(before map[int64]NodeMeta) map[int64]struct{} {
	ids := make(map[int64]struct{}, len(before))
	for id := range before {
		ids[id] = struct{}{}
	}
	for _, nodes := range s.data.DailyNodes {
		for id := range nodes {
			if id > 0 {
				ids[id] = struct{}{}
			}
		}
	}
	for _, target := range s.redirects {
		if target > 0 {
			ids[target] = struct{}{}
		}
	}
	return ids
}

// ArchiveDeletedNodes snapshots metadata from beforeProfiles and moves every
// deleted positive profile ID onto one stable unique
// negative tombstone ID (< 0) across all days so daily rows remain grouped and
// future ID reuse can never collide with or inherit old traffic.
func (s *TrafficStore) ArchiveDeletedNodes(beforeProfiles []model.ProxyProfile, deletedIDs map[int64]bool) {
	if len(deletedIDs) == 0 {
		return
	}
	beforeMeta := NodeMetaMap(beforeProfiles)

	s.mu.Lock()
	defer s.mu.Unlock()

	present := s.priorNodeIDsLocked(beforeMeta)
	toArchive := make([]int64, 0, len(deletedIDs))
	for id, del := range deletedIDs {
		if !del || id <= 0 {
			continue
		}
		if _, ok := present[id]; ok {
			toArchive = append(toArchive, id)
		}
	}
	if len(toArchive) == 0 {
		return
	}
	archiveMap := s.archiveDestinationsLocked(toArchive, beforeMeta)

	nextRedirects := make(map[int64]int64, len(s.redirects)+len(archiveMap))
	for orig, cur := range s.redirects {
		next := cur
		if tomb, ok := archiveMap[cur]; ok {
			next = tomb
		}
		if next != orig {
			nextRedirects[orig] = next
		}
	}
	for id, tomb := range archiveMap {
		if _, existed := s.redirects[id]; existed {
			continue
		}
		nextRedirects[id] = tomb
	}
	s.redirects = nextRedirects

	changed := false
	for day, nodes := range s.data.DailyNodes {
		dayChanged := false
		for id, tomb := range archiveMap {
			row, ok := nodes[id]
			if !ok {
				continue
			}
			delete(nodes, id)
			if meta, hasMeta := beforeMeta[id]; hasMeta {
				applyLiveNodeMeta(&row, meta, true)
			}
			nodes[tomb] = row
			dayChanged = true
		}
		if dayChanged {
			s.data.DailyNodes[day] = nodes
			changed = true
		}
	}
	if changed {
		s.dirty = true
		s.dataGen++
	}
}

// ReconcileSubscriptionNodes reconciles traffic rows across a subscription
// refresh or deduplication: matched old IDs remap cleanly (merging bytes and
// preserving non-empty metadata), while removed IDs (and any pre-existing
// orphaned IDs colliding with newly inserted IDs or remap targets) are archived
// onto stable unique negative tombstone IDs (< 0).
func (s *TrafficStore) ReconcileSubscriptionNodes(
	beforeProfiles, afterProfiles []model.ProxyProfile,
	remap map[int64]int64,
	deletedIDs map[int64]bool,
) {
	beforeMeta := NodeMetaMap(beforeProfiles)
	afterMeta := NodeMetaMap(afterProfiles)

	effectiveRemap := make(map[int64]int64, len(remap))
	remapTargets := make(map[int64]struct{}, len(remap))
	for oldID, newID := range remap {
		if oldID > 0 && newID > 0 && oldID != newID {
			effectiveRemap[oldID] = newID
			remapTargets[newID] = struct{}{}
		}
	}

	removedSet := make(map[int64]struct{}, len(deletedIDs))
	for id, del := range deletedIDs {
		if del && id > 0 {
			if _, isRemapped := effectiveRemap[id]; !isRemapped {
				removedSet[id] = struct{}{}
			}
		}
	}
	for id := range beforeMeta {
		if _, alive := afterMeta[id]; !alive {
			if _, isRemapped := effectiveRemap[id]; !isRemapped {
				removedSet[id] = struct{}{}
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	present := s.priorNodeIDsLocked(beforeMeta)
	toArchive := make([]int64, 0, len(removedSet))
	for id := range present {
		if _, isRemapped := effectiveRemap[id]; isRemapped {
			continue
		}
		if _, removed := removedSet[id]; removed {
			toArchive = append(toArchive, id)
			continue
		}
		// Evacuate pre-existing orphaned positive IDs if a newly added profile or
		// remap target is about to reuse that numeric ID.
		if _, wasLiveBefore := beforeMeta[id]; !wasLiveBefore {
			_, collidesNew := afterMeta[id]
			_, collidesTarget := remapTargets[id]
			if collidesNew || collidesTarget {
				toArchive = append(toArchive, id)
			}
		}
	}
	archiveMap := s.archiveDestinationsLocked(toArchive, beforeMeta)

	if len(effectiveRemap) == 0 && len(archiveMap) == 0 {
		return
	}

	nextRedirects := make(map[int64]int64, len(s.redirects)+len(effectiveRemap)+len(archiveMap))
	for orig, cur := range s.redirects {
		var next int64
		if cur < 0 {
			next = cur
		} else if mapped := effectiveRemap[cur]; mapped > 0 {
			next = mapped
		} else if tomb, ok := archiveMap[cur]; ok {
			next = tomb
		} else {
			next = cur
		}
		if next != orig {
			nextRedirects[orig] = next
		}
	}
	for oldID, newID := range effectiveRemap {
		if _, existed := s.redirects[oldID]; existed {
			continue
		}
		nextRedirects[oldID] = newID
	}
	for oldID, tombID := range archiveMap {
		if _, existed := s.redirects[oldID]; existed {
			continue
		}
		nextRedirects[oldID] = tombID
	}
	s.redirects = nextRedirects

	changed := false
	for day, nodes := range s.data.DailyNodes {
		if len(nodes) == 0 {
			continue
		}
		nextNodes := make(map[int64]model.NodeTrafficTotal, len(nodes))
		dayChanged := false
		for id, row := range nodes {
			if id <= 0 {
				nextNodes[id] = row
				continue
			}
			if nextID := effectiveRemap[id]; nextID > 0 {
				if meta, hasBefore := beforeMeta[id]; hasBefore {
					applyLiveNodeMeta(&row, meta, false)
				}
				dst := nextNodes[nextID]
				dst.TxBytes += row.TxBytes
				dst.RxBytes += row.RxBytes
				mergeNodeMeta(&dst, row)
				if meta, hasAfter := afterMeta[nextID]; hasAfter {
					applyLiveNodeMeta(&dst, meta, true)
				}
				nextNodes[nextID] = dst
				dayChanged = true
				continue
			}
			if tombID, archived := archiveMap[id]; archived {
				if meta, hasBefore := beforeMeta[id]; hasBefore {
					applyLiveNodeMeta(&row, meta, true)
				}
				nextNodes[tombID] = row
				dayChanged = true
				continue
			}
			dst := nextNodes[id]
			dst.TxBytes += row.TxBytes
			dst.RxBytes += row.RxBytes
			mergeNodeMeta(&dst, row)
			if meta, hasAfter := afterMeta[id]; hasAfter {
				if applyLiveNodeMeta(&dst, meta, false) {
					dayChanged = true
				}
			}
			nextNodes[id] = dst
		}
		if dayChanged {
			s.data.DailyNodes[day] = nextNodes
			changed = true
		}
	}
	if changed {
		s.dirty = true
		s.dataGen++
	}
}

// ReconcileSyncedNodes handles full-table profile replacement on CloudSync pull:
// snapshots metadata from beforeProfiles, archives ANY orphaned or deleted
// positive profileId (> 0) not confirmed into afterProfiles onto one stable
// unique negative tombstone ID (< 0) across all days (preventing ID-reuse
// collisions), and remaps confirmed moves while preserving non-empty metadata.
func (s *TrafficStore) ReconcileSyncedNodes(
	beforeProfiles, afterProfiles []model.ProxyProfile,
	confirmed, remap map[int64]int64,
	staleIDs, validNewIDs map[int64]struct{},
) {
	beforeMeta := NodeMetaMap(beforeProfiles)
	afterMeta := NodeMetaMap(afterProfiles)

	fullConfirmed := make(map[int64]int64, len(confirmed)+len(remap))
	for oldID, newID := range confirmed {
		if oldID > 0 && newID > 0 {
			fullConfirmed[oldID] = newID
		}
	}
	for oldID, newID := range remap {
		if oldID > 0 && newID > 0 {
			fullConfirmed[oldID] = newID
		}
	}
	// If a caller supplied only remap + staleIDs + validNewIDs without confirmed,
	// treat surviving non-stale pre-pull IDs that remain in validNewIDs as identity-kept.
	if confirmed == nil {
		remapTargets := make(map[int64]struct{}, len(remap))
		for _, newID := range remap {
			if newID > 0 {
				remapTargets[newID] = struct{}{}
			}
		}
		for id := range beforeMeta {
			if _, ok := fullConfirmed[id]; ok {
				continue
			}
			if _, isStale := staleIDs[id]; isStale {
				continue
			}
			if _, isTarget := remapTargets[id]; isTarget {
				continue
			}
			if _, stillValid := validNewIDs[id]; stillValid {
				fullConfirmed[id] = id
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	present := s.priorNodeIDsLocked(beforeMeta)
	toArchive := make([]int64, 0)
	for id := range present {
		if nextID, ok := fullConfirmed[id]; ok && nextID > 0 {
			continue
		}
		toArchive = append(toArchive, id)
	}
	archiveMap := s.archiveDestinationsLocked(toArchive, beforeMeta)

	nextRedirects := make(map[int64]int64, len(s.redirects)+len(fullConfirmed)+len(archiveMap))
	for orig, cur := range s.redirects {
		var next int64
		if cur < 0 {
			next = cur
		} else if mapped, ok := fullConfirmed[cur]; ok && mapped > 0 {
			next = mapped
		} else if tomb, ok := archiveMap[cur]; ok {
			next = tomb
		}
		if next != 0 && next != orig {
			nextRedirects[orig] = next
		}
	}
	for oldID, newID := range fullConfirmed {
		if oldID == newID {
			continue
		}
		if _, existed := s.redirects[oldID]; existed {
			continue
		}
		nextRedirects[oldID] = newID
	}
	for oldID, tombID := range archiveMap {
		if _, existed := s.redirects[oldID]; existed {
			continue
		}
		nextRedirects[oldID] = tombID
	}
	s.redirects = nextRedirects

	changed := false
	for day, nodes := range s.data.DailyNodes {
		if len(nodes) == 0 {
			continue
		}
		nextNodes := make(map[int64]model.NodeTrafficTotal, len(nodes))
		dayChanged := false
		for id, row := range nodes {
			if id <= 0 {
				nextNodes[id] = row
				continue
			}
			if nextID, ok := fullConfirmed[id]; ok && nextID > 0 {
				if meta, hasBefore := beforeMeta[id]; hasBefore {
					if applyLiveNodeMeta(&row, meta, false) {
						dayChanged = true
					}
				}
				dst := nextNodes[nextID]
				dst.TxBytes += row.TxBytes
				dst.RxBytes += row.RxBytes
				mergeNodeMeta(&dst, row)
				if meta, hasAfter := afterMeta[nextID]; hasAfter {
					if applyLiveNodeMeta(&dst, meta, true) {
						dayChanged = true
					}
				}
				nextNodes[nextID] = dst
				if nextID != id {
					dayChanged = true
				}
				continue
			}
			if tombID, archived := archiveMap[id]; archived {
				if meta, hasBefore := beforeMeta[id]; hasBefore {
					applyLiveNodeMeta(&row, meta, true)
				}
				nextNodes[tombID] = row
				dayChanged = true
				continue
			}
			nextNodes[id] = row
		}
		if dayChanged {
			s.data.DailyNodes[day] = nextNodes
			changed = true
		}
	}
	if changed {
		s.dirty = true
		s.dataGen++
	}
}

// RemapNodes moves only matched subscription nodes. A connection opened
// before a refresh may still report its old tag until the core is replaced.
func (s *TrafficStore) RemapNodes(remap map[int64]int64) {
	if len(remap) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nextRedirects := make(map[int64]int64, len(s.redirects)+len(remap))
	for old, current := range s.redirects {
		next := current
		if current > 0 {
			if mapped := remap[current]; mapped > 0 {
				next = mapped
			}
		}
		if next != old {
			nextRedirects[old] = next
		}
	}
	for old, next := range remap {
		if old <= 0 || next <= 0 || old == next {
			continue
		}
		if _, existed := s.redirects[old]; existed {
			continue
		}
		nextRedirects[old] = next
	}
	s.redirects = nextRedirects
	for day, nodes := range s.data.DailyNodes {
		if len(nodes) == 0 {
			continue
		}
		nextNodes := make(map[int64]model.NodeTrafficTotal, len(nodes))
		dayChanged := false
		for id, row := range nodes {
			target := id
			if id > 0 {
				if next := remap[id]; next > 0 && next != id {
					target = next
					dayChanged = true
				}
			}
			dst := nextNodes[target]
			dst.TxBytes += row.TxBytes
			dst.RxBytes += row.RxBytes
			mergeNodeMeta(&dst, row)
			nextNodes[target] = dst
		}
		if dayChanged {
			s.data.DailyNodes[day] = nextNodes
			s.dirty = true
			s.dataGen++
		}
	}
}

func (s *TrafficStore) BeginSession() {
	s.mu.Lock()
	s.redirects = nil
	s.tombstoneMeta = nil
	s.mu.Unlock()
}

func (s *TrafficStore) Record(now time.Time, deltas []model.AppTrafficDelta) {
	if len(deltas) == 0 {
		return
	}
	localNow := now.Local()
	dayKey := formatDayKey(localNow)
	hour := localNow.Hour()
	if hour < 0 || hour > 23 {
		hour = 0
	}

	// Resolve live profile metadata outside TrafficStore.mu to keep lock order acyclic.
	var liveMeta map[int64]NodeMeta
	s.mu.Lock()
	lookup := s.profileLookup
	var lookupIDs []int64
	if lookup != nil {
		var seen map[int64]struct{}
		for _, d := range deltas {
			if d.ProfileID <= 0 || (d.ProxyUp <= 0 && d.ProxyDown <= 0) {
				continue
			}
			effID := d.ProfileID
			if cur := s.redirects[effID]; cur != 0 {
				effID = cur
			}
			if effID <= 0 {
				continue
			}
			if seen == nil {
				seen = make(map[int64]struct{}, 4)
			}
			if _, ok := seen[effID]; !ok {
				seen[effID] = struct{}{}
				lookupIDs = append(lookupIDs, effID)
			}
		}
	}
	s.mu.Unlock()
	if lookup != nil && len(lookupIDs) > 0 {
		liveMeta = make(map[int64]NodeMeta, len(lookupIDs))
		for _, id := range lookupIDs {
			if meta, ok := lookup(id); ok {
				liveMeta[id] = meta
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dayApps := s.data.DailyApps[dayKey]
	if dayApps == nil {
		dayApps = make(map[string]*trafficCounters)
		s.data.DailyApps[dayKey] = dayApps
	}
	if s.data.DailyNodes == nil {
		s.data.DailyNodes = make(map[string]map[int64]model.NodeTrafficTotal)
	}
	dayNodes := s.data.DailyNodes[dayKey]
	if dayNodes == nil {
		dayNodes = make(map[int64]model.NodeTrafficTotal)
		s.data.DailyNodes[dayKey] = dayNodes
	}
	hours := s.data.Hourly[dayKey]

	recorded := false
	for _, d := range deltas {
		if d.ProxyUp <= 0 && d.ProxyDown <= 0 && d.DirectUp <= 0 && d.DirectDown <= 0 {
			continue
		}
		appKey := strings.TrimSpace(d.App)
		rec := dayApps[appKey]
		if rec == nil {
			rec = &trafficCounters{ProcessPath: d.ProcessPath}
			dayApps[appKey] = rec
		} else if rec.ProcessPath == "" && d.ProcessPath != "" {
			rec.ProcessPath = d.ProcessPath
		}
		rec.add(d.ProxyUp, d.ProxyDown, d.DirectUp, d.DirectDown)
		hours[hour].add(d.ProxyUp, d.ProxyDown, d.DirectUp, d.DirectDown)
		if d.ProfileID > 0 && (d.ProxyUp > 0 || d.ProxyDown > 0) {
			id := d.ProfileID
			if current := s.redirects[id]; current != 0 {
				id = current
			}
			node := dayNodes[id]
			node.TxBytes += max(d.ProxyUp, 0)
			node.RxBytes += max(d.ProxyDown, 0)
			if id > 0 {
				if meta, ok := liveMeta[id]; ok {
					applyLiveNodeMeta(&node, meta, true)
				}
			} else if id < 0 {
				if meta, ok := s.tombstoneMeta[id]; ok {
					applyLiveNodeMeta(&node, meta, false)
				} else if node.ProfileName == "" || node.Protocol == "" {
					if meta, ok := s.latestNodeMetaLocked(id); ok {
						applyLiveNodeMeta(&node, meta, false)
					}
				}
			}
			dayNodes[id] = node
		}
		recorded = true
	}
	if recorded {
		s.data.Hourly[dayKey] = hours
		s.pruneLocked(localNow)
		s.dirty = true
		s.dataGen++
	}
}

func (s *TrafficStore) RecordDomains(now time.Time, deltas []model.DomainTrafficDelta) {
	if len(deltas) == 0 {
		return
	}
	localNow := now.Local()
	dayKey := formatDayKey(localNow)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.data.DailyDomains == nil {
		s.data.DailyDomains = make(map[string]map[string]*trafficCounters)
	}
	dayDomains := s.data.DailyDomains[dayKey]
	if dayDomains == nil {
		dayDomains = make(map[string]*trafficCounters)
		s.data.DailyDomains[dayKey] = dayDomains
	}

	recorded := false
	for _, d := range deltas {
		dom := strings.ToLower(strings.TrimSpace(d.Domain))
		if dom == "" || (d.ProxyUp <= 0 && d.ProxyDown <= 0 && d.DirectUp <= 0 && d.DirectDown <= 0) {
			continue
		}
		rec := dayDomains[dom]
		if rec == nil {
			rec = &trafficCounters{}
			dayDomains[dom] = rec
		}
		rec.add(d.ProxyUp, d.ProxyDown, d.DirectUp, d.DirectDown)
		recorded = true
	}
	if recorded {
		s.pruneLocked(localNow)
		s.dirty = true
		s.dataGen++
	}
}

func (s *TrafficStore) pruneLocked(now time.Time) {
	dailyCutoff := formatDayKey(now.AddDate(0, 0, -(trafficMaxRetainDays - 1)))
	for day := range s.data.DailyNodes {
		if day < dailyCutoff {
			delete(s.data.DailyNodes, day)
		}
	}
	for day := range s.data.DailyApps {
		if day < dailyCutoff {
			delete(s.data.DailyApps, day)
		}
	}
	for day, domMap := range s.data.DailyDomains {
		if day < dailyCutoff {
			delete(s.data.DailyDomains, day)
			continue
		}
		if len(domMap) > maxDomainsRetainDaily {
			type kv struct {
				k      string
				total  int64
				proxy  int64
				direct int64
			}
			all := make([]kv, 0, len(domMap))
			for k, v := range domMap {
				all = append(all, kv{
					k:      k,
					total:  v.total(),
					proxy:  v.ProxyUp + v.ProxyDown,
					direct: v.DirectUp + v.DirectDown,
				})
			}
			keep := make(map[string]struct{}, maxDomainsRetainDaily*2)
			sort.Slice(all, func(i, j int) bool { return all[i].total > all[j].total })
			for i := 0; i < len(all) && i < maxDomainsRetainDaily; i++ {
				keep[all[i].k] = struct{}{}
			}
			perBucketCap := maxDomainsRetainDaily / 2
			sort.Slice(all, func(i, j int) bool { return all[i].proxy > all[j].proxy })
			for i := 0; i < len(all) && i < perBucketCap && all[i].proxy > 0; i++ {
				keep[all[i].k] = struct{}{}
			}
			sort.Slice(all, func(i, j int) bool { return all[i].direct > all[j].direct })
			for i := 0; i < len(all) && i < perBucketCap && all[i].direct > 0; i++ {
				keep[all[i].k] = struct{}{}
			}
			for k := range domMap {
				if _, ok := keep[k]; !ok {
					delete(domMap, k)
				}
			}
		}
	}
	hourlyCutoff := formatDayKey(now.AddDate(0, 0, -(hourlyMaxRetainDays - 1)))
	for day := range s.data.Hourly {
		if day < hourlyCutoff {
			delete(s.data.Hourly, day)
		}
	}
}

func (s *TrafficStore) Flush() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	if s.loadErr != nil {
		s.mu.Unlock()
		return s.loadErr
	}
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	raw, err := json.Marshal(s.data)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	gen := s.dataGen
	fp := s.filePath
	s.mu.Unlock()

	if err := userfile.Replace(fp, raw); err != nil {
		return err
	}
	s.mu.Lock()
	if s.dataGen == gen {
		s.dirty = false
	}
	s.mu.Unlock()
	return nil
}

func (s *TrafficStore) Reset() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	empty := persistedTrafficData{
		Version:      1,
		DailyApps:    make(map[string]map[string]*trafficCounters),
		DailyDomains: make(map[string]map[string]*trafficCounters),
		Hourly:       make(map[string][24]trafficCounters),
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		return err
	}

	s.mu.Lock()
	fp := s.filePath
	s.mu.Unlock()

	// Persist the empty state BEFORE mutating in-memory counters so any lock/rename failure
	// leaves in-memory state, dirty bit, and future flushes consistent with the disk file.
	if err := userfile.Replace(fp, raw); err != nil {
		return err
	}

	s.mu.Lock()
	s.data = empty
	s.loadErr = nil
	s.dirty = false
	s.redirects = nil
	s.tombstoneMeta = nil
	s.dataGen++
	s.mu.Unlock()
	return nil
}

func normalizeDesktopAppLabel(appID string) string {
	trimmed := strings.TrimSpace(appID)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, ".exe") && len(trimmed) > 4 {
		return trimmed[:len(trimmed)-4]
	}
	return trimmed
}

func (s *TrafficStore) Query(rangeKey string, now time.Time) model.TrafficStatsResponse {
	localNow := now.Local()
	normalized := strings.ToLower(strings.TrimSpace(rangeKey))
	var days int
	switch normalized {
	case "week":
		days = 7
	case "month":
		days = 30
	default:
		normalized = "day"
		days = 1
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneLocked(localNow)
	todayKey := formatDayKey(localNow)

	appAgg := make(map[string]*trafficCounters)
	domainAgg := make(map[string]*trafficCounters)
	var totalPU, totalPD, totalDU, totalDD int64

	buckets := make([]model.TrafficTimeBucket, 0, 30)
	if normalized == "day" {
		hours := s.data.Hourly[todayKey]
		for h := 0; h < 24; h++ {
			hc := hours[h]
			pBytes := hc.ProxyUp + hc.ProxyDown
			dBytes := hc.DirectUp + hc.DirectDown
			buckets = append(buckets, model.TrafficTimeBucket{
				Key:         fmt.Sprintf("%02d", h),
				Label:       fmt.Sprintf("%02d:00", h),
				ProxyBytes:  pBytes,
				DirectBytes: dBytes,
				TotalBytes:  pBytes + dBytes,
			})
		}
		for appKey, rec := range s.data.DailyApps[todayKey] {
			if rec == nil || rec.total() <= 0 {
				continue
			}
			cp := *rec
			appAgg[appKey] = &cp
			totalPU += rec.ProxyUp
			totalPD += rec.ProxyDown
			totalDU += rec.DirectUp
			totalDD += rec.DirectDown
		}
		for domKey, rec := range s.data.DailyDomains[todayKey] {
			if rec == nil || rec.total() <= 0 {
				continue
			}
			cp := *rec
			domainAgg[domKey] = &cp
		}
	} else {
		for offset := days - 1; offset >= 0; offset-- {
			dayTime := localNow.AddDate(0, 0, -offset)
			dayKey := formatDayKey(dayTime)
			var dayProxy, dayDirect int64
			for appKey, rec := range s.data.DailyApps[dayKey] {
				if rec == nil || rec.total() <= 0 {
					continue
				}
				dayProxy += rec.ProxyUp + rec.ProxyDown
				dayDirect += rec.DirectUp + rec.DirectDown
				totalPU += rec.ProxyUp
				totalPD += rec.ProxyDown
				totalDU += rec.DirectUp
				totalDD += rec.DirectDown

				agg := appAgg[appKey]
				if agg == nil {
					agg = &trafficCounters{ProcessPath: rec.ProcessPath}
					appAgg[appKey] = agg
				} else if agg.ProcessPath == "" && rec.ProcessPath != "" {
					agg.ProcessPath = rec.ProcessPath
				}
				agg.add(rec.ProxyUp, rec.ProxyDown, rec.DirectUp, rec.DirectDown)
			}
			for domKey, rec := range s.data.DailyDomains[dayKey] {
				if rec == nil || rec.total() <= 0 {
					continue
				}
				agg := domainAgg[domKey]
				if agg == nil {
					agg = &trafficCounters{}
					domainAgg[domKey] = agg
				}
				agg.add(rec.ProxyUp, rec.ProxyDown, rec.DirectUp, rec.DirectDown)
			}
			buckets = append(buckets, model.TrafficTimeBucket{
				Key:         dayKey,
				Label:       dayTime.Format("01/02"),
				ProxyBytes:  dayProxy,
				DirectBytes: dayDirect,
				TotalBytes:  dayProxy + dayDirect,
			})
		}
	}

	apps := make([]model.AppTrafficRankItem, 0, len(appAgg))
	for appKey, rec := range appAgg {
		tot := rec.total()
		if tot <= 0 {
			continue
		}
		apps = append(apps, model.AppTrafficRankItem{
			AppID:       appKey,
			Label:       normalizeDesktopAppLabel(appKey),
			ProcessPath: rec.ProcessPath,
			ProxyUp:     rec.ProxyUp,
			ProxyDown:   rec.ProxyDown,
			DirectUp:    rec.DirectUp,
			DirectDown:  rec.DirectDown,
			TotalBytes:  tot,
		})
	}
	sort.Slice(apps, func(i, j int) bool {
		if apps[i].TotalBytes != apps[j].TotalBytes {
			return apps[i].TotalBytes > apps[j].TotalBytes
		}
		return apps[i].AppID < apps[j].AppID
	})

	allDomains := make([]model.DomainTrafficRankItem, 0, len(domainAgg))
	for domKey, rec := range domainAgg {
		tot := rec.total()
		if tot <= 0 {
			continue
		}
		allDomains = append(allDomains, model.DomainTrafficRankItem{
			Domain:     domKey,
			ProxyUp:    rec.ProxyUp,
			ProxyDown:  rec.ProxyDown,
			DirectUp:   rec.DirectUp,
			DirectDown: rec.DirectDown,
			TotalBytes: tot,
		})
	}
	// Preserve top 50 by total PLUS top 50 proxy-only and top 50 direct-only so large direct
	// domains can never evict proxy domains (or vice versa) before UI mode filtering.
	selected := make(map[string]model.DomainTrafficRankItem, 64)
	pickTop := func(score func(model.DomainTrafficRankItem) int64) {
		cand := make([]model.DomainTrafficRankItem, 0, len(allDomains))
		for _, d := range allDomains {
			if score(d) > 0 {
				cand = append(cand, d)
			}
		}
		sort.Slice(cand, func(i, j int) bool {
			si, sj := score(cand[i]), score(cand[j])
			if si != sj {
				return si > sj
			}
			return cand[i].Domain < cand[j].Domain
		})
		if len(cand) > 50 {
			cand = cand[:50]
		}
		for _, d := range cand {
			selected[d.Domain] = d
		}
	}
	pickTop(func(d model.DomainTrafficRankItem) int64 { return d.TotalBytes })
	pickTop(func(d model.DomainTrafficRankItem) int64 { return d.ProxyUp + d.ProxyDown })
	pickTop(func(d model.DomainTrafficRankItem) int64 { return d.DirectUp + d.DirectDown })

	domains := make([]model.DomainTrafficRankItem, 0, len(selected))
	for _, d := range selected {
		domains = append(domains, d)
	}
	sort.Slice(domains, func(i, j int) bool {
		if domains[i].TotalBytes != domains[j].TotalBytes {
			return domains[i].TotalBytes > domains[j].TotalBytes
		}
		return domains[i].Domain < domains[j].Domain
	})

	// Legacy per-profile totals have no date, so never import them into a range.
	// Iterate newest -> oldest so mergeNodeMeta preserves the latest non-empty
	// (ProfileName, Protocol) snapshot across multi-day aggregation.
	nodes := make(map[int64]model.NodeTrafficTotal)
	for offset := 0; offset < days; offset++ {
		day := formatDayKey(localNow.AddDate(0, 0, -offset))
		for id, delta := range s.data.DailyNodes[day] {
			total := nodes[id]
			total.TxBytes += delta.TxBytes
			total.RxBytes += delta.RxBytes
			mergeNodeMeta(&total, delta)
			nodes[id] = total
		}
	}
	return model.TrafficStatsResponse{
		Nodes:      nodes,
		Range:      normalized,
		TotalBytes: totalPU + totalPD + totalDU + totalDD,
		ProxyUp:    totalPU,
		ProxyDown:  totalPD,
		DirectUp:   totalDU,
		DirectDown: totalDD,
		Buckets:    buckets,
		Apps:       apps,
		Domains:    domains,
	}
}
