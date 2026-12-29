package winbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge/internal/macflow"
)

func macEntries() []model.PerAppEntry {
	return []model.PerAppEntry{
		{MatchMode: model.MatchModeBundlePrefix, Pattern: "/Applications/Example.app", Enabled: true},
		{MatchMode: model.MatchModeProcessName, Pattern: "example-cli", Enabled: true},
		{MatchMode: model.MatchModeRegex, Pattern: `^/opt/Example-[0-9]+/tool$`, Enabled: true},
		{MatchMode: model.MatchModeProcessName, Pattern: "disabled", Enabled: false},
	}
}

func sampleHeader(kind string) macflow.Header {
	return macflow.Header{Kind: kind, Path: "/Applications/Example.app/Contents/MacOS/Example", PID: 1001, UID: 501, Target: netip.MustParseAddrPort("192.0.2.100:443")}
}

func TestMacAdmissionMatchesBuilderAndRejectsUnselectedFlows(t *testing.T) {
	m := newProcessMatcher(false, macEntries())
	var wire bytes.Buffer
	if err := macflow.WriteJSON(&wire, macPolicy(m), macflow.MaxPolicy); err != nil {
		t.Fatal(err)
	}
	var p macflow.Policy
	if err := macflow.ReadJSON(&wire, &p, macflow.MaxPolicy); err != nil {
		t.Fatal(err)
	}
	s := macflow.Session{UID: 501, PID: 1000}
	h := sampleHeader(macflow.TCP)
	for _, path := range []string{
		h.Path,
		"/Applications/Example.app/Contents/Frameworks/Child.app/Contents/MacOS/Child",
		"/Applications/Example.app2/Contents/MacOS/Example",
		"/Applications/Other.app/Contents/MacOS/Example",
		"/opt/homebrew/bin/example-cli", "/usr/bin/disabled", "/opt/Example-12/tool", "/opt/Example-x/tool",
	} {
		h.Path = path
		if got := p.Allows(s, h); got != m.shouldIntercept(path) {
			t.Errorf("admission for %s differs from desktop matcher", path)
		}
	}
	for _, edit := range []func(*macflow.Header){
		func(h *macflow.Header) { h.Path = "" },
		func(h *macflow.Header) { h.Path = "/Applications/Example.app/../Other.app/helper" },
		func(h *macflow.Header) { h.Path = "/Applications/Example.app/Contents/MacOS/hacbox-core" },
		func(h *macflow.Header) { h.UID = 502 },
		func(h *macflow.Header) { h.UID = 0 },
		func(h *macflow.Header) { h.PID = s.PID },
		func(h *macflow.Header) { h.PID = 0 },
		func(h *macflow.Header) { h.Target = netip.MustParseAddrPort("[::1]:443") },
		func(h *macflow.Header) { h.Target = netip.MustParseAddrPort("127.0.0.1:9999") },
		func(h *macflow.Header) { h.Target = netip.MustParseAddrPort("10.0.0.1:80") },
		func(h *macflow.Header) { h.Target = netip.MustParseAddrPort("192.0.2.1:53") },
		func(h *macflow.Header) { h.Kind = macflow.Control },
	} {
		h = sampleHeader(macflow.UDP)
		edit(&h)
		if p.Allows(s, h) {
			t.Errorf("unselected or protected flow accepted: %+v", h)
		}
	}
}

func TestMacExtensionRegistrationStates(t *testing.T) {
	for code, expected := range map[int]macStatus{
		0: {packaged: true, installed: true, available: true},
		3: {packaged: true},
		4: {packaged: true, installed: true},
		1: {}, 2: {}, -1: {},
	} {
		if got := macStatusFromExit(code); got != expected {
			t.Fatalf("status %d = %+v, want %+v", code, got, expected)
		}
	}
}

func TestMacIsolatedDesktopSkipsCachedAndForcedChecks(t *testing.T) {
	t.Setenv("HACBOX_ISOLATED_DESKTOP", "1")
	cache := statusCache{path: "core", value: macStatusFromExit(0), expires: time.Now().Add(time.Hour)}
	for _, force := range []bool{false, true} {
		got := cache.get("core", force, func(string) macStatus {
			t.Fatal("isolated desktop queried the system extension")
			return macStatus{}
		})
		if got.packaged || got.installed || got.available {
			t.Fatal("isolated desktop exposed the extension")
		}
	}
	packaged, installed, available := MacOSStatus("core")
	if macHost("core") != "" || Available("core") || packaged || installed || available || RefreshMacOSStatus("core") {
		t.Fatal("isolated desktop can launch OS integration")
	}
}

