package topology

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"
	"strings"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
)

const (
	smartMaxAWGCount              = 128
	smartMaxAWGPaddingOrJunkBytes = 8192
	smartMaxAWGHandshakeJunkBytes = 256 * 1024
)

func validateAmneziaOptions(amnezia map[string]string) error {
	if len(amnezia) == 0 {
		return errors.New("missing AmneziaWG options")
	}
	seen := make(map[string]struct{}, len(amnezia))
	var jc, jmin, jmax uint64
	for rawKey, value := range amnezia {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if _, dup := seen[key]; dup {
			return errors.New("duplicate AmneziaWG option")
		}
		if strings.ContainsAny(value, "\r\n\x00") || len(value) > 4096 || value == "" {
			return errors.New("invalid AmneziaWG option value")
		}
		switch key {
		case "jc", "jmin", "jmax", "s1", "s2", "s3", "s4":
			n, err := strconv.ParseUint(value, 10, 16)
			if err != nil || n > smartMaxAWGPaddingOrJunkBytes || (key == "jc" && n > smartMaxAWGCount) {
				return errors.New("invalid AmneziaWG integer option")
			}
			switch key {
			case "jc":
				jc = n
			case "jmin":
				jmin = n
			case "jmax":
				jmax = n
			}
		case "h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5":
		default:
			return errors.New("unsupported AmneziaWG option")
		}
		seen[key] = struct{}{}
	}
	if jmin > jmax {
		return errors.New("invalid AmneziaWG jmin exceeds jmax")
	}
	if jc*jmax > smartMaxAWGHandshakeJunkBytes {
		return errors.New("AmneziaWG junk packet budget exceeded")
	}
	return nil
}

// Endpoints are constructed eagerly by sing-box. Reject invalid candidates
// before adding them to the shared graph, without starting any VPN or dialer.
func validateSmartEndpoint(c ProxyConfig, ep map[string]any) error {
	if strings.TrimSpace(c.Server) == "" || c.ServerPort > 65535 || (c.ServerPort <= 0 && ep["type"] != "openvpn-client") {
		return errors.New("invalid endpoint address")
	}
	if ep["type"] == "wireguard" || ep["type"] == "amneziawg" {
		for i, key := range []string{c.WgPrivateKey, c.WgPeerPublicKey, c.WgPreSharedKey} {
			if i == 2 && key == "" {
				continue
			}
			decoded, err := base64.StdEncoding.DecodeString(key)
			if err != nil || len(decoded) != 32 {
				return errors.New("invalid WireGuard key")
			}
		}
		// Only a three-byte value is emitted by BuildWireGuardEndpoint.
		if len(c.WgReserved) == 3 {
			if len(c.WgAmnezia) != 0 {
				return errors.New("reserved bytes conflict with AmneziaWG")
			}
			for _, v := range c.WgReserved {
				if v < 0 || v > 255 {
					return errors.New("invalid WireGuard reserved byte")
				}
			}
		}
		seenAddr := make(map[netip.Addr]struct{}, len(c.WgLocalAddresses))
		for _, addr := range c.WgLocalAddresses {
			prefix, err := netip.ParsePrefix(addr)
			if err != nil {
				return err
			}
			if _, dup := seenAddr[prefix.Addr()]; dup {
				return errors.New("duplicate WireGuard local address")
			}
			seenAddr[prefix.Addr()] = struct{}{}
		}
		if ep["type"] == "amneziawg" {
			if err := validateAmneziaOptions(c.WgAmnezia); err != nil {
				return err
			}
		}
		return nil
	}
	// Use the locked OpenVPN/OpenConnect constructors for certificate,
	// authentication and mode constraints. No Start, no network traffic.
	ctx, cancel := context.WithCancel(include.Context(context.Background()))
	defer cancel()
	probe := make(map[string]any, len(ep))
	for k, v := range ep {
		if k != "detour" {
			probe[k] = v
		}
	}
	raw, err := json.Marshal(map[string]any{"endpoints": []any{probe}, "log": map[string]any{"disabled": true}})
	if err != nil {
		return err
	}
	opts, err := singjson.UnmarshalExtendedContext[option.Options](ctx, raw)
	if err != nil {
		return err
	}
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		return err
	}
	_ = instance.Close()
	return nil
}
