//go:build cgo

package mactun

/*
#cgo CFLAGS: -fobjc-arc -fblocks -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Foundation -framework Security
#include <stdlib.h>
#include <stdbool.h>
char *hb_tun_core_hash(void);
void *hb_tun_connect(void);
bool hb_tun_alive(void *client);
bool hb_tun_current(void *client);
char *hb_tun_call(void *client, int version, int op, const void *data, size_t length, int *fd);
void hb_tun_disconnect(void *client);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/hacrubin/hacbox/core-daemon/internal/mactun/protocol"
	"golang.org/x/sys/unix"
)

func coreHash() string {
	hash := C.hb_tun_core_hash()
	if hash == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(hash))
	return C.GoString(hash)
}

var validBundle = sync.OnceValue(func() bool { return coreHash() != "" })

func Supported() bool {
	return os.Getenv("HACBOX_ISOLATED_DESKTOP") != "1" && validBundle()
}

type Client struct {
	mu        sync.Mutex
	conn      unsafe.Pointer
	nextCheck time.Time
}

func connect() (*Client, error) {
	if !Supported() {
		return nil, errors.New("TUN requires a complete HacBox.app running as a regular user")
	}
	if !serviceFilesReady() {
		return nil, errors.New("missing or unsafe TUN service files")
	}
	conn := C.hb_tun_connect()
	if conn == nil {
		return nil, errors.New("could not authenticate the bundled TUN helper")
	}
	return &Client{conn: conn}, nil
}

func (c *Client) call(op int, data []byte) (int, error) {
	if c.conn == nil {
		return -1, errors.New("closed TUN connection")
	}
	fd := C.int(-1)
	err := C.hb_tun_call(c.conn, protocol.Version, C.int(op), unsafe.Pointer(unsafe.SliceData(data)), C.size_t(len(data)), &fd)
	if err != nil {
		defer C.free(unsafe.Pointer(err))
		return -1, errors.New(C.GoString(err))
	}
	return int(fd), nil
}

func Ping() error {
	c, err := connect()
	if err != nil {
		return err
	}
	defer C.hb_tun_disconnect(c.conn)
	_, err = c.call(protocol.Ping, nil)
	return err
}

// Prepare returns a descriptor owned by the caller, with no routes or DNS
// interception until the userspace stack has started and calls Activate.
func Prepare(cfg protocol.Config) (*Client, int, error) {
	if err := cfg.Validate(); err != nil {
		return nil, -1, err
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, -1, err
	}
	c, err := connect()
	if err != nil {
		return nil, -1, err
	}
	fd, err := c.call(protocol.Prepare, data)
	if err != nil {
		C.hb_tun_disconnect(c.conn)
		return nil, -1, err
	}
	if fd < 3 {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
		_ = c.Close()
		return nil, -1, errors.New("invalid TUN descriptor")
	}
	unix.CloseOnExec(fd)
	return c, fd, nil
}

func (c *Client) Activate() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.call(protocol.Activate, nil)
	c.nextCheck = time.Now().Add(30 * time.Second)
	return err
}

func (c *Client) Check() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || !bool(C.hb_tun_alive(c.conn)) {
		return errors.New("TUN helper disconnected")
	}
	if time.Now().Before(c.nextCheck) {
		return nil
	}
	if !bool(C.hb_tun_current(c.conn)) {
		return errors.New("HacBox installation changed. Restart HacBox and authorize the TUN helper again")
	}
	_, err := c.call(protocol.Check, nil)
	c.nextCheck = time.Now().Add(30 * time.Second)
	return err
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	var err error
	if bool(C.hb_tun_alive(c.conn)) {
		_, err = c.call(protocol.Release, nil)
	}
	C.hb_tun_disconnect(c.conn)
	c.conn = nil
	return err
}
