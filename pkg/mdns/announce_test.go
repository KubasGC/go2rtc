package mdns

import (
	"net"
	"slices"
	"sync"
	"testing"
)

type capturePacketConn struct {
	net.PacketConn
	mu   sync.Mutex
	sent [][]byte
	to   []net.Addr
}

func (c *capturePacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, slices.Clone(p))
	c.to = append(c.to, addr)
	return len(p), nil
}

func TestAnnounce(t *testing.T) {
	send := &capturePacketConn{}
	b := &Browser{Service: ServiceHAP, Sends: []net.PacketConn{send}}

	entry := &ServiceEntry{Name: "Camera 1", Port: 1984, Info: map[string]string{"sf": "0"}}
	entry.SetInfo("sf", "1")

	if err := b.Announce(entry); err != nil {
		t.Fatal(err)
	}
	if len(send.sent) != 1 || send.to[0].String() != MulticastAddr.String() {
		t.Fatalf("sent %d packets to %v", len(send.sent), send.to)
	}

	msg, err := unpackDNSMessage(send.sent[0])
	if err != nil {
		t.Fatal(err)
	}
	if msg.flags&dnsFlagQR == 0 || len(msg.questions) != 0 {
		t.Fatalf("not an unsolicited response: flags=%x questions=%d", msg.flags, len(msg.questions))
	}

	var txt *dnsRecord
	for i, r := range msg.answers {
		if r.typ == dnsTypeA {
			t.Fatal("announcement must not carry an A record")
		}
		if r.typ == dnsTypeTXT {
			txt = &msg.answers[i]
		}
	}
	if txt == nil || txt.class != ClassCacheFlush || !slices.Contains(txt.txt, "sf=1") {
		t.Fatalf("TXT record = %+v", txt)
	}
}

// TestServiceEntryConcurrentInfo is meant for -race: the responder reads the
// TXT record while the owner updates the status flag.
func TestServiceEntryConcurrentInfo(t *testing.T) {
	entry := &ServiceEntry{Name: "Camera", Info: map[string]string{"sf": "1"}}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			entry.SetInfo("sf", []string{"0", "1"}[i%2])
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			_ = entry.TXT()
			_ = entry.String()
		}
	}()
	wg.Wait()
}
