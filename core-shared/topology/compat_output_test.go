package topology

import "testing"

func TestTLSAndOpenVPNModeFields(t *testing.T) {
	for _, p := range []string{"NAIVE", "TUIC", "HYSTERIA", "VMESS", "VLESS", "TROJAN"} {
		cfg := ProxyConfig{Transport: "quic", TlsEnabled: true, UtlsFingerprint: "chrome"}
		ob := BuildProxyOutbound(cfg, p, "proxy", "", "", "")
		if tls, _ := ob["tls"].(map[string]any); tls["utls"] != nil {
			t.Fatal(p)
		}
	}
	for _, mode := range []string{"static_key", "tls"} {
		ep := BuildOpenVPNEndpoint(ProxyConfig{OvpnMode: mode, OvpnCipher: "AES-128-CBC", OvpnDataCiphers: []string{"AES-128-GCM"}, Username: "fixture", Password: "fixture"}, "proxy", "")
		if mode == "tls" && ep["cipher"] != nil || mode == "static_key" && (ep["username"] != nil || ep["data_ciphers"] != nil) {
			t.Fatal(mode)
		}
	}
}
func TestWrappedLookaheadAlternatives(t *testing.T) {
	f, err := CompileFilterRegex("((?=.*east).*|(?=.*west).*)")
	if err != nil || !f.MatchString("west") || f.MatchString("south") {
		t.Fatal(err)
	}
}

func TestDeletedDetourCannotDialDirect(t *testing.T) {
	req := CompileRequest{ActiveProfileID: 7, ActiveGroupID: 1, OutboundMode: "RULE", Profiles: []ProfileInput{
		{ID: 7, GroupID: 1, Name: "exit", Protocol: "SOCKS5", Config: ProxyConfig{Protocol: "SOCKS5", Server: "exit.example", ServerPort: 1080, DetourRef: "block"}},
	}}
	result, err := Compile(req)
	if err != nil {
		t.Fatal(err)
	}
	blocked, detoured := false, false
	for _, ob := range result.Outbounds {
		if ob["tag"] == "block" && ob["type"] == "block" {
			blocked = true
		}
		if ob["tag"] == "proxy" && ob["detour"] == "block" {
			detoured = true
		}
	}
	if !blocked || !detoured {
		t.Fatal(result.Outbounds)
	}
}
