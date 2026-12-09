package hksv

import (
	"bufio"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/AlexxIT/go2rtc/pkg/hap"
	"github.com/AlexxIT/go2rtc/pkg/mdns"
)

// threePairings mirrors a Home setup: the controller that ran Pair Setup
// (admin) plus two pairings added later through Add Pairing as users.
var threePairings = []string{
	"client_id=owner&client_public=01&permissions=1",
	"client_id=member-1&client_public=02&permissions=0",
	"client_id=member-2&client_public=03&permissions=0",
}

type announceRecorder struct {
	mu  sync.Mutex
	got []string // status flag at the time of each announcement
}

func (a *announceRecorder) announce(entry *mdns.ServiceEntry) {
	a.mu.Lock()
	a.got = append(a.got, entry.GetInfo(hap.TXTStatusFlags))
	a.mu.Unlock()
}

func (a *announceRecorder) list() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.got...)
}

func newPairedServer(t *testing.T, store *mockPairingStore, ann *announceRecorder) *Server {
	t.Helper()
	return newTestServer(t, func(c *Config) {
		c.Pairings = append([]string(nil), threePairings...)
		c.Store = store
		c.Announce = ann.announce
	})
}

func TestDelPair_LastAdminRemovesAll(t *testing.T) {
	store := newMockPairingStore()
	ann := &announceRecorder{}
	srv := newPairedServer(t, store, ann)

	if got := srv.mdns.GetInfo(hap.TXTStatusFlags); got != hap.StatusPaired {
		t.Fatalf("sf before = %q, want paired", got)
	}

	srv.DelPair("owner")

	if n := len(srv.pairings); n != 0 {
		t.Fatalf("pairings left: %d %v", n, srv.pairings)
	}
	if saved := store.get("test-camera"); len(saved) != 0 {
		t.Fatalf("saved pairings: %v", saved)
	}
	if got := srv.mdns.GetInfo(hap.TXTStatusFlags); got != hap.StatusNotPaired {
		t.Fatalf("sf = %q, want %q", got, hap.StatusNotPaired)
	}
	if got := ann.list(); len(got) != 1 || got[0] != hap.StatusNotPaired {
		t.Fatalf("announcements = %v, want one with sf=%s", got, hap.StatusNotPaired)
	}
	for _, id := range []string{"owner", "member-1", "member-2"} {
		if srv.GetPair(id) != nil || srv.IsAdmin(id) {
			t.Fatalf("%s still paired", id)
		}
	}

	// Pair Setup is accepted again.
	state, code, public := pairSetupM1(t, srv)
	if state != hap.StateM2 || code != 0 || public == "" {
		t.Fatalf("pair-setup after unpair: state=%d error=%d", state, code)
	}
}

func TestDelPair_UserKeepsOthers(t *testing.T) {
	store := newMockPairingStore()
	ann := &announceRecorder{}
	srv := newPairedServer(t, store, ann)

	srv.DelPair("member-1")

	want := []string{threePairings[0], threePairings[2]}
	if len(srv.pairings) != 2 || srv.pairings[0] != want[0] || srv.pairings[1] != want[1] {
		t.Fatalf("pairings = %v, want %v", srv.pairings, want)
	}
	if saved := store.get("test-camera"); len(saved) != 2 {
		t.Fatalf("saved pairings: %v", saved)
	}
	if got := srv.mdns.GetInfo(hap.TXTStatusFlags); got != hap.StatusPaired {
		t.Fatalf("sf = %q, want paired", got)
	}
	if got := ann.list(); len(got) != 0 {
		t.Fatalf("unexpected announcements: %v", got)
	}

	// Removing a user while another admin exists keeps the admin too.
	srv.AddPair("admin-2", []byte{4}, hap.PermissionAdmin)
	srv.DelPair("owner")
	if !srv.IsAdmin("admin-2") || srv.GetPair("member-2") == nil {
		t.Fatalf("pairings = %v", srv.pairings)
	}
}

func TestPairingPermissions(t *testing.T) {
	srv := newTestServer(t, func(c *Config) {
		c.Pairings = append([]string(nil), threePairings...)
		c.Pairings = append(c.Pairings, "client_id=legacy&client_public=04")
	})

	for id, want := range map[string]bool{
		"owner": true, "member-1": false, "member-2": false,
		"legacy": true, // no permissions field: never treated as a user
		"":       false, "unknown": false,
	} {
		if got := srv.IsAdmin(id); got != want {
			t.Errorf("IsAdmin(%q) = %v, want %v", id, got, want)
		}
	}

	// Add Pairing for an existing controller updates its permissions.
	srv.AddPair("member-1", []byte{2}, hap.PermissionAdmin)
	if !srv.IsAdmin("member-1") || len(srv.pairings) != 4 {
		t.Fatalf("permissions not updated: %v", srv.pairings)
	}
}

// TestDelPair_ClosesRemovedSessions checks that HAP sessions of removed
// controllers are closed, and those of remaining ones are not.
func TestDelPair_ClosesRemovedSessions(t *testing.T) {
	old := pairingTeardownDelay
	pairingTeardownDelay = 0
	t.Cleanup(func() { pairingTeardownDelay = old })

	srv := newPairedServer(t, newMockPairingStore(), &announceRecorder{})

	open := func(id string) net.Conn {
		local, remote := net.Pipe()
		t.Cleanup(func() {
			_ = local.Close()
			_ = remote.Close()
		})
		rw := bufio.NewReadWriter(bufio.NewReader(local), bufio.NewWriter(local))
		c, err := hap.NewConn(local, rw, make([]byte, 32), false)
		if err != nil {
			t.Fatal(err)
		}
		c.ClientID = id
		srv.AddConn(c)
		return remote
	}
	closed := func(remote net.Conn) bool {
		_ = remote.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, err := remote.Read(make([]byte, 1))
		return err == io.EOF || err == io.ErrClosedPipe
	}

	member := open("member-1")
	owner := open("owner")

	srv.DelPair("member-1")
	if !closed(member) {
		t.Fatal("session of removed controller still open")
	}
	if closed(owner) {
		t.Fatal("session of remaining controller closed")
	}

	other := open("member-2")
	srv.DelPair("owner") // last admin: removes member-2 as well
	if !closed(owner) || !closed(other) {
		t.Fatal("sessions not closed after the last admin was removed")
	}
}
