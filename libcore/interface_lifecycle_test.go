package libcore

import (
	"github.com/sagernet/sing/common/control"
	"testing"
)

type deniedPlatform struct{ mockPowerPlatform }

func (*deniedPlatform) ProtectFd(int32) bool { return false }
func TestProtectOnlyActiveTunnel(t *testing.T) {
	p := &deniedPlatform{}
	if newPrimaryPlatformBridge(p, -1).AutoDetectInterfaceControl(42) != nil {
		t.Fatal("proxy-only requires protect")
	}
	if newPrimaryPlatformBridge(p, 3).AutoDetectInterfaceControl(42) == nil || newPlatformBridge(p, -1).AutoDetectInterfaceControl(42) == nil {
		t.Fatal("VPN and its probes must respect protect failure")
	}
}
func TestLateDefaultInterfaceWakesOnce(t *testing.T) {
	setAndroidDefaultInterface("", 0)
	defer setAndroidDefaultInterface("", 0)
	m := newAndroidInterfaceMonitor()
	defer m.Close()
	calls := 0
	el := m.RegisterCallback(func(info *control.Interface, flags int) {
		calls++
		if info == nil || m.DefaultInterface().Index != 4 {
			t.Error("missing route")
		}
	})
	setAndroidDefaultInterface("fixture", 4)
	setAndroidDefaultInterface("fixture", 4)
	m.UnregisterCallback(el)
	setAndroidDefaultInterface("", 0)
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestInterfaceUnregisterNilDoesNotDropListener(t *testing.T) {
	m := newAndroidInterfaceMonitor()
	defer m.Close()
	el := m.RegisterCallback(func(*control.Interface, int) {})
	m.UnregisterCallback(nil)
	if m.callbacks.Len() != 1 {
		t.Fatal("lost live callback")
	}
	m.UnregisterCallback(el)
}
