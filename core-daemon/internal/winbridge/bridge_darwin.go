package winbridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge/internal/macflow"
)

// The extension owns the application's NEAppProxyFlow. The signed host owns
// the VPN connection, and this process owns the engine and the relay socket.
// Losing any one of those three participants tears down the generation.
type Bridge struct {
	mu      sync.Mutex
	active  *macSession
	standby bool
}

func New() *Bridge { return &Bridge{} }
func (b *Bridge) IsActive() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active != nil && b.active.ctx.Err() == nil
}

func (b *Bridge) IsStandby() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.standby
}

type macSession struct {
	cfg      Config
	ctx      context.Context
	cancel   context.CancelCauseFunc
	launch   macflow.Session
	listener *net.UnixListener
	control  *net.UnixConn
	command  *exec.Cmd
	stdin    io.WriteCloser
	exited   chan struct{}
	ack      chan struct{}

	// A policy publication is acknowledged only after the provider has
	// installed it. Hold new admissions until both sides agree.
	rules  sync.RWMutex
	policy macflow.Policy

	wg         sync.WaitGroup
	slots      chan struct{}
	nextPort   atomic.Uint32
	interfaces macInterfaces
	failures   relayFailures
}

func macPolicy(m *processMatcher) macflow.Policy {
	return macflow.Policy{Names: m.names, Patterns: m.regexes}
}

func (b *Bridge) Start(cfg Config) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stop()
	if cfg.BypassMode {
		return errors.New("macOS transparent proxy requires an application allowlist")
	}
	m := newProcessMatcher(false, cfg.Entries)
	if m.isEmpty() {
		b.standby = true
		return nil
	}
	if cfg.RouteTCP == nil || cfg.RouteUDP == nil {
		return errors.New("macOS transparent proxy requires both TCP and UDP router callbacks")
	}
	host := macHost(cfg.CoreExecPath)
	if host == "" || os.Geteuid() == 0 {
		return errors.New("run the signed HacBox app as your desktop user and approve its Network Extension")
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	s := &macSession{ctx: ctx, cancel: cancel, cfg: cfg, policy: macPolicy(m), ack: make(chan struct{}, 1), slots: make(chan struct{}, 2048)}
	if err := s.start(host); err != nil {
		s.close()
		return fmt.Errorf("macOS transparent proxy: %w", err)
	}
	b.active = s
	go s.watch(b)
	return nil
}

// The provider's policy acknowledgement and the host's NEVPNStatusConnected
// notification are independent. Both must arrive before Start succeeds.
type macHostReady chan struct{}

func (r macHostReady) Write(data []byte) (int, error) {
	if len(data) != 1 || data[0] != 1 {
		return 0, errors.New("unexpected Network Extension host response")
	}
	select {
	case r <- struct{}{}:
	default:
	}
	return len(data), nil
}

func (s *macSession) start(host string) error {
	// A short, private directory avoids the Darwin sockaddr_un length limit.
	dir, err := os.MkdirTemp("/private/tmp", "hacbox-ne-")
	if err != nil {
		return err
	}
	s.launch = macflow.Session{Socket: filepath.Join(dir, "relay"), Token: rand.Text(), UID: uint32(os.Geteuid()), PID: uint32(os.Getpid())}
	s.listener, err = net.ListenUnix("unix", &net.UnixAddr{Name: s.launch.Socket, Net: "unix"})
	if err != nil {
		return err
	}
	if err = os.Chmod(s.launch.Socket, 0600); err != nil {
		return err
	}
	context.AfterFunc(s.ctx, func() { s.listener.Close() })

	cmd := exec.Command(host, "--macos-transparent", "run")
	var message bytes.Buffer
	cmd.Stderr = &message
	ready := make(macHostReady, 1)
	cmd.Stdout = ready
	s.stdin, err = cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	s.command = cmd
	s.exited = make(chan struct{})
	go func() {
		err := cmd.Wait()
		if msg := strings.TrimSpace(message.String()); msg != "" {
			err = errors.New(msg)
		} else if err == nil {
			err = errors.New("Network Extension host disconnected")
		}
		s.cancel(err)
		close(s.exited)
	}()
	if err = json.NewEncoder(s.stdin).Encode(s.launch); err != nil {
		return err
	}

	// No flow is accepted before the signed system extension has connected
	// and confirmed the initial rules and its network settings.
	s.listener.SetDeadline(time.Now().Add(18 * time.Second))
	c, err := s.listener.AcceptUnix()
	if err != nil {
		if cause := context.Cause(s.ctx); cause != nil {
			return cause
		}
		return fmt.Errorf("waiting for the approved Network Extension: %w", err)
	}
	s.control = c
	context.AfterFunc(s.ctx, func() { c.Close() })
	h, err := s.readHeader(c)
	if err != nil || h.Kind != macflow.Control {
		return errors.New("invalid Network Extension handshake")
	}
	go s.readAcks()
	if err = s.publish(s.policy, 15*time.Second); err != nil {
		return err
	}
	select {
	case <-s.ctx.Done():
		return context.Cause(s.ctx)
	case <-ready:
	case <-time.After(8 * time.Second):
		return errors.New("macOS did not confirm the Network Extension connection")
	}
	if err := context.Cause(s.ctx); err != nil {
		return err
	}
	s.listener.SetDeadline(time.Time{})
	s.wg.Add(1)
	go s.serve()
	return nil
}

