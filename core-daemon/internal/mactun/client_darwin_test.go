//go:build cgo

package mactun

import (
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/mactun/protocol"
)

func TestIsolationBlocksXPCBeforeSignatureProbe(t *testing.T) {
	t.Setenv("HACBOX_ISOLATED_DESKTOP", "1")
	previous := signedBundle
	defer func() { signedBundle = previous }()
	signedBundle = func() bool { t.Fatal("signature probe in isolated mode"); return true }
	if Supported() || Ping() == nil {
		t.Fatal("isolated service probe")
	}
	client, fd, err := Prepare(protocol.Config{MTU: 1500})
	if client != nil || fd != -1 || err == nil {
		t.Fatal("isolated device request")
	}
}
