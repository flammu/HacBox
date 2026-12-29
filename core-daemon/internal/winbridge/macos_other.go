//go:build !darwin

package winbridge

// MacOSStatus is only relevant to the macOS host.
func MacOSStatus(string) (bool, bool, bool) { return false, false, false }

// RefreshMacOSStatus forces a permission check after a user action.
func RefreshMacOSStatus(string) bool { return false }
