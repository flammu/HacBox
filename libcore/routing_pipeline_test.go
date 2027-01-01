package libcore

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hacrubin/hacbox/core-shared/subscription"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/service"
)

// HACBOX_ANDROID_E2E=1 also runs the Kotlin unit-test builder on these actual
// gomobile API results. This requires a local Android SDK and the existing AAR.
func TestMobileRoutingPipeline(t *testing.T) {
	dir := setupTempDirs(t)
	cases := []struct {
		name, filter string
		direct       bool
	}{
		{"exact", "", true},
		{"network", `,"network":["udp"]`, false},
		{"port", `,"port_range":["8000:8100"]`, false},
		{"source", `,"source_ip_cidr":["192.0.2.0/24"]`, false},
		{"invert", `,"invert":true`, false},
		{"package", `,"package_name":"other.app"`, false},
		{"path", `,"process_path":"/test/only"`, false},
		{"process", `,"process_name":"other.exe"`, false},
		{"matching-source", `,"source_ip_cidr":["127.0.0.0/8"]`, true},
		{"protocol", `,"protocol":["quic","bittorrent"]`, false},
	}
	var rules []string
	for _, tc := range cases {
		rules = append(rules, `{"domain":"route.example","outbound":"DIRECT"`+tc.filter+"}")
	}
	rules = append(rules, `{"domain_regex":"^route[.]example.{0,2}$","network":["tcp","udp"],"outbound":"DIRECT"}`)
	cases = append(cases, struct {
		name, filter string
		direct       bool
	}{"regex", "", true})
	input := `{"outbounds":[{"type":"http","tag":"test","server":"127.0.0.1","server_port":1},{"type":"direct","tag":"DIRECT"}],"route":{"rules":[` + strings.Join(rules, ",") + `],"final":"test"}}`
	if err := CheckConfig(input); err != nil {
		t.Fatal(err)
	}
	data, err := ParseFullSubscriptionWithCacheJson(input, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct{ Rules []subscription.ParsedRule }
	if err = json.Unmarshal([]byte(data), &parsed); err != nil || len(parsed.Rules) != len(cases) {
		t.Fatalf("lost rules %v %v", err, parsed.Rules)
	}
	if !parsed.Rules[4].Invert || parsed.Rules[1].Network != "udp" || parsed.Rules[3].SourceIpCidrs == "" || parsed.Rules[7].ProcessNames == "" {
		t.Fatal("missing constraints")
	}
	const request = `{"activeProfileId":1,"activeGroupId":1,"profiles":[{"id":1,"groupId":1,"name":"test","config":{"protocol":"HTTP","server":"127.0.0.1","serverPort":1}}],"policyGroupsEnabled":true,"policyGroups":[{"tag":"Pool","type":"selector","memberRefs":["node:1"]}],"outboundMode":"RULE","ruleOutbounds":["direct"]}`
	compiled, err := CompileTopologyJson(request)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HACBOX_ANDROID_E2E") != "1" {
		return
	}
	files := map[string]string{"input": data, "topology": compiled}
	for _, mode := range []string{"disabled", "missing"} {
		req := strings.Replace(request, `"ruleOutbounds":["direct"]`, `"ruleOutbounds":["pg:Lost"]`, 1)
		req = strings.Replace(req, `"memberRefs":["node:1"]`, `"memberRefs":["direct","node:1"],"selected":"direct"`, 1)
		if mode == "disabled" {
			req = strings.Replace(req, `"policyGroupsEnabled":true`, `"policyGroupsEnabled":false`, 1)
		}
		files[mode], err = CompileTopologyJson(req)
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		if err = os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wrapper := "./gradlew"
	if runtime.GOOS == "windows" {
		wrapper = "gradlew.bat"
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), filepath.Join(root, wrapper), "--offline", "--console=plain", "--max-workers=3", ":app:testDebugUnitTest", "--tests", "*RoutingRegressionTest", "--rerun")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HACBOX_ROUTING_FIXTURES="+dir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("JVM fixtures: %v\n%s", err, output)
	}
	for _, mode := range []string{"disabled", "missing", "alias", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, mode+"-runtime.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err = CheckConfig(string(raw)); err != nil {
				t.Fatal(err)
			}
			checkMobileRoute(t, raw, mode == "legacy", mode == "legacy")
		})
	}
	for i, tc := range cases {
		for _, mode := range []string{"vpn", "single", "multi"} {
			t.Run(mode+"-"+tc.name, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%s-%d.json", mode, i)))
				if err != nil {
					t.Fatal(err)
				}
				if err = CheckConfig(string(raw)); err != nil {
					t.Fatal(err)
				}
				if mode != "vpn" {
					checkMobileRoute(t, raw, tc.direct, mode == "single" || tc.name == "exact")
				}
			})
		}
	}
}

