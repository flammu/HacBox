//go:build darwin

package store

import (
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestMacLegacyProxySettings(t *testing.T) {
	for _, mode := range []string{"tun", "bridge", "system"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			original, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			_, err = original.UpdateSettings(func(s *model.AppSettings) {
				s.AutoConnect = true
				s.TunEnabled = mode == "tun"
				s.WinBridgeEnabled = mode == "bridge"
				s.SystemProxyEnabled = mode == "system"
				s.MixedPort = 12080
			})
			if err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			got := reopened.Settings()
			if got.TunEnabled || got.WinBridgeEnabled || got.AutoConnect != (mode == "system") ||
				got.SystemProxyEnabled != (mode == "system") || got.MixedPort != 12080 {
				t.Fatal("unexpected settings after macOS migration")
			}
			called := false
			approved, err := OpenWithNetworkCheck(dir, func(st model.AppSettings) bool {
				called = true
				return st.TunEnabled != st.WinBridgeEnabled
			})
			if err != nil {
				t.Fatal(err)
			}
			got = approved.Settings()
			if called != (mode != "system") || !got.AutoConnect || got.TunEnabled != (mode == "tun") ||
				got.WinBridgeEnabled != (mode == "bridge") || got.MixedPort != 12080 {
				t.Fatal("approved mode must survive a normal macOS restart")
			}
		})
	}
}
