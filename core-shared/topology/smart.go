package topology

import (
	"fmt"
	"strings"
)

// SmartCompileConfig is local to the device. It is not a profile or a policy group.
type SmartCompileConfig struct {
	Enabled          bool   `json:"enabled"`
	Active           bool   `json:"active"`
	ActiveGroupID    int64  `json:"activeGroupId"`
	Strategy         string `json:"strategy"`
	LatencyWeight    int    `json:"latencyWeight"`
	StabilityWeight  int    `json:"stabilityWeight"`
	ThroughputWeight int    `json:"throughputWeight"`
	StickySession    bool   `json:"stickySession"`
	StickyTTLSec     int    `json:"stickyTtlSec"`
	ToleranceMs      int    `json:"toleranceMs"`
	FastFailover     bool   `json:"fastFailover"`
	ProbeIntervalSec int    `json:"probeIntervalSec"`
	ExcludeInfoNodes bool   `json:"excludeInfoNodes"`
	IncludeRegex     string `json:"includeRegex"`
	ExcludeRegex     string `json:"excludeRegex"`
	PriorityRules    string `json:"priorityRules"`
}

func DefaultSmartConfig() SmartCompileConfig {
	return SmartCompileConfig{Strategy: "balanced", LatencyWeight: 45, StabilityWeight: 40, ThroughputWeight: 15, StickySession: true, StickyTTLSec: 900, ToleranceMs: 50, FastFailover: true, ProbeIntervalSec: 300, ExcludeInfoNodes: true}
}

func (cfg SmartCompileConfig) ForGroup(groupID int64, policy bool) *SmartCompileConfig {
	if !cfg.Enabled || !cfg.Active || policy || groupID <= 0 || cfg.ActiveGroupID != groupID {
		return nil
	}
	return &cfg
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
	return func(name, protocol string) bool {
		return !strings.EqualFold(protocol, "CUSTOM") && !strings.EqualFold(protocol, "SHADOWTLS") &&
			(!cfg.ExcludeInfoNodes || !info.MatchString(name)) && include.MatchString(name) &&
			(cfg.ExcludeRegex == "" || !exclude.MatchString(name))
	}, nil
}

func (st *compilerState) compileSmart(cfg SmartCompileConfig) error {
	eligible, err := cfg.CandidateFilter()
	if err != nil {
		return err
	}
	names := make(map[string]string)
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
	}
	if len(tags) == 0 {
		return fmt.Errorf("smart: no eligible proxy in active group %d", st.req.ActiveGroupID)
	}
	st.outbounds = append(st.outbounds, map[string]any{"type": "smart", "tag": "proxy", "outbounds": tags, "names": names, "settings": cfg, "url": st.req.DefaultUrlTestUrl})
	return nil
}
