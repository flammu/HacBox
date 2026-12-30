package winbridge

import "testing"

func TestIPv6Extensions(t *testing.T) {
	pkt := make([]byte, 76)
	pkt[6] = 0
	pkt[40] = 60
	pkt[48] = 6
	if n, p := ipv6Transport(pkt); n != 56 || p != 6 {
		t.Fatal(n, p)
	}
	pkt[40] = 44
	pkt[51] = 1
	if n, _ := ipv6Transport(pkt); n != 0 {
		t.Fatal("fragment treated as TCP")
	}
	if n, _ := ipv6Transport(pkt[:45]); n != 0 {
		t.Fatal("truncated")
	}
}
