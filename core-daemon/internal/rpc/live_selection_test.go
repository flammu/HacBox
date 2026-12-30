package rpc

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"golang.org/x/net/proxy"
)

func TestFirstTrafficAfterLiveSwitchAndDelete(t *testing.T) {
	s, pg, one, two := newPolicySelectionServer(t, "")
	wireTestTrafficStore(s)
	one.Config.ServerPort = startLocalSOCKS5ConnectRelay(t)
	two.Config.ServerPort = startLocalSOCKS5ConnectRelay(t)
	for _, p := range []model.ProxyProfile{one, two} {
		if _, e := s.store.SaveProfile(p); e != nil {
			t.Fatal(e)
		}
	}
	_, e := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "GLOBAL"
		st.BypassLanInCore = false
		st.BypassLan = false
		st.SniffEnabled = false
		st.UrlTestUrl = "http://127.0.0.1:1/"
	})
	if e != nil {
		t.Fatal(e)
	}
	if e := s.startCore(); e != nil {
		t.Fatal(e)
	}
	defer s.stopCore()
	gen := s.runtimeGen
	accepted := make(chan struct{}, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 8192)) }))
	srv.Config.ConnState = func(_ net.Conn, v http.ConnState) {
		if v == http.StateNew {
			accepted <- struct{}{}
		}
	}
	srv.Start()
	defer srv.Close()
	pick := func(id int64) {
		raw, _ := json.Marshal(map[string]any{"groupTag": pg.Tag, "targetTag": fmt.Sprintf("node_%d", id), "subGroupId": one.GroupID})
		if _, e := s.dispatch("policy/select", raw); e != nil {
			t.Fatal(e)
		}
	}
	pick(two.ID)
	d, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", s.store.Settings().MixedPort), nil, &net.Dialer{Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	select {
	case <-accepted:
	case <-time.After(2500 * time.Millisecond):
		t.Fatal("no established TCP at target")
	}
	pick(one.ID)
	if len(s.traffic.Query("day", time.Now()).Nodes) > 0 {
		t.Fatal("already flushed")
	}
	del := two
	b, _ := json.Marshal(map[string]int64{"profileId": del.ID})
	if _, e := s.dispatch("profile/delete", b); e != nil {
		t.Fatal(e)
	}
	if gen != s.runtimeGen {
		t.Fatal("core restarted")
	}
	if _, err := fmt.Fprintf(c, "GET / HTTP/1.0\r\nHost: localhost\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(c)
	if len(body) < 8192 {
		t.Fatalf("existing route closed len=%d err=%v", len(body), err)
	}
	if e := s.settleTrafficSnapshot(time.Now(), true, true); e != nil {
		t.Fatal(e)
	}
	v := s.traffic.Query("day", time.Now()).Nodes
	if len(v) != 1 {
		t.Fatalf("expected one archived node, got %+v", v)
	}
	for id, row := range v {
		if id >= 0 || row.ProfileName != two.Name || row.Protocol != string(two.Protocol) || row.TxBytes == 0 || row.RxBytes < 8192 {
			t.Fatalf("wrong attribution: %+v", v)
		}
	}
}

func countingSOCKSRelay(t *testing.T) (int, *atomic.Int32) {
	port := startLocalSOCKS5ConnectRelay(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	counter := new(atomic.Int32)
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			counter.Add(1)
			go func(c net.Conn) {
				defer c.Close()
				r, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
				if e != nil {
					return
				}
				defer r.Close()
				go func() { io.Copy(r, c); r.(*net.TCPConn).CloseWrite() }()
				io.Copy(c, r)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, counter
}

func TestLiveDetourEditSwitchesNextConnection(t *testing.T) {
	s, _, one, two := newPolicySelectionServer(t, "")
	oldport, old := countingSOCKSRelay(t)
	newport, fresh := countingSOCKSRelay(t)
	one.Config.ServerPort = startLocalSOCKS5ConnectRelay(t)
	one.Config.DetourRef = fmt.Sprintf("node:%d", two.ID)
	two.Config.ServerPort = oldport
	for _, p := range []model.ProxyProfile{one, two} {
		if _, e := s.store.SaveProfile(p); e != nil {
			t.Fatal(e)
		}
	}
	_, e := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "GLOBAL"
		st.BypassLanInCore = false
		st.BypassLan = false
		st.SniffEnabled = false
		st.PolicyGroupsEnabled = false
		st.UrlTestUrl = "http://127.0.0.1:1/"
	})
	if e != nil {
		t.Fatal(e)
	}
	if e := s.startCore(); e != nil {
		t.Fatal(e)
	}
	defer s.stopCore()
	gen := s.runtimeGen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 8192)) }))
	defer srv.Close()
	send := func() { sendTrafficThroughMixedProxy(t, s.store.Settings().MixedPort, srv.URL) }
	send()
	before := old.Load()
	if before == 0 || fresh.Load() != 0 {
		t.Fatal("fixture did not use detour")
	}
	other := two
	other.ID = 0
	other.Name = "unused"
	extra, err := s.store.SaveProfile(other)
	if err != nil {
		t.Fatal(err)
	}
	extra.Config.ServerPort = newport
	edit, _ := json.Marshal(extra)
	if _, err := s.dispatch("profile/save", edit); err != nil {
		t.Fatal(err)
	}
	if s.runtimeGen != gen {
		t.Fatal("unrelated edit restarted the core")
	}
	two.Config.ServerPort = newport
	b, _ := json.Marshal(two)
	if _, e := s.dispatch("profile/save", b); e != nil {
		t.Fatal(e)
	}
	p, ok := s.store.GetProfile(two.ID)
	if !ok || p.Config.ServerPort != newport {
		t.Fatal("not saved")
	}
	send()
	t.Logf("selected profile ID=%d, edited hop=%d, initial connections=%d, post-save additional old=%d new=%d genChanged=%v", one.ID, two.ID, before, old.Load()-before, fresh.Load(), gen != s.runtimeGen)
	if fresh.Load() == 0 || old.Load() != before {
		t.Errorf("new TCP connection used the previous hop after successful save")
	}
}

