package rpc

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceReadyAfterEndpointPublication(t *testing.T) {
	dir := t.TempDir()
	addr := &net.UnixAddr{Name: filepath.Join(dir, "notify"), Net: "unixgram"}
	socket, err := net.ListenUnixgram("unixgram", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	t.Setenv("HACBOX_SYSTEMD_SERVICE", "1")
	s, err := NewServer(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	t.Setenv("NOTIFY_SOCKET", addr.Name)
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- s.ServeTCPService(stop) }()
	defer close(stop)
	if err := socket.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var buf [64]byte
	for {
		n, err := socket.Read(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		// Child processes can send EXIT_STATUS to the inherited socket.
		if string(buf[:n]) == "READY=1" {
			break
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "service-endpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ep ServiceEndpointFile
	if err := json.Unmarshal(raw, &ep); err != nil || ep.PID != os.Getpid() || ep.BinarySHA256 == "" {
		t.Fatalf("missing fresh endpoint at readiness: %v", err)
	}
	c, err := net.DialTimeout("tcp4", ep.Addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	req := map[string]any{"jsonrpc": "2.0", "method": "auth", "id": 1, "params": map[string]string{"token": ep.Token}}
	if err := json.NewEncoder(c).Encode(req); err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID    int
		Error any
	}
	if err := json.NewDecoder(c).Decode(&response); err != nil || response.ID != 1 || response.Error != nil {
		t.Fatalf("authentication failed at readiness: %v", err)
	}
	c.Close()
	s.Shutdown()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