// Replace only endpoints. No OS proxy, Android VPN, external DNS or upstream service.
func checkMobileRoute(t *testing.T, raw []byte, direct, localDNS bool) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "DIRECT")
		w.(http.Flusher).Flush()
		<-done
	}))
	defer target.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" {
			t.Errorf("unexpected method %s", r.Method)
			return
		}
		c, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\n\r\n")
		if _, err = http.ReadRequest(buf.Reader); err != nil {
			return
		}
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\nPROXY!")
		<-done
	}))
	defer upstream.Close()
	defer close(done)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	for _, in := range doc["inbounds"].([]any) {
		in.(map[string]any)["listen_port"] = port
	}
	for _, v := range doc["outbounds"].([]any) {
		ob := v.(map[string]any)
		if ob["type"] == "http" {
			ob["server_port"] = upstream.Listener.Addr().(*net.TCPAddr).Port
		}
	}
	servers := doc["dns"].(map[string]any)["servers"].([]any)
	for i, v := range servers {
		tag := v.(map[string]any)["tag"]
		ip := "127.0.0.1"
		if tag == "dns-remote" {
			ip = "127.0.0.2"
		}
		servers[i] = map[string]any{"type": "hosts", "tag": tag, "predefined": map[string]string{"route.example": ip}}
	}
	modified, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err = Start(string(modified), -1, nil); err != nil {
		t.Fatal(err)
	}
	defer Stop()
	ips, err := service.FromContext[adapter.DNSRouter](mainCtx).Lookup(t.Context(), "route.example", adapter.DNSQueryOptions{})
	if err != nil || len(ips) != 1 || (ips[0].String() == "127.0.0.1") != localDNS {
		t.Fatalf("unexpected DNS path %v %v", ips, err)
	}
	proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 4 * time.Second}
	resp, err := client.Get(strings.Replace(target.URL, "127.0.0.1", "route.example", 1))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 6)
	if _, err = io.ReadFull(resp.Body, buf); err != nil {
		t.Fatal(err)
	}
	want := "PROXY!"
	if direct {
		want = "DIRECT"
	}
	if string(buf) != want {
		t.Fatalf("got %s, want %s", buf, want)
	}
	var conns []ConnectionSnapshot
	if err = json.Unmarshal([]byte(GetConnectionsJson()), &conns); err != nil || len(conns) != 1 || conns[0].IsDirect != direct || conns[0].Rule == "" {
		t.Fatalf("tracker: %+v %v", conns, err)
	}
	var stats CoreStats
	if err = json.Unmarshal([]byte(GetStatsJson()), &stats); err != nil || (stats.DirectDownlinkTotal > 0) != direct || (stats.ProxyDownlinkTotal > 0) == direct {
		t.Fatalf("stats: %+v %v", stats, err)
	}
}

