package topology

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// SmartGroupConfig stores per-subscription Smart routing preferences persisted across
// group switches, subscription refreshes, restarts, and cloud sync.
type SmartGroupConfig struct {
	Strategy          string   `json:"strategy"`
	LatencyWeight     int      `json:"latencyWeight"`
	StabilityWeight   int      `json:"stabilityWeight"`
	ThroughputWeight  int      `json:"throughputWeight"`
	StickySession     bool     `json:"stickySession"`
	StickyTTLSec      int      `json:"stickyTtlSec"`
	ToleranceMs       int      `json:"toleranceMs"`
	FastFailover      bool     `json:"fastFailover"`
	ProbeIntervalSec  int      `json:"probeIntervalSec"`
	ExcludeInfoNodes  bool     `json:"excludeInfoNodes"`
	IncludeRegex      string   `json:"includeRegex"`
	ExcludeRegex      string   `json:"excludeRegex"`
	ExcludedNodeNames []string `json:"excludedNodeNames,omitempty"`
	PriorityRules     string   `json:"priorityRules"`
}

func (g SmartGroupConfig) Equal(other SmartGroupConfig) bool {
	return g.Strategy == other.Strategy &&
		g.LatencyWeight == other.LatencyWeight &&
		g.StabilityWeight == other.StabilityWeight &&
		g.ThroughputWeight == other.ThroughputWeight &&
		g.StickySession == other.StickySession &&
		g.StickyTTLSec == other.StickyTTLSec &&
		g.ToleranceMs == other.ToleranceMs &&
		g.FastFailover == other.FastFailover &&
		g.ProbeIntervalSec == other.ProbeIntervalSec &&
		g.ExcludeInfoNodes == other.ExcludeInfoNodes &&
		g.IncludeRegex == other.IncludeRegex &&
		g.ExcludeRegex == other.ExcludeRegex &&
		g.PriorityRules == other.PriorityRules &&
		slices.Equal(g.ExcludedNodeNames, other.ExcludedNodeNames)
}

func (g SmartGroupConfig) Clone() SmartGroupConfig {
	out := g
	if len(g.ExcludedNodeNames) > 0 {
		out.ExcludedNodeNames = slices.Clone(g.ExcludedNodeNames)
	} else {
		out.ExcludedNodeNames = nil
	}
	return out
}

// SmartCompileConfig is local to the device. It is not a profile or a policy group.
type SmartCompileConfig struct {
	Enabled           bool                        `json:"enabled"`
	Active            bool                        `json:"active"`
	ActiveGroupID     int64                       `json:"activeGroupId"`
	Strategy          string                      `json:"strategy"`
	LatencyWeight     int                         `json:"latencyWeight"`
	StabilityWeight   int                         `json:"stabilityWeight"`
	ThroughputWeight  int                         `json:"throughputWeight"`
	StickySession     bool                        `json:"stickySession"`
	StickyTTLSec      int                         `json:"stickyTtlSec"`
	ToleranceMs       int                         `json:"toleranceMs"`
	FastFailover      bool                        `json:"fastFailover"`
	ProbeIntervalSec  int                         `json:"probeIntervalSec"`
	ExcludeInfoNodes  bool                        `json:"excludeInfoNodes"`
	IncludeRegex      string                      `json:"includeRegex"`
	ExcludeRegex      string                      `json:"excludeRegex"`
	ExcludedNodeNames []string                    `json:"excludedNodeNames,omitempty"`
	PriorityRules     string                      `json:"priorityRules"`
	GroupOverrides    map[string]SmartGroupConfig `json:"groupOverrides,omitempty"`
}

func DefaultSmartConfig() SmartCompileConfig {
	return SmartCompileConfig{Strategy: "balanced", LatencyWeight: 45, StabilityWeight: 40, ThroughputWeight: 15, StickySession: true, StickyTTLSec: 900, ToleranceMs: 100, FastFailover: true, ProbeIntervalSec: 300, ExcludeInfoNodes: true}
}

