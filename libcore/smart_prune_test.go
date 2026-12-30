package libcore

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
)

func TestMobilePruneTimedOutSmartCandidate(t *testing.T) {
	oldWork, oldTemp := workingDir, tempDir
	workingDir, tempDir = t.TempDir(), t.TempDir()
	t.Cleanup(func() { workingDir, tempDir = oldWork, oldTemp })
	var active, stale atomic.Int32
	var recovered atomic.Bool
	newProxy := func(number int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "CONNECT" || r.Host != "127.0.0.1:60123" {
				w.WriteHeader(502)
				return
			}
			if number == 1 {
				active.Add(1)
				w.WriteHeader(502)
				return
			}
			stale.Add(1)
			if !recovered.Load() {
				w.WriteHeader(502)
				return
			}
			c, b, e := w.(http.Hijacker).Hijack()
			if e != nil {
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(3 * time.Second))
			fmt.Fprint(b, "HTTP/1.1 200 Connection Established\r\n\r\n")
			b.Flush()
			s, _ := b.ReadString('\n')
			if s == "ping\n" {
				fmt.Fprint(c, "node_2\n")
			}
		}))
	}
	a := newProxy(1)
	defer a.Close()
	b := newProxy(2)
	defer b.Close()
	for _, pruned := range []bool{false, true} {
		tags := "\"node_1\",\"node_2\""
		cfg := fmt.Sprintf(`{"log":{"level":"error"},"outbounds":[{"type":"smart","tag":"proxy","url":"http://127.0.0.1:1/","settings":{"fastFailover":false},"outbounds":[%s]},{"type":"http","tag":"node_1","server":"127.0.0.1","server_port":%d},{"type":"http","tag":"node_2","server":"127.0.0.1","server_port":%d}],"route":{"final":"proxy"}}`, tags, a.Listener.Addr().(*net.TCPAddr).Port, b.Listener.Addr().(*net.TCPAddr).Port)
		if err := Start(cfg, -1, nil); err != nil {
			t.Fatal(err)
		}
		func() {
			defer Stop()
			ob, ok := mainBox.Outbound().Outbound("proxy")
			if !ok {
				t.Fatal("no Smart")
			}
			{
				SetOutboundDelay("node_1", 20)
				SetOutboundDelay("node_2", 0)
				if !strings.Contains(GetOutboundGroupsJson(), "node_2") {
					t.Fatal("fixture missing member")
				}
			}
			gen := GetCoreInstanceGen()
			if pruned {
				if RemoveSmartCandidatesForGenJson(gen+1, `["node_2"]`) || !strings.Contains(GetOutboundGroupsJson(), "node_2") {
					t.Fatal("stale generation pruned current pool")
				}
				if !RemoveSmartCandidatesForGenJson(gen, `["node_2"]`) || strings.Contains(GetOutboundGroupsJson(), "node_2") {
					t.Fatal("prune failed")
				}
				if RemoveSmartCandidatesForGenJson(gen, `["node_1"]`) {
					t.Fatal("pruned last candidate")
				}
			}
			if GetCoreInstanceGen() != gen {
				t.Fatal("unexpected restart")
			}
			recovered.Store(true)
			old, other := stale.Load(), active.Load()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			c, e := ob.DialContext(ctx, "tcp", M.ParseSocksaddr("127.0.0.1:60123"))
			var reply string
			if e == nil {
				defer c.Close()
				c.SetDeadline(time.Now().Add(2 * time.Second))
				fmt.Fprint(c, "ping\n")
				reply, _ = bufio.NewReader(c).ReadString('\n')
			}
			t.Logf("updated member list=%v, node_1 attempts=%d node_2 attempts=%d node_2 echoed=%v", pruned, active.Load()-other, stale.Load()-old, reply == "node_2\n")
			if active.Load() == other {
				t.Error("primary not tried")
			}
			if !pruned && (stale.Load() == old || reply != "node_2\n") {
				t.Error("no-reload reachability not demonstrated")
			}
			if pruned && (stale.Load() != old || e == nil) {
				t.Error("removed node was dialled")
			}
		}()
	}
}
