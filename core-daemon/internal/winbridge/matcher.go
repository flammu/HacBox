package winbridge

import (
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hacrubin/hacbox/core-daemon/internal/config"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge/internal/flowpolicy"
)

type processMatcher struct {
	bypassMode bool
	regexes    []*regexp.Regexp
	names      map[string]bool
}

func newProcessMatcher(bypassMode bool, entries []model.PerAppEntry) *processMatcher {
	pm := &processMatcher{
		bypassMode: bypassMode,
		names:      make(map[string]bool),
	}
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		rx, pn := config.CompilePerAppEntryRegex(e)
		if rx != "" {
			if compiled, err := regexp.Compile(rx); err == nil {
				pm.regexes = append(pm.regexes, compiled)
			}
		}
		if pn != "" {
			pm.names[pn] = true
		}
	}
	return pm
}

func (pm *processMatcher) isEmpty() bool {
	return len(pm.regexes) == 0 && len(pm.names) == 0
}

func (pm *processMatcher) shouldIntercept(execPath string) bool {
	if execPath == "" {
		return pm.bypassMode
	}
	return flowpolicy.Selected(execPath, pm.names, pm.regexes) != pm.bypassMode
}

func isBypassDestination(ip netip.Addr) bool { return flowpolicy.BypassDestination(ip) }

func isProtectedBridgePeer(execPath string) bool {
	if execPath == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(execPath))
	return base == "proxybridgesvc.exe" || base == "proxybridge.exe"
}

// Unknown owners must never cause the relay to intercept its own upstream sockets.
func (pm *processMatcher) permits(pid, self uint32, path string) bool {
	return pid != 0 && pid != self && pm != nil && !isProtectedBridgePeer(path) && pm.shouldIntercept(path)
}