func (s *macSession) readHeader(c *net.UnixConn) (macflow.Header, error) {
	var h macflow.Header
	// A Developer ID system extension runs as root. Never accept a local
	// user process in its place, even if it discovered the socket name.
	if err := macflow.CheckPeer(c, 0, 0); err != nil {
		return h, err
	}
	c.SetReadDeadline(time.Now().Add(macflow.Timeout))
	err := macflow.ReadJSON(c, &h, macflow.MaxHeader)
	c.SetReadDeadline(time.Time{})
	if err != nil || subtle.ConstantTimeCompare([]byte(h.Token), []byte(s.launch.Token)) != 1 {
		return h, macflow.ErrInvalid
	}
	return h, nil
}

func (s *macSession) readAcks() {
	var ack [1]byte
	for {
		if _, err := io.ReadFull(s.control, ack[:]); err != nil || ack[0] != 1 {
			s.cancel(errors.New("Network Extension control connection lost"))
			return
		}
		select {
		case s.ack <- struct{}{}:
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *macSession) publish(policy macflow.Policy, timeout time.Duration) error {
	if err := s.exchange(&policy, timeout); err != nil {
		return err
	}
	s.policy = policy
	return nil
}

// A nil policy is an inexpensive heartbeat, serialized with changes by rules.
// An unresponsive provider must not leave a stale Active status indefinitely.
func (s *macSession) exchange(policy *macflow.Policy, timeout time.Duration) error {
	s.control.SetWriteDeadline(time.Now().Add(macflow.Timeout))
	if err := macflow.WriteJSON(s.control, policy, macflow.MaxPolicy); err != nil {
		return err
	}
	select {
	case <-s.ctx.Done():
		return context.Cause(s.ctx)
	case <-s.ack:
		return nil
	case <-time.After(timeout):
		return errors.New("Network Extension did not acknowledge the control message")
	}
}

// Returning false delegates standby transitions and failed publications to
// the RPC layer's existing synchronous rebuild and rollback.
func (b *Bridge) UpdateMatcher(bypass bool, entries []model.PerAppEntry) bool {
	m := newProcessMatcher(false, entries)
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.active
	if bypass || m.isEmpty() || s == nil || s.ctx.Err() != nil {
		return false
	}
	s.rules.Lock()
	defer s.rules.Unlock()
	if err := s.publish(macPolicy(m), macflow.Timeout); err != nil {
		s.cancel(err)
		s.cfg.warn(err)
		return false
	}
	return true
}

func (s *macSession) serve() {
	defer s.wg.Done()
	for {
		c, err := s.listener.AcceptUnix()
		if err != nil {
			s.cancel(err)
			return
		}
		select {
		case s.slots <- struct{}{}:
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() { <-s.slots }()
				defer c.Close()
				stop := context.AfterFunc(s.ctx, func() { c.Close() })
				defer stop()
				h, err := s.readHeader(c)
				if err == nil {
					s.route(c, h)
				}
			}()
		default:
			s.failures.busy.Add(1)
			c.Close()
		}
	}
}

func (s *macSession) route(c net.Conn, h macflow.Header) {
	s.rules.RLock()
	allowed := s.policy.Allows(s.launch, h)
	s.rules.RUnlock()
	if !allowed || s.ctx.Err() != nil {
		return
	}
	h.Source = s.source(h)
	if !isValidDomainName(h.Host) {
		h.Host = ""
	}
	if h.Kind == macflow.TCP {
		if err := s.cfg.RouteTCP(s.ctx, c, h.Source, h.Target, h.Host, nil, h.PID, h.Path); err != nil && s.ctx.Err() == nil {
			s.failures.tcp.Add(1)
		}
	} else {
		s.routeUDP(c, h)
	}
}

func (s *macSession) watch(b *Bridge) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.failures.flush(s.cfg)
			s.rules.Lock()
			err := s.exchange(nil, macflow.Timeout)
			s.rules.Unlock()
			if err != nil {
				s.cancel(err)
			}
		case <-s.ctx.Done():
			b.mu.Lock()
			if b.active != s {
				b.mu.Unlock()
				return
			}
			b.stop()
			b.mu.Unlock()
			s.cfg.reportFailure("macOS transparent proxy stopped: " + context.Cause(s.ctx).Error())
			return
		}
	}
}

func (b *Bridge) Stop() { b.mu.Lock(); defer b.mu.Unlock(); b.stop() }
func (b *Bridge) stop() {
	s := b.active
	b.active = nil
	b.standby = false
	if s != nil {
		s.close()
	}
}

func (s *macSession) close() {
	if s.stdin != nil {
		s.stdin.Close()
	} // EOF tells the host to stop its own VPN connection.
	s.cancel(context.Canceled)
	if s.listener != nil {
		s.listener.Close()
	}
	if s.control != nil {
		s.control.Close()
	}
	if s.exited != nil {
		select {
		case <-s.exited:
		case <-time.After(5 * time.Second):
			s.cfg.warn(errors.New("Network Extension host timed out during shutdown"))
			s.command.Process.Kill()
			<-s.exited
		}
	}
	s.wg.Wait()
	if s.launch.Socket != "" {
		os.Remove(s.launch.Socket)
		os.Remove(filepath.Dir(s.launch.Socket))
	}
	s.failures.flush(s.cfg)
}
