package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/config"
	"github.com/hacrubin/hacbox/core-daemon/internal/engine"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/store"
	"github.com/hacrubin/hacbox/core-shared/subscription"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/service"
)

// Each test uses a real mixed inbound or bridge connection. The two HTTP responders
// return different bodies and keep their socket open until we inspect the tracker.
func TestRoutingDestinations(t *testing.T) {
	for _, tc := range []struct{ variant, want string }{
		{"actual-process-local", "DIRECT"},
		{"actual-process-local-off", "DIRECT"},
		{"actual-process-local-resolve", "DIRECT"},
		{"direct-final-local", "DIRECT"},
		{"direct-mode-single", "DIRECT"}, {"direct-mode-topology", "DIRECT"},
		{"direct-mode-no-lan", "DIRECT"},
		{"local-via-network", "DIRECT"},
		{"import-plain", "DIRECT"}, {"import-port-match", "DIRECT"}, {"import-port-miss", "PROXY!"},
		{"wrong-case-domain", "DIRECT"},
		{"order-top", "DIRECT"},
		{"selector", "DIRECT"},
		{"regex-match", "DIRECT"},
		{"bridge-process", "DIRECT"},
		{"bridge-port", "DIRECT"},
		{"bridge-domain", "DIRECT"},
		{"source-match", "DIRECT"},
		{"dns-only-app", "PROXY!"},
		{"dns-only-port", "PROXY!"},
		{"dns-lan-port", "PROXY!"},
		{"dns-block-app", "PROXY!"},
		{"dns-block-early", "PROXY!"},
		{"import-invert", "PROXY!"},
		{"import-network", "PROXY!"}, {"legacy-network", "PROXY!"},
		{"import-path", "PROXY!"},
		{"import-source", "PROXY!"}, {"import-package", "PROXY!"},
		{"import-combined", "PROXY!"},
		{"order-bottom", "PROXY!"},
		{"regex-miss", "PROXY!"}, {"import-comma", "PROXY!"},
		{"port-range", "PROXY!"},
		{"exact-host", "PROXY!"}, {"quick-host", "DIRECT"}, {"quick-neighbor", "PROXY!"},
		{"bridge-miss", "PROXY!"},
		{"bridge-no-name", "PROXY!"},
		{"bridge-path", "PROXY!"},
		{"chain", "PROXY!"}, {"chain-node", "PROXY!"}, {"missing-policy", "PROXY!"}, {"missing-policy-multi", "PROXY!"},
		{"missing-node", "reject"}, {"import-protocol", "PROXY!"}, {"legacy-space", "DIRECT"},
		{"dns-invert", "DIRECT"}, {"clash-regex", "PROXY!"},
	} {
		variant := tc.variant
		t.Run(variant, func(t *testing.T) {
			if runtime.GOOS != "windows" && strings.HasPrefix(variant, "actual-process-") {
				t.Skip("Windows process lookup")
			}
			s := newTestRPCServer(t)
			done := make(chan struct{})
			real := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, "DIRECT")
				w.(http.Flusher).Flush()
				<-done
			}))
			defer real.Close()
			hp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "CONNECT" {
					t.Errorf("unexpected method %s", r.Method)
					return
				}
				c, b, e := w.(http.Hijacker).Hijack()
				if e != nil {
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(6 * time.Second))
				fmt.Fprint(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				request, e := http.ReadRequest(b.Reader)
				if e != nil {
					return
				}
				if strings.HasPrefix(variant, "chain") {
					if request.Method != "CONNECT" {
						t.Error("second chain hop missing")
						return
					}
					fmt.Fprint(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
					if _, e = http.ReadRequest(b.Reader); e != nil {
						return
					}
				}
				fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\nPROXY!")
				<-done
			}))
			defer hp.Close()
			finish := sync.OnceFunc(func() { close(done) })
			defer finish()
			st := s.store.Settings()
			st.SystemProxyEnabled = true
			st.BypassLanInCore = false
			st.PolicyGroupsEnabled = false
			st.EnableFakeDns = false
			st.EnableDnsRouting = true
			st.ResolveDestination = false
			st.OutboundMode = "RULE"
			st.DirectDns = "192.0.2.1"
			_, port, _ := net.SplitHostPort(hp.Listener.Addr().String())
			p, _ := strconv.Atoi(port)
			profiles := []model.ProxyProfile{{ID: 1, GroupID: 1, Protocol: model.ProtocolHTTP, Config: model.ProxyConfig{Protocol: model.ProtocolHTTP, Server: "127.0.0.1", ServerPort: p}}}
			host := "other.example"
			rule := model.RoutingRule{Name: "user", Enabled: true, Outbound: "direct", Domains: host}
			var groups []model.PolicyGroup
			var paths map[string]string
			var other []model.RoutingRule
			switch variant {
			case "actual-process-local", "actual-process-local-off", "actual-process-local-resolve":
				n, _ := os.Executable()
				rule.Domains = ""
				rule.ProcessNames = filepath.Base(n)
				st.LocalDnsDomainSuffixes = "example"
				if variant == "actual-process-local-off" {
					st.EnableDnsRouting = false
				}
				if variant == "actual-process-local-resolve" {
					st.ResolveDestination = true
				}
			case "direct-mode-single", "direct-mode-topology", "direct-mode-no-lan":
				st.OutboundMode = "DIRECT"
				st.BypassLanInCore = variant != "direct-mode-no-lan"
				st.LocalDnsDomainSuffixes = "example"
			case "direct-final-local":
				rule.Domains = "unused.example"
				st.LocalDnsDomainSuffixes = "example"
				st.ResolvedDefaultOutbound = "direct"
			case "dns-only-app", "dns-block-app", "dns-block-early":
				rule.ProcessNames = "not-current.exe"
				if variant != "dns-only-app" {
					rule.Outbound = "block"
				}
				st.ResolveDestination = variant == "dns-block-early"
			case "dns-only-port", "dns-lan-port":
				rule.Ports = "443"
				st.BypassLanInCore = variant == "dns-lan-port"

			case "import-port-match", "import-port-miss", "import-protocol", "import-comma", "import-combined", "import-invert", "import-network", "import-plain", "import-path", "import-package", "import-source":
				remote := map[string]any{"outbound": "direct", "domain": host, "action": "route"}
				switch variant {
				case "import-port-match":
					remote["port"] = real.Listener.Addr().(*net.TCPAddr).Port
				case "import-port-miss":
					remote["port"] = 53
				case "import-protocol":
					remote["protocol"] = []string{"quic", "bittorrent"}
				case "import-comma":
					delete(remote, "domain")
					remote["domain_regex"] = "^literal,.*$"
				case "import-combined":
					n, _ := os.Executable()
					remote["process_name"] = filepath.Base(n)
					remote["process_path_regex"] = "^never$"
				case "import-invert":
					remote["invert"] = true
				case "import-network":
					remote["network"] = []string{"udp"}
				case "import-path":
					remote["process_path"] = "not-current.exe"
				case "import-package":
					remote["package_name"] = "nonmatching.test.app"
				case "import-source":
					remote["source_ip_cidr"] = "192.0.2.0/24"
				}
				root, _ := json.Marshal(map[string]any{"outbounds": []any{map[string]any{"type": "socks", "tag": "test", "server": "127.0.0.1", "server_port": 1}, map[string]any{"type": "direct", "tag": "direct"}}, "route": map[string]any{"rules": []any{remote}}})
				if err := s.engine.CheckConfig(string(root)); err != nil {
					t.Fatal("source:", err)
				}
				b, err := subscription.ParseFullConfig(string(root))
				if err != nil {
					t.Fatal(err)
				}
				if err := subscription.FinalizeFullBundle(b, nil); err != nil {
					t.Fatal(err)
				}
				r := buildImportedRules(2, b.Rules, nil, nil)
				if len(r) != 1 {
					t.Fatalf("import failed: %v", b.Warnings)
				}
				rule = r[0]
			case "chain", "chain-node":
				prox := profiles[0]
				prox.ID = 2
				chain := model.ProxyProfile{ID: 3, GroupID: 1, Protocol: model.ProtocolChain, Config: model.ProxyConfig{Protocol: model.ProtocolChain, ChainHops: []string{"node:1", "node:2"}}}
				profiles = append(profiles, prox, chain)
				rule.Outbound = "chain:3"
				if variant == "chain-node" {
					rule.Outbound = "node:3"
				}
			case "legacy-network":
				rule.Network = "[udp]"
				rule.Outbound = "DIRECT"
			case "wrong-case-domain":
				rule.Domains = "Other.Example"
			case "exact-host":
				host = "other.github.io"
				rule.Domains = "demo.github.io"
			case "bridge-process", "bridge-port", "bridge-miss", "bridge-path", "bridge-domain", "bridge-no-name":
				st.SystemProxyEnabled = false
				st.SniffEnabled = false
				switch variant {
				case "bridge-process":
					rule.ProcessNames = "Demo.exe"
				case "bridge-miss":
					rule.ProcessNames = "another.exe"
				case "bridge-path":
					rule.ProcessPathRegexes = "^never$"
					rule.ProcessNames = "Demo.exe"
				case "bridge-port":
					rule.Ports = fmt.Sprint(real.Listener.Addr().(*net.TCPAddr).Port)
				}
			case "source-match":
				rule.SourceIpCidrs = "127.0.0.0/8"
			case "regex-match":
				rule.Domains = ""
				rule.DomainRegexes = "^other[.]example.{0,2}$"
			case "regex-miss":
				rule.Domains = ""
				rule.DomainRegexes = "^another[.]example.{0,2}$"
				rule.Network = "tcp"
			case "port-range":
				rule.Ports = "8000:8100"
			case "local-via-network":
				st.LocalDnsDomainSuffixes = "example"
				rule.Network = "tcp"
				rule.Domains = ""
			case "order-bottom", "order-top", "quick-host", "quick-neighbor":
				host = "one.google.com"
				rule.Domains = ""
				rule.DomainSuffixes = "google.com"
				other = store.DefaultRoutingRules()
				assets, _ := filepath.Abs("../../../app/src/main/assets/rulesets")
				s.rules = engine.NewRuleSetManager(s.dataDir, assets)
				if err := s.rules.EnsureBundled(); err != nil {
					t.Fatal(err)
				}
				paths = s.rules.ResolvePaths(engine.BundledRuleSetTags)
			case "selector":
				groups = []model.PolicyGroup{{Tag: "Pool", Type: "selector", Selected: "direct", MemberRefs: []string{"direct", "node:1"}}}
				st.PolicyGroupsEnabled = true
				rule.Outbound = "pg:Pool"
			case "missing-node":
				rule.Outbound = "node:999"
			case "missing-policy", "missing-policy-multi":
				rule.Outbound = "pg:Missing"
				if variant == "missing-policy-multi" {
					groups = []model.PolicyGroup{{Tag: "Pool", Type: "selector", Selected: "direct", MemberRefs: []string{"direct", "node:1"}}}
					st.PolicyGroupsEnabled = true
				}
			case "legacy-space":
				rule.Ports = "  "
			case "dns-invert":
				other = []model.RoutingRule{rule}
				rule.Invert = true
				rule.Outbound = "proxy"
			case "clash-regex":
				b, err := subscription.ParseFullConfig(`proxies:
  - {name: exit, type: http, server: 127.0.0.1, port: 1}
rules:
  - 'DOMAIN-REGEX,^literal,.*$,DIRECT'
  - 'MATCH,exit'`)
				if err != nil {
					t.Fatal(err)
				}
				if err := subscription.FinalizeFullBundle(b, nil); err != nil {
					t.Fatal(err)
				}
				imported := buildImportedRules(2, b.Rules, nil, nil)
				if len(imported) != 1 || len(config.RuleExpressions(imported[0].DomainRegexes)) != 1 {
					t.Fatalf("invalid regex import: %+v", imported)
				}
				rule = imported[0]
			}
			rules := append([]model.RoutingRule{rule}, other...)
			if variant == "order-bottom" {
				rules = append(other, rule)
			}
			if strings.HasPrefix(variant, "quick-") {
				// When both suites share HACBOX_ROUTING_FIXTURES, use the real
				// serialized Rust command from the headless click, without edits.
				raw := []byte(`{"enabled":true,"quickGroupId":1,"domains":"demo.github.io","outbound":"direct"}`)
				if dir := os.Getenv("HACBOX_ROUTING_FIXTURES"); dir != "" {
					var err error
					raw, err = os.ReadFile(filepath.Join(dir, "quick.json"))
					if err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.dispatch("rule/save", raw); err != nil {
					t.Fatal(err)
				}
				reopened, err := store.Open(s.dataDir)
				if err != nil {
					t.Fatal(err)
				}
				rules, st.ResolvedDefaultOutbound = reopened.EffectiveRoutingForGroup(1, false, "default")
				if len(rules) == 0 || rules[0].Domains != "demo.github.io" || rules[0].Outbound != "direct" {
					t.Fatal("wrong rule saved")
				}
				host = "demo.github.io"
				if variant == "quick-neighbor" {
					host = "other.github.io"
				}
			}
			built, err := config.BuildRuntimeConfigWithTopology(1, profiles, groups, st, rules, paths, "")
			if err != nil {
				t.Fatal(err)
			}
			if variant == "direct-mode-single" {
				built.ConfigJSON, err = config.BuildRuntimeConfig(profiles[0].Config, st, rules, paths, "")
				if err != nil {
					t.Fatal(err)
				}
			}
			var doc map[string]any
			if err = json.Unmarshal([]byte(built.ConfigJSON), &doc); err != nil {
				t.Fatal(err)
			}
			if st.OutboundMode == "DIRECT" {
				resolves := 0
				for _, v := range doc["route"].(map[string]any)["rules"].([]any) {
					row := v.(map[string]any)
					if row["action"] == "resolve" {
						resolves++
						if (row["server"] == "dns-local") == st.BypassLanInCore {
							t.Fatalf("incorrect resolver scope: %+v", row)
						}
					}
				}
				if resolves != 1 {
					t.Fatalf("expected exactly one resolve action, got %d", resolves)
				}
			}
			servers := doc["dns"].(map[string]any)["servers"].([]any)
			for i, v := range servers {
				tag := v.(map[string]any)["tag"].(string)
				// Strictly local test. Distinguish the resolver by the returned loopback address.
				ip := "127.0.0.1"
				if st.LocalDnsDomainSuffixes != "" && tag != "dns-local" {
					ip = "127.0.0.2"
				}
				if strings.HasPrefix(variant, "dns-") {
					ip = "192.0.2.11"
					if tag == "dns-direct" {
						ip = "192.0.2.12"
						if variant == "dns-lan-port" {
							ip = "10.1.2.3"
						}
					}
					if tag == "dns-local" {
						ip = "192.0.2.13"
						if variant == "dns-invert" {
							ip = "127.0.0.1"
						}
					}
				}
				servers[i] = map[string]any{"type": "hosts", "tag": tag, "predefined": map[string]string{host: ip}}
			}
			data, _ := json.Marshal(doc)
			if err := s.engine.Start(string(data)); err != nil {
				t.Fatal(err)
			}
			defer s.engine.Stop()
			if strings.HasPrefix(variant, "dns-") {
				ctx, _ := s.engine.AgentRuntime()
				ips, err := service.FromContext[adapter.DNSRouter](ctx).Lookup(ctx, host, adapter.DNSQueryOptions{})
				want := "192.0.2.11"
				if variant == "dns-lan-port" {
					want = "10.1.2.3"
				} else if variant == "dns-invert" {
					want = "127.0.0.1"
				}
				if err != nil || len(ips) != 1 || ips[0].String() != want {
					t.Fatalf("unexpected DNS answer: %v, want %s: %v", ips, want, err)
				}
			}
			if tc.want == "reject" {
				rules := doc["route"].(map[string]any)["rules"].([]any)
				if !slices.ContainsFunc(rules, func(v any) bool {
					row := v.(map[string]any)
					return strings.Contains(fmt.Sprint(row["domain"]), host) && row["action"] == "reject"
				}) {
					t.Fatal("explicit missing target not blocked")
				}
			}
			var resp *http.Response
			var cli net.Conn
			if strings.HasPrefix(variant, "bridge-") {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				var eng net.Conn
				cli, eng = net.Pipe()
				defer cli.Close()
				defer eng.Close()
				cli.SetDeadline(time.Now().Add(4 * time.Second))
				dst := real.Listener.Addr().(*net.TCPAddr).AddrPort()
				name := host
				if variant == "bridge-no-name" {
					name = ""
				}
				go s.engine.RouteBridgeTCP(ctx, eng, netip.MustParseAddrPort("127.0.0.1:40009"), dst, name, nil, 42, filepath.Join("test", "Demo.exe"))
				if _, err := fmt.Fprintf(cli, "GET / HTTP/1.1\r\nHost: %s\r\n\r\n", host); err != nil {
					t.Fatal(err)
				}
				resp, err = http.ReadResponse(bufio.NewReader(cli), nil)
			} else {
				proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", st.MixedPort))
				client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 4 * time.Second}
				defer client.CloseIdleConnections()
				resp, err = client.Get(strings.Replace(real.URL, "127.0.0.1", host, 1))
				if tc.want == "reject" {
					if err == nil {
						defer resp.Body.Close()
						if resp.StatusCode < 400 {
							t.Fatalf("request escaped via %s", resp.Status)
						}
					}
					if s.engine.Stats().DownlinkTotal != 0 {
						t.Fatal("blocked request transferred data")
					}
					return
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			buf := make([]byte, 6)
			_, err = io.ReadFull(resp.Body, buf)
			if err != nil || resp.StatusCode != 200 || string(buf) != tc.want {
				t.Fatalf("status %d got %q want %s: %v", resp.StatusCode, buf, tc.want, err)
			}
			list, err := s.dispatch("connections/list", nil)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := list.([]model.ActiveConnection)
			direct := tc.want == "DIRECT"
			if len(snapshot) != 1 || snapshot[0].IsDirect != direct {
				t.Fatalf("wrong connection: %+v", snapshot)
			}
			if strings.HasPrefix(variant, "chain") && snapshot[0].Outbound != "node_3" {
				t.Fatalf("lost chain: %v", snapshot)
			}
			if variant == "missing-policy-multi" && snapshot[0].Outbound != "node_1" {
				t.Fatalf("did not use active proxy: %+v", snapshot)
			}
			if variant == "selector" && snapshot[0].Outbound != "Pool" {
				t.Fatalf("lost selector %v", snapshot)
			}
			if direct && st.OutboundMode == "RULE" && variant != "direct-final-local" && snapshot[0].Rule == "" {
				t.Fatal("missing rule")
			}
			// net.Pipe can wake the reader before the tracker accounts for Write.
			stats := s.engine.Stats()
			for deadline := time.Now().Add(time.Second); stats.DownlinkTotal == 0 && time.Now().Before(deadline); {
				time.Sleep(time.Millisecond)
				stats = s.engine.Stats()
			}
			if (stats.DirectDownlinkTotal > 0) != direct || (stats.ProxyDownlinkTotal > 0) == direct {
				t.Fatalf("unexpected counters: %+v", stats)
			}
			if cli != nil {
				cli.Close()
				finish()
				for i := 0; i < 100 && s.engine.Stats().ActiveConnections != 0; i++ {
					time.Sleep(5 * time.Millisecond)
				}
				list, err = s.dispatch("connections/list", nil)
				if err != nil || len(list.([]model.ActiveConnection)) != 0 {
					t.Fatalf("stale list %v %v", list, err)
				}
			}
		})
	}
}
func TestQuickRuleSaveScopeAndReload(t *testing.T) {
	for _, mode := range []string{"bound", "full", "stopped", "global", "running"} {
		t.Run(mode, func(t *testing.T) {
			s := newTestRPCServer(t)
			assets, _ := filepath.Abs("../../../app/src/main/assets/rulesets")
			s.rules = engine.NewRuleSetManager(s.dataDir, assets)
			if err := s.rules.EnsureBundled(); err != nil {
				t.Fatal(err)
			}
			g := model.ProxyGroup{Name: "source", Type: model.GroupSubscription, ImportMode: "NODES_ONLY"}
			if mode == "full" {
				g.ImportMode = "FULL_CONFIG"
				g.FinalOutbound = "proxy"
			}
			if mode == "bound" {
				rp, err := s.store.SaveRoutingProfile(model.RoutingProfile{Name: "Bound", DefaultOutbound: "proxy"}, false)
				if err != nil {
					t.Fatal(err)
				}
				g.RoutingProfileID = rp.ID
			}
			g, err := s.store.CreateGroup(g)
			if err != nil {
				t.Fatal(err)
			}
			p, err := s.store.SaveProfile(model.ProxyProfile{Name: "Demo", GroupID: g.ID, Protocol: model.ProtocolSOCKS5, Config: model.ProxyConfig{Protocol: model.ProtocolSOCKS5, Server: "127.0.0.1", ServerPort: 1}})
			if err != nil {
				t.Fatal(err)
			}
			st, err := s.store.UpdateSettings(func(st *model.AppSettings) {
				st.SelectedProfileId = p.ID
				st.SelectedGroupId = g.ID
				st.ActiveRoutingProfileID = "default"
				st.OutboundMode = "RULE"
				if mode == "global" {
					st.OutboundMode = "GLOBAL"
				}
				st.PolicyGroupsEnabled = (g.ImportMode == "FULL_CONFIG")
			})
			if err != nil {
				t.Fatal(err)
			}
			if st.PolicyGroupsEnabled {
				if err := s.store.ReplaceSubscriptionFullConfig(g.ID, nil, []model.RoutingRule{{Name: "fromSource", Domains: "from.example", Enabled: true, Outbound: "proxy"}}, "", "proxy"); err != nil {
					t.Fatal(err)
				}
			}
			n := len(s.store.Rules())

			if mode == "running" {
				built, _, _, err := s.buildAndCheckStagedRuntimeLocked("start", s.store)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.engine.Start(built.ConfigJSON); err != nil {
					t.Fatal(err)
				}
				s.activeConfigJSON = built.ConfigJSON
				s.state = model.StateRunning
				defer s.engine.Stop()
			}
			for _, input := range []string{
				`{"enabled":true,"outbound":"DIRECT"}`,
				`{"enabled":true,"outbound":"DIRECT","ports":"443 8443","domains":"x.example"}`,
				`{"enabled":true,"outbound":"DIRECT","ports":"65536","domains":"x.example"}`,
				`{"enabled":true,"outbound":"DIRECT","network":"[unknown]","domains":"x.example"}`,
				`{"enabled":true,"outbound":"DIRECT","domainRegexes":"[","network":"tcp"}`,
				`{"enabled":true,"outbound":"DIRECT","quickGroupId":-1,"domains":"x.example"}`,
				fmt.Sprintf(`{"enabled":true,"outbound":"pg:Other","quickGroupId":%d,"domains":"x.example"}`, g.ID),
			} {
				if _, err = s.dispatch("rule/save", []byte(input)); err == nil || len(s.store.Rules()) != n {
					t.Fatal("invalid rule saved", input)
				}
			}
			raw := map[string]any{"enabled": true, "name": "custom", "domains": "Temp.Example", "outbound": "DIRECT", "orderIndex": n, "quickGroupId": g.ID}
			save := func(row map[string]any) error {
				buf, _ := json.Marshal(row)
				_, err := s.dispatch("rule/save", buf)
				return err
			}
			if mode == "global" {
				if save(raw) == nil {
					t.Fatal("accepted quick route outside rule mode")
				}
				delete(raw, "quickGroupId")
				raw["orderIndex"] = 0
			}
			if err := save(raw); err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(s.dataDir)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "global" {
				if _, err = db.UpdateSettings(func(s *model.AppSettings) { s.OutboundMode = "RULE" }); err != nil {
					t.Fatal(err)
				}
			}
			effective, _ := db.EffectiveRoutingForGroup(g.ID, st.PolicyGroupsEnabled, "default")
			if len(effective) == 0 || effective[0].Name != "custom" || effective[0].Outbound != "direct" || effective[0].Domains != "temp.example" || len(db.Rules()) != n+1 {
				t.Fatalf("wrong scope / order: %+v", effective)
			}
			if _, _, _, err := s.buildAndCheckStagedRuntimeLocked("on start", db); err != nil {
				t.Fatal(err)
			}
			if mode == "full" {
				id := effective[0].ID
				if !effective[0].UserManaged {
					t.Fatal("user rule not marked")
				}
				if err := save(map[string]any{"id": id, "domainRegexes": "^x[.]example.{0,2}$", "sourceIpCidrs": "127.0.0.0/8", "invert": true}); err != nil {
					t.Fatal(err)
				}
				if err := save(map[string]any{"id": id, "enabled": false, "userManaged": false}); err != nil {
					t.Fatal(err)
				}
				data, _ := json.Marshal(map[string]any{"ruleA": map[string]any{"id": id, "orderIndex": 1}, "ruleB": map[string]any{"id": effective[1].ID, "orderIndex": 0}})
				if _, err := s.dispatch("rule/swapOrder", data); err != nil {
					t.Fatal(err)
				}
				if err := s.store.ReplaceSubscriptionFullConfig(g.ID, nil, []model.RoutingRule{{Name: "changed", Domains: "from.example", Enabled: true, Outbound: "proxy"}}, "", "proxy"); err != nil {
					t.Fatal(err)
				}
				if !slices.ContainsFunc(s.store.Rules(), func(r model.RoutingRule) bool {
					return r.ID == id && r.UserManaged && !r.Enabled && r.Invert && r.SourceIpCidrs != "" && r.DomainRegexes == "^x[.]example.{0,2}$"
				}) {
					t.Fatal("refresh lost user rule conditions")
				}
			}
		})
	}
}