func (cfg SmartCompileConfig) Equal(other SmartCompileConfig) bool {
	if cfg.Enabled != other.Enabled ||
		cfg.Active != other.Active ||
		cfg.ActiveGroupID != other.ActiveGroupID ||
		cfg.Strategy != other.Strategy ||
		cfg.LatencyWeight != other.LatencyWeight ||
		cfg.StabilityWeight != other.StabilityWeight ||
		cfg.ThroughputWeight != other.ThroughputWeight ||
		cfg.StickySession != other.StickySession ||
		cfg.StickyTTLSec != other.StickyTTLSec ||
		cfg.ToleranceMs != other.ToleranceMs ||
		cfg.FastFailover != other.FastFailover ||
		cfg.ProbeIntervalSec != other.ProbeIntervalSec ||
		cfg.ExcludeInfoNodes != other.ExcludeInfoNodes ||
		cfg.IncludeRegex != other.IncludeRegex ||
		cfg.ExcludeRegex != other.ExcludeRegex ||
		cfg.PriorityRules != other.PriorityRules ||
		!slices.Equal(cfg.ExcludedNodeNames, other.ExcludedNodeNames) {
		return false
	}
	if len(cfg.GroupOverrides) != len(other.GroupOverrides) {
		return false
	}
	for k, v := range cfg.GroupOverrides {
		ov, ok := other.GroupOverrides[k]
		if !ok || !v.Equal(ov) {
			return false
		}
	}
	return true
}

func (cfg SmartCompileConfig) Clone() SmartCompileConfig {
	out := cfg
	if len(cfg.ExcludedNodeNames) > 0 {
		out.ExcludedNodeNames = slices.Clone(cfg.ExcludedNodeNames)
	} else {
		out.ExcludedNodeNames = nil
	}
	if len(cfg.GroupOverrides) > 0 {
		out.GroupOverrides = make(map[string]SmartGroupConfig, len(cfg.GroupOverrides))
		for k, v := range cfg.GroupOverrides {
			out.GroupOverrides[k] = v.Clone()
		}
	} else {
		out.GroupOverrides = nil
	}
	return out
}

// EffectiveForGroup overlays any per-subscription Smart config stored for groupID onto cfg.
func (cfg SmartCompileConfig) EffectiveForGroup(groupID int64) SmartCompileConfig {
	if groupID <= 0 || len(cfg.GroupOverrides) == 0 {
		return cfg
	}
	ov, ok := cfg.GroupOverrides[strconv.FormatInt(groupID, 10)]
	if !ok {
		return cfg
	}
	out := cfg
	if strings.TrimSpace(ov.Strategy) != "" {
		out.Strategy = ov.Strategy
	}
	out.LatencyWeight = ov.LatencyWeight
	out.StabilityWeight = ov.StabilityWeight
	out.ThroughputWeight = ov.ThroughputWeight
	out.StickySession = ov.StickySession
	out.StickyTTLSec = ov.StickyTTLSec
	out.ToleranceMs = ov.ToleranceMs
	out.FastFailover = ov.FastFailover
	out.ProbeIntervalSec = ov.ProbeIntervalSec
	out.ExcludeInfoNodes = ov.ExcludeInfoNodes
	out.IncludeRegex = ov.IncludeRegex
	out.ExcludeRegex = ov.ExcludeRegex
	out.ExcludedNodeNames = slices.Clone(ov.ExcludedNodeNames)
	out.PriorityRules = ov.PriorityRules
	return out
}

// WithoutGroup drops any persisted per-subscription override for groupID.
func (cfg SmartCompileConfig) WithoutGroup(groupID int64) SmartCompileConfig {
	out := cfg.Clone()
	if groupID > 0 && len(out.GroupOverrides) > 0 {
		delete(out.GroupOverrides, strconv.FormatInt(groupID, 10))
		if len(out.GroupOverrides) == 0 {
			out.GroupOverrides = nil
		}
	}
	return out
}

// RemapGroups rekeys persisted per-subscription overrides across group ID remapping (e.g. cloud sync).
func (cfg SmartCompileConfig) RemapGroups(remap func(int64) (int64, bool)) SmartCompileConfig {
	out := cfg.Clone()
	if len(out.GroupOverrides) == 0 {
		return out
	}
	next := make(map[string]SmartGroupConfig, len(out.GroupOverrides))
	for k, v := range out.GroupOverrides {
		oldID, err := strconv.ParseInt(strings.TrimSpace(k), 10, 64)
		if err != nil || oldID <= 0 {
			continue
		}
		if newID, ok := remap(oldID); ok && newID > 0 {
			next[strconv.FormatInt(newID, 10)] = v.Clone()
		}
	}
	if len(next) == 0 {
		out.GroupOverrides = nil
	} else {
		out.GroupOverrides = next
	}
	return out
}

func (cfg SmartCompileConfig) ForGroup(groupID int64, policy bool) *SmartCompileConfig {
	if !cfg.Enabled || !cfg.Active || policy || groupID <= 0 || cfg.ActiveGroupID != groupID {
		return nil
	}
	eff := cfg.EffectiveForGroup(groupID)
	return &eff
}