func TestMacStandbyAndStatus(t *testing.T) {
	t.Setenv("HACBOX_ISOLATED_DESKTOP", "")

	b := New()
	if err := b.Start(Config{}); err != nil || !b.IsStandby() || b.IsActive() {
		t.Fatalf("standby failed: %v", err)
	}
	if b.UpdateMatcher(false, macEntries()) {
		t.Fatal("standby needs a real activation")
	}
	if err := b.Start(Config{BypassMode: true}); err == nil || b.IsStandby() {
		t.Fatal("bypass mode must not attach")
	}
	if err := b.Start(Config{Entries: macEntries()}); err == nil {
		t.Fatal("missing backend reported as active")
	}
	b.Stop()
	b.Stop()
	packaged, installed, available := MacOSStatus("/tmp/hacbox-core")
	if b.IsStandby() || b.IsActive() || Available("/tmp/hacbox-core") || packaged || installed || available {
		t.Fatal("invalid platform status")
	}
	var calls atomic.Int32
	query := func(string) macStatus { return macStatus{packaged: true, available: calls.Add(1) > 1} }
	var cache statusCache
	var readers sync.WaitGroup
	for range 15 {
		readers.Add(1)
		go func() { defer readers.Done(); cache.get("core", false, query) }()
	}
	readers.Wait()
	if calls.Load() != 1 || !cache.get("core", true, query).available || calls.Load() != 2 {
		t.Fatal("status cache not shared or refreshed")
	}
}

// Use only the private Unix socket. No real extension, VPN, or Internet
// connection is created. Both peer identities are checked by the kernel.
func localProvider(t *testing.T) (*macflow.Provider, *net.UnixListener, *macSession) {
	t.Helper()
	uid := uint32(os.Geteuid())
	if uid == 0 {
		t.Skip("the Network Extension must only proxy a desktop user")
	}
	dir, err := os.MkdirTemp("/private/tmp", "hb-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(dir) })
	launch := macflow.Session{UID: uid, PID: uint32(os.Getpid()), Socket: filepath.Join(dir, "socket"), Token: rand.Text()}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: launch.Socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	listener.SetDeadline(time.Now().Add(4 * time.Second))
	provider := macflow.NewProvider(launch)
	t.Cleanup(provider.Close)
	prepared := make(chan error, 1)
	go func() { prepared <- provider.Prepare() }()
	c, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(4 * time.Second))
	if err := macflow.CheckPeer(c, uid, launch.PID); err != nil {
		t.Fatal(err)
	}
	if err := macflow.CheckPeer(c, 0, 0); err == nil {
		t.Fatal("unprivileged client accepted as system extension")
	}
	var header macflow.Header
	if err := macflow.ReadJSON(c, &header, macflow.MaxHeader); err != nil || header.Token != launch.Token || header.Kind != macflow.Control {
		t.Fatalf("invalid control hello: %v", err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	s := &macSession{ctx: ctx, cancel: cancel, launch: launch, control: c, ack: make(chan struct{}, 1)}
	t.Cleanup(func() { s.cancel(context.Canceled) })
	go s.readAcks()
	go func() {
		if err := <-prepared; err != nil {
			s.cancel(err)
			return
		}
		provider.Run()
	}()
	if err := s.publish(macPolicy(newProcessMatcher(false, macEntries())), 3*time.Second); err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Time{})
	return provider, listener, s
}

func openLocalFlow(t *testing.T, p *macflow.Provider, l *net.UnixListener, s *macSession, h macflow.Header) (*macflow.Flow, *net.UnixConn) {
	t.Helper()
	h.UID = s.launch.UID
	h.PID = s.launch.PID + 1
	f := p.Admit(h)
	if f == nil {
		t.Fatal("selected flow declined")
	}
	t.Cleanup(f.Close)
	if err := f.Connect(); err != nil {
		t.Fatal(err)
	}
	c, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(4 * time.Second))
	var got macflow.Header
	if err := macflow.ReadJSON(c, &got, macflow.MaxHeader); err != nil {
		t.Fatal(err)
	}
	h.Token = s.launch.Token
	if got != h {
		t.Fatal("flow metadata changed between extension and daemon")
	}
	return f, c
}

