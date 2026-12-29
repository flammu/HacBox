package winbridge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const extensionID = "com.hacrubin.hacbox.transparent"

type macStatus struct{ packaged, installed, available bool }
type statusCache struct {
	sync.Mutex
	path    string
	expires time.Time
	value   macStatus
}

var extensionStatus statusCache

// Only the signed bundle can host this provider. Never search PATH or run an
// executable adjacent to an unbundled developer build.
func macHost(core string) string {
	if os.Getenv("HACBOX_ISOLATED_DESKTOP") == "1" {
		return ""
	}
	exe, err := os.Executable()
	if err != nil || exe != core {
		return ""
	}
	bin := filepath.Dir(core)
	contents := filepath.Dir(bin)
	if !filepath.IsAbs(core) || filepath.Base(core) != "hacbox-core" || filepath.Base(bin) != "MacOS" ||
		filepath.Base(contents) != "Contents" || filepath.Ext(filepath.Dir(contents)) != ".app" {
		return ""
	}
	provider := filepath.Join(contents, "Library", "SystemExtensions", extensionID+".systemextension", "Contents", "MacOS", extensionID)
	if info, err := os.Stat(provider); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return filepath.Join(bin, "HacBox")
}

func queryMacStatus(core string) macStatus {
	host := macHost(core)
	if host == "" {
		return macStatus{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	err := exec.CommandContext(ctx, host, "--macos-transparent", "status").Run()
	var failure *exec.ExitError
	if err == nil {
		return macStatusFromExit(0)
	}
	if errors.As(err, &failure) {
		return macStatusFromExit(failure.ExitCode())
	}
	return macStatus{}
}

func macStatusFromExit(code int) macStatus {
	switch code {
	case 0:
		return macStatus{packaged: true, installed: true, available: true}
	case 3:
		return macStatus{packaged: true}
	case 4:
		return macStatus{packaged: true, installed: true}
	default:
		return macStatus{}
	}
}

func (c *statusCache) get(core string, force bool, query func(string) macStatus) macStatus {
	if os.Getenv("HACBOX_ISOLATED_DESKTOP") == "1" {
		return macStatus{}
	}
	c.Lock()
	defer c.Unlock()
	if force || c.path != core || time.Now().After(c.expires) {
		c.value = query(core)
		c.path = core
		c.expires = time.Now().Add(30 * time.Second)
	}
	return c.value
}

// MacOSStatus takes one snapshot so that an approval change cannot split
// the three flags across consecutive reads.
func MacOSStatus(core string) (packaged, installed, available bool) {
	s := extensionStatus.get(core, false, queryMacStatus)
	return s.packaged, s.installed, s.available
}

// Available is a bounded read-only query, shared by status polls.
func Available(core string) bool { return extensionStatus.get(core, false, queryMacStatus).available }

// RefreshMacOSStatus forces a new check after installation or removal.
func RefreshMacOSStatus(core string) bool {
	return extensionStatus.get(core, true, queryMacStatus).available
}