func TestMobileTemplateRules(t *testing.T) {
	const modern = `{"outbounds":[{"type":"http","tag":"exit","server":"127.0.0.1","server_port":1},{"type":"direct","tag":"local"}],"route":{"rules":[
		{"clash_mode":"Global","outbound":"exit"},{"clash_mode":"Direct","outbound":"local"},
		{"action":"sniff"},{"protocol":["quic","bittorrent"],"action":"reject"},
		{"domain":"safe.example","outbound":"local"},
		{"type":"logical","mode":"or","rules":[{"ip_version":4},{"network":"udp"}],"outbound":"exit"}
	],"final":"exit"}}`
	if err := CheckConfig(modern); err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(modern, `"outbounds":[`, `"outbounds":[{"type":"dns","tag":"dns-out"},`, 1)
	legacy = strings.Replace(legacy, `"rules":[`, `"rules":[{"protocol":"dns","outbound":"dns-out"},`, 1)
	for _, input := range []string{modern, legacy} {
		data, err := ParseFullSubscriptionWithCacheJson(input, 0, "", "")
		var b subscription.ParsedBundle
		if err != nil || json.Unmarshal([]byte(data), &b) != nil || len(b.Rules) != 2 || b.Rules[0].Protocols != "quic,bittorrent" ||
			b.Rules[0].Outbound != "REJECT" || b.Rules[1].Outbound != "DIRECT" || len(b.Warnings) != 1 {
			t.Fatalf("template import failed: %v rules=%+v warnings=%v", err, b.Rules, b.Warnings)
		}
	}
}

func TestMobileUnsupportedRouteSelectorOrder(t *testing.T) {
	const template = `{"outbounds":[{"type":"http","tag":"exit","server":"127.0.0.1","server_port":1},
		{"type":"direct","tag":"local"},{"type":"selector","tag":"Main","outbounds":["exit"]},
		{"type":"selector","tag":"Choice","outbounds":["exit","local"]},
		{"type":"selector","tag":"FINAL","outbounds":["Choice"]}],
		"route":{"rules":[%s]%s}}`
	const unknown = `{"ip_version":4,"action":"reject"}`
	const choice = `{"domain":"private.example","outbound":"Choice"}`
	const exit = `,"final":"exit"`
	for _, tc := range []struct {
		rules, final string
		unsafe       bool
	}{
		{unknown, "", true},
		{unknown + "," + choice, exit, true},
		{choice + "," + unknown, exit, false},
		{unknown, exit, false},
	} {
		input := fmt.Sprintf(template, tc.rules, tc.final)
		if err := CheckConfig(input); err != nil {
			t.Fatal(err)
		}
		_, err := ParseFullSubscriptionWithCacheJson(input, 0, "", "")
		if (err != nil) != tc.unsafe || err != nil && !strings.Contains(err.Error(), "rule #1") {
			t.Fatalf("unexpected result for %+v: %v", tc, err)
		}
	}
}

func TestMobileUnsupportedRouteWithDirectFinal(t *testing.T) {
	const input = `{"outbounds":[{"type":"http","tag":"exit","server":"127.0.0.1","server_port":1},{"type":"direct","tag":"local"}],"route":{"rules":[{"domain":"protected.example","ip_version":4,"action":"reject"}],"final":"local"}}`
	if err := CheckConfig(input); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseFullSubscriptionWithCacheJson(input, 0, "", ""); err == nil {
		t.Fatal("lost a reject rule before a direct final")
	}
	exception := strings.Replace(input, `"action":"reject"`, `"outbound":"local"`, 1)
	exception = strings.Replace(exception, `"final":"local"`, `"final":"exit"`, 1)
	encoded, err := ParseFullSubscriptionJson(exception)
	var bundle subscription.ParsedBundle
	if err != nil || json.Unmarshal([]byte(encoded), &bundle) != nil || len(bundle.Warnings) == 0 || len(bundle.Rules) != 0 || bundle.FinalOutbound != "exit" {
		t.Fatalf("unsupported direct exception was not isolated: %v", err)
	}
	if nodes, err := ParseGroupNodesJson(input); err != nil || nodes == "[]" {
		t.Fatalf("unrelated node import failed: %v", err)
	}
}