func TestMacTCPRelayHalfCloseAndControlLoss(t *testing.T) {
	p, l, s := localProvider(t)
	h := sampleHeader(macflow.TCP)
	h.Host = "example.invalid"
	f, c := openLocalFlow(t, p, l, s, h)
	h.UID = s.launch.UID
	h.PID = s.launch.PID + 1
	s.cfg.RouteTCP = func(ctx context.Context, c net.Conn, src, dst netip.AddrPort, host string, peeked []byte, pid uint32, path string) error {
		if !src.IsValid() || dst != h.Target || host != h.Host || len(peeked) != 0 || pid != h.PID || path != h.Path {
			return errors.New("bad metadata")
		}
		data, err := io.ReadAll(c)
		if err != nil || string(data) != "request" {
			return errors.New("bad request")
		}
		_, err = c.Write([]byte("response"))
		return err
	}
	routed := make(chan struct{})
	go func() { s.route(c, h); c.Close(); close(routed) }()
	if err := f.Write([]byte("request"), netip.AddrPort{}); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(nil, netip.AddrPort{}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 128)
	if _, n, err := f.Read(buf); err != nil || string(buf[:n]) != "response" {
		t.Fatalf("missing reply after half-close: %v", err)
	}
	<-routed
	if s.failures.tcp.Load() != 0 {
		t.Fatal("TCP route failed")
	}
	f2, _ := openLocalFlow(t, p, l, s, h)
	s.control.Close()
	select {
	case <-s.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("lost extension did not fail the generation")
	}
	done := make(chan error, 1)
	go func() { _, _, err := f2.Read(buf); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("flow survived control channel loss")
		}
	case <-time.After(time.Second):
		t.Fatal("provider left the flow open")
	}
}

func TestMacRulesUpdateRevokesEstablishedFlow(t *testing.T) {
	p, l, s := localProvider(t)
	b := &Bridge{active: s}
	h := sampleHeader(macflow.TCP)
	f, _ := openLocalFlow(t, p, l, s, h)
	if err := s.exchange(nil, time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.Done():
		t.Fatal("heartbeat cancelled an active flow")
	default:
	}
	if !b.UpdateMatcher(false, []model.PerAppEntry{{MatchMode: model.MatchModeProcessName, Pattern: "other", Enabled: true}}) {
		t.Fatal("policy update not confirmed")
	}
	select {
	case <-f.Done():
	default:
		t.Fatal("rule acknowledgement preceded the revocation")
	}
	if err := f.Write([]byte("x"), netip.AddrPort{}); err == nil {
		t.Fatal("revoked application retained access")
	}
	h.UID = s.launch.UID
	h.PID = s.launch.PID + 1
	if p.Admit(h) != nil {
		t.Fatal("revoked application re-admitted")
	}
	h.Path = "/opt/bin/other"
	if f := p.Admit(h); f == nil {
		t.Fatal("new rule not active")
	} else {
		f.Close()
	}
}

type echoPacket struct {
	net.PacketConn
	target   netip.AddrPort
	received chan []byte
	closed   chan struct{}
	once     sync.Once
}

func (e *echoPacket) ReadFrom(dst []byte) (int, net.Addr, error) {
	select {
	case <-e.closed:
		return 0, nil, net.ErrClosed
	case data := <-e.received:
		return copy(dst, data), net.UDPAddrFromAddrPort(e.target), nil
	}
}
func (e *echoPacket) WriteTo(data []byte, addr net.Addr) (int, error) {
	if addr.String() != e.target.String() {
		return 0, macflow.ErrInvalid
	}
	select {
	case <-e.closed:
		return 0, net.ErrClosed
	case e.received <- bytes.Clone(data):
		return len(data), nil
	}
}
func (e *echoPacket) Close() error                     { e.once.Do(func() { close(e.closed) }); return nil }
func (e *echoPacket) SetReadDeadline(time.Time) error  { return nil }
func (e *echoPacket) SetWriteDeadline(time.Time) error { return nil }