// CandidateFilter compiles the same name filters for selection, removal and the runtime pool.
func (cfg SmartCompileConfig) CandidateFilter() (func(string, string) bool, error) {
	cfg.IncludeRegex = strings.TrimSpace(cfg.IncludeRegex)
	cfg.ExcludeRegex = strings.TrimSpace(cfg.ExcludeRegex)
	include, err := CompileFilterRegex(cfg.IncludeRegex)
	if err != nil {
		return nil, fmt.Errorf("smart include: %w", err)
	}
	exclude, err := CompileFilterRegex(cfg.ExcludeRegex)
	if err != nil {
		return nil, fmt.Errorf("smart exclude: %w", err)
	}
	info, _ := CompileFilterRegex(DefaultInfoExcludeRegex)
	var manualExcluded map[string]struct{}
	if len(cfg.ExcludedNodeNames) > 0 {
		manualExcluded = make(map[string]struct{}, len(cfg.ExcludedNodeNames))
		for _, raw := range cfg.ExcludedNodeNames {
			if name := strings.TrimSpace(raw); name != "" {
				manualExcluded[name] = struct{}{}
			}
		}
	}
	return func(name, protocol string) bool {
		if len(manualExcluded) > 0 {
			if _, blocked := manualExcluded[strings.TrimSpace(name)]; blocked {
				return false
			}
		}
		return !strings.EqualFold(protocol, "CUSTOM") && !strings.EqualFold(protocol, "SHADOWTLS") &&
			(!cfg.ExcludeInfoNodes || !info.MatchString(name)) && include.MatchString(name) &&
			(cfg.ExcludeRegex == "" || !exclude.MatchString(name))
	}, nil
}

func (st *compilerState) compileSmart(cfg SmartCompileConfig) error {
	cfg = cfg.EffectiveForGroup(st.req.ActiveGroupID)
	eligible, err := cfg.CandidateFilter()
	if err != nil {
		return err
	}
	names := make(map[string]string)
	initialDelays := make(map[string]int)
	var tags []string
	for _, p := range st.orderedProfiles {
		if p.GroupID != st.req.ActiveGroupID || p.ID <= 0 || isCustomProtocol(p) || !eligible(p.Name, effectiveProtocol(p)) {
			continue
		}
		// A failed candidate must not leave a partial chain or its own DNS resolver behind.
		if effectiveProtocol(p) == "CHAIN" || strings.TrimSpace(p.Config.DetourRef) != "" || p.Config.ServerDns != "" || len(p.Config.ServerDnsFallbacks) > 0 {
			trial := *st
			trial.outbounds = nil
			trial.endpoints = nil
			trial.warnings = nil
			trial.emittedTags = map[string]bool{}
			trial.tagToProfileID = map[string]int64{}
			trial.nodeDnsServers = map[string][]string{}
			trial.dnsByAddr = map[string]string{}
			trial.compiledGroupMembers = map[string][]string{}
			trial.desiredSelect = map[string]string{}
			if _, err := trial.compileProfileCanonical(p, nil); err != nil {
				st.warnings = append(st.warnings, fmt.Sprintf("smart: skipped invalid chain %d", p.ID))
				continue
			}
		}
		tag, err := st.compileProfileCanonical(p, nil)
		if err != nil {
			st.warnings = append(st.warnings, fmt.Sprintf("smart: skipped invalid node %d", p.ID))
			continue
		}
		tags = append(tags, tag)
		names[tag] = p.Name
		if p.LatencyMs > 0 && p.LatencyMs < 10000 {
			initialDelays[tag] = p.LatencyMs
		}
	}
	if len(tags) == 0 {
		return fmt.Errorf("smart: no eligible proxy in active group %d", st.req.ActiveGroupID)
	}
	ob := map[string]any{"type": "smart", "tag": "proxy", "outbounds": tags, "names": names, "settings": cfg, "url": st.req.DefaultUrlTestUrl}
	if len(initialDelays) > 0 {
		ob["initialDelays"] = initialDelays
	}
	st.outbounds = append(st.outbounds, ob)
	return nil
}

// ParseSmartPriority uses the last colon so the pattern itself can contain colons.
func ParseSmartPriority(raw string) (*regexp.Regexp, float64, bool) {
	k := strings.LastIndexByte(raw, ':')
	if k < 1 {
		return nil, 0, false
	}
	pattern := strings.TrimSpace(raw[:k])
	mult, err := strconv.ParseFloat(strings.TrimSpace(raw[k+1:]), 64)
	if err != nil || !(mult > 0) || math.IsInf(mult, 0) || pattern == "" {
		return nil, 0, false
	}
	re, err := regexp.Compile("(?i)" + pattern)
	return re, mult, err == nil
}
