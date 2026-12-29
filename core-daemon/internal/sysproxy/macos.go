package sysproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/userfile"
)

// The native adapter projects only the proxy fields we change. Service UUIDs
// survive localized names, renames and changes to the current Network Location.
// Keep the journal and restore policy independent of the host for unit tests.
type macProxyConfig map[string]any

type macNetworkService struct {
	Enabled bool           `json:"enabled"`
	Proxy   macProxyConfig `json:"proxy"`
}

type macProxyChange struct {
	From macProxyConfig `json:"from"`
	To   macProxyConfig `json:"to"`
}

type macProxyRecord struct {
	Port   int                       `json:"port"`
	Bypass []string                  `json:"bypass"`
	Before map[string]macProxyConfig `json:"before"`
}

type macProxyManager struct {
	dir       string
	active    int
	services  func() (map[string]macNetworkService, error)
	apply     func(map[string]macProxyChange) error
	reachable func(context.Context, int) bool
}

var macProtocols = []string{"HTTP", "HTTPS", "SOCKS"}

func macTargetPort(target string) (int, error) {
	host, raw, err := net.SplitHostPort(target)
	port, e := strconv.Atoi(raw)
	if err != nil || e != nil || host != "127.0.0.1" || port < 1 || port > 65535 {
		return 0, errors.New("invalid local proxy target")
	}
	return port, nil
}

