//go:build !windows && !linux && !darwin

package winbridge

import (
	"errors"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

// Bridge reserves the same lifecycle on unsupported platforms.
type Bridge struct{}

// New creates an inactive platform stub.
func New() *Bridge { return &Bridge{} }

// Available stays false until the platform can intercept applications.
func Available(string) bool { return false }

// IsActive reports whether traffic is being redirected.
func (*Bridge) IsActive() bool { return false }

// IsStandby distinguishes a supported empty allowlist from an unsupported platform.
func (*Bridge) IsStandby() bool { return false }

// Start explicitly rejects unsupported configurations.
func (*Bridge) Start(Config) error {
	return errors.New("transparent proxy unavailable on this platform")
}

// UpdateMatcher cannot publish rules to an absent provider.
func (*Bridge) UpdateMatcher(bool, []model.PerAppEntry) bool { return false }

// Stop is idempotent even after failed startup.
func (*Bridge) Stop() {}
