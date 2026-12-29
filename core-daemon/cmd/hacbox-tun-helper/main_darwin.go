//go:build cgo

// LaunchDaemon for the HacBox TUN. There is no CLI, shell, configuration file,
// or network listener here. Only a verified local core may request a lease.
package main

/*
#cgo CFLAGS: -fobjc-arc -fblocks -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Foundation -framework Security -framework SystemConfiguration
#include <stdint.h>
#include <stdlib.h>
#include <stdbool.h>
bool hb_tun_listen(int version, int release, int max_payload);
*/
import "C"

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
	"unsafe"

	"github.com/hacrubin/hacbox/core-daemon/internal/mactun/protocol"
)

var sessions = protocol.Server{Open: openDevice}

func main() {
	if os.Geteuid() != 0 || len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "HacBox TUN must be launched by its registered LaunchDaemon.")
		os.Exit(1)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	if !bool(C.hb_tun_listen(protocol.Version, protocol.Release, protocol.MaxPayload)) {
		fmt.Fprintln(os.Stderr, "Cannot register the signed HacBox TUN XPC listener.")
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