// Only allow the same property-list types we get from SystemConfiguration.
// A malformed backup must never be written to network preferences.
func (r *macProxyRecord) valid() bool {
	if r.Port < 1 || r.Port > 65535 || len(r.Before) == 0 {
		return false
	}
	for id, cfg := range r.Before {
		if id == "" || cfg == nil {
			return false
		}
		for key, value := range cfg {
			switch key {
			case "ExceptionsList":
				entries, ok := value.([]any)
				if !ok {
					return false
				}
				for _, entry := range entries {
					if _, ok := entry.(string); !ok {
						return false
					}
				}
			case "HTTPProxy", "HTTPSProxy", "SOCKSProxy":
				if _, ok := value.(string); !ok {
					return false
				}
			case "HTTPPort", "HTTPSPort", "SOCKSPort":
				port, ok := value.(float64)
				if !ok || port < 0 || port > 65535 || port != float64(int(port)) {
					return false
				}
			case "HTTPEnable", "HTTPSEnable", "SOCKSEnable", "ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable", "ExcludeSimpleHostnames":
				if value != true && value != false && value != 0.0 && value != 1.0 {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}

func (r *macProxyRecord) desired() macProxyConfig {
	// JSON numbers decode as float64, including the CFNumber flags and ports.
	cfg := macProxyConfig{"ProxyAutoConfigEnable": 0.0, "ProxyAutoDiscoveryEnable": 0.0, "ExcludeSimpleHostnames": 0.0}
	for _, p := range macProtocols {
		cfg[p+"Enable"] = 1.0
		cfg[p+"Proxy"] = "127.0.0.1"
		cfg[p+"Port"] = float64(r.Port)
	}
	var domains []any
	for _, entry := range r.Bypass {
		if entry == "<local>" {
			cfg["ExcludeSimpleHostnames"] = 1.0
		} else if entry != "" {
			domains = append(domains, entry)
		}
	}
	if len(domains) != 0 {
		cfg["ExceptionsList"] = domains
	}
	return cfg
}

func (cfg macProxyConfig) enabled(key string) bool {
	return cfg[key] == 1.0 || cfg[key] == true
}

func (cfg macProxyConfig) targets(proto string, port int) bool {
	return cfg[proto+"Proxy"] == "127.0.0.1" && cfg[proto+"Port"] == float64(port)
}

func (cfg macProxyConfig) check(port int) error {
	if cfg.enabled("ProxyAutoConfigEnable") || cfg.enabled("ProxyAutoDiscoveryEnable") {
		return ErrProxyChanged
	}
	var err error
	for _, p := range macProtocols {
		if !cfg.enabled(p + "Enable") {
			err = errProxyNotApplied
		} else if !cfg.targets(p, port) {
			return ErrProxyChanged
		}
	}
	return err
}

// Restore each protocol as a unit. A new endpoint, a changed bypass list or
// an explicitly disabled switch belongs to the user, even after a crash.
func (r *macProxyRecord) restore(before, live macProxyConfig) macProxyConfig {
	result := maps.Clone(live)
	restore := func(key string) {
		if value, ok := before[key]; ok {
			result[key] = value
		} else {
			delete(result, key)
		}
	}
	owned := 0
	for _, p := range macProtocols {
		if !live.targets(p, r.Port) || !live.enabled(p+"Enable") {
			continue
		}
		owned++
		for _, field := range []string{"Enable", "Proxy", "Port"} {
			restore(p + field)
		}
	}
	if owned == len(macProtocols) {
		expected := r.desired()
		for _, key := range []string{"ExceptionsList", "ExcludeSimpleHostnames", "ProxyAutoConfigEnable", "ProxyAutoDiscoveryEnable"} {
			if reflect.DeepEqual(live[key], expected[key]) {
				restore(key)
			}
		}
	}
	return result
}

func (m *macProxyManager) recordPath() string {
	return filepath.Join(m.dir, "macos-proxy.json")
}

func (m *macProxyManager) locked(fn func() error) error {
	if m.dir == "" {
		return errors.New("missing macOS proxy data directory")
	}
	if err := os.MkdirAll(m.dir, 0700); err != nil {
		return err
	}
	lock, err := userfile.LockWait(m.recordPath()+".lock", true, 2*time.Second)
	if err != nil {
		return err
	}
	defer lock.Close()
	return fn()
}

func (m *macProxyManager) enable(ctx context.Context, port int, bypass []string) error {
	return m.locked(func() error {
		// Finish interrupted operations before taking another snapshot. Never
		// replace the original settings with a second copy of our own proxy.
		if err := m.restoreLocked(ctx, m.active == 0, m.active); err != nil {
			return err
		}
		services, err := m.services()
		if err != nil {
			return err
		}
		record := macProxyRecord{Port: port, Bypass: bypass, Before: make(map[string]macProxyConfig)}
		changes := make(map[string]macProxyChange)
		desired := record.desired()
		for id, service := range services {
			if !service.Enabled {
				continue
			}
			record.Before[id] = service.Proxy
			changes[id] = macProxyChange{From: service.Proxy, To: desired}
		}
		if len(changes) == 0 {
			return errors.New("no enabled macOS network services with proxy support")
		}
		if !record.valid() {
			return errors.New("unsupported macOS proxy configuration")
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		if err := userfile.Replace(m.recordPath(), raw); err != nil {
			return fmt.Errorf("save original macOS proxies: %w", err)
		}
		if err := m.apply(changes); err != nil {
			// Even a failed ApplyChanges can follow a successful disk commit.
			return errors.Join(err, m.restoreLocked(ctx, false, port))
		}
		m.active = port
		return nil
	})
}

func (m *macProxyManager) clear(ctx context.Context, staleOnly bool, targetPort int) error {
	if _, err := os.Stat(m.recordPath()); os.IsNotExist(err) {
		m.active = 0
		return nil
	}
	return m.locked(func() error { return m.restoreLocked(ctx, staleOnly, targetPort) })
}

func (m *macProxyManager) restoreLocked(ctx context.Context, staleOnly bool, targetPort int) error {
	raw, err := os.ReadFile(m.recordPath())
	if os.IsNotExist(err) {
		m.active = 0
		return nil
	}
	if err != nil {
		return err
	}
	var record macProxyRecord
	if json.Unmarshal(raw, &record) != nil || !record.valid() {
		return errors.New("invalid macOS proxy recovery record")
	}
	if targetPort != 0 && targetPort != record.Port {
		return ErrProxyChanged
	}
	if staleOnly && m.reachable(ctx, record.Port) {
		return ErrProxyRecoveryDeferred
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	services, err := m.services()
	if err != nil {
		return err
	}
	changes := make(map[string]macProxyChange)
	for id, before := range record.Before {
		service, exists := services[id]
		if !exists {
			continue // service was deleted
		}
		next := record.restore(before, service.Proxy)
		if !reflect.DeepEqual(next, service.Proxy) {
			changes[id] = macProxyChange{From: service.Proxy, To: next}
		}
	}
	if len(changes) > 0 {
		if err := m.apply(changes); err != nil {
			return err // leave the journal intact for the next recovery attempt
		}
	}
	m.active = 0
	return os.Remove(m.recordPath())
}
