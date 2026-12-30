//go:build with_quic && with_gvisor

package masqueoutbound

import (
	"testing"
	"time"

	"github.com/sagernet/gvisor/pkg/tcpip"
	"github.com/sagernet/gvisor/pkg/tcpip/stack"
)

type blockingDispatcher struct {
	stack.NetworkDispatcher
	entered, release chan struct{}
}

func (d blockingDispatcher) DeliverNetworkPacket(_ tcpip.NetworkProtocolNumber, _ *stack.PacketBuffer) {
	select {
	case d.entered <- struct{}{}:
	default:
	}
	<-d.release
}

func TestICMPDeliveryNeverBlocksLinkWriter(t *testing.T) {
	d := blockingDispatcher{entered: make(chan struct{}, 1), release: make(chan struct{})}
	h := &masqueTunnel{closed: make(chan struct{}), icmpQueue: make(chan []byte, 1), dispatcher: d}
	done := make(chan struct{})
	h.readers.Go(h.receiveICMP)
	go func() { h.readers.Wait(); close(done) }()
	pkt := make([]byte, 20)
	pkt[0] = 0x45
	go h.queueICMP(pkt)
	select {
	case <-d.entered:
	case <-time.After(time.Second):
		t.Fatal("not delivered")
	}
	wrote := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			h.queueICMP(pkt)
		}
		close(wrote)
	}()
	select {
	case <-wrote:
	case <-time.After(time.Second):
		t.Error("blocked write")
	}
	close(h.closed)
	close(d.release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker leaked")
	}
	if len(d.entered) != 0 {
		t.Fatal("delivered stale packet after close")
	}
}