func TestMacUDPMultiplePeersAndEmptyDatagrams(t *testing.T) {
	p, l, s := localProvider(t)
	h := sampleHeader(macflow.UDP)
	h.Source = netip.MustParseAddrPort("192.0.2.44:50000")
	h.PID = s.launch.PID + 1
	h.UID = s.launch.UID
	f, c := openLocalFlow(t, p, l, s, h)
	var opens atomic.Int32
	s.cfg.RouteUDP = func(ctx context.Context, src, dst netip.AddrPort, pid uint32, path string) (net.PacketConn, error) {
		if pid != h.PID || src != h.Source || path != h.Path {
			return nil, macflow.ErrInvalid
		}
		opens.Add(1)
		return &echoPacket{target: dst, received: make(chan []byte, 1), closed: make(chan struct{})}, nil
	}
	done := make(chan struct{})
	go func() { s.route(c, h); c.Close(); close(done) }()
	buf := make([]byte, macflow.MaxDatagram)
	for i, dst := range []netip.AddrPort{h.Target, netip.MustParseAddrPort("[2001:db8::123]:9000"), h.Target} {
		data := bytes.Repeat([]byte{byte(i)}, []int{0, 128, macflow.MaxDatagram}[i])
		if err := f.Write(data, dst); err != nil {
			t.Fatal(err)
		}
		got, n, err := f.Read(buf)
		if err != nil || got != dst || !bytes.Equal(data, buf[:n]) {
			t.Fatalf("UDP roundtrip %d: %s, %d bytes, %v", i, got, n, err)
		}
	}
	f.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("UDP flow leaked after close")
	}
	if opens.Load() != 2 || s.failures.udp.Load() != 0 {
		t.Fatalf("opened %d peers, %d failures", opens.Load(), s.failures.udp.Load())
	}
}

func TestMacControlFailureDetachesBeforeRecovery(t *testing.T) {
	_, l, s := localProvider(t)
	s.listener = l
	b := &Bridge{active: s}
	failure := make(chan bool, 2)
	s.cfg.OnFatalError = func(reason string) { failure <- reason != "" && !b.IsActive() }
	go s.watch(b)
	s.control.Close()
	select {
	case detached := <-failure:
		if !detached {
			t.Fatal("recovery ran before detachment")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("recovery not scheduled")
	}
	b.Stop()
	if len(failure) != 0 {
		t.Fatal("duplicate recovery callback")
	}
	if _, err := os.Stat(filepath.Dir(s.launch.Socket)); !os.IsNotExist(err) {
		t.Fatalf("session directory leaked: %v", err)
	}
}

func TestMacSourceAddressMetadata(t *testing.T) {
	s := &macSession{}
	v4 := netip.MustParseAddr("192.0.2.4")
	v6 := netip.MustParseAddr("2001:db8::a")
	s.interfaces.byIndex = map[uint32]macInterfaceIPs{
		8: {v4: v4, v6: v6, expires: time.Now().Add(time.Minute)},
	}
	h := sampleHeader(macflow.TCP)
	h.Interface = 8
	first := s.source(h)
	if first.Addr() != v4 || first.Port() == 0 || first == s.source(h) {
		t.Fatal("missing distinct TCP source metadata")
	}
	h.Target = netip.MustParseAddrPort("[2001:db8::77]:443")
	if got := s.source(h); got.Addr() != v6 || got.Port() == 0 {
		t.Fatalf("IPv6 metadata: %s", got)
	}
	h.Kind = macflow.UDP
	h.Source = netip.MustParseAddrPort("[::]:9988")
	if got := s.source(h); got.Addr() != v6 || got.Port() != 9988 {
		t.Fatalf("wildcard UDP source: %s", got)
	}
	h.Source = netip.MustParseAddrPort("[2001:db8::cafe]:12345")
	if got := s.source(h); got != h.Source {
		t.Fatalf("bound UDP source changed: %s", got)
	}
	h.Interface = 0
	h.Source = netip.AddrPort{}
	if got := s.source(h); got.Addr() != netip.IPv6Loopback() {
		t.Fatalf("wrong fallback family: %s", got)
	}
}

func TestMacInvalidRecordsFailClosed(t *testing.T) {
	for _, frame := range [][]byte{{0, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff}, {0, 0, 0, 9, '{'}} {
		if macflow.ReadJSON(bytes.NewReader(frame), &macflow.Header{}, macflow.MaxHeader) == nil {
			t.Fatal("accepted invalid frame")
		}
	}
	var w bytes.Buffer
	if macflow.WriteJSON(&w, "too long", 2) == nil || w.Len() != 0 {
		t.Fatal("oversize record sent")
	}
	if macflow.WritePacket(&w, netip.MustParseAddrPort("[::ffff:127.0.0.1]:80"), nil) == nil {
		t.Fatal("mapped loopback accepted")
	}
	if macflow.WritePacket(&w, netip.MustParseAddrPort("192.0.2.1:80"), make([]byte, macflow.MaxDatagram+1)) == nil {
		t.Fatal("oversize UDP datagram sent")
	}
	ready := make(macHostReady, 1)
	if _, err := ready.Write([]byte("ready")); err == nil || len(ready) != 0 {
		t.Fatal("untrusted host output marked session ready")
	}
	if _, err := ready.Write([]byte{1}); err != nil || len(ready) != 1 {
		t.Fatal("missed host connection notification")
	}
}
