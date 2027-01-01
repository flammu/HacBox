package trusttunneloutbound

import (
	"testing"

	"github.com/sagernet/sing/common/bufio/deadline"
)

func TestStreamAndPacketReadTimers(t *testing.T) {
	for _, c := range []any{&ttStreamConn{}, &ttPacketConn{}, &ttConnectedPacketConn{}} {
		if !deadline.NeedAdditionalReadDeadline(c) {
			t.Fatalf("%T lacks fallback timer", c)
		}
	}
}
