//go:build !windows && !linux

package sysproxy

func readPlatformExternalProxy(_ string) (server, bypass string, ok bool) {
	return "", "", false
}
