package sysproxy

import (
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"runtime"
	"testing"
)

// No live system preferences are read or written by these tests.
func fakeMacProxy(t *testing.T) (*macProxyManager, map[string]macNetworkService) {
	t.Helper()
	services := map[string]macNetworkService{
		"wifi-id": {true, macProxyConfig{
			"HTTPEnable": 1.0, "HTTPProxy": "proxy.example.org", "HTTPPort": 8181.0,
			"ProxyAutoConfigEnable": 1.0, "ExceptionsList": []any{"intranet.example.org"},
		}},
		"lan-id":      {true, macProxyConfig{}},
		"disabled-id": {false, macProxyConfig{"HTTPSProxy": "managed.example.org"}},
	}
	m := &macProxyManager{
		dir:       t.TempDir(),
		services:  func() (map[string]macNetworkService, error) { return services, nil },
		reachable: func(context.Context, int) bool { return false },
	}
	m.apply = func(changes map[string]macProxyChange) error {
		if _, err := os.Stat(m.recordPath()); err != nil {
			t.Fatalf("missing write-ahead journal: %v", err)
		}
		for id, change := range changes {
			if !reflect.DeepEqual(services[id].Proxy, change.From) {
				return ErrProxyChanged
			}
		}
		for id, change := range changes {
			services[id] = macNetworkService{services[id].Enabled, maps.Clone(change.To)}
		}
		return nil
	}
	return m, services
}

func TestMacProxyRoundTrip(t *testing.T) {
	m, services := fakeMacProxy(t)
	original := maps.Clone(services)
	ctx := t.Context()
	for _, port := range []int{2080, 2081} {
		if err := m.enable(ctx, port, []string{"localhost", "<local>", "*.example.com"}); err != nil {
			t.Fatal(err)
		}
		file, err := os.Stat(m.recordPath())
		if err != nil || (runtime.GOOS != "windows" && file.Mode().Perm()&0077 != 0) {
			t.Fatal("missing or publicly readable recovery record")
		}
		if !reflect.DeepEqual(services["disabled-id"], original["disabled-id"]) {
			t.Fatal("disabled service changed")
		}
		for _, id := range []string{"wifi-id", "lan-id"} {
			live := services[id].Proxy
			if live.check(port) != nil || !live.enabled("ExcludeSimpleHostnames") ||
				!reflect.DeepEqual(live["ExceptionsList"], []any{"localhost", "*.example.com"}) {
				t.Fatalf("incorrect proxy on %s: %+v", id, live)
			}
		}
	}
	if err := m.clear(ctx, false, 2080); !errors.Is(err, ErrProxyChanged) {
		t.Fatalf("old core cleared a new port: %v", err)
	}
	if err := m.clear(ctx, false, 2081); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(services, original) || m.active != 0 {
		t.Fatalf("original settings not restored: %+v", services)
	}
	if _, err := os.Stat(m.recordPath()); !os.IsNotExist(err) {
		t.Fatal("journal retained after successful restoration")
	}
}

func TestMacProxyCrashAndExternalChanges(t *testing.T) {
	m, services := fakeMacProxy(t)
	ctx := t.Context()
	if err := m.enable(ctx, 2080, DefaultBypassDomains); err != nil {
		t.Fatal(err)
	}
	m.active = 0 // new process
	m.reachable = func(context.Context, int) bool { return true }
	if err := m.clear(ctx, true, 0); !errors.Is(err, ErrProxyRecoveryDeferred) {
		t.Fatalf("live detached core lost ownership: %v", err)
	}
	m.reachable = func(context.Context, int) bool { return false }
	services["wifi-id"].Proxy["HTTPSProxy"] = "changed.example.org"
	services["lan-id"].Proxy["ExceptionsList"] = []any{"keep.this"}
	services["lan-id"] = macNetworkService{false, services["lan-id"].Proxy}
	if err := m.clear(ctx, true, 0); err != nil {
		t.Fatal(err)
	}
	wifi := services["wifi-id"].Proxy
	if wifi["HTTPSProxy"] != "changed.example.org" || wifi["HTTPProxy"] != "proxy.example.org" || wifi["SOCKSEnable"] != nil {
		t.Fatalf("lost external edits or retained owned proxy: %v", wifi)
	}
	if !reflect.DeepEqual(services["lan-id"].Proxy, macProxyConfig{"ExceptionsList": []any{"keep.this"}}) {
		t.Fatal("location switch left stale settings or clobbered bypass list")
	}
}

func TestMacProxyInterruptedCommitAndFailedCleanup(t *testing.T) {
	m, services := fakeMacProxy(t)
	original := maps.Clone(services)
	apply := m.apply
	ctx := t.Context()
	failure := errors.New("apply failed after commit")
	calls := 0
	m.apply = func(changes map[string]macProxyChange) error {
		calls++
		if calls == 1 {
			if err := apply(changes); err != nil {
				return err
			}
		}
		return failure
	}
	if err := m.enable(ctx, 2080, nil); !errors.Is(err, failure) || calls != 2 {
		t.Fatalf("expected rollback after failed commit, got %d calls and %v", calls, err)
	}
	if _, err := os.Stat(m.recordPath()); err != nil {
		t.Fatal("missing journal after failed rollback")
	}
	m.apply = apply
	if err := m.clear(ctx, true, 0); err != nil || !reflect.DeepEqual(services, original) {
		t.Fatalf("recovery failed: %v", err)
	}
}

func TestMacProxyNoOwnershipNoMutation(t *testing.T) {
	m, services := fakeMacProxy(t)
	m.apply = func(map[string]macProxyChange) error { t.Fatal("unexpected mutation"); return nil }
	if err := m.clear(t.Context(), false, 0); err != nil {
		t.Fatal(err)
	}
	for id, s := range services {
		s.Enabled = false
		services[id] = s
	}
	if err := m.enable(t.Context(), 2080, nil); err == nil {
		t.Fatal("claimed success without any enabled service")
	}
	for _, raw := range []string{
		"malformed",
		`{"port":2080,"before":{"wifi-id":null}}`,
		`{"port":2080,"before":{"wifi-id":{"ExceptionsList":[1]}}}`,
		`{"port":2080,"before":{"wifi-id":{"HTTPPort":"80"}}}`,
		`{"port":2080,"before":{"wifi-id":{"HTTPEnable":[]}}}`,
		`{"port":2080,"before":{"wifi-id":{"ProxyAutoConfigURLString":"https://example.org"}}}`,
	} {
		if err := os.WriteFile(m.recordPath(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := m.clear(t.Context(), true, 0); err == nil {
			t.Errorf("ignored corrupt journal %s", raw)
		}
	}
}

func TestMacProxyCheck(t *testing.T) {
	for _, invalid := range []string{"host:2080", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1"} {
		if _, err := macTargetPort(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	port, err := macTargetPort("127.0.0.1:2080")
	if err != nil || port != 2080 {
		t.Fatal(err)
	}
	cfg := (&macProxyRecord{Port: port}).desired()
	cfg["HTTPEnable"] = true
	if err := cfg.check(port); err != nil {
		t.Fatal(err)
	}
	cfg["HTTPEnable"] = false
	if !errors.Is(cfg.check(port), errProxyNotApplied) {
		t.Fatal("partially disabled proxy reported active")
	}
	cfg["ProxyAutoDiscoveryEnable"] = 1.0
	if !errors.Is(cfg.check(port), ErrProxyChanged) {
		t.Fatal("external proxy not detected")
	}
}
