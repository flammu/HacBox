//go:build cgo

// launchd supplies the approved user's UID and the exact core cdhash from a
// root-owned job. Only that local core may request a TUN lease.
package main

/*
#cgo CFLAGS: -fobjc-arc -fblocks -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Foundation -framework Security -framework SystemConfiguration
#include <stdint.h>
#include <stdlib.h>
#include <stdbool.h>
bool hb_tun_listen(int version, int release, int max_payload, unsigned int uid, const char *core_hash);
*/
import "C"

import (
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"github.com/hacrubin/hacbox/core-daemon/internal/mactun/protocol"
)

var sessions = protocol.Server{Open: openDevice}

func main() {
	if os.Geteuid() != 0 || os.Getppid() != 1 || len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "HacBox TUN must be launched by its registered LaunchDaemon.")
		os.Exit(1)
	}
	uid, err := strconv.ParseUint(os.Args[1], 10, 32)
	if err != nil || uid == 0 || uid == 0xffffffff {
		fmt.Fprintln(os.Stderr, "Invalid TUN service owner.")
		os.Exit(1)
	}
	hash := C.CString(os.Args[2])
	defer C.free(unsafe.Pointer(hash))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	if !bool(C.hb_tun_listen(protocol.Version, protocol.Release, protocol.MaxPayload, C.uint(uid), hash)) {
		fmt.Fprintln(os.Stderr, "Cannot register the HacBox TUN XPC listener.")
		os.Exit(1)
	}
	const idle = 90 * time.Second
	check := time.NewTicker(idle)
	defer check.Stop()
	for {
		select {
		case <-stop:
			_ = sessions.Shutdown()
			return
		case now := <-check.C:
			if sessions.StopIfIdle(now.Add(-idle)) {
				return
			}
		}
	}
}

//export hbTunRequest
func hbTunRequest(peer C.uint64_t, op C.int, data unsafe.Pointer, size C.int, out *C.int) *C.char {
	fd, err := sessions.Handle(uint64(peer), int(op), C.GoBytes(data, size))
	if err != nil {
		return C.CString(err.Error())
	}
	*out = C.int(fd)
	return nil
}
