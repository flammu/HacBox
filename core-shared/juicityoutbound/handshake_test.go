package juicityoutbound

import "testing"

func TestWriteHandshakeState(t *testing.T) {
	var c juicityStreamConn
	if !c.NeedHandshakeForWrite() {
		t.Fatal("missing header request")
	}
	c.headerSent = true
	if c.NeedHandshakeForWrite() {
		t.Fatal("duplicate header request")
	}
}
