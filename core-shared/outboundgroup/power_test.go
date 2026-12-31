package outboundgroup

import (
	"container/list"
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-shared/topology"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
	"github.com/sagernet/sing/service/pause"
)

type blockingProbeOutbound struct {
	adapter.Outbound
	tag      string
	dialed   chan struct{}
	canceled chan struct{}
	count    atomic.Int32
}

func (b *blockingProbeOutbound) Tag() string            { return b.tag }
func (b *blockingProbeOutbound) Type() string           { return "vless" }
func (b *blockingProbeOutbound) Network() []string      { return []string{"tcp", "udp"} }
func (b *blockingProbeOutbound) Dependencies() []string { return nil }
func (b *blockingProbeOutbound) DialContext(ctx context.Context, network string, dst M.Socksaddr) (net.Conn, error) {
	b.count.Add(1)
	if b.dialed != nil {
		select {
		case b.dialed <- struct{}{}:
		default:
		}
	}
	<-ctx.Done()
	if b.canceled != nil {
		select {
		case b.canceled <- struct{}{}:
		default:
		}
	}
	return nil, ctx.Err()
}

func TestSmartProbeCancelsOnDevicePause(t *testing.T) {
	t.Cleanup(func() { SetScreenInteractive(true) })
	SetScreenInteractive(true)

	baseCtx := pause.WithDefaultManager(t.Context())
	pm := service.FromContext[pause.Manager](baseCtx)
	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()

	dialed := make(chan struct{}, 4)
	canceled := make(chan struct{}, 4)
	node := &blockingProbeOutbound{tag: "node_1", dialed: dialed, canceled: canceled}

	s := &Smart{
		ctx:     ctx,
		cancel:  cancel,
		pause:   pm,
		history: urltest.NewHistoryStorage(),
		sites:   map[string]*list.Element{},
		wake:    make(chan struct{}, 1),
		powerCh: make(chan struct{}, 1),
	}
	s.opts.Outbounds = []string{"node_1"}
	s.opts.URL = "http://192.0.2.1/generate_204"
	s.opts.Settings = topology.DefaultSmartConfig()
	s.opts.Settings.ProbeIntervalSec = 60
	s.weights = smartWeights(s.opts.Settings)
	s.nodes = []*smartNode{{Outbound: node, boost: 1}}
	s.setActiveLeaf("node_1")
	s.lastActive.Store(time.Now().UnixNano())

	s.wg.Add(1)
	go s.probeLoop()
	t.Cleanup(func() {
		_ = s.Close()
		_ = s.history.Close()
	})

	select {
	case <-dialed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected initial Smart probe dial to start")
	}

	start := time.Now()
	pm.DevicePause()

	select {
	case <-canceled:
	case <-time.After(1 * time.Second):
		t.Fatal("expected DevicePause to cancel in-flight Smart.probe() promptly")
	}
	if elapsed := time.Since(start); elapsed > 800*time.Millisecond {
		t.Fatalf("DevicePause cancellation took too long: %v", elapsed)
	}

	// While paused, manual/periodic probe must NOT start a dial.
	before := node.count.Load()
	s.probe(s.ctx)
	if after := node.count.Load(); after != before {
		t.Fatalf("expected periodic probe to be skipped while DevicePause is active (before=%d after=%d)", before, after)
	}
}

