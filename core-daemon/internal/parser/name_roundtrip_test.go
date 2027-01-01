package parser

import (
	"strings"
	"testing"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
)

func TestShareNameWithRuntimeDNS(t *testing.T) {
	c := model.ProxyConfig{Protocol: model.ProtocolHTTP, Server: "node.example", ServerPort: 8080, ServerDns: "local", ServerDnsFallbacks: []string{"dns.example"}}
	link := ExportShareLink("A + B", c)
	p, ok := ParseShareLink(link)
	if !ok || p.Name != "A + B" || !strings.Contains(link, "%20") {
		t.Fatal("fragment or DNS hints broke round trip")
	}
}

func TestTUICShareRetainsEarlyDataAndALPN(t *testing.T) {
	p, ok := ParseShareLink("tuic://demo:fixture@node.example:443?reduce_rtt=1&alpn=h3&sni=node.example")
	if !ok {
		t.Fatal("TUIC parse")
	}
	node, ok := ParseShareLink(ExportShareLink("test", p.Config))
	if !ok || !node.Config.ZeroRttHandshake || strings.Join(node.Config.Alpn, ",") != "h3" {
		t.Fatal("TUIC lost handshake options")
	}
}

func TestTransportOptionRoundTrip(t *testing.T) {
	for _, line := range []string{
		"https://node.example:8443?sni=edge.example&insecure=1",
		"hysteria2://demo@node.example:443?upmbps=21&downmbps=37",
		"anytls://demo@node.example:443?pbk=fixture&sid=abcd&fp=chrome",
		"juicity://demo:fixture@node.example:443?alpn=h3",
		"tt://demo:fixture@node.example:443?alpn=h2",
		"masque://node.example:443?alpn=h3",
	} {
		src, ok := ParseShareLink(line)
		if !ok {
			t.Errorf("parse %s", line)
			continue
		}
		link := ExportShareLink("test", src.Config)
		got, ok := ParseShareLink(link)
		if !ok {
			t.Errorf("export %s", line)
			continue
		}
		c := got.Config
		scheme, _, _ := strings.Cut(line, ":")
		switch scheme {
		case "https":
			ok = c.Sni == "edge.example" && c.AllowInsecure
		case "hysteria2":
			ok = c.UpMbps == 21 && c.DownMbps == 37
		case "anytls":
			ok = c.RealityEnabled && c.RealityPublicKey == "fixture" && c.RealityShortId == "abcd"
		case "tt":
			ok = len(c.Alpn) == 1 && c.Alpn[0] == "h2"
		default:
			ok = len(c.Alpn) == 1 && c.Alpn[0] == "h3"
		}
		if !ok {
			t.Errorf("lost transport fields: %s", line)
		}
	}
	if _, ok := ParseShareLink("https://node.example:443?sni=host.example&token=fixture"); ok {
		t.Fatal("classified subscription as proxy")
	}
}

func TestXTLSSettings(t *testing.T) {
	rows := ParseSubscriptionContent(`{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"relay.example","port":443,"users":[{"id":"demo"}]}]},"streamSettings":{"security":"xtls","xtlsSettings":{"serverName":"edge.example","fingerprint":"chrome","alpn":["h2"]}}}]}`)
	if len(rows) != 1 || !rows[0].Config.TlsEnabled || rows[0].Config.Sni != "edge.example" || rows[0].Config.UtlsFingerprint != "chrome" || len(rows[0].Config.Alpn) != 1 {
		t.Fatal("missing XTLS settings")
	}
}
