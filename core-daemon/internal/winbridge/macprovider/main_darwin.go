//go:build darwin && cgo && hacbox_transparent

// Build as a C archive, linked only into the Network Extension. The public
// Objective-C side owns all NetworkExtension objects. Go keeps only numeric
// handles and single-use, retained completion blocks between callbacks.
package main

/*
#include <stdint.h>
#include <stdlib.h>
extern void HBDeliver(void *callback, int status, void *bytes, int length, const char *ip, int port);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/hacrubin/hacbox/core-daemon/internal/winbridge/internal/macflow"
)

func main() {}

var sequence atomic.Uint64
var providers, flows sync.Map

func deliver(cb unsafe.Pointer, err error, data []byte, addr netip.AddrPort) {
	var code C.int
	if errors.Is(err, io.EOF) {
		code = 1
	} else if err != nil {
		code = -1
	}
	var ip *C.char
	if addr.IsValid() {
		ip = C.CString(addr.Addr().String())
		defer C.free(unsafe.Pointer(ip))
	}
	C.HBDeliver(cb, code, unsafe.Pointer(unsafe.SliceData(data)), C.int(len(data)), ip, C.int(addr.Port()))
}

func done(cb unsafe.Pointer, err error) { deliver(cb, err, nil, netip.AddrPort{}) }

//export HBPrepare
func HBPrepare(data unsafe.Pointer, n C.int, cb unsafe.Pointer) C.uint64_t {
	var session macflow.Session
	if n <= 0 || n > 4096 || json.Unmarshal(C.GoBytes(data, n), &session) != nil {
		done(cb, macflow.ErrInvalid)
		return 0
	}
	id := sequence.Add(1)
	p := macflow.NewProvider(session)
	providers.Store(id, p)
	go func() { done(cb, p.Prepare()) }()
	return C.uint64_t(id)
}

//export HBReady
func HBReady(id C.uint64_t, cb unsafe.Pointer) {
	p, ok := providers.Load(uint64(id))
	if !ok {
		done(cb, macflow.ErrInvalid)
		return
	}
	go func() { done(cb, p.(*macflow.Provider).Run()) }()
}

//export HBStopProvider
func HBStopProvider(id C.uint64_t) {
	if p, ok := providers.LoadAndDelete(uint64(id)); ok {
		p.(*macflow.Provider).Close()
	}
}

func address(ip *C.char, port C.int) netip.AddrPort {
	if ip == nil || port < 0 || port > 65535 {
		return netip.AddrPort{}
	}
	addr, err := netip.ParseAddr(C.GoString(ip))
	if err != nil {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(addr.Unmap(), uint16(port))
}

//export HBAdmit
func HBAdmit(id C.uint64_t, pid, uid C.uint32_t, path *C.char, udp C.int, ip *C.char, port C.int, localIP *C.char, localPort C.int, ifIndex C.uint32_t, host *C.char) C.uint64_t {
	p, ok := providers.Load(uint64(id))
	if !ok {
		return 0
	}
	h := macflow.Header{Kind: macflow.TCP, PID: uint32(pid), UID: uint32(uid), Path: C.GoString(path),
		Interface: uint32(ifIndex), Source: address(localIP, localPort), Target: address(ip, port), Host: C.GoString(host)}
	if udp != 0 {
		h.Kind = macflow.UDP
	}
	f := p.(*macflow.Provider).Admit(h)
	if f == nil {
		return 0
	}
	key := sequence.Add(1)
	flows.Store(key, f)
	return C.uint64_t(key)
}

//export HBConnect
func HBConnect(id C.uint64_t, cb unsafe.Pointer) {
	value, ok := flows.Load(uint64(id))
	if !ok {
		done(cb, macflow.ErrInvalid)
		return
	}
	go func() { done(cb, value.(*macflow.Flow).Connect()) }()
}

//export HBWatchFlow
func HBWatchFlow(id C.uint64_t, cb unsafe.Pointer) {
	value, ok := flows.Load(uint64(id))
	if !ok {
		done(cb, macflow.ErrInvalid)
		return
	}
	go func() {
		<-value.(*macflow.Flow).Done()
		done(cb, nil)
	}()
}

//export HBRead
func HBRead(id C.uint64_t, udp C.int, cb unsafe.Pointer) {
	value, ok := flows.Load(uint64(id))
	if !ok {
		done(cb, macflow.ErrInvalid)
		return
	}
	go func() {
		size := 16 << 10
		if udp != 0 {
			size = macflow.MaxDatagram
		}
		buf := make([]byte, size)
		peer, n, err := value.(*macflow.Flow).Read(buf)
		deliver(cb, err, buf[:n], peer)
	}()
}

//export HBWrite
func HBWrite(id C.uint64_t, data unsafe.Pointer, n C.int, ip *C.char, port C.int, cb unsafe.Pointer) {
	value, ok := flows.Load(uint64(id))
	if !ok || n < 0 {
		done(cb, macflow.ErrInvalid)
		return
	}
	buf := C.GoBytes(data, n)
	target := address(ip, port)
	go func() { done(cb, value.(*macflow.Flow).Write(buf, target)) }()
}

//export HBFlowClose
func HBFlowClose(id C.uint64_t) {
	if f, ok := flows.LoadAndDelete(uint64(id)); ok {
		f.(*macflow.Flow).Close()
	}
}
