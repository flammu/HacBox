package winbridge

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge/internal/macflow"
)

// An NEAppProxyUDPFlow represents a socket, not necessarily a connected
// socket. The router needs a separate association per original destination.
func (s *macSession) routeUDP(conn net.Conn, h macflow.Header) {
	ctx, cancel := context.WithCancel(s.ctx)
	peers := make(map[netip.AddrPort]net.PacketConn)
	var mu, writer sync.Mutex
	var readers sync.WaitGroup
	defer func() { cancel(); readers.Wait() }()

	open := func(target netip.AddrPort) net.PacketConn {
		mu.Lock()
		defer mu.Unlock()
		if pc := peers[target]; pc != nil {
			return pc
		}
		if len(peers) >= 128 {
			s.failures.busy.Add(1)
			return nil
		}
		pc, err := s.cfg.RouteUDP(ctx, h.Source, target, h.PID, h.Path)
		if err != nil || pc == nil {
			s.failures.udp.Add(1)
			return nil
		}
		peers[target] = pc
		readers.Add(1)
		go func() {
			defer readers.Done()
			defer func() { mu.Lock(); delete(peers, target); mu.Unlock() }()
			defer pc.Close()
			stop := context.AfterFunc(ctx, func() { pc.Close() })
			defer stop()
			buf := make([]byte, macflow.MaxDatagram)
			for {
				pc.SetReadDeadline(time.Now().Add(2 * time.Minute))
				n, _, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				// The router may have rewritten the remote IP. Preserve the
				// application's original peer as the address on the reply.
				writer.Lock()
				conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
				err = macflow.WritePacket(conn, target, buf[:n])
				writer.Unlock()
				if err != nil {
					conn.Close()
					return
				}
			}
		}()
		return pc
	}

	buf := make([]byte, macflow.MaxDatagram)
	for {
		target, n, err := macflow.ReadPacket(conn, buf)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				s.failures.udp.Add(1)
			}
			return
		}
		if pc := open(target); pc != nil {
			pc.SetWriteDeadline(time.Now().Add(10 * time.Second))
			pc.SetReadDeadline(time.Now().Add(2 * time.Minute))
			if _, err = pc.WriteTo(buf[:n], net.UDPAddrFromAddrPort(target)); err != nil {
				pc.Close()
				s.failures.udp.Add(1)
			}
		}
	}
}
