package libcore

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-shared/outboundgroup"
	coreruntime "github.com/hacrubin/hacbox/core-shared/runtime"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

type stubTrackedOutbound struct {
	adapter.Outbound
	tag string
	typ string
}

func (s stubTrackedOutbound) Tag() string       { return s.tag }
func (s stubTrackedOutbound) Type() string      { return s.typ }
func (s stubTrackedOutbound) Network() []string { return []string{"tcp", "udp"} }

type stubOwnerPlatform struct {
	AndroidPlatform
	uid int32
	pkg string
}

func (p *stubOwnerPlatform) FindConnectionOwner(int32, string, int32, string, int32) int32 {
	return p.uid
}
func (p *stubOwnerPlatform) PackageNameByUid(uid int32) string {
	if uid == p.uid {
		return p.pkg
	}
	return ""
}
func (p *stubOwnerPlatform) ProtectFd(int32) bool                 { return true }
func (p *stubOwnerPlatform) BindPhysicalSocket(int32, int64) bool { return true }
func (p *stubOwnerPlatform) OnLog(int32, string)                  {}

func TestLibcoreTrackerDetailedConnectionSnapshot(t *testing.T) {
	plat := &stubOwnerPlatform{uid: 10234, pkg: "app.example.browser"}
	tr := newTrafficTracker(plat)

	groupOb := stubTrackedOutbound{tag: "Auto-Proxy", typ: "selector"}
	leafOb := stubTrackedOutbound{tag: "node_42", typ: "vless"}
	up := new(atomic.Int64)
	down := new(atomic.Int64)
	up.Store(1200)
	down.Store(3400)

	// Case 1: Full metadata with OutboundChain, OriginDestination != Destination, FakeIP, lazy Android owner UID.
	meta1 := adapter.InboundContext{
		InboundType:       "tun",
		Inbound:           "tun-in",
		Network:           "tcp",
		Source:            M.SocksaddrFrom(netip.MustParseAddr("172.19.0.1"), 54321),
		Destination:       M.ParseSocksaddrHostPort("api.example", 443),
		OriginDestination: M.SocksaddrFrom(netip.MustParseAddr("198.18.0.5"), 443),
		FakeIP:            true,
		Domain:            "api.example",
		Protocol:          "tls",
		OutboundChain:     []adapter.Outbound{groupOb, leafOb},
	}
	e1 := tr.buildEntry(meta1, nil, groupOb, up, down, nil)

	// Case 2: No OutboundChain (fallback [outbound]), OriginDestination == Destination (must be omitted), ProcessInfo with UID 0 & PID.
	directOb := stubTrackedOutbound{tag: "direct", typ: "direct"}
	sameDst := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.10"), 80)
	meta2 := adapter.InboundContext{
		InboundType:       "mixed",
		Network:           "udp",
		Source:            M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 40000),
		Destination:       sameDst,
		OriginDestination: sameDst,
		ProcessInfo: &adapter.ConnectionOwner{
			ProcessID:           777,
			UserId:              0,
			AndroidPackageNames: []string{"app.example.root"},
		},
	}
	e2 := tr.buildEntry(meta2, nil, directOb, new(atomic.Int64), new(atomic.Int64), nil)

	// Case 3: Unknown owner (no android platform lookup match, no ProcessInfo) -> UID must default to -1.
	meta3 := adapter.InboundContext{
		Inbound:     "socks-in",
		Network:     "tcp",
		Destination: M.ParseSocksaddrHostPort("198.51.100.7", 443),
	}
	e3 := tr.buildEntry(meta3, nil, leafOb, new(atomic.Int64), new(atomic.Int64), nil)
	defer func() {
		tr.removeEntry(e1)
		tr.removeEntry(e2)
		tr.removeEntry(e3)
	}()

	// Concurrent snapshot calls to verify race freedom.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = tr.ConnectionsJson()
		}()
	}
	wg.Wait()

	raw := tr.ConnectionsJson()
	var snaps []ConnectionSnapshot
	if err := json.Unmarshal([]byte(raw), &snaps); err != nil {
		t.Fatalf("unmarshal ConnectionsJson: %v", err)
	}
	byID := make(map[string]ConnectionSnapshot, len(snaps))
	for _, s := range snaps {
		byID[s.ID] = s
	}

	s1 := byID[e1.id]
	if s1.Inbound != "tun/tun-in" {
		t.Fatalf("s1.Inbound = %q, want tun/tun-in", s1.Inbound)
	}
	if !slices.Equal(s1.Chains, []string{"Auto-Proxy", "node_42"}) {
		t.Fatalf("s1.Chains = %v, want [Auto-Proxy node_42]", s1.Chains)
	}
	if s1.OutboundType != "vless" {
		t.Fatalf("s1.OutboundType = %q, want vless", s1.OutboundType)
	}
	if s1.OriginDestination != "198.18.0.5:443" {
		t.Fatalf("s1.OriginDestination = %q, want 198.18.0.5:443", s1.OriginDestination)
	}
	if !s1.FakeIP {
		t.Fatal("expected s1.FakeIP = true")
	}
	if s1.UID != 10234 || s1.Process != "app.example.browser" {
		t.Fatalf("s1 owner = (uid=%d, process=%q), want (10234, app.example.browser)", s1.UID, s1.Process)
	}

	s2 := byID[e2.id]
	if s2.Inbound != "mixed" {
		t.Fatalf("s2.Inbound = %q, want mixed", s2.Inbound)
	}
	if !slices.Equal(s2.Chains, []string{"direct"}) {
		t.Fatalf("s2.Chains = %v, want [direct]", s2.Chains)
	}
	if s2.OutboundType != "direct" {
		t.Fatalf("s2.OutboundType = %q, want direct", s2.OutboundType)
	}
	if s2.OriginDestination != "" {
		t.Fatalf("s2.OriginDestination = %q, want empty when equal to destination", s2.OriginDestination)
	}
	if s2.UID != 0 || s2.PID != 777 {
		t.Fatalf("s2 uid/pid = (%d, %d), want (0, 777)", s2.UID, s2.PID)
	}

	s3 := byID[e3.id]
	if s3.Inbound != "socks-in" {
		t.Fatalf("s3.Inbound = %q, want socks-in", s3.Inbound)
	}
	if s3.UID != -1 || s3.PID != 0 {
		t.Fatalf("s3 uid/pid = (%d, %d), want (-1, 0)", s3.UID, s3.PID)
	}
}

