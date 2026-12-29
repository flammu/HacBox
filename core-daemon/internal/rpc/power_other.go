//go:build !windows && !linux

package rpc

import (
	"net"
	"runtime"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

// macOS keeps its proxy while the listener is recycled. Its read-only watcher
// reports external changes, so waking never silently reclaims someone else's
// proxy. Only the exhausted recovery that still owns this core can release it.
func (s *Server) restoreBackgroundProxy(gen, epoch uint64, clear bool) {
	if !platformSupportsPowerProxySync() || !clear {
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if !s.activeSysProxy || s.state != model.StateStopped || s.runtimeGen != gen ||
		s.powerEpoch != epoch || s.deviceSuspended || s.wantRunningAfterRecovery || s.pendingResume.active {
		return
	}
	if err := s.sysProxyOps().disable(s.userSID); err != nil {
		s.logDiagnostic(3, "[sysproxy] recovery cleanup failed: "+err.Error())
		return
	}
	s.activeSysProxy = false
	s.activeSysProxyTarget = ""
	s.activeSysProxyBypass = nil
}

func (*Server) clearDetachedProxyOnShutdown() {}

func platformServiceDelegatesSysProxy() bool { return false }
func platformSupportsPowerProxySync() bool   { return runtime.GOOS == "darwin" }
func platformSupportsNativeRouteProbe() bool { return false }
func platformRequiresIPv4DefaultRoute() bool { return false }

func probePlatformNetwork() networkReadiness {
	ifaces, err := net.Interfaces()
	if err != nil {
		return networkReadiness{
			ProbeErr: err.Error(),
		}
	}
	var res networkReadiness
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
				continue
			}
			if ip.To4() != nil {
				res.HasIPv4DefaultRoute = true
				if res.IPv4Interface == "" {
					res.IPv4Interface = iface.Name
				}
			} else if ip.To16() != nil {
				res.HasIPv6DefaultRoute = true
				if res.IPv6Interface == "" {
					res.IPv6Interface = iface.Name
				}
			}
		}
	}
	return res
}
