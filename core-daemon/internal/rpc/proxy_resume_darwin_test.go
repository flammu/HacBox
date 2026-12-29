//go:build darwin

package rpc

import (
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestMacOSProxyRecoveryGuards(t *testing.T) {
	disabled := 0
	s := &Server{
		sysProxy:       &sysProxyDriver{disable: func(string) error { disabled++; return nil }},
		state:          model.StateRunning,
		activeSysProxy: true, activeSysProxyTarget: "127.0.0.1:2080",
		runtimeGen: 2, powerEpoch: 3,
	}
	s.restoreBackgroundProxy(2, 3, false) // a healthy wake never rewrites preferences
	s.restoreBackgroundProxy(2, 3, true)  // still running
	s.state = model.StateStopped
	s.restoreBackgroundProxy(1, 3, true)
	s.restoreBackgroundProxy(2, 2, true)
	s.wantRunningAfterRecovery = true
	s.restoreBackgroundProxy(2, 3, true)
	if disabled != 0 || !s.activeSysProxy {
		t.Fatal("released a live or recovering proxy")
	}
	s.wantRunningAfterRecovery = false
	s.restoreBackgroundProxy(2, 3, true)
	s.restoreBackgroundProxy(2, 3, true)
	if disabled != 1 || s.activeSysProxy || s.activeSysProxyTarget != "" {
		t.Fatal("expected one cleanup after retry exhaustion")
	}
}
