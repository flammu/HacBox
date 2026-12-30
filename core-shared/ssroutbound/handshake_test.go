package ssroutbound

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestFirstWriteSendsAddressBeforePayload(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	conn := &lazyAddrConn{Conn: a, addrBytes: []byte{3, 2, 1}}
	if !conn.NeedHandshakeForWrite() {
		t.Fatal("missing handshake")
	}
	done := make(chan error, 1)
	go func() { _, err := conn.Write(nil); done <- err }()
	b.SetReadDeadline(time.Now().Add(time.Second))
	header := make([]byte, 3)
	if _, err := io.ReadFull(b, header); err != nil || !bytes.Equal(header, conn.addrBytes) {
		t.Fatal(err)
	}
	if err := <-done; err != nil || conn.NeedHandshakeForWrite() {
		t.Fatal(err)
	}
	var unready authChainASession
	if err := unready.decode(&bytes.Buffer{}, bytes.NewBufferString("early")); err != io.ErrUnexpectedEOF {
		t.Fatal(err)
	}
}
