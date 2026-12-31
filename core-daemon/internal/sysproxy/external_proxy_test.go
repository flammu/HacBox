package sysproxy

import (
	"net/http"
	"testing"
)

func TestExternalHTTPProxyParsingAndGuards(t *testing.T) {
	if pu := parseExternalProxySpec("127.0.0.1:7890", "https"); pu == nil || pu.String() != "http://127.0.0.1:7890" {
		t.Fatalf("bare host:port => %v", pu)
	}
	if pu := parseExternalProxySpec("http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:7892", "https"); pu == nil || pu.String() != "http://127.0.0.1:7891" {
		t.Fatalf("per-protocol https => %v", pu)
	}
	if pu := parseExternalProxySpec("socks=127.0.0.1:10808", "https"); pu == nil || pu.String() != "socks5://127.0.0.1:10808" {
		t.Fatalf("socks fallback => %v", pu)
	}
	if pu := parseExternalProxySpec("javascript://evil:80", "https"); pu != nil {
		t.Fatalf("unsupported scheme must be rejected, got %v", pu)
	}

	// A stopped HacBox has no listener. Another application can legitimately
	// use the same default port configured for the next HacBox start.
	proxy := manualProxy("https=127.0.0.1:7890", "*.local;<local>;10.0.0.0/8;api.example:443;http://other.example")
	for _, tc := range []struct {
		target  string
		proxied bool
	}{
		{"https://public.example", true},
		{"http://public.example", false},
		{"https://localhost.:8443", false},
		{"https://[::1]", false},
		{"https://127.0.0.1:25500", false},
		{"https://app.local", false},
		{"https://intranet", false},
		{"https://10.0.0.1", false},
		{"https://api.example", false},
		{"https://api.example:8443", true},
		{"https://other.example", true},
	} {
		req, err := http.NewRequest(http.MethodGet, tc.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		pu, err := proxy(req)
		if err != nil || (pu != nil) != tc.proxied {
			t.Errorf("%s: proxy=%v, err=%v", tc.target, pu, err)
		}
	}
}
