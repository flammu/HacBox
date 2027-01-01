//go:build with_openvpn && with_openconnect

package topology_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/hacrubin/hacbox/core-shared/topology"
)

func TestSmartValidVPNEndpoints(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	for _, proto := range []string{"OPENCONNECT", "OPENVPN"} {
		t.Run(proto, func(t *testing.T) {
			profile := topology.ProfileInput{ID: 1, GroupID: 1, Name: proto, Protocol: proto, Config: topology.ProxyConfig{
				Protocol: proto, Server: "gateway.invalid", ServerPort: 443, Username: "sample", Password: t.Name(),
				OcFlavor: "anyconnect", OvpnPeerFingerprints: []string{strings.Repeat("aa:", 31) + "aa"},
			}}
			res, err := topology.Compile(topology.CompileRequest{ActiveGroupID: 1, Profiles: []topology.ProfileInput{profile}, Smart: &cfg})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Endpoints) != 1 {
				t.Fatal("valid endpoint lost")
			}
			inst, _, cancel := validateWithSingBox(t, res)
			defer cancel()
			inst.Close()
		})
	}
}

func TestSmartDetouredVPNEndpoints(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	detourHop := topology.ProfileInput{
		ID: 1, GroupID: 2, Name: "hop", Protocol: "SOCKS5",
		Config: topology.ProxyConfig{Protocol: "SOCKS5", Server: "127.0.0.1", ServerPort: 1080},
	}
	for _, proto := range []string{"OPENCONNECT", "OPENVPN"} {
		t.Run(proto, func(t *testing.T) {
			profile := topology.ProfileInput{ID: 2, GroupID: 1, Name: proto + "-detour", Protocol: proto, Config: topology.ProxyConfig{
				Protocol: proto, Server: "gateway.invalid", ServerPort: 443, Username: "sample", Password: t.Name(),
				OcFlavor: "anyconnect", OvpnPeerFingerprints: []string{strings.Repeat("aa:", 31) + "aa"},
				DetourRef: "node:1",
			}}
			res, err := topology.Compile(topology.CompileRequest{
				ActiveGroupID: 1,
				Profiles:      []topology.ProfileInput{detourHop, profile},
				Smart:         &cfg,
			})
			if err != nil {
				t.Fatalf("detoured %s rejected: %v", proto, err)
			}
			if len(res.Warnings) != 0 || len(res.Endpoints) != 1 || res.Endpoints[0]["detour"] != "node_1" {
				t.Fatalf("unexpected detoured %s result: warnings=%v endpoints=%+v", proto, res.Warnings, res.Endpoints)
			}
			inst, _, cancel := validateWithSingBox(t, res)
			defer cancel()
			inst.Close()
		})
	}
}

func TestSmartMalformedAmneziaWGSkipped(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	baseCfg := func(awg map[string]string) topology.ProxyConfig {
		return topology.ProxyConfig{
			Protocol:         "WIREGUARD",
			Server:           "198.51.100.1",
			ServerPort:       51820,
			WgPrivateKey:     key,
			WgPeerPublicKey:  key,
			WgLocalAddresses: []string{"10.0.0.2/32"},
			WgAmnezia:        awg,
		}
	}
	profiles := []topology.ProfileInput{
		{ID: 1, GroupID: 1, Name: "valid-awg", Protocol: "WIREGUARD", Config: baseCfg(map[string]string{"jc": "4", "jmin": "10", "jmax": "50", "s1": "15", "s3": "5", "h1": "1024-1200"})},
		{ID: 2, GroupID: 1, Name: "valid-wg", Protocol: "WIREGUARD", Config: baseCfg(nil)},
	}
	badOptions := []map[string]string{
		{"jc": "129", "jmin": "10", "jmax": "20"},
		{"jc": "1", "jmin": "100", "jmax": "50"},
		{"jc": "128", "jmin": "10", "jmax": "4096"},
		{"jc": "1", "jmin": "10", "jmax": "8193"},
		{"private_key": "bad"},
		{"Jc": "4", "jc": "5"},
		{"s4": "-1"},
		{"h1": "1\nlisten_port=10000"},
	}
	for i, opts := range badOptions {
		profiles = append(profiles, topology.ProfileInput{
			ID: int64(10 + i), GroupID: 1, Name: "bad-awg", Protocol: "WIREGUARD", Config: baseCfg(opts),
		})
	}
	res, err := topology.Compile(topology.CompileRequest{
		ActiveGroupID: 1, Profiles: profiles, Smart: &cfg, DefaultUrlTestUrl: "http://127.0.0.1:1/",
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if len(res.Endpoints) != 2 || len(res.Warnings) != len(badOptions) {
		t.Fatalf("expected 2 valid endpoints and %d warnings, got endpoints=%d warnings=%v", len(badOptions), len(res.Endpoints), res.Warnings)
	}
	inst, _, cancel := validateWithSingBox(t, res)
	defer cancel()
	inst.Close()
}

func TestSmartDuplicateWireGuardLocalAddressSkipped(t *testing.T) {
	cfg := topology.DefaultSmartConfig()
	cfg.Enabled = true
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	mkWG := func(id int64, addrs []string, awg map[string]string) topology.ProfileInput {
		return topology.ProfileInput{
			ID: id, GroupID: 1, Name: "wg", Protocol: "WIREGUARD",
			Config: topology.ProxyConfig{
				Protocol:         "WIREGUARD",
				Server:           "198.51.100.2",
				ServerPort:       51820,
				WgPrivateKey:     key,
				WgPeerPublicKey:  key,
				WgLocalAddresses: addrs,
				WgAmnezia:        awg,
			},
		}
	}
	valid := mkWG(1, []string{"10.0.0.2/32", "fd00::2/128"}, nil)
	bad := []topology.ProfileInput{
		mkWG(2, []string{"10.0.0.2/32", "10.0.0.2/32"}, nil),
		mkWG(3, []string{"10.0.0.2/32", "10.0.0.2/24"}, nil),
		mkWG(4, []string{"fd00::1/128", "fd00:0::1/64"}, nil),
		mkWG(5, []string{"not-a-cidr"}, nil),
		mkWG(6, []string{"10.0.0.3/32", "10.0.0.3/24"}, map[string]string{"jc": "3", "jmin": "10", "jmax": "20"}),
	}
	profiles := append([]topology.ProfileInput{valid}, bad...)
	res, err := topology.Compile(topology.CompileRequest{
		ActiveGroupID: 1, Profiles: profiles, Smart: &cfg, DefaultUrlTestUrl: "http://127.0.0.1:1/",
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if len(res.Endpoints) != 1 || len(res.Warnings) != len(bad) {
		t.Fatalf("expected 1 valid endpoint and %d warnings, got endpoints=%d warnings=%v", len(bad), len(res.Endpoints), res.Warnings)
	}
	inst, _, cancel := validateWithSingBox(t, res)
	defer cancel()
	inst.Close()

	if _, err := topology.Compile(topology.CompileRequest{
		ActiveGroupID: 1, Profiles: bad, Smart: &cfg, DefaultUrlTestUrl: "http://127.0.0.1:1/",
	}); err == nil {
		t.Fatal("duplicate/invalid WireGuard local_address pool must fail closed")
	}
}
