package macflow

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Provider runs in the System Extension. It makes admission decisions locally
// before the NEAppProxyFlow is opened or any data is sent to the desktop app.
type Provider struct {
	session Session
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	control *net.UnixConn
	policy  *Policy
	flows   map[*Flow]struct{}
}

func NewProvider(s Session) *Provider {
	ctx, cancel := context.WithCancel(context.Background())
	return &Provider{session: s, ctx: ctx, cancel: cancel, flows: make(map[*Flow]struct{})}
}

func (p *Provider) Prepare() error {
	c, err := p.session.Dial(p.ctx, Header{Kind: Control})
	if err != nil {
		return err
	}
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		c.Close()
		return context.Canceled
	}
	p.control = c
	p.mu.Unlock()
	c.SetReadDeadline(time.Now().Add(Timeout))
	if err = p.load(c); err != nil {
		p.Close()
		return err
	}
	c.SetReadDeadline(time.Time{})
	return nil
}

func (p *Provider) load(c io.Reader) error {
	var next *Policy
	if err := ReadJSON(c, &next, MaxPolicy); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil {
		return context.Canceled
	}
	if next == nil {
		if p.policy == nil {
			return ErrInvalid
		}
		return nil // heartbeat after initial policy
	}
	p.policy = next
	for f := range p.flows {
		if !next.Allows(p.session, f.header) {
			f.stop()
			delete(p.flows, f)
		}
	}
	return nil
}

// Run confirms setup only after macOS has applied the network settings.
// Losing the private control stream cancels every application relay.
func (p *Provider) Run() error {
	defer p.Close()
	p.mu.Lock()
	c := p.control
	p.mu.Unlock()
	if c == nil {
		return ErrInvalid
	}
	for {
		c.SetWriteDeadline(time.Now().Add(Timeout))
		if _, err := c.Write([]byte{1}); err != nil {
			return err
		}
		if err := p.load(c); err != nil {
			return err
		}
	}
}

func (p *Provider) Close() {
	p.cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.control != nil {
		p.control.Close()
		p.control = nil
	}
	for f := range p.flows {
		f.stop()
		delete(p.flows, f)
	}
	p.policy = nil
}

// Admit only inspects the verified audit-token identity and the first
// destination. No IPC is performed synchronously on the OS flow callback.
func (p *Provider) Admit(h Header) *Flow {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil || !p.policy.Allows(p.session, h) {
		return nil
	}
	ctx, cancel := context.WithCancel(p.ctx)
	f := &Flow{provider: p, ctx: ctx, cancel: cancel, header: h}
	p.flows[f] = struct{}{}
	return f
}

type Flow struct {
	provider *Provider
	header   Header
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	conn     *net.UnixConn
}

func (f *Flow) Connect() error {
	c, err := f.provider.session.Dial(f.ctx, f.header)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ctx.Err() != nil {
		c.Close()
		return context.Canceled
	}
	f.conn = c
	return nil
}

func (f *Flow) stop() {
	f.cancel()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn != nil {
		f.conn.Close()
	}
}

// Done also fires if a policy change revokes an otherwise idle flow.
func (f *Flow) Done() <-chan struct{} { return f.ctx.Done() }

func (f *Flow) Close() {
	f.provider.mu.Lock()
	delete(f.provider.flows, f)
	f.provider.mu.Unlock()
	f.stop()
}

func (f *Flow) socket() (*net.UnixConn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conn == nil || f.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	return f.conn, nil
}

// The NE side maintains one read and one write in flight per application
// socket. Completion of one is the backpressure signal for the next.
func (f *Flow) Read(buf []byte) (netip.AddrPort, int, error) {
	c, err := f.socket()
	if err != nil {
		return netip.AddrPort{}, 0, err
	}
	if f.header.Kind == UDP {
		return ReadPacket(c, buf)
	}
	n, err := c.Read(buf)
	if n > 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return netip.AddrPort{}, n, err
}

func (f *Flow) Write(data []byte, target netip.AddrPort) error {
	c, err := f.socket()
	if err != nil {
		return err
	}
	if f.header.Kind == UDP {
		return WritePacket(c, target, data)
	}
	if len(data) == 0 {
		return c.CloseWrite()
	}
	_, err = c.Write(data)
	return err
}
