package topology_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	runtime "github.com/hacrubin/hacbox/core-shared/runtime"
	"github.com/hacrubin/hacbox/core-shared/topology"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

func TestSmartTopology(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	cfg.Active = true
	cfg.ActiveGroupID = 1
	nodes := sampleProfiles()[:2]
	nodes[0].Config.DetourRef = "node:1"
	nodes[1].Config.Server = "127.0.0.1"
	nodes[1].Config.ServerPort = 1
	for i, kind := range []string{"CUSTOM", "SHADOWTLS", "unknown", "HTTP", "SOCKS5"} {
		p := nodes[1]
		p.ID = int64(3 + i)
		p.Config.Protocol = kind
		p.Protocol = kind
		if i == 3 {
			p.Name = "剩余流量"
		}
		if i == 4 {
			p.GroupID = 2
		}
		nodes = append(nodes, p)
	}
	req := topology.CompileRequest{ActiveGroupID: 1, ActiveProfileID: 2, Profiles: nodes, Smart: &cfg, RuleOutbounds: []string{"node:2"}, DefaultUrlTestUrl: "http://127.0.0.1:1/"}
	res, err := topology.Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outbounds) != 2 || res.PrimaryTag != "proxy" || res.RuleOutboundMap["node:2"] != "node_2" || len(res.Warnings) < 2 {
		t.Fatalf("bad result: %+v", res)
	}
	inst, ctx, cancel := validateWithSingBox(t, res)
	defer cancel()
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	proxy, _ := inst.Outbound().Outbound("proxy")
	if _, ok := proxy.(adapter.OutboundGroup); ok {
		t.Fatal("router would bypass smart dialer")
	}
	groups := runtime.SnapshotGroups(inst, ctx)
	if len(groups) != 1 || groups[0].Resolved != "node_2" || groups[0].Type != "smart" {
		t.Fatalf("groups: %+v", groups)
	}
	if id, direct := runtime.TrafficRoute(proxy, "tcp", 2); id != 0 || direct {
		t.Fatal("attributed to fallback")
	}
	cfg.IncludeRegex = "no-match"
	if _, err := topology.Compile(req); err == nil {
		t.Fatal("empty pool accepted")
	}
	cfg.IncludeRegex = "["
	if _, err := topology.Compile(req); err == nil {
		t.Fatal("invalid regex accepted")
	}
	req.OutboundMode = "DIRECT"
	if res, err := topology.Compile(req); err != nil || res.PrimaryTag != "direct" {
		t.Fatal("direct mode not isolated")
	}
}

// The reserved target exists only inside this CONNECT tunnel. A direct dial cannot pass.
func TestSmartDialThroughCompiledHTTPProxy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "smart.invalid:443" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		c, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		fmt.Fprint(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
		b := make([]byte, 4)
		if _, err = io.ReadFull(rw, b); err == nil && string(b) == "ping" {
			fmt.Fprint(c, "pong")
		}
	}))
	defer server.Close()
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled, cfg.Active, cfg.ActiveGroupID = true, true, 1
	profile := topology.ProfileInput{ID: 1, GroupID: 1, Name: "test", Protocol: "HTTP", Config: topology.ProxyConfig{
		Protocol: "HTTP", Server: "127.0.0.1", ServerPort: server.Listener.Addr().(*net.TCPAddr).Port,
	}}
	result, err := topology.Compile(topology.CompileRequest{ActiveGroupID: 1, ActiveProfileID: 1, Profiles: []topology.ProfileInput{profile}, Smart: &cfg, DefaultUrlTestUrl: "http://127.0.0.1:1/"})
	if err != nil {
		t.Fatal(err)
	}
	inst, ctx, cancel := validateWithSingBox(t, result)
	defer cancel()
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	smart, _ := inst.Outbound().Outbound("proxy")
	dialCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	conn, err := smart.DialContext(dialCtx, "tcp", M.ParseSocksaddr("smart.invalid:443"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 4)
	if _, err := io.ReadFull(conn, response); err != nil || string(response) != "pong" {
		t.Fatalf("missing proxy response: %q %v", response, err)
	}
}

func TestSmartEffectiveEndpointValidation(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	var nodes []topology.ProfileInput
	for i, protocol := range []string{"SSH", "MASQUE", "HTTP"} {
		p := topology.ProfileInput{ID: int64(i + 1), GroupID: 1, Protocol: protocol, Name: protocol,
			Config: topology.ProxyConfig{Protocol: protocol, Server: "server.invalid"}}
		if protocol == "HTTP" {
			p.Config.ServerDns = "https://resolver.invalid/dns-query"
		}
		nodes = append(nodes, p)
	}
	res, err := topology.Compile(topology.CompileRequest{ActiveGroupID: 1, Profiles: nodes, Smart: &cfg})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outbounds) != 3 || len(res.NodeDnsServers) != 0 || len(res.Warnings) == 0 {
		t.Fatal("lost default ports or retained an invalid node's DNS resolver")
	}
}

