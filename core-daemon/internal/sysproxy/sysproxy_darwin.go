//go:build darwin

package sysproxy

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

var (
	macMu    sync.Mutex
	macProxy = macProxyManager{
		services:  macReadServices,
		apply:     macApplyChanges,
		reachable: macListenerReachable,
	}
)

func macListenerReachable(ctx context.Context, port int) bool {
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func SetDataDir(dir string) {
	macMu.Lock()
	defer macMu.Unlock()
	configDir, _ := os.UserConfigDir()
	macProxy.setDataDir(configDir, dir)
}

func Enable(host string, port int, bypass []string, _ string) error {
	if (host != "" && host != "127.0.0.1") || port < 1 || port > 65535 {
		return errors.New("invalid local proxy target")
	}
	if len(bypass) == 0 {
		bypass = DefaultBypassDomains
	}
	macMu.Lock()
	defer macMu.Unlock()
	return macProxy.enable(context.Background(), port, bypass)
}

func Disable(_ string) error {
	macMu.Lock()
	defer macMu.Unlock()
	if macProxy.active == 0 {
		return nil // an idle core must not clear a background core's proxy
	}
	return macProxy.clear(context.Background(), false, macProxy.active)
}

func IsActive() bool {
	macMu.Lock()
	defer macMu.Unlock()
	return macProxy.active != 0
}

func Clear(_ string) error {
	macMu.Lock()
	defer macMu.Unlock()
	return macProxy.clear(context.Background(), false, 0)
}

func RecoverStaleProxy(ctx context.Context, _ string, _ bool) error {
	macMu.Lock()
	defer macMu.Unlock()
	return macProxy.clear(ctx, true, 0)
}

func CheckUserProxy(ctx context.Context, target string) error {
	port, err := macTargetPort(target)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cfg, err := macReadEffective()
	if err != nil {
		return err
	}
	return cfg.check(port)
}

func SyncUserProxy(ctx context.Context, target string, bypass []string, clear bool) error {
	if os.Getenv("HACBOX_ISOLATED_DESKTOP") == "1" {
		if clear {
			return nil
		}
		return ErrMacProxyIsolated
	}
	port, err := macTargetPort(target)
	if err != nil {
		return err
	}
	macMu.Lock()
	defer macMu.Unlock()
	if clear {
		return macProxy.clear(ctx, false, port)
	}
	if !macListenerReachable(ctx, port) {
		return errProxyUnavailable
	}
	if err := CheckUserProxy(ctx, target); err == nil || errors.Is(err, ErrProxyChanged) {
		return err
	} else if !errors.Is(err, errProxyNotApplied) {
		return err
	}
	return macProxy.refresh(ctx, port, bypass)
}
