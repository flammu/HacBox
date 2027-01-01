package engine

import (
	"encoding/json"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	coreruntime "github.com/hacrubin/hacbox/core-shared/runtime"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

type testOutboundStub struct {
	adapter.Outbound
	tag string
	typ string
}

func (s testOutboundStub) Tag() string       { return s.tag }
func (s testOutboundStub) Type() string      { return s.typ }
func (s testOutboundStub) Network() []string { return []string{"tcp", "udp"} }

func TestTrafficTrackerDetailedActiveConnectionFields(t *testing.T) {
	tr := NewTrafficTracker()
	groupOb := testOutboundStub{tag: "Proxy", typ: "selector"}
	subOb := testOutboundStub{tag: "Auto-HK", typ: "urltest"}
	leafOb := testOutboundStub{tag: "node_7", typ: "vless"}

	up := new(atomic.Int64)
	down := new(atomic.Int64)
	up.Store(512)
	down.Store(2048)

	// Full chain + FakeIP + OriginDestination != Destination + ProcessInfo (PID + UID).
	e1 := tr.buildEntry(adapter.InboundContext{
		InboundType:       "tun",
		Inbound:           "tun-in",
		Network:           "tcp",
		Source:            M.SocksaddrFrom(netip.MustParseAddr("172.19.0.1"), 55000),
		Destination:       M.ParseSocksaddrHostPort("service.example", 443),
		OriginDestination: M.SocksaddrFrom(netip.MustParseAddr("198.18.0.9"), 443),
		FakeIP:            true,
		Domain:            "service.example",
		Protocol:          "tls",
		OutboundChain:     []adapter.Outbound{groupOb, subOb, leafOb},
		ProcessInfo: &adapter.ConnectionOwner{
			ProcessID:   4321,
			UserId:      1000,
			ProcessPath: "/usr/bin/example-app",
		},
	}, nil, groupOb, up, down, nil)

	// Fallback chains ([outbound]), OriginDestination == Destination (omitted), UID defaults to -1 on Windows ProcessInfo.
	directOb := testOutboundStub{tag: "direct", typ: "direct"}
	dst2 := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.55"), 80)
	e2 := tr.buildEntry(adapter.InboundContext{
		InboundType:       "mixed",
		Network:           "tcp",
		Source:            M.SocksaddrFrom(netip.MustParseAddr("127.0.0.1"), 51234),
		Destination:       dst2,
		OriginDestination: dst2,
		ProcessInfo: &adapter.ConnectionOwner{
			ProcessID:   9001,
			UserId:      -1,
			ProcessPath: `C:\Apps\Example\tool.exe`,
		},
	}, nil, directOb, new(atomic.Int64), new(atomic.Int64), nil)

	// Inbound tag only, nil ProcessInfo -> UID == -1, PID == 0, root UID 0 verified in e4.
	e3 := tr.buildEntry(adapter.InboundContext{
		Inbound:     "socks-in",
		Network:     "udp",
		Destination: M.ParseSocksaddrHostPort("198.51.100.3", 53),
	}, nil, leafOb, new(atomic.Int64), new(atomic.Int64), nil)

	e4 := tr.buildEntry(adapter.InboundContext{
		InboundType: "tun",
		Inbound:     "tun-in",
		Network:     "tcp",
		Destination: M.ParseSocksaddrHostPort("203.0.113.9", 443),
		ProcessInfo: &adapter.ConnectionOwner{UserId: 0},
	}, nil, directOb, new(atomic.Int64), new(atomic.Int64), nil)

	defer func() {
		tr.removeEntry(e1)
		tr.removeEntry(e2)
		tr.removeEntry(e3)
		tr.removeEntry(e4)
	}()

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = tr.Connections()
		}()
	}
	wg.Wait()

	list := tr.Connections()
	byID := make(map[string]model.ActiveConnection, len(list))
	for _, c := range list {
		byID[c.ID] = c
	}

	c1 := byID[e1.id]
	if c1.Inbound != "tun/tun-in" {
		t.Fatalf("c1.Inbound = %q, want tun/tun-in", c1.Inbound)
	}
	if !slices.Equal(c1.Chains, []string{"Proxy", "Auto-HK", "node_7"}) {
		t.Fatalf("c1.Chains = %v, want [Proxy Auto-HK node_7]", c1.Chains)
	}
	if c1.OutboundType != "vless" {
		t.Fatalf("c1.OutboundType = %q, want vless", c1.OutboundType)
	}
	if c1.OriginDestination != "198.18.0.9:443" {
		t.Fatalf("c1.OriginDestination = %q, want 198.18.0.9:443", c1.OriginDestination)
	}
	if !c1.FakeIP || c1.UID != 1000 || c1.PID != 4321 {
		t.Fatalf("c1 unexpected metadata: fakeIp=%v uid=%d pid=%d", c1.FakeIP, c1.UID, c1.PID)
	}
	// Mutating returned slice must not mutate tracker internals.
	c1.Chains[0] = "MUTATED"
	if got := tr.Connections(); len(got) > 0 {
		for _, c := range got {
			if c.ID == e1.id && c.Chains[0] != "Proxy" {
				t.Fatalf("tracker chains mutated through snapshot slice: %v", c.Chains)
			}
		}
	}

	c2 := byID[e2.id]
	if c2.Inbound != "mixed" || !slices.Equal(c2.Chains, []string{"direct"}) || c2.OutboundType != "direct" {
		t.Fatalf("c2 unexpected route fields: %+v", c2)
	}
	if c2.OriginDestination != "" || c2.FakeIP || c2.UID != -1 || c2.PID != 9001 {
		t.Fatalf("c2 unexpected fields: %+v", c2)
	}

	c3 := byID[e3.id]
	if c3.Inbound != "socks-in" || c3.UID != -1 || c3.PID != 0 {
		t.Fatalf("c3 unexpected fields: %+v", c3)
	}

	// Verify UID 0 (root) survives JSON round-trip without being omitted.
	c4 := byID[e4.id]
	raw, err := json.Marshal(c4)
	if err != nil {
		t.Fatalf("marshal c4: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal c4: %v", err)
	}
	if v, ok := decoded["uid"]; !ok || v.(float64) != 0 {
		t.Fatalf("expected uid=0 serialized in JSON, got %s", string(raw))
	}
}