func TestLivePolicyRejectsDeletedMember(t *testing.T) {
	s, pg, one, two := newPolicySelectionServer(t, "")
	p1, kept := countingSOCKSRelay(t)
	p2, dropped := countingSOCKSRelay(t)
	one.Config.ServerPort = p1
	two.Config.ServerPort = p2
	for _, p := range []model.ProxyProfile{one, two} {
		if _, e := s.store.SaveProfile(p); e != nil {
			t.Fatal(e)
		}
	}
	_, e := s.store.UpdateSettings(func(st *model.AppSettings) {
		st.OutboundMode = "GLOBAL"
		st.BypassLanInCore = false
		st.BypassLan = false
		st.SniffEnabled = false
		st.UrlTestUrl = "http://127.0.0.1:1/"
	})
	if e != nil {
		t.Fatal(e)
	}
	if e := s.startCore(); e != nil {
		t.Fatal(e)
	}
	defer s.stopCore()
	gen := s.runtimeGen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 8192)) }))
	defer srv.Close()
	send := func() { sendTrafficThroughMixedProxy(t, s.store.Settings().MixedPort, srv.URL) }
	send()
	if kept.Load() == 0 || dropped.Load() != 0 {
		t.Fatal("expected the retained node to be active first")
	}
	raw, _ := json.Marshal(map[string]any{"groupTag": pg.Tag, "targetTag": fmt.Sprintf("node_%d", two.ID), "subGroupId": one.GroupID})
	b, _ := json.Marshal(map[string]int64{"profileId": two.ID})
	if _, e := s.dispatch("profile/delete", b); e != nil {
		t.Fatal(e)
	}
	if _, ok := s.store.GetProfile(two.ID); ok {
		t.Fatal("not deleted")
	}
	old := dropped.Load()
	good := kept.Load()
	_, err := s.dispatch("policy/select", raw)
	send()
	t.Logf("deleted profile rejected=%v genChanged=%v new TCP to retained=%d to deleted=%d", err != nil, gen != s.runtimeGen, kept.Load()-good, dropped.Load()-old)
	if gen != s.runtimeGen {
		t.Fatal("inactive member deletion restarted the core")
	}
	if err == nil || dropped.Load() != old || kept.Load() <= good {
		t.Error("deleted profile selectable via policy/select")
	}
	checkPolicySelection(t, s, one)
}

func TestLostSelectorUsesRelayOnFirstConnection(t *testing.T) {
	for _, selected := range []string{"proxy", ""} {
		s, pg, one, _ := newPolicySelectionServer(t, "")
		port, hits := countingSOCKSRelay(t)
		one.Config.ServerPort = port
		if _, err := s.store.SaveProfile(one); err != nil {
			t.Fatal(err)
		}
		pg.Selected = selected
		pg.MemberRefs = []string{"proxy", "direct", fmt.Sprintf("node:%d", one.ID)}
		pg.IncludeAllNodes = false
		pg.SourceGroupIds = nil
		if _, err := s.store.SavePolicyGroup(pg); err != nil {
			t.Fatal(err)
		}
		if _, err := s.store.UpdateSettings(func(st *model.AppSettings) {
			st.OutboundMode = "GLOBAL"
			st.BypassLanInCore = false
			st.BypassLan = false
			st.SniffEnabled = false
			st.UrlTestUrl = "http://127.0.0.1:1/"
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.startCore(); err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 8192)) }))
		defer srv.Close()
		before := hits.Load()
		sendTrafficThroughMixedProxy(t, s.store.Settings().MixedPort, srv.URL)
		if err := s.stopCore(); err != nil {
			t.Fatal(err)
		}
		if hits.Load() == before {
			t.Fatalf("selected %q: first request bypassed relay", selected)
		}
	}
}
