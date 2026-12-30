//go:build linux

package engine

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
)

func sampleTunInbounds() []option.Inbound {
	return []option.Inbound{
		{
			Tag: "tun-in",
			Options: &option.TunInboundOptions{
				InterfaceName: "hacbox0",
				AutoRoute:     true,
				Address: []netip.Prefix{
					netip.MustParsePrefix("172.19.0.1/30"),
					netip.MustParsePrefix("fdfe:dcba:9877::1/126"),
				},
			},
		},
	}
}

func TestLinuxTunDNSSkipsWhenSystemdResolvedActive(t *testing.T) {
	called := false
	release, err := installTunDNSWithOps(sampleTunInbounds(), linuxTunDNSOps{
		systemdResolved: func() bool { return true },
		lookPath: func(string) (string, error) {
			called = true
			return "/sbin/resolvconf", nil
		},
	})
	if err != nil || release != nil || called {
		t.Fatalf("expected no-op under systemd-resolved, got release=%v err=%v called=%v", release != nil, err, called)
	}
}

func TestLinuxTunDNSResolvconfFallback(t *testing.T) {
	var calls []string
	release, err := installTunDNSWithOps(sampleTunInbounds(), linuxTunDNSOps{
		systemdResolved: func() bool { return false },
		lookPath:        func(bin string) (string, error) { return "/usr/sbin/" + bin, nil },
		runCmd: func(name, stdin string, args ...string) error {
			calls = append(calls, name+" "+strings.Join(args, " ")+"|"+strings.TrimSpace(stdin))
			return nil
		},
	})
	if err != nil || release == nil {
		t.Fatalf("expected resolvconf release func, got release=%v err=%v", release != nil, err)
	}
	release()
	release() // idempotent
	if len(calls) != 2 || !strings.Contains(calls[0], "-a hacbox0") || !strings.Contains(calls[0], "nameserver 172.19.0.2") || !strings.Contains(calls[1], "-d hacbox0") {
		t.Fatalf("unexpected resolvconf calls: %v", calls)
	}
}

func TestLinuxTunDNSResolvConfBackupAndRespectExternalEdit(t *testing.T) {
	dir := t.TempDir()
	resolvPath := filepath.Join(dir, "resolv.conf")
	orig := "nameserver 192.168.1.1\n"
	if err := os.WriteFile(resolvPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	ops := linuxTunDNSOps{
		resolvConfPath:  resolvPath,
		systemdResolved: func() bool { return false },
		lookPath:        func(string) (string, error) { return "", os.ErrNotExist },
	}
	release, err := installTunDNSWithOps(sampleTunInbounds(), ops)
	if err != nil || release == nil {
		t.Fatalf("expected resolv.conf release func, got err=%v", err)
	}
	written, _ := os.ReadFile(resolvPath)
	if !strings.HasPrefix(string(written), hacboxResolvConfSentinel) || !strings.Contains(string(written), "nameserver 172.19.0.2") {
		t.Fatalf("unexpected managed resolv.conf:\n%s", string(written))
	}
	release()
	restored, _ := os.ReadFile(resolvPath)
	if string(restored) != orig {
		t.Fatalf("expected original resolv.conf restored, got %q", string(restored))
	}

	// If externally overwritten while active, release must NOT clobber the external edit.
	release2, err := installTunDNSWithOps(sampleTunInbounds(), ops)
	if err != nil || release2 == nil {
		t.Fatalf("second install failed: %v", err)
	}
	external := "nameserver 8.8.8.8\n"
	_ = os.WriteFile(resolvPath, []byte(external), 0o644)
	release2()
	afterExternal, _ := os.ReadFile(resolvPath)
	if string(afterExternal) != external {
		t.Fatalf("release clobbered external resolv.conf edit: got %q", string(afterExternal))
	}
}

func TestServiceDNSRecoveryBeforeEngineStart(t *testing.T) {
	const original = "nameserver 192.0.2.1\n"
	const managed = hacboxResolvConfSentinel + "nameserver 172.19.0.2\n"
	for _, tc := range []struct {
		name, current    string
		symlink, missing bool
	}{
		{"crash", managed, false, false},
		{"external edit", "nameserver 192.0.2.9\n", false, false},
		{"resolver manager", managed, true, false},
		{"missing backup", managed, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path, backup := filepath.Join(dir, "resolv.conf"), filepath.Join(dir, "state", "resolv.conf.bak")
			if err := os.Mkdir(filepath.Dir(backup), 0700); err != nil {
				t.Fatal(err)
			}
			if !tc.missing {
				if err := os.WriteFile(backup, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.symlink {
				if err := os.Symlink(filepath.Join(dir, "stub"), path); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte(tc.current), 0644); err != nil {
				t.Fatal(err)
			}
			recoverManagedResolver(path, backup)
			recoverManagedResolver(path, backup)
			want := tc.current
			if tc.name == "crash" {
				want = original
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != want {
				t.Fatalf("resolver = %q, %v, want %q", got, err, want)
			}
			if _, err := os.Stat(backup); os.IsNotExist(err) != (tc.missing || tc.name == "crash") {
				t.Fatalf("unexpected backup state: %v", err)
			}
		})
	}
}

func TestResolverRecoveredAfterCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resolv.conf")
	const before = "nameserver 192.0.2.1\n"
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	ops := linuxTunDNSOps{resolvConfPath: path, lookPath: func(string) (string, error) { return "", os.ErrNotExist }, systemdResolved: func() bool { return false }}
	for i := 0; i < 2; i++ {
		stop, err := installTunDNSWithOps(sampleTunInbounds(), ops)
		if err != nil || stop == nil {
			t.Fatal(err)
		}
		if i == 1 {
			stop()
		}
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != before {
		t.Fatal("original resolver lost")
	}
	if cleanup, err := installTunDNSWithOps(sampleTunInbounds(), ops); err != nil || cleanup == nil {
		t.Fatal("setup", err)
	}
	if _, err := installTunDNSWithOps(nil, ops); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != before {
		t.Fatal("resolver not recovered when restarting without TUN")
	}
}
