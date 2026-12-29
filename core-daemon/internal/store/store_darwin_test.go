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
		})
	}
}