func TestEngineStartDisabledLogUsesNOPFactoryAndClearsLogHub(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "runtime")
	tmpDir := filepath.Join(t.TempDir(), "tmp")
	eng := New(workDir, tmpDir)
	eng.LogHub().AppendSystem(int(log.LevelInfo), "stale pre-start line")
	if eng.LogHub().Count() == 0 {
		t.Fatal("expected seeded stale line")
	}

	cfg := `{"log":{"disabled":true},"inbounds":[{"type":"mixed","tag":"mixed-in","listen":"127.0.0.1","listen_port":0}],"outbounds":[{"type":"direct","tag":"direct"}],"route":{"final":"direct"}}`
	if err := eng.Start(cfg); err != nil {
		t.Fatalf("Engine.Start(log.disabled=true): %v", err)
	}
	eng.mu.Lock()
	lf := service.FromContext[log.Factory](eng.ctx)
	eng.mu.Unlock()
	stats := eng.Stats()
	if err := eng.Stop(); err != nil {
		t.Fatalf("Engine.Stop: %v", err)
	}

	if lf != log.NewNOPFactory() {
		t.Fatalf("expected log.NewNOPFactory() when log.disabled=true, got %T", lf)
	}
	if stats.LogCount != 0 {
		t.Fatalf("expected LogCount=0 when log.disabled=true, got %d", stats.LogCount)
	}
}

func TestTrafficTrackerResolvesNodeTagsAndPreservesDirectSemantics(t *testing.T) {
	tr := NewTrafficTracker()
	tr.tagNames = coreruntime.NewConnectionNames(map[string]string{
		"node_5700": "HK-01",
		"node_88":   "direct",
		"proxy":     "must-not-replace-proxy",
	})

	groupOb := testOutboundStub{tag: "Main", typ: "selector"}
	autoOb := testOutboundStub{tag: "Auto", typ: "urltest"}
	leafOb := testOutboundStub{tag: "node_5700", typ: "shadowsocks"}
	directNamedLeaf := testOutboundStub{tag: "node_88", typ: "vless"}

	e1 := tr.buildEntry(adapter.InboundContext{
		Network:       "tcp",
		Destination:   M.ParseSocksaddrHostPort("example.com", 443),
		OutboundChain: []adapter.Outbound{groupOb, autoOb, leafOb},
	}, nil, groupOb, new(atomic.Int64), new(atomic.Int64), nil)
	e2 := tr.buildEntry(adapter.InboundContext{
		Network:       "tcp",
		Destination:   M.ParseSocksaddrHostPort("example.org", 443),
		OutboundChain: []adapter.Outbound{directNamedLeaf},
	}, nil, directNamedLeaf, new(atomic.Int64), new(atomic.Int64), nil)
	defer func() {
		tr.removeEntry(e1)
		tr.removeEntry(e2)
	}()

	byID := func() map[string]model.ActiveConnection {
		list := tr.Connections()
		out := make(map[string]model.ActiveConnection, len(list))
		for _, c := range list {
			out[c.ID] = c
		}
		return out
	}

	m := byID()
	if !m[e1.id].LabelsResolved || !slices.Equal(m[e1.id].Chains, []string{"Main", "Auto", "HK-01"}) {
		t.Fatalf("expected resolved chain, got %v", m[e1.id].Chains)
	}
	if m[e2.id].Outbound != "direct" || m[e2.id].IsDirect {
		t.Fatalf("proxy node named direct must keep IsDirect=false: %+v", m[e2.id])
	}

	// Live rename updates node_5700 without dropping cached node_88.
	tr.updateProfileNames(map[string]string{"node_5700": "HK-01-Renamed"})
	m2 := byID()
	if !slices.Equal(m2[e1.id].Chains, []string{"Main", "Auto", "HK-01-Renamed"}) {
		t.Fatalf("expected live-renamed chain, got %v", m2[e1.id].Chains)
	}
	if m2[e2.id].Outbound != "direct" {
		t.Fatalf("expected existing node_88 name preserved after merge, got %q", m2[e2.id].Outbound)
	}

	// Even when compiled node tag maps are empty (e.g. DIRECT/BLOCK-only policy group),
	// a tracker bound via StartWithProfiles reports LabelsResolved=true so literal "node_42"
	// policy group names are not rewritten by UI fallbacks.
	emptyTr := NewTrafficTracker()
	emptyTr.labelsResolved = true
	literalGroup := testOutboundStub{tag: "node_42", typ: "selector"}
	e3 := emptyTr.buildEntry(adapter.InboundContext{
		Network:       "tcp",
		Destination:   M.ParseSocksaddrHostPort("example.net", 443),
		OutboundChain: []adapter.Outbound{literalGroup},
	}, nil, literalGroup, new(atomic.Int64), new(atomic.Int64), nil)
	defer emptyTr.removeEntry(e3)
	if list := emptyTr.Connections(); len(list) != 1 || !list[0].LabelsResolved || list[0].Outbound != "node_42" {
		t.Fatalf("expected LabelsResolved=true with empty tag map, got %+v", list)
	}
}