func TestLibcoreStartDisabledLogUsesNOPFactoryAndClearsStaleLogs(t *testing.T) {
	dir := t.TempDir()
	if err := Setup(dir, filepath.Join(dir, "work"), filepath.Join(dir, "tmp")); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	t.Cleanup(func() {
		_ = Stop()
		ClearLogs()
	})

	// Seed stale entry into globalLogHub before starting with log.disabled=true.
	globalLogHub.SetMaxLevel(log.LevelInfo)
	AppendLog(int32(log.LevelInfo), "stale entry before disabled start")
	if globalLogHub.Count() == 0 {
		t.Fatal("expected seeded stale log entry")
	}

	cfg := `{
		"log": {"disabled": true},
		"inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 0}],
		"outbounds": [{"type": "direct", "tag": "direct"}],
		"route": {"final": "direct"}
	}`
	if err := Start(cfg, -1, nil); err != nil {
		t.Fatalf("Start(log.disabled=true): %v", err)
	}

	instanceMu.RLock()
	lf := service.FromContext[log.Factory](mainCtx)
	instanceMu.RUnlock()
	if lf != log.NewNOPFactory() {
		t.Fatalf("expected log.NewNOPFactory(), got %T", lf)
	}
	if globalLogHub.Count() != 0 {
		t.Fatalf("expected globalLogHub cleared and receiving 0 core logs when disabled, got %d", globalLogHub.Count())
	}
}

