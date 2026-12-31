package agentmcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBandwidthTestDownloadUploadAndBoth(t *testing.T) {
	chunk := make([]byte, 256<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__down":
			w.Header().Set("Content-Type", "application/octet-stream")
			for range 8 {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		case "/__up":
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	norm, err := normalizeBandwidthOptions(BandwidthOptions{
		Direction:   "both",
		Bytes:       2 << 20,
		UploadBytes: 512 << 10,
		DurationSec: 5,
		Streams:     2,
	})
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	raw, err := runBandwidthTest(t.Context(), srv.Client(), "node_1", norm, srv.URL+"/__down", srv.URL+"/__up")
	if err != nil {
		t.Fatalf("runBandwidthTest failed: %v", err)
	}
	m, ok := raw.(map[string]any)
	if !ok || m["success"] != true {
		t.Fatalf("expected success, got %#v", raw)
	}
	if m["bytesDownloaded"].(int64) < 1<<20 {
		t.Fatalf("unexpected bytesDownloaded: %#v", m["bytesDownloaded"])
	}
	if m["bytesUploaded"].(int64) < 256<<10 {
		t.Fatalf("unexpected bytesUploaded: %#v", m["bytesUploaded"])
	}
	if m["downloadMbps"].(float64) <= 0 || m["uploadMbps"].(float64) <= 0 {
		t.Fatalf("expected positive Mbps: %#v", m)
	}
}

func TestBandwidthOptionsValidation(t *testing.T) {
	if _, err := normalizeBandwidthOptions(BandwidthOptions{Direction: "invalid"}); err == nil {
		t.Fatal("expected invalid direction error")
	}
	if _, err := normalizeBandwidthOptions(BandwidthOptions{Bytes: 100 << 20}); err == nil {
		t.Fatal("expected oversized bytes error")
	}
	if _, err := normalizeBandwidthOptions(BandwidthOptions{Streams: 8}); err == nil {
		t.Fatal("expected excessive streams error")
	}
	if _, err := normalizeBandwidthOptions(BandwidthOptions{Direction: "upload", URL: "https://example.com/upload"}); err == nil {
		t.Fatal("custom URL must be rejected for upload direction")
	}
	if _, err := normalizeBandwidthOptions(BandwidthOptions{URL: "ftp://example.com/file"}); err == nil {
		t.Fatal("non-http URL must be rejected")
	}
}

func TestBandwidthBusyGuard(t *testing.T) {
	if !bandwidthBusy.CompareAndSwap(false, true) {
		t.Fatal("expected idle busy guard")
	}
	defer bandwidthBusy.Store(false)
	// Confirm busy guard state directly without invoking nil box.
	if bandwidthBusy.CompareAndSwap(false, true) {
		t.Fatal("busy guard allowed concurrent acquisition")
	}
}

func TestMaskDestination(t *testing.T) {
	h4, p4 := MaskDestination("1.2.3.4:443", "")
	if h4 != "***.***.***.***" || p4 != 443 {
		t.Fatalf("v4 mask mismatch: %q %d", h4, p4)
	}
	hd, pd := MaskDestination("example.com:8443", "example.com")
	if hd != "***" || pd != 8443 {
		t.Fatalf("domain mask mismatch: %q %d", hd, pd)
	}
	_ = context.Background()
}

func TestBandwidthRejectedUpload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(make([]byte, 1<<20))
	}))
	defer srv.Close()
	for _, dir := range []string{"upload", "both"} {
		opts, err := normalizeBandwidthOptions(BandwidthOptions{Direction: dir, UploadBytes: 256 << 10, Bytes: 1 << 20, Streams: 2})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := runBandwidthTest(t.Context(), srv.Client(), "proxy", opts, srv.URL, srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		m := raw.(map[string]any)
		if m["success"] != false || m["uploadError"] != "provider" || m["error"] != "provider" || m["uploadMbps"] != float64(0) {
			t.Fatalf("rejected upload: %v", m)
		}
		if dir == "both" && m["bytesDownloaded"].(int64) == 0 {
			t.Fatal("lost successful download")
		}
	}
}
