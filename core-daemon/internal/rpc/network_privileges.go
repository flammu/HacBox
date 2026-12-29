package rpc

import (
	"errors"
	"runtime"

	"github.com/hacrubin/hacbox/core-daemon/internal/elevate"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-daemon/internal/sysproxy"
	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge"
)

// Report packaging separately from approval. Merely running as root grants
// neither a signed Service Management job nor a system extension on macOS.
func desktopPrivileges(exe string) model.PrivilegeStatus {
	p := elevate.Status(exe)
	if runtime.GOOS == "darwin" {
		packaged, installed, available := winbridge.MacOSStatus(exe)
		p.WinBridgeSupported = &packaged
		p.WinBridgeInstalled = installed
		p.WinBridgeAvailable = available
	}
	return p
}

func macOSNetworkModeError(st model.AppSettings, p model.PrivilegeStatus) error {
	switch {
	case st.TunEnabled && st.WinBridgeEnabled:
		return errors.New("TUN and transparent proxy are mutually exclusive")
	case st.TunEnabled && !p.TunSupported:
		return errors.New("TUN is unavailable on macOS in this build. Install the signed HacBox app with its TUN helper")
	case st.TunEnabled && !p.TunReady:
		return errors.New("approve the HacBox TUN service in System Settings before enabling TUN")
	case st.WinBridgeEnabled && (p.WinBridgeSupported == nil || !*p.WinBridgeSupported):
		return errors.New("transparent proxy is unavailable on macOS in this build. Install HacBox with its signed network extension")
	case st.WinBridgeEnabled && !p.WinBridgeAvailable:
		return errors.New("approve the HacBox network extension before enabling transparent proxy")
	}
	return nil
}

func (s *Server) checkMacOSModeChange(prev, next model.AppSettings) error {
	if !prev.SystemProxyEnabled && next.SystemProxyEnabled && isolatedMacDesktop() {
		return sysproxy.ErrMacProxyIsolated
	}
	if runtime.GOOS != "darwin" || (!next.TunEnabled && !next.WinBridgeEnabled) ||
		(prev.TunEnabled == next.TunEnabled && prev.WinBridgeEnabled == next.WinBridgeEnabled) {
		return nil
	}
	return macOSNetworkModeError(next, desktopPrivileges(s.execPath))
}

func (s *Server) checkNetworkPrivileges(st model.AppSettings, useBridge bool) error {
	if runtime.GOOS == "darwin" {
		// Starting an isolated copy can inherit a normal desktop's proxy
		// preset. Only an explicit change requests permission to enable it.
		if !st.TunEnabled && !st.WinBridgeEnabled {
			return nil
		}
		return macOSNetworkModeError(st, desktopPrivileges(s.execPath))
	}
	if (st.TunEnabled || (useBridge && runtime.GOOS == "windows")) && !elevate.IsElevated() {
		if runtime.GOOS == "windows" {
			return errors.New("Requires HacBoxCoreService (Administrator). Click 'Enable Service Mode' first.")
		}
		return errors.New("TUN mode requires root authorization (setuid). Click 'Grant TUN Permission' first.")
	}
	return nil
}