func TestGroupSaveUpgradesAndRefreshesFullConfigOnce(t *testing.T) {
	s := newTestRPCServer(t)
	var requests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"outbounds":[{"type":"http","tag":"relay","server":"127.0.0.1","server_port":1},{"type":"direct","tag":"direct"},{"type":"dns","tag":"dns-out"}],
        "route":{"rules":[{"port":53,"outbound":"dns-out"},{"type":"logical","mode":"or","rules":[{"port":53},{"protocol":"dns"}],"outbound":"dns-out"},
        {"port":53,"domain":"probe.example","outbound":"direct"},{"protocol":"quic","outbound":"relay"}],"final":"relay"}}`)
	}))
	defer remote.Close()
	group, err := s.store.CreateGroup(model.ProxyGroup{Type: model.GroupSubscription, Name: "example", SubscriptionUrl: remote.URL, ImportMode: "NODES_ONLY"})
	if err != nil {
		t.Fatal(err)
	}
	// Upgrade and then save the unchanged group. Only the first save should fetch.
	group.ImportMode = "FULL_CONFIG"
	for range 2 {
		raw, err := json.Marshal(group)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.dispatch("group/save", raw); err != nil {
			t.Fatal(err)
		}
		if requests.Load() != 1 {
			t.Fatal("unexpected refresh count", requests.Load())
		}
		group, _ = s.store.GetGroup(group.ID)
	}
	reopened, err := store.Open(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	var rules []model.RoutingRule
	for _, rule := range reopened.Rules() {
		if rule.OriginGroupId == group.ID {
			rules = append(rules, rule)
		}
	}
	if len(rules) != 2 || rules[0].Ports != "53" || rules[0].Domains != "probe.example" || rules[0].Outbound != "direct" || rules[1].Protocols != "quic" || rules[1].Outbound == "direct" {
		t.Fatalf("unexpected upgraded routes: %+v", rules)
	}
}

func TestFullConfigTemplateImportAndRefresh(t *testing.T) {
	s := newTestRPCServer(t)
	const body = `{"outbounds":[{"type":"http","tag":"exit","server":"127.0.0.1","server_port":1},{"type":"direct","tag":"local"}],
		"route":{"rules":[{"clash_mode":"Global","outbound":"exit"},{"clash_mode":"Direct","outbound":"local"},
		{"action":"sniff"},{"protocol":"quic","action":"reject"},{"protocol":"bittorrent","action":"reject"},
		{"domain":"intranet.example","outbound":"local"},{"inbound":"external","outbound":"exit"}],"final":"exit"}}`
	if err := s.engine.CheckConfig(body); err != nil {
		t.Fatal(err)
	}
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer remote.Close()
	result, err := s.importSubscriptionURLWithOptions(remote.URL, "template", "FULL_CONFIG", "", false, 24)
	if err != nil {
		t.Fatal(err)
	}
	group := result.(map[string]any)["group"].(model.ProxyGroup)
	if _, err := s.refreshSubscriptionGroup(group); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	var rules []model.RoutingRule
	for _, rule := range reopened.Rules() {
		if rule.OriginGroupId == group.ID {
			rules = append(rules, rule)
		}
	}
	if len(rules) != 3 || rules[0].Protocols != "quic" || rules[1].Protocols != "bittorrent" ||
		rules[0].Outbound != "block" || rules[1].Outbound != "block" || rules[2].Outbound != "direct" {
		t.Fatalf("changed template routes: %+v", rules)
	}
	settings := reopened.Settings()
	settings.SniffEnabled = true
	settings.OutboundMode = "RULE"
	built, err := config.BuildRuntimeConfigWithTopology(reopened.Profiles()[0].ID, reopened.Profiles(), nil, settings, rules, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.engine.CheckConfig(built.ConfigJSON); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Route struct{ Rules []map[string]any }
	}
	if err = json.Unmarshal([]byte(built.ConfigJSON), &doc); err != nil {
		t.Fatal(err)
	}
	var rejected []string
	for _, row := range doc.Route.Rules {
		if row["action"] == "reject" {
			rejected = append(rejected, fmt.Sprint(row["protocol"]))
		}
	}
	if !slices.Equal(rejected, []string{"[quic]", "[bittorrent]"}) {
		t.Fatalf("changed reject conditions: %v", rejected)
	}
}

func TestUnsupportedRouteRefreshPreservesPreviousRules(t *testing.T) {
	s := newTestRPCServer(t)
	const template = `{"outbounds":[{"type":"http","tag":"exit","server":"127.0.0.1","server_port":1},{"type":"direct","tag":"local"}],"route":{"rules":[{"domain":"protected.example",%s"outbound":"exit"},{"domain":"safe.example","outbound":"local"}],"final":"local"}}`
	var body atomic.Value
	body.Store(fmt.Sprintf(template, ""))
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body.Load()) }))
	defer remote.Close()
	result, err := s.importSubscriptionURLWithOptions(remote.URL, "test", "FULL_CONFIG", "", false, 24)
	if err != nil {
		t.Fatal(err)
	}
	group := result.(map[string]any)["group"].(model.ProxyGroup)
	before := s.store.Rules()
	if !slices.ContainsFunc(before, func(r model.RoutingRule) bool {
		return r.OriginGroupId == group.ID && r.Domains == "protected.example" && strings.HasPrefix(r.Outbound, "node:")
	}) {
		t.Fatal("initial route missing")
	}
	changed := fmt.Sprintf(template, `"ip_version":4,`)
	if err = s.engine.CheckConfig(changed); err != nil {
		t.Fatal(err)
	}
	body.Store(changed)
	if _, err = s.refreshSubscriptionGroup(group); err == nil {
		t.Error("accepted a refresh that lost the proxy rule before a direct final")
	}
	reopened, err := store.Open(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, reopened.Rules()) {
		t.Error("the old configuration was overwritten")
	}
}

func TestLocalFullConfigCannotDropOnlyRejectRule(t *testing.T) {
	s := newTestRPCServer(t)
	const input = `{"outbounds":[{"type":"http","tag":"exit","server":"127.0.0.1","server_port":1}],"route":{"rules":[{"domain":"protected.example","ip_version":4,"action":"reject"}]}}`
	if err := s.engine.CheckConfig(input); err != nil {
		t.Fatal(err)
	}
	before := len(s.store.Groups())
	args := groupImportParams{Name: "protected", ImportMode: "FULL_CONFIG", Content: input}
	data, _ := json.Marshal(args)
	if _, err := s.dispatch("group/importFile", data); err == nil || !strings.Contains(err.Error(), "rule #1") || len(s.store.Groups()) != before {
		t.Fatalf("full file was downgraded or partially committed: %v", err)
	}
	args.ImportMode = "NODES_ONLY"
	fileCall(t, s, "group/importFile", args)
	if len(s.store.Profiles()) != 1 {
		t.Fatal("unrelated node import failed")
	}
}

func TestMissingClashMemberCannotPromoteDirect(t *testing.T) {
	s := newTestRPCServer(t)
	const input = `proxies:
  - {name: exit, type: http, server: 127.0.0.1, port: 1}
