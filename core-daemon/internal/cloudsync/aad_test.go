package cloudsync

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPasswordRequiresAuthenticatedEnvelope(t *testing.T) {
	p := SyncPayload{SchemaVersion: 1, UpdatedAtMs: 42, Groups: nil}
	clear, err := EncodeEnvelope(p, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodeEnvelope(clear, "test"); err == nil {
		t.Fatal("plaintext accepted")
	}
	enc, err := EncodeEnvelope(p, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodeEnvelope(enc, "test"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"engineVersion", "schemaVersion", "updatedAtMs", "aadVersion"} {
		var e map[string]any
		json.Unmarshal(enc, &e)
		e[key] = 3
		raw, _ := json.Marshal(e)
		if _, err := DecodeEnvelope(raw, "test"); err == nil {
			t.Fatal(key)
		}
	}
}

func TestAndroidAndGoEnvelopeFixtures(t *testing.T) {
	for _, name := range []string{"envelope-v0.json", "envelope-v1.json"} {
		raw, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		p, err := DecodeEnvelope(raw, "fixture")
		if err != nil || p.DeviceName != "fixture" || p.UpdatedAtMs != 42 {
			t.Fatal(name, err)
		}
	}
}

func TestOnlyPushMayUpgradePlaintext(t *testing.T) {
	p := SyncPayload{SchemaVersion: 1, EngineVersion: EngineVersion, DeviceName: "fixture", UpdatedAtMs: 42}
	old, err := EncodeEnvelope(p, "")
	if err != nil {
		t.Fatal(err)
	}
	base, err := DecodePushBase(old, "new")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := EncodeEnvelope(*base, "new")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodeEnvelope(old, "new"); err == nil {
		t.Fatal("pull accepted cleartext")
	}
	if _, err = DecodePushBase(enc, "wrong"); err == nil {
		t.Fatal("wrong secret allowed")
	}
	if next, err := DecodeEnvelope(enc, "new"); err != nil || next.DeviceName != "fixture" {
		t.Fatal("failed round trip", err)
	}
	var e Envelope
	if err = json.Unmarshal(enc, &e); err != nil {
		t.Fatal(err)
	}
	e.Encrypted = false
	e.Payload = &p
	mixed, _ := json.Marshal(e)
	if _, err = DecodePushBase(mixed, "new"); err == nil {
		t.Fatal("mixed ciphertext and plaintext accepted")
	}
}

func TestPlaintextUpgradeRejectsUnverifiableModules(t *testing.T) {
	for _, tc := range []struct {
		id      string
		version int
	}{{ModuleAppearance, 2}, {"unknown", 1}, {ModuleSubscriptions, 1}} {
		p := SyncPayload{SchemaVersion: 1, EngineVersion: EngineVersion, Modules: map[string]ModuleEnvelope{tc.id: {Version: tc.version, Scope: ScopeShared, Data: json.RawMessage(`{}`)}}}
		clear, err := EncodeEnvelope(p, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = DecodePushBase(clear, "new"); err == nil {
			t.Errorf("accepted unsupported plaintext %s v%d", tc.id, tc.version)
		}
		if _, err = DecodePushBase(clear, ""); err != nil {
			t.Fatal(err)
		}
		encrypted, err := EncodeEnvelope(p, "existing")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = DecodePushBase(encrypted, "existing"); err != nil {
			t.Fatal("authenticated backup should remain forward compatible", err)
		}
	}
}
