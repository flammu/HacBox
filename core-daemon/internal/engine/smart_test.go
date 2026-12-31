package engine

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hacrubin/hacbox/core-shared/outboundgroup"
	M "github.com/sagernet/sing/common/metadata"
)

func TestSmartCacheAcrossEngineRestarts(t *testing.T) {
	// Only manual samples should influence the selection between these loopback proxies.
	interactive := outboundgroup.IsScreenInteractive()
	outboundgroup.SetScreenInteractive(false)
	defer outboundgroup.SetScreenInteractive(interactive)
	var hits [2]atomic.Int32
	proxy := func(i int) int {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hits[i].Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(server.Close)
		return server.Listener.Addr().(*net.TCPAddr).Port
	}
	cfg := fmt.Sprintf(`{"outbounds":[
 {"type":"smart","tag":"proxy","outbounds":["node_1","node_2"],"url":"http://127.0.0.1:1/","settings":{"fastFailover":false}},
 {"type":"http","tag":"node_1","server":"127.0.0.1","server_port":%d},
 {"type":"http","tag":"node_2","server":"127.0.0.1","server_port":%d}],
 "route":{"final":"proxy"}}`, proxy(0), proxy(1))
	e := New(t.TempDir(), t.TempDir())
	defer e.Stop()
	start := func() {
		t.Helper()
		if err := e.Start(cfg); err != nil {
			t.Fatal(err)
		}
	}
	dial := func(want int) {
		t.Helper()
		_, box := e.AgentRuntime()
		ob, ok := box.Outbound().Outbound("proxy")
		if !ok {
			t.Fatal("no Smart outbound")
		}
		before := hits[want].Load()
		conn, err := ob.DialContext(t.Context(), "tcp", M.ParseSocksaddr("127.0.0.1:60123"))
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		if hits[want].Load() != before+1 {
			t.Fatalf("expected CONNECT via node_%d", want+1)
		}
	}
	start()
	e.SetOutboundDelay("node_1", 320)
	e.SetOutboundDelay("node_2", 45)
	dial(1)
	start()
	// Observe the cached choice before a new dial adds independent passive metrics.
	if groups := e.OutboundGroups(); len(groups) != 1 || groups[0].Selected != "node_2" {
		t.Fatalf("warm restart: %+v", groups)
	}
	_, before := e.AgentRuntime()
	e.ClearOutboundDelays([]string{"node_2"})
	if _, after := e.AgentRuntime(); before != after {
		t.Fatal("clearing the delay reloaded the engine")
	}
	if groups := e.OutboundGroups(); len(groups) != 1 || groups[0].Selected != "node_1" {
		t.Fatalf("after clear: %+v", groups)
	}
	dial(0)
	start()
	dial(0)
}
