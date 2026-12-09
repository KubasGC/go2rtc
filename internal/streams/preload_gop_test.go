package streams

import (
	"slices"
	"sync"
	"testing"

	"github.com/AlexxIT/go2rtc/pkg/core"
	"github.com/AlexxIT/go2rtc/pkg/h264"
)

// gopViewer attaches its video sender the way the HomeKit live consumer does
// (pkg/homekit/consumer.go): KeepGOP on the track, then WithParentFromKeyframe.
type gopViewer struct {
	core.Connection
	mu  sync.Mutex
	got []uint16
}

func newGOPViewer() *gopViewer {
	return &gopViewer{Connection: core.Connection{
		ID: core.NewID(),
		Medias: []*core.Media{{
			Kind: core.KindVideo, Direction: core.DirectionSendonly,
			Codecs: []*core.Codec{{Name: core.CodecH264}},
		}},
	}}
}

func (v *gopViewer) AddTrack(media *core.Media, _ *core.Codec, track *core.Receiver) error {
	sender := core.NewSender(media, track.Codec)
	sender.Handler = func(p *core.Packet) {
		v.mu.Lock()
		v.got = append(v.got, p.SequenceNumber)
		v.mu.Unlock()
	}
	track.KeepGOP(h264.KeyframeTest(track.Codec))
	sender.WithParentFromKeyframe(track)
	sender.Start()
	v.Senders = append(v.Senders, sender)
	return nil
}

// received stops the viewer and returns the sequence numbers it was sent.
func (v *gopViewer) received(s *Stream) []uint16 {
	s.RemoveConsumer(v)
	for _, sender := range v.Senders {
		sender.Wait()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.got
}

// With the stream held open by a preload, the first HomeKit viewer turns the
// keyframe cache on; it stays on after that viewer leaves, so the next viewer
// starts at the last keyframe instead of waiting for the next one.
func TestPreloadKeepsGOPForNextViewer(t *testing.T) {
	resetTestStreams(t)

	s := newPreloadTestStream("camera", nil)
	defer func() { _ = DelPreload("camera") }()
	if err := AddPreload("camera", "video"); err != nil {
		t.Fatal(err)
	}

	prod := s.producers[0].conn.(*preloadTestProducer)
	if len(prod.Receivers) != 1 {
		t.Fatalf("preload opened %d receivers", len(prod.Receivers))
	}
	video := prod.Receivers[0]

	var seq uint16
	send := func(nalu byte) {
		// one RTP packet carrying a single NAL unit; timestamp per packet
		p := &core.Packet{Payload: []byte{nalu, 0x88}}
		p.SequenceNumber, p.Timestamp = seq, uint32(seq)*3000
		seq++
		video.Input(p)
	}
	const idr, slice = 0x65, 0x41

	// Preload alone does not cache: the first viewer still has to wait.
	send(idr)
	send(slice)
	first := newGOPViewer()
	if err := s.AddConsumer(first); err != nil {
		t.Fatal(err)
	}
	send(slice) // seq 2: live packet for the first viewer
	if got := first.received(s); !slices.Equal(got, []uint16{2}) {
		t.Fatalf("first viewer: got %v, want only the live packet", got)
	}

	// The viewer left, the preload still holds the same receiver and source.
	if prod.Receivers[0] != video || !s.producers[0].started() {
		t.Fatal("source was stopped or replaced when the viewer left")
	}
	send(idr)   // seq 3: cache restarts here
	send(slice) // seq 4
	send(slice) // seq 5

	second := newGOPViewer()
	if err := s.AddConsumer(second); err != nil {
		t.Fatal(err)
	}
	send(slice) // seq 6
	if got := second.received(s); !slices.Equal(got, []uint16{3, 4, 5, 6}) {
		t.Fatalf("second viewer: got %v, want replay from the keyframe", got)
	}
}
