//go:build cgo

package elevate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hacrubin/hacbox/core-daemon/internal/mactun"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

const (
	macUnregistered     = "0"
	macEnabled          = "1"
	macApprovalRequired = "2"
	macMissing          = "3"
)

var macStatus struct {
	sync.Mutex
	value   model.PrivilegeStatus
	expires time.Time
}

func Status(coreExecPath string) model.PrivilegeStatus {
	macStatus.Lock()
	defer macStatus.Unlock()
	if os.Getenv("HACBOX_ISOLATED_DESKTOP") == "1" || coreExecPath != macStatus.value.CoreExecutablePath || time.Now().After(macStatus.expires) {
		updateMacStatus(coreExecPath, "status")
	}
	return macStatus.value
}

func RefreshMacOSStatus(coreExecPath string) {
	macStatus.Lock()
	defer macStatus.Unlock()
	updateMacStatus(coreExecPath, "status")
}

func RequestInstallService(coreExecPath, _, _ string) error {
	macStatus.Lock()
	defer macStatus.Unlock()
	return updateMacStatus(coreExecPath, "install")
}

func RequestUninstallService(coreExecPath string) error {
	macStatus.Lock()
	defer macStatus.Unlock()
	return updateMacStatus(coreExecPath, "uninstall")
}

func updateMacStatus(coreExecPath, operation string) error {
	status := model.PrivilegeStatus{Platform: "darwin", CoreExecutablePath: coreExecPath, IsElevated: IsElevated()}
	defer func() {
		macStatus.value = status
		ttl := 30 * time.Second
		if status.ServiceInstalled && !status.TunReady {
			ttl = 5 * time.Second
		}
		macStatus.expires = time.Now().Add(ttl)
	}()
	if os.Getenv("HACBOX_ISOLATED_DESKTOP") == "1" {
		status.Message = "TUN is unavailable in an isolated desktop session."
		return errors.New(status.Message)
	}
	if status.IsElevated || !mactun.Supported() {
		status.Message = "TUN requires the signed, notarized HacBox app on macOS 13 or later, running as a regular user."
		return errors.New(status.Message)
	}
	state, err := runMacService(operation)
	if err != nil {
		status.Message = err.Error()
		return err
	}
	return applyMacStatus(&status, state, mactun.Ping)
}

func applyMacStatus(status *model.PrivilegeStatus, state string, ping func() error) error {
	status.TunSupported = state == macUnregistered || state == macEnabled || state == macApprovalRequired
	status.ServiceInstalled = state == macEnabled || state == macApprovalRequired
	status.ServiceRunning = false
	status.TunReady = false
	status.Message = ""
	switch state {
	case macEnabled:
		if err := ping(); err != nil {
			status.Message = "Re-register the HacBox TUN helper to repair or upgrade it: " + err.Error()
			return errors.New(status.Message)
		}
		status.ServiceRunning = true
		status.TunReady = true
	case macApprovalRequired:
		status.Message = "Approve HacBox in System Settings > General > Login Items & Extensions."
	case macUnregistered:
		status.Message = "Register the HacBox TUN helper to use TUN."
	case macMissing:
		status.Message = "The HacBox TUN LaunchDaemon is missing from this app bundle."
		return errors.New(status.Message)
	default:
		status.Message = "Unexpected macOS TUN helper registration status."
		return errors.New(status.Message)
	}
	return nil
}

// The app must register its own bundled LaunchDaemon. Never accept a caller's
// executable path or configuration as part of the privileged operation.
func runMacService(operation string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	app := filepath.Join(filepath.Dir(self), "HacBox")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, app, "--macos-tun-service", operation)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("TUN helper %s: %w", operation, ctx.Err())
		}
		return "", fmt.Errorf("TUN helper %s: %w (%s)", operation, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(output)), nil
}
