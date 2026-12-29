//go:build cgo

package elevate

import (
	"errors"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestMacServiceApprovalAndRepair(t *testing.T) {
	for _, tc := range []struct {
		state                                       string
		broken, supported, installed, ready, failed bool
	}{
		{macUnregistered, false, true, false, false, false},
		{macApprovalRequired, false, true, true, false, false},
		{macEnabled, false, true, true, true, false},
		{macEnabled, true, true, true, false, true},
		{macMissing, false, false, false, false, true},
		{"bad", false, false, false, false, true},
	} {
		s := model.PrivilegeStatus{TunReady: true, ServiceRunning: true, ServiceInstalled: true}
		err := applyMacStatus(&s, tc.state, func() error {
			if tc.state != macEnabled {
				t.Fatalf("probed unapproved helper: %v", tc)
			}
			if tc.broken {
				return errors.New("incompatible helper version")
			}
			return nil
		})
		if (err != nil) != tc.failed || s.TunSupported != tc.supported || s.ServiceInstalled != tc.installed || s.TunReady != tc.ready || s.ServiceRunning != tc.ready {
			t.Fatalf("%+v got %+v; err=%v", tc, s, err)
		}
	}
}

func TestIsolatedDesktopBlocksAllServiceActions(t *testing.T) {
	t.Setenv("HACBOX_ISOLATED_DESKTOP", "1")
	const exe = "/isolated/core"
	macStatus.Lock()
	macStatus.value = model.PrivilegeStatus{ServiceInstalled: true, TunReady: true, TunSupported: true, CoreExecutablePath: exe}
	macStatus.expires = time.Now().Add(time.Hour)
	macStatus.Unlock()
	t.Cleanup(func() {
		macStatus.Lock()
		macStatus.expires = time.Time{}
		macStatus.Unlock()
	})
	if s := Status(exe); s.TunReady || s.TunSupported || s.ServiceInstalled {
		t.Fatalf("cached permission leaked into isolated mode: %+v", s)
	}
	RefreshMacOSStatus(exe)
	if RequestInstallService(exe, "", "") == nil || RequestUninstallService(exe) == nil {
		t.Fatal("isolated service mutation accepted")
	}
}
