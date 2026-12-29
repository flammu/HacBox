//go:build darwin && cgo

package sysproxy

import "testing"

// Always read-only. Exercise the SystemConfiguration/JSON bridge on a real Mac.
func TestMacNativeProxyReads(t *testing.T) {
	if _, err := macReadServices(); err != nil {
		t.Fatal(err)
	}
	if _, err := macReadEffective(); err != nil {
		t.Fatal(err)
	}
}