proxy-groups:
  - {name: Final, type: select, proxies: [%s, DIRECT, exit]}
rules:
  - RULE-SET,custom_proxy_list,exit
  - MATCH,Final`
	bad := fmt.Sprintf(input, "SkippedOrMissing")
	data, _ := json.Marshal(groupImportParams{Name: "missing", ImportMode: "FULL_CONFIG", Content: bad})
	before := len(s.store.Groups())
	if _, err := s.dispatch("group/importFile", data); err == nil || !strings.Contains(err.Error(), "rule #1") || len(s.store.Groups()) != before {
		t.Fatalf("unsafe file committed: %v", err)
	}
	var body atomic.Value
	body.Store(fmt.Sprintf(input, "exit"))
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body.Load()) }))
	defer remote.Close()
	result, err := s.importSubscriptionURLWithOptions(remote.URL, "original", "FULL_CONFIG", "", false, 24)
	if err != nil {
		t.Fatal(err)
	}
	group := result.(map[string]any)["group"].(model.ProxyGroup)
	snapshot := func(st *store.Store) string {
		v, _ := json.Marshal([]any{st.Profiles(), st.PolicyGroups(), st.Rules(), st.Groups()})
		return string(v)
	}
	prior := snapshot(s.store)
	body.Store(bad)
	if _, err = s.refreshSubscriptionGroup(group); err == nil || !strings.Contains(err.Error(), "rule #1") {
		t.Fatalf("accepted unsafe refresh: %v", err)
	}
	reopened, err := store.Open(s.dataDir)
	if err != nil || snapshot(reopened) != prior {
		t.Fatalf("previous configuration changed: %v", err)
	}
}