func TestSmartServerFirstShadowsocks(t *testing.T) {
	listen := func() net.Listener {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		return l
	}
	backend := listen()
	proxyPort := listen()
	port := proxyPort.Addr().(*net.TCPAddr).Port
	proxyPort.Close()
	ctx, cancel := newTestBoxContext(t)
	defer cancel()
	secret := fmt.Sprintf("loopback-%d", port)
	raw := fmt.Sprintf(`{"inbounds":[{"type":"shadowsocks","listen":"127.0.0.1","listen_port":%d,"method":"aes-128-gcm","password":%q}],"outbounds":[{"type":"direct","tag":"direct"}]}`, port, secret)
	opts, err := singjson.UnmarshalExtendedContext[option.Options](ctx, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	server, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		c, err := backend.Accept()
		if err == nil {
			defer c.Close()
			_, _ = io.WriteString(c, "SSH-2.0-local\r\n")
		}
	}()
	p := topology.ProfileInput{ID: 1, GroupID: 1, Protocol: "SHADOWSOCKS", Name: "test",
		Config: topology.ProxyConfig{Protocol: "SHADOWSOCKS", Server: "127.0.0.1", ServerPort: port, Method: "aes-128-gcm", Password: secret}}
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	result, err := topology.Compile(topology.CompileRequest{ActiveGroupID: 1, ActiveProfileID: 1, Profiles: []topology.ProfileInput{p}, Smart: &cfg, DefaultUrlTestUrl: "http://127.0.0.1:1/"})
	if err != nil {
		t.Fatal(err)
	}
	inst, clientCtx, stop := validateWithSingBox(t, result)
	defer stop()
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	smart, _ := inst.Outbound().Outbound("proxy")
	conn, err := smart.DialContext(clientCtx, "tcp", M.ParseSocksaddr(backend.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if !N.NeedHandshakeForWrite(conn) {
		t.Fatal("hidden early handshake")
	}
	if _, err = conn.Write(nil); err != nil {
		t.Fatal(err)
	}
	banner := make([]byte, len("SSH-2.0-local\r\n"))
	if _, err = io.ReadFull(conn, banner); err != nil || string(banner) != "SSH-2.0-local\r\n" {
		t.Fatal("missing server-first response", err)
	}
}

func TestSmartBadEndpointIsLocal(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	var nodes []topology.ProfileInput
	for i, proto := range []string{"HTTP", "WIREGUARD", "OPENVPN", "OPENCONNECT"} {
		p := topology.ProfileInput{ID: int64(i + 1), GroupID: 1, Protocol: proto, Name: proto, Config: topology.ProxyConfig{
			Protocol: proto, Server: "127.0.0.1", ServerPort: 1, WgPrivateKey: "!", OvpnMode: "static_key", OcFlavor: "unsupported"}}
		nodes = append(nodes, p)
	}
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	badReserved := nodes[1]
	badReserved.ID = 5
	badReserved.Config.WgPrivateKey, badReserved.Config.WgPeerPublicKey = key, key
	badReserved.Config.WgReserved = []int{1, 2, 256}
	nodes = append(nodes, badReserved)
	req := topology.CompileRequest{ActiveGroupID: 1, Profiles: nodes, Smart: &cfg, DefaultUrlTestUrl: "http://127.0.0.1:1/"}
	res, err := topology.Compile(req)
	if err != nil || len(res.Warnings) != len(nodes)-1 || len(res.Endpoints) != 0 {
		t.Fatalf("invalid endpoint accepted or valid peer lost: %v", err)
	}
	inst, _, cancel := validateWithSingBox(t, res)
	defer cancel()
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	inst.Close()
	req.Profiles = nodes[1:]
	if _, err := topology.Compile(req); err == nil {
		t.Fatal("empty pool must fail closed")
	}
	req.Profiles = []topology.ProfileInput{{ID: 1, GroupID: 1, Protocol: "MIERU", Config: topology.ProxyConfig{Server: "127.0.0.1", MieruPortRange: "3000-4000"}}}
	if _, err := topology.Compile(req); err != nil {
		t.Fatal(err)
	}
}