func TestSmartProbeScreenInteractivePauseAndResume(t *testing.T) {
	t.Cleanup(func() { SetScreenInteractive(true) })
	SetScreenInteractive(true)

	baseCtx := pause.WithDefaultManager(t.Context())
	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()

	dialed := make(chan struct{}, 8)
	canceled := make(chan struct{}, 8)
	node := &blockingProbeOutbound{tag: "node_1", dialed: dialed, canceled: canceled}

	s := &Smart{
		ctx:     ctx,
		cancel:  cancel,
		pause:   service.FromContext[pause.Manager](baseCtx),
		history: urltest.NewHistoryStorage(),
		sites:   map[string]*list.Element{},
		wake:    make(chan struct{}, 1),
		powerCh: make(chan struct{}, 1),
	}
	s.opts.Outbounds = []string{"node_1"}
	s.opts.URL = "http://192.0.2.2/generate_204"
	s.opts.Settings = topology.DefaultSmartConfig()
	s.opts.Settings.ProbeIntervalSec = 60
	s.weights = smartWeights(s.opts.Settings)
	s.nodes = []*smartNode{{Outbound: node, boost: 1}}
	s.setActiveLeaf("node_1")
	s.lastActive.Store(time.Now().UnixNano())

	s.wg.Add(1)
	go s.probeLoop()
	t.Cleanup(func() {
		_ = s.Close()
		_ = s.history.Close()
	})

	// Wait for initial probe to start dialing.
	select {
	case <-dialed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected initial probe dial")
	}

	// Screen off cancels in-flight probe immediately.
	SetScreenInteractive(false)
	select {
	case <-canceled:
	case <-time.After(1 * time.Second):
		t.Fatal("expected SetScreenInteractive(false) to cancel in-flight probe")
	}
	// Wait briefly for probe() goroutine to finish defer and clear checking flag.
	deadline := time.Now().Add(time.Second)
	for s.checking.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	// Periodic probe while screen is off must be skipped.
	before := node.count.Load()
	s.probe(s.ctx)
	if after := node.count.Load(); after != before {
		t.Fatalf("expected periodic probe skipped while screen is off (before=%d after=%d)", before, after)
	}

	// Screen back on resumes probing cleanly when no probe has completed yet.
	SetScreenInteractive(true)
	select {
	case <-dialed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected SetScreenInteractive(true) to resume Smart probe cleanly")
	}
}

func TestSmartActiveLeafAndGroupsRevisionAdvance(t *testing.T) {
	s := smartTestPool(t, 2)
	s.setActiveLeaf("node_1")
	if got := s.ActiveLeaf(); got != "node_1" {
		t.Fatalf("expected ActiveLeaf=node_1, got %q", got)
	}

	rev0 := GroupsRevision()
	// Penalize node_1 externally (0ms failure) -> should switch activeLeaf to node_2 and advance revision.
	s.RecordExternalDelay("node_1", 0, nil)
	rev1 := GroupsRevision()
	if rev1 <= rev0 {
		t.Fatalf("expected GroupsRevision to advance on RecordExternalDelay: before=%d after=%d", rev0, rev1)
	}
	if got := s.ActiveLeaf(); got != "node_2" {
		t.Fatalf("expected ActiveLeaf=node_2 after node_1 penalized, got %q", got)
	}

	// Removing non-active node still bumps revision cleanly.
	rev2 := GroupsRevision()
	s.opts.Outbounds = []string{"node_1", "node_2"}
	if !s.RemoveCandidates([]string{"node_1"}) {
		t.Fatal("expected RemoveCandidates(node_1) to succeed")
	}
	if GroupsRevision() <= rev2 {
		t.Fatal("expected GroupsRevision to advance on RemoveCandidates")
	}
	if got := s.ActiveLeaf(); got != "node_2" {
		t.Fatalf("expected ActiveLeaf=node_2, got %q", got)
	}
}

func TestScreenListenerUnregisteredOnClose(t *testing.T) {
	t.Cleanup(func() { SetScreenInteractive(true) })
	SetScreenInteractive(true)

	screenListenerMu.Lock()
	baseCount := len(screenListeners)
	screenListenerMu.Unlock()

	baseCtx := service.ContextWithPtr(pause.WithDefaultManager(t.Context()), urltest.NewHistoryStorage())
	node := &blockingProbeOutbound{tag: "node_1"}

	// URLTestGroup registers on PostStart and unregisters on Close.
	ug, err := NewURLTestGroup(baseCtx, nil, nil, []adapter.Outbound{node}, "http://192.0.2.3/generate_204", time.Minute, 50, 5*time.Minute, false)
	if err != nil {
		t.Fatalf("NewURLTestGroup: %v", err)
	}
	SetScreenInteractive(false) // prevent PostStart from spawning an unwanted probe
	ug.PostStart()
	ug.Touch()
	SetScreenInteractive(true)
	SetScreenInteractive(false)
	if err := ug.Close(); err != nil {
		t.Fatalf("URLTestGroup.Close: %v", err)
	}

	// Fallback registers on StartStateStarted and unregisters on Close.
	var fbCloseErr error
	fb := &Fallback{
		ctx:         baseCtx,
		history:     service.PtrFromContext[urltest.HistoryStorage](baseCtx),
		pause:       service.FromContext[pause.Manager](baseCtx),
		outbounds:   []adapter.Outbound{node},
		tags:        []string{"node_1"},
		interval:    time.Minute,
		idleTimeout: 5 * time.Minute,
		closeCh:     make(chan struct{}),
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		fb.access.Lock()
		fb.started.Store(true)
		fb.screenListenerID = registerScreenListener(func(bool) {})
		fb.access.Unlock()
		fbCloseErr = fb.Close()
	}()
	wg.Wait()
	if fbCloseErr != nil {
		t.Fatalf("Fallback.Close: %v", fbCloseErr)
	}

	screenListenerMu.Lock()
	afterCount := len(screenListeners)
	screenListenerMu.Unlock()
	if afterCount != baseCount {
		t.Fatalf("screenListeners leaked: before=%d after=%d", baseCount, afterCount)
	}
	// Verify errors import sanity / non-nil sentinel usage
	if errors.Is(context.Canceled, context.DeadlineExceeded) {
		t.Fatal("impossible")
	}
}