func TestLibcoreStatsGroupsRevisionSmartLeafAndScreenToggle(t *testing.T) {
	dir := t.TempDir()
	if err := Setup(dir, filepath.Join(dir, "work"), filepath.Join(dir, "tmp")); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	t.Cleanup(func() {
		SetScreenInteractive(true)
		_ = Stop()
	})

	SetScreenInteractive(false)
	if outboundgroup.IsScreenInteractive() {
		t.Fatal("expected SetScreenInteractive(false) to update outboundgroup state")
	}
	SetScreenInteractive(true)
	if !outboundgroup.IsScreenInteractive() {
		t.Fatal("expected SetScreenInteractive(true) to restore outboundgroup state")
	}

	cfg := `{
		"log": {"disabled": true},
		"inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 0}],
		"outbounds": [
			{"type": "selector", "tag": "Proxy", "outbounds": ["direct", "block"], "default": "direct"},
			{"type": "direct", "tag": "direct"},
			{"type": "block", "tag": "block"}
		],
		"route": {"final": "Proxy"}
	}`
	if err := Start(cfg, -1, nil); err != nil {
		t.Fatalf("Start: %v", err)
	}

	readStats := func() CoreStats {
		t.Helper()
		var st CoreStats
		if err := json.Unmarshal([]byte(GetStatsJson()), &st); err != nil {
			t.Fatalf("unmarshal GetStatsJson: %v", err)
		}
		return st
	}

	st1 := readStats()
	if !st1.Running || st1.GroupsRevision <= 0 {
		t.Fatalf("unexpected initial stats: %+v", st1)
	}
	if st1.SmartLeaf != "" {
		t.Fatalf("expected empty SmartLeaf when Smart is inactive, got %q", st1.SmartLeaf)
	}

	if err := SelectOutbound("Proxy", "block"); err != nil {
		t.Fatalf("SelectOutbound: %v", err)
	}
	st2 := readStats()
	if st2.GroupsRevision <= st1.GroupsRevision {
		t.Fatalf("expected groupsRevision to advance on SelectOutbound: before=%d after=%d", st1.GroupsRevision, st2.GroupsRevision)
	}
}

