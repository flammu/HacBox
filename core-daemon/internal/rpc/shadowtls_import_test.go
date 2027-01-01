package rpc

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/config"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/store"
)

func TestShadowTLSImportAndRefresh(t *testing.T) {
	for _, mode := range []string{"text", "file", "NODES_ONLY", "FULL_CONFIG"} {
		for _, address := range []string{"", `"server":"inner.example","server_port":8388,`} {
			t.Run(fmt.Sprintf("%s/explicit=%t", mode, address != ""), func(t *testing.T) {
				s := newTestRPCServer(t)
				var port atomic.Int32
				port.Store(443)
				document := func() string {
					return fmt.Sprintf(`{"outbounds":[
       {"type":"selector","tag":"pick","outbounds":["inner"]},
       {"type":"shadowtls","tag":"outer","server":"127.0.0.1","server_port":%d,
        "version":3,"password":"test","tls":{"enabled":true,"server_name":"edge.example"}},
       {"type":"shadowsocks","tag":"inner",%s"method":"aes-128-gcm","password":"test","detour":"outer"}
     ]}`, port.Load(), address)
				}
				var group model.ProxyGroup
				switch mode {
				case "text":
					fileCall(t, s, "import/text", map[string]string{"text": document(), "groupName": "shadow"})
				case "file":
					fileCall(t, s, "group/importFile", groupImportParams{Name: "shadow", Content: document()})
				default:
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, document()) }))
					defer srv.Close()
					res, err := s.importSubscriptionURLWithOptions(srv.URL, "shadow", mode, "", false, 24)
					if err != nil {
						t.Fatal(err)
					}
					group = res.(map[string]any)["group"].(model.ProxyGroup)
				}
				verify := func() int64 {
					t.Helper()
					db, err := store.Open(s.dataDir)
					if err != nil {
						t.Fatal(err)
					}
					profiles := db.Profiles()
					if len(profiles) != 2 {
						t.Fatalf("persisted %d nodes", len(profiles))
					}
					outer, inner := profiles[0], profiles[1]
					if outer.Name != "outer" || outer.Config.ServerPort != int(port.Load()) || inner.Config.DetourRef != fmt.Sprintf("node:%d", outer.ID) {
						t.Fatal("lost or stale upstream binding")
					}
					st := db.Settings()
					if st.SelectedProfileId != inner.ID {
						t.Fatalf("selected %d, want inner %d", st.SelectedProfileId, inner.ID)
					}
					if got, _ := store.PickDefaultProfile(profiles, outer.ID); got.ID != outer.ID {
						t.Fatal("explicit selection lost")
					}
					if mode == "FULL_CONFIG" && len(db.PolicyGroups()) != 1 {
						t.Fatal("missing policy")
					}
					for _, policy := range []bool{false, true} {
						if policy && mode != "FULL_CONFIG" {
							continue
						}
						st.PolicyGroupsEnabled = policy
						built, err := s.buildActiveRuntimeWithOverrides(inner.ID, st, "")
						if err != nil {
							t.Fatal(err)
						}
						checkShadowTLSConfig(t, s, built.ConfigJSON, address != "")
						if err = s.engine.Start(built.ConfigJSON); err != nil {
							t.Fatal(err)
						}
						if err = s.engine.Stop(); err != nil {
							t.Fatal(err)
						}
					}
					batch, err := config.BuildBatchUrlTestConfigWithTopology([]model.ProxyProfile{inner}, profiles, db.PolicyGroups(), st)
					if err != nil {
						t.Fatal(err)
					}
					checkShadowTLSConfig(t, s, batch, address != "")
					return inner.ID
				}
				old := verify()
				if group.ID != 0 {
					if _, err := s.refreshSubscriptionGroup(group); err != nil {
						t.Fatal(err)
					}
					if s.store.Settings().SelectedProfileId != old {
						t.Fatal("unchanged refresh replaced IDs")
					}
					port.Store(8443)
					if _, err := s.refreshSubscriptionGroup(group); err != nil {
						t.Fatal(err)
					}
					if verify() == old {
						t.Fatal("changed subscription not replaced")
					}
				}
			})
		}
	}
}

func checkShadowTLSConfig(t *testing.T, s *Server, raw string, explicit bool) {
	t.Helper()
	var cfg struct{ Outbounds []map[string]any }
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	var outer, inner map[string]any
	for _, ob := range cfg.Outbounds {
		switch ob["type"] {
		case "shadowtls":
			outer = ob
		case "shadowsocks":
			inner = ob
		}
	}
	if outer == nil || inner == nil || inner["detour"] != outer["tag"] {
		t.Fatal("compiled chain broken")
	}
	if explicit {
		if inner["server"] != "inner.example" || inner["server_port"] != float64(8388) {
			t.Fatal("lost explicit address")
		}
	} else if inner["server"] != nil || inner["server_port"] != nil {
		t.Fatal("invented inner address")
	}
	if err := s.engine.CheckConfig(raw); err != nil {
		t.Fatal(err)
	}
}

func TestTextClashDetourStaysInNewBatch(t *testing.T) {
	s := newTestRPCServer(t)
	const doc = `proxies:
  - {name: exit, type: socks5, server: exit.example, port: 1080, dialer-proxy: via}
  - {name: via, type: socks5, server: via.example, port: 1081}
`
	for range 2 {
		fileCall(t, s, "import/text", map[string]string{"text": doc})
	}
	profiles := s.store.Profiles()
	if len(profiles) != 4 || profiles[2].Config.DetourRef != fmt.Sprintf("node:%d", profiles[3].ID) {
		t.Fatal("batch reference escaped")
	}
	raw, _ := json.Marshal(map[string]string{"text": strings.Split(doc, "  - {name: via")[0]})
	if _, err := s.dispatch("import/text", raw); err == nil {
		t.Fatal("missing dependency bound outside the document")
	}
}

func TestShadowTransportIsNotProbedAsAnExit(t *testing.T) {
	s := newTestRPCServer(t)
	// A local peer accepts the TLS client and hangs up. The inner probe should
	// fail, but the transport must never receive its own failed measurement.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	raw := fmt.Sprintf(`{"outbounds":[
  {"type":"shadowtls","tag":"via","server":"127.0.0.1","server_port":%d,"version":3,"password":"test","tls":{"enabled":true,"server_name":"tls.example"}},
  {"type":"shadowsocks","tag":"exit","method":"aes-128-gcm","password":"test","detour":"via"}
 ]}`, listener.Addr().(*net.TCPAddr).Port)
	fileCall(t, s, "import/text", map[string]string{"text": raw})
	profiles := s.store.Profiles()
	if len(profiles) != 2 {
		t.Fatal("missing nodes")
	}
	if _, err = s.store.UpdateSettings(func(st *model.AppSettings) { st.UrlTestUrl = "http://192.0.2.2/" }); err != nil {
		t.Fatal(err)
	}
	result, err := s.runUrlTestBatch([]int64{profiles[0].ID, profiles[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	if result.(map[string]any)["tested"] != 1 {
		t.Fatal("unexpected probe count")
	}
	after := s.store.Profiles()
	if after[0].LatencyMs != -1 || after[1].LatencyMs != 0 {
		t.Fatalf("latencies: %d %d", after[0].LatencyMs, after[1].LatencyMs)
	}
}