func TestSmartScreenOffNetworkSwitchProbesOnWake(t *testing.T) {
	t.Cleanup(func() { SetScreenInteractive(true) })
	SetScreenInteractive(true)

	baseCtx := pause.WithDefaultManager(t.Context())
	ctx, cancel := context.WithCancel(baseCtx)
	defer cancel()

	dialed := make(chan struct{}, 8)
	node := &blockingProbeOutbound{tag: "node_1", dialed: dialed}

	s := &Smart{
		ctx:     ctx,
		cancel:  cancel,
		pause:   service.FromContext[pause.Manager](baseCtx),
		history: urltest.NewHistoryStorage(),
		sites:   map[string]*list.Element{},
		wake:    make(chan struct{}, 1),
		powerCh: make(chan struct{}, 1),
	}
	s.opts.Outbounds = []string{"node_1"}
	s.opts.URL = "http://192.0.2.4/generate_204"
	s.opts.Settings = topology.DefaultSmartConfig()
	s.opts.Settings.ProbeIntervalSec = 300
	s.weights = smartWeights(s.opts.Settings)
	s.nodes = []*smartNode{{Outbound: node, boost: 1}}
	s.setActiveLeaf("node_1")
	s.lastActive.Store(time.Now().UnixNano())
	// Pretend a probe just finished 1s ago while screen was on.
	s.lastProbeAt.Store(time.Now().UnixNano())

	SetScreenInteractive(false)
	s.wg.Add(1)
	go s.probeLoop()
	t.Cleanup(func() {
		_ = s.Close()
		_ = s.history.Close()
	})
	// Wait briefly to ensure probeLoop is parked while screen is off.
	time.Sleep(30 * time.Millisecond)

	// Network changes while screen is off -> reset(false) must clear lastProbeAt without probing yet.
	s.InterfaceUpdated(ctx)
	if got := s.lastProbeAt.Load(); got != 0 {
		t.Fatalf("expected Smart.reset to clear lastProbeAt, got %d", got)
	}
	if got := node.count.Load(); got != 0 {
		t.Fatalf("expected no dial while screen is off, got %d", got)
	}

	// Screen wakes well within the 300s interval -> must probe immediately instead of waiting 300s.
	SetScreenInteractive(true)
	select {
	case <-dialed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected immediate Smart probe on screen-on after screen-off network switch")
	}
}

func TestURLTestGroupDeferredProbeRunsOnScreenOn(t *testing.T) {
	t.Cleanup(func() { SetScreenInteractive(true) })
	SetScreenInteractive(false)

	baseCtx := service.ContextWithPtr(pause.WithDefaultManager(t.Context()), urltest.NewHistoryStorage())
	dialed := make(chan struct{}, 4)
	node := &blockingProbeOutbound{tag: "node_1", dialed: dialed}

	ug, err := NewURLTestGroup(baseCtx, nil, nil, []adapter.Outbound{node}, "http://192.0.2.5/generate_204", 5*time.Minute, 50, 10*time.Minute, false)
	if err != nil {
		t.Fatalf("NewURLTestGroup: %v", err)
	}
	t.Cleanup(func() { _ = ug.Close() })

	// Start while screen is off -> initial probe must be deferred, not skipped forever.
	ug.PostStart()
	time.Sleep(40 * time.Millisecond)
	if got := node.count.Load(); got != 0 {
		t.Fatalf("expected initial URLTestGroup probe deferred while screen is off, got %d dials", got)
	}

	// Screen turns on even before Touch() (ticker == nil) -> deferred probe must fire promptly.
	SetScreenInteractive(true)
	select {
	case <-dialed:
	case <-time.After(2 * time.Second):
		t.Fatal("expected deferred URLTestGroup probe to fire immediately on screen-on")
	}
}
