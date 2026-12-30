package outboundgroup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
)

func TestSmartRemovedProbeCannotRestoreHistory(t *testing.T) {
	s := smartTestPool(t, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	s.opts.URL = srv.URL + "/generate_204"
	started, gate := make(chan struct{}, 1), make(chan struct{})
	for i, n := range s.nodes {
		n.Outbound = smartProbeOutbound{tag: n.Tag(), dial: func(ctx context.Context, network string, dst M.Socksaddr) (net.Conn, error) {
			if i == 1 {
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-gate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		}}
	}
	done := make(chan struct{})
	go func() { s.probe(s.ctx); close(done) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(gate)
		t.Fatal("no probe")
	}
	ok := s.RemoveCandidates([]string{"node_2"})
	close(gate)
	<-done
	if !ok || s.history.LoadURLTestHistory("node_1") == nil {
		t.Fatal("control failed")
	}
	if s.history.LoadURLTestHistory("node_2") != nil {
		t.Error("in-flight probe restored delay for removed node_2")
	}
}
func TestSmartPruneDuringDial(t *testing.T) {
	for _, lateWin := range []bool{false, true} {
		t.Run(fmt.Sprintf("inflight=%v", lateWin), func(t *testing.T) {
			s := smartTestPool(t, 3)
			s.opts.Settings.FastFailover = false
			var endpoints [3]string
			var opened [3]atomic.Int32
			for i, n := range s.nodes {
				name := n.Tag()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, name) }))
				defer srv.Close()
				endpoints[i] = srv.Listener.Addr().String()
				n.Outbound = smartProbeOutbound{tag: name, dial: func(ctx context.Context, network string, dst M.Socksaddr) (net.Conn, error) {
					opened[i].Add(1)
					if i == 0 {
						if lateWin {
							if !s.RemoveCandidates([]string{"node_1"}) {
								return nil, errors.New("prune rejected")
							}
						} else {
							if !s.RemoveCandidates([]string{"node_2"}) {
								return nil, errors.New("prune rejected")
							}
							return nil, errors.New("controlled primary failure after removal")
						}
					}
					var d net.Dialer
					return d.DialContext(ctx, "tcp", endpoints[i])
				}}
			}
			c, err := s.DialContext(t.Context(), "tcp", M.ParseSocksaddr("audit.invalid:80"))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err = fmt.Fprint(c, "GET / HTTP/1.0\r\nHost: audit.invalid\r\nConnection: close\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			buf, err := io.ReadAll(c)
			if err != nil {
				t.Fatal(err)
			}
			_, id, ok := strings.Cut(string(buf), "\r\n\r\n")
			if !ok || !strings.HasPrefix(id, "node_") {
				t.Fatal("no labelled response")
			}
			t.Logf("remaining=%v, actual HTTP response from %s", s.All(), id)
			if !lateWin && opened[1].Load() != 0 {
				t.Fatal("removed fallback was dialed")
			}
			for _, tag := range s.All() {
				if tag == id {
					return
				}
			}
			t.Errorf("data sent to a pruned proxy: %s", id)
		})
	}
}
