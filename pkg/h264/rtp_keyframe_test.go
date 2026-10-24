package h264

import (
	"testing"

	"github.com/AlexxIT/go2rtc/pkg/core"
)

func TestIsKeyframeRTP(t *testing.T) {
	pkt := func(b ...byte) *core.Packet { return &core.Packet{Payload: b} }
	check := func(want bool, p *core.Packet) {
		t.Helper()
		if got := IsKeyframeRTP(p); got != want {
			t.Errorf("IsKeyframeRTP(% x) = %v, want %v", p.Payload, got, want)
		}
	}

	check(true, pkt(0x67, 0x42))                                           // SPS
	check(true, pkt(0x65, 0x88))                                           // IDR slice, unfragmented
	check(false, pkt(0x41, 0x9a))                                          // P slice
	check(false, pkt(0x68, 0xce))                                          // PPS alone
	check(true, pkt(0x18, 0x00, 0x02, 0x67, 0x42, 0x00, 0x02, 0x68, 0xce)) // STAP-A: SPS, PPS
	check(false, pkt(0x18, 0x00, 0x02, 0x06, 0x05))                        // STAP-A: SEI only
	check(true, pkt(0x7c, 0x85, 0x88))                                     // FU-A, IDR, start
	check(false, pkt(0x7c, 0x05, 0x88))                                    // FU-A, IDR, continuation
	check(false, pkt(0x7c, 0x81, 0x9a))                                    // FU-A, P slice, start
	check(false, pkt(0x18, 0x00, 0x09, 0x67))                              // STAP-A, truncated
}
