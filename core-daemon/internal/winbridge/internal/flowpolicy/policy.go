// Package flowpolicy keeps the daemon and the standalone macOS provider on the
// same allowlist semantics without linking the router into a system extension.
package flowpolicy

import (
	"net/netip"
	"path/filepath"
	"regexp"
)

func Selected(path string, names map[string]bool, patterns []*regexp.Regexp) bool {
	if names[filepath.Base(path)] {
		return true
	}
	for _, rx := range patterns {
		if rx != nil && rx.MatchString(path) {
			return true
		}
	}
	return false
}

func BypassDestination(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Is4() {
		b := ip.As4()
		if b[0] == 255 || (b[0] == 100 && b[1] >= 64 && b[1] <= 127) {
			return true
		}
	}
	return false
}
