//go:build windows

package sysproxy

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

func readPlatformExternalProxy(userSID string) (server, bypass string, ok bool) {
	sid := strings.TrimSpace(userSID)
	root, key := registry.CURRENT_USER, internetSettingsPath
	if sid != "" {
		// A service must never substitute its own HKCU for the requesting user.
		root, key = registry.USERS, sid+`\`+internetSettingsPath
	}
	k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
	if err != nil {
		return "", "", false
	}
	defer k.Close()
	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return "", "", false
	}
	server, _, _ = k.GetStringValue("ProxyServer")
	bypass, _, _ = k.GetStringValue("ProxyOverride")
	return server, bypass, strings.TrimSpace(server) != ""
}
