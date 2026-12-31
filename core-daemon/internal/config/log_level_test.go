package config_test

import (
	"encoding/json"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/config"
	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestNormalizeCoreLogLevel(t *testing.T) {
	cases := map[string]string{
		"":         "info",
		"   ":      "info",
		"unknown":  "info",
		"info":     "info",
		"INFO":     "info",
		"debug":    "debug",
		"warn":     "warn",
		"warning":  "warn",
		"WARNING":  "warn",
		"error":    "error",
		"disabled": "disabled",
		"DISABLED": "disabled",
		"silent":   "disabled",
		"none":     "disabled",
		"off":      "disabled",
		"  Off  ":  "disabled",
	}
	for in, want := range cases {
		if got := model.NormalizeCoreLogLevel(in); got != want {
			t.Errorf("NormalizeCoreLogLevel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildRuntimeConfigsEmitCoreLogLevel(t *testing.T) {
	cfg := model.DefaultProxyConfig()
	cfg.Protocol = model.ProtocolVLESS
	cfg.Server = "edge.example"
	cfg.ServerPort = 443
	cfg.UUID = "11111111-2222-3333-4444-555555555555"

	profile := model.ProxyProfile{
		ID:       10,
		GroupID:  1,
		Name:     "Edge-Example",
		Protocol: model.ProtocolVLESS,
		Config:   cfg,
	}

	assertLogBlock := func(t *testing.T, rawJSON string, wantDisabled bool, wantLevel string) {
		t.Helper()
		var parsed struct {
			Log map[string]any `json:"log"`
		}
		if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
			t.Fatalf("unmarshal config: %v", err)
		}
		if wantDisabled {
			if disabled, ok := parsed.Log["disabled"].(bool); !ok || !disabled {
				t.Fatalf("expected log.disabled=true, got %#v", parsed.Log)
			}
			if _, hasLevel := parsed.Log["level"]; hasLevel {
				t.Fatalf("expected no log.level when disabled, got %#v", parsed.Log)
			}
			return
		}
		if gotLevel, _ := parsed.Log["level"].(string); gotLevel != wantLevel {
			t.Fatalf("expected log.level=%q, got %#v", wantLevel, parsed.Log)
		}
		if ts, ok := parsed.Log["timestamp"].(bool); !ok || ts {
			t.Fatalf("expected log.timestamp=false, got %#v", parsed.Log)
		}
		if _, hasDisabled := parsed.Log["disabled"]; hasDisabled {
			t.Fatalf("expected no log.disabled for active level, got %#v", parsed.Log)
		}
	}

	for _, tc := range []struct {
		input        string
		wantDisabled bool
		wantLevel    string
	}{
		{"disabled", true, ""},
		{"silent", true, ""},
		{"error", false, "error"},
		{"warn", false, "warn"},
		{"warning", false, "warn"},
		{"info", false, "info"},
		{"debug", false, "debug"},
		{"", false, "info"},
	} {
		settings := model.DefaultAppSettings()
		settings.CoreLogLevel = tc.input
		settings.TunEnabled = false

		singleJSON, err := config.BuildRuntimeConfig(cfg, settings, nil, nil, "")
		if err != nil {
			t.Fatalf("BuildRuntimeConfig(%q): %v", tc.input, err)
		}
		assertLogBlock(t, singleJSON, tc.wantDisabled, tc.wantLevel)

		topoOut, err := config.BuildRuntimeConfigWithTopology(
			profile.ID,
			[]model.ProxyProfile{profile},
			nil,
			settings,
			nil,
			nil,
			"",
		)
		if err != nil {
			t.Fatalf("BuildRuntimeConfigWithTopology(%q): %v", tc.input, err)
		}
		assertLogBlock(t, topoOut.ConfigJSON, tc.wantDisabled, tc.wantLevel)
	}
}
