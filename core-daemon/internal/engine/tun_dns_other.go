//go:build !linux

package engine

import "github.com/sagernet/sing-box/option"

func RecoverServiceTunDNS() {}

func installTunDNS(_ []option.Inbound) (func(), error) {
	return nil, nil
}