func TestLibcoreHttpGetViaOutboundTimeoutAndCancelHandle(t *testing.T) {
	dir := t.TempDir()
	if err := Setup(dir, filepath.Join(dir, "work"), filepath.Join(dir, "tmp")); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	t.Cleanup(func() {
		_ = Stop()
	})

	// Fast responder & stalling responder over loopback.
	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.42"}`))
	}))
	defer fastSrv.Close()

	stallRelease := make(chan struct{})
	stallStarted := make(chan struct{}, 2)
	stallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case stallStarted <- struct{}{}:
		default:
		}
		select {
		case <-stallRelease:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(stallRelease)
		stallSrv.Close()
	}()

	// Local SOCKS5/HTTP proxy or direct tagged as "proxy" so HttpGetViaOutbound("proxy", ...) exercises the "proxy" tag.
	cfg := `{
		"log": {"disabled": true},
		"inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 0}],
		"outbounds": [
			{"type": "direct", "tag": "proxy"},
			{"type": "direct", "tag": "direct"}
		],
		"route": {"final": "proxy"}
	}`
	if err := Start(cfg, -1, nil); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// 1. Happy path via outboundTag == "proxy".
	body, err := HttpGetViaOutbound("proxy", fastSrv.URL, 2000)
	if err != nil {
		t.Fatalf("HttpGetViaOutbound(proxy): %v", err)
	}
	if body != `{"ip":"203.0.113.42"}` {
		t.Fatalf("unexpected body: %q", body)
	}

	// 2. Bounded timeout against stalling server.
	start := time.Now()
	_, err = HttpGetViaOutbound("proxy", stallSrv.URL, 180)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error from stalling server")
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("HttpGetViaOutbound exceeded bounded timeout: elapsed=%v", elapsed)
	}

	// 3. Immediate cancellation via CancelHandle while blocked in-flight.
	handle := NewCancelHandle()
	done := make(chan error, 1)
	go func() {
		_, reqErr := HttpGetViaOutboundWithHandle(handle, "proxy", stallSrv.URL, 5000)
		done <- reqErr
	}()
	select {
	case <-stallStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("stalling server did not receive request")
	}
	cancelAt := time.Now()
	handle.Cancel()
	select {
	case reqErr := <-done:
		if reqErr == nil {
			t.Fatal("expected error after handle.Cancel()")
		}
		if d := time.Since(cancelAt); d > 800*time.Millisecond {
			t.Fatalf("handle.Cancel() took too long: %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("HttpGetViaOutboundWithHandle hung after handle.Cancel()")
	}

	// 4. Pre-cancelled CancelHandle returns immediately without dialing.
	preCanceled := NewCancelHandle()
	preCanceled.Cancel()
	if _, err := HttpGetViaOutboundWithHandle(preCanceled, "proxy", fastSrv.URL, 2000); err == nil {
		t.Fatal("expected error for pre-cancelled handle")
	}

	// Silence unused net import check if any
	_ = net.IPv4len
}

func TestLibcoreTrackerResolvesNodeTagsInConnectionsAndDiag(t *testing.T) {
	tr := newTrafficTracker(nil)
	tr.tagNames = coreruntime.NewConnectionNames(map[string]string{
		"node_5700": "HK-01",
		"node_77":   "direct",
	})
	groupOb := stubTrackedOutbound{tag: "Main", typ: "selector"}
	autoOb := stubTrackedOutbound{tag: "Auto", typ: "urltest"}
	leafOb := stubTrackedOutbound{tag: "node_5700", typ: "shadowsocks"}
	directNamed := stubTrackedOutbound{tag: "node_77", typ: "vless"}

	e1 := tr.buildEntry(adapter.InboundContext{
		Network:       "tcp",
		Destination:   M.ParseSocksaddrHostPort("service.example", 443),
		OutboundChain: []adapter.Outbound{groupOb, autoOb, leafOb},
	}, nil, groupOb, new(atomic.Int64), new(atomic.Int64), nil)
	e2 := tr.buildEntry(adapter.InboundContext{
		Network:       "tcp",
		Destination:   M.ParseSocksaddrHostPort("other.example", 443),
		OutboundChain: []adapter.Outbound{directNamed},
	}, nil, directNamed, new(atomic.Int64), new(atomic.Int64), nil)
	defer func() {
		tr.removeEntry(e1)
		tr.removeEntry(e2)
	}()

	var snaps []ConnectionSnapshot
	if err := json.Unmarshal([]byte(tr.ConnectionsJson()), &snaps); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	byID := make(map[string]ConnectionSnapshot, len(snaps))
	for _, s := range snaps {
		byID[s.ID] = s
	}
	if !byID[e1.id].LabelsResolved || !slices.Equal(byID[e1.id].Chains, []string{"Main", "Auto", "HK-01"}) {
		t.Fatalf("unexpected resolved chains: %v", byID[e1.id].Chains)
	}
	if byID[e2.id].Outbound != "direct" || byID[e2.id].IsDirect {
		t.Fatalf("proxy node named direct must keep IsDirect=false: %+v", byID[e2.id])
	}

	// Verify remoteConnections (Android MCP) also resolves node_<id> and honors live renames.
	instanceMu.Lock()
	prevTracker := mainTracker
	mainTracker = tr
	instanceMu.Unlock()
	defer func() {
		instanceMu.Lock()
		mainTracker = prevTracker
		instanceMu.Unlock()
	}()
	UpdateProfileNames(`{"node_5700":"HK-Live"}`)
	rows, err := remoteConnections(20, "proxy")
	if err != nil {
		t.Fatalf("remoteConnections: %v", err)
	}
	foundLive := false
	for _, row := range rows {
		if chains, ok := row["chains"].([]string); ok && slices.Equal(chains, []string{"Main", "Auto", "HK-Live"}) {
			foundLive = true
		}
	}
	if !foundLive {
		t.Fatalf("expected MCP remoteConnections to return live-resolved chain, got %#v", rows)
	}

	emptyTr := newTrafficTracker(nil)
	emptyTr.labelsResolved = true
	literalGroup := stubTrackedOutbound{tag: "node_42", typ: "selector"}
	e3 := emptyTr.buildEntry(adapter.InboundContext{
		Network:       "tcp",
		Destination:   M.ParseSocksaddrHostPort("literal.example", 443),
		OutboundChain: []adapter.Outbound{literalGroup},
	}, nil, literalGroup, new(atomic.Int64), new(atomic.Int64), nil)
	defer emptyTr.removeEntry(e3)
	var emptySnaps []ConnectionSnapshot
	if err := json.Unmarshal([]byte(emptyTr.ConnectionsJson()), &emptySnaps); err != nil {
		t.Fatalf("unmarshal emptySnaps: %v", err)
	}
	if len(emptySnaps) != 1 || !emptySnaps[0].LabelsResolved || emptySnaps[0].Outbound != "node_42" {
		t.Fatalf("expected LabelsResolved=true with empty tag map, got %+v", emptySnaps)
	}
}
