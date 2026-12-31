//go:build linux

package sysproxy

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"
)

func readPlatformExternalProxy(_ string) (server, bypass string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	state, err := activeOwnDriver.readState(ctx)
	if err != nil || state.Mode != "manual" {
		return "", "", false
	}
	var parts []string
	if state.HTTPSHost != "" && state.HTTPSPort > 0 {
		parts = append(parts, "https="+net.JoinHostPort(state.HTTPSHost, strconv.Itoa(state.HTTPSPort)))
	}
	if state.HTTPHost != "" && state.HTTPPort > 0 {
		parts = append(parts, "http="+net.JoinHostPort(state.HTTPHost, strconv.Itoa(state.HTTPPort)))
	}
	if state.SOCKSHost != "" && state.SOCKSPort > 0 {
		parts = append(parts, "socks="+net.JoinHostPort(state.SOCKSHost, strconv.Itoa(state.SOCKSPort)))
	}
	if len(parts) == 0 {
		return "", "", false
	}
	return strings.Join(parts, ";"), strings.Join(state.IgnoreHosts, ";"), true
}
