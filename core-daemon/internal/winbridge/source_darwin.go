package winbridge

import (
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge/internal/macflow"
)

type macInterfaceIPs struct {
	v4, v6  netip.Addr
	expires time.Time
}
type macInterfaces struct {
	sync.Mutex
	byIndex map[uint32]macInterfaceIPs
}

// NEAppProxyTCPFlow has no public local-endpoint getter. If NetworkExtension
// supplies an interface, use its address for the router's source metadata.
// Never bind a new socket or change the application's interface for this.
func (m *macInterfaces) addresses(index uint32) macInterfaceIPs {
	if index == 0 {
		return macInterfaceIPs{}
	}
	m.Lock()
	defer m.Unlock()
	if cached := m.byIndex[index]; time.Now().Before(cached.expires) {
		return cached
	}
	addrs := macInterfaceIPs{expires: time.Now().Add(5 * time.Second)}
	if iface, err := net.InterfaceByIndex(int(index)); err == nil {
		ips, _ := iface.Addrs()
		for _, entry := range ips {
			prefix, err := netip.ParsePrefix(entry.String())
			if err != nil {
				continue
			}
			addr := prefix.Addr().Unmap()
			if !addr.IsGlobalUnicast() {
				continue
			}
			if addr.Is4() && !addrs.v4.IsValid() {
				addrs.v4 = addr
			}
			if addr.Is6() && !addrs.v6.IsValid() {
				addrs.v6 = addr
			}
		}
	}
	if m.byIndex == nil {
		m.byIndex = make(map[uint32]macInterfaceIPs)
	}
	m.byIndex[index] = addrs
	return addrs
}

func (s *macSession) source(h macflow.Header) netip.AddrPort {
	ip, port := h.Source.Addr().Unmap(), h.Source.Port()
	v6 := h.Target.Addr().Unmap().Is6()
	if !ip.IsValid() || ip.IsUnspecified() || ip.Is6() != v6 {
		addrs := s.interfaces.addresses(h.Interface)
		ip = addrs.v4
		if v6 {
			ip = addrs.v6
		}
		if !ip.IsValid() {
			ip = netip.MustParseAddr("127.0.0.1")
			if v6 {
				ip = netip.IPv6Loopback()
			}
		}
	}
	// Preserve a UDP binding. TCP or an unbound UDP socket needs a unique
	// logical port so concurrent routed connections remain distinguishable.
	if port == 0 {
		port = uint16(1024 + s.nextPort.Add(1)%64512)
	}
	return netip.AddrPortFrom(ip, port)
}
