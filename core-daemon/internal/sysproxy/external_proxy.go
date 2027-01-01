package sysproxy

import (
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Snapshot the system settings once per import, but evaluate the destination
// for every request. Providers and redirects can have different bypass rules.
func ExternalHTTPProxy(userSID string) func(*http.Request) (*url.URL, error) {
	server, bypass, manual := readPlatformExternalProxy(userSID)
	if manual {
		return manualProxy(server, bypass)
	}
	return func(req *http.Request) (*url.URL, error) {
		if isLoopbackHost(req.URL.Hostname()) {
			return nil, nil
		}
		return http.ProxyFromEnvironment(req)
	}
}

func manualProxy(server, bypass string) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if isLoopbackHost(req.URL.Hostname()) || targetMatchesBypass(req.URL, bypass) {
			return nil, nil
		}
		return parseExternalProxySpec(server, req.URL.Scheme), nil
	}
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func parseExternalProxySpec(raw, targetScheme string) *url.URL {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		return nil
	}
	wantScheme := strings.ToLower(strings.TrimSpace(targetScheme))
	if wantScheme == "" {
		wantScheme = "https"
	}

	// WinINet supports either a single endpoint ("127.0.0.1:7890" / "http://...")
	// or semicolon-delimited per-protocol entries ("http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:7891").
	if strings.Contains(spec, "=") {
		entries := make(map[string]string)
		for _, part := range strings.Split(spec, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				entries[k] = v
			}
		}
		order := []string{wantScheme, "socks5", "socks"}
		for _, key := range order {
			if ep := entries[key]; ep != "" {
				defaultScheme := "http"
				if key == "socks" || key == "socks5" {
					defaultScheme = "socks5"
				}
				if pu := parseSingleProxyEndpoint(ep, defaultScheme); pu != nil {
					return pu
				}
			}
		}
		return nil
	}
	return parseSingleProxyEndpoint(spec, "http")
}

func parseSingleProxyEndpoint(raw, defaultScheme string) *url.URL {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return nil
	}
	if !strings.Contains(s, "://") {
		s = defaultScheme + "://" + s
	}
	pu, err := url.Parse(s)
	if err != nil || pu == nil {
		return nil
	}
	scheme := strings.ToLower(pu.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	case "socks":
		pu.Scheme = "socks5"
	default:
		return nil
	}
	if strings.TrimSpace(pu.Hostname()) == "" {
		return nil
	}
	port, err := strconv.Atoi(pu.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil
	}
	return pu
}

func targetMatchesBypass(target *url.URL, rawBypass string) bool {
	host := strings.ToLower(strings.TrimSuffix(target.Hostname(), "."))
	port := target.Port()
	if port == "" {
		port = "80"
		if target.Scheme == "https" {
			port = "443"
		}
	}
	for _, token := range strings.FieldsFunc(rawBypass, func(r rune) bool { return r == ';' || r == ',' }) {
		pattern := strings.ToLower(strings.TrimSpace(token))
		if pattern == "<local>" {
			if !strings.Contains(host, ".") && net.ParseIP(host) == nil {
				return true
			}
			continue
		}
		if scheme, rest, ok := strings.Cut(pattern, "://"); ok {
			if scheme != target.Scheme {
				continue
			}
			pattern = rest
		}
		if _, subnet, err := net.ParseCIDR(pattern); err == nil {
			if subnet.Contains(net.ParseIP(host)) {
				return true
			}
			continue
		}
		if name, p, err := net.SplitHostPort(pattern); err == nil {
			if p != port {
				continue
			}
			pattern = name
		}
		pattern = strings.Trim(pattern, "[]")
		if ok, _ := path.Match(pattern, host); ok {
			return true
		}
		if strings.HasPrefix(pattern, ".") && (host == pattern[1:] || strings.HasSuffix(host, pattern)) {
			return true
		}
	}
	return false
}
