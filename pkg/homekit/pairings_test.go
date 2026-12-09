package homekit

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"testing"

	"github.com/AlexxIT/go2rtc/pkg/hap"
	"github.com/AlexxIT/go2rtc/pkg/hap/tlv8"
)

type fakePairs struct {
	keys  map[string][]byte
	admin map[string]bool
	added []string
	del   []string
}

func (f *fakePairs) GetPair(id string) []byte { return f.keys[id] }
func (f *fakePairs) IsAdmin(id string) bool   { return f.admin[id] }
func (f *fakePairs) AddPair(id string, public []byte, permissions byte) {
	f.added = append(f.added, id)
	f.keys[id] = public
	f.admin[id] = permissions&hap.PermissionAdmin != 0
}
func (f *fakePairs) DelPair(id string) {
	f.del = append(f.del, id)
	delete(f.keys, id)
	delete(f.admin, id)
}

func newFakePairs() *fakePairs {
	return &fakePairs{
		keys:  map[string][]byte{"owner": {1}, "member": {2}},
		admin: map[string]bool{"owner": true},
	}
}

func controllerConn(t *testing.T, id string) net.Conn {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() {
		_ = a.Close()
		_ = b.Close()
	})
	c, err := hap.NewConn(a, bufio.NewReadWriter(bufio.NewReader(a), bufio.NewWriter(a)), make([]byte, 32), false)
	if err != nil {
		t.Fatal(err)
	}
	c.ClientID = id
	return c
}

func pairingsRequest(t *testing.T, conn net.Conn, srv ServerPair, method byte, id string, public []byte, perm byte) (*http.Response, byte) {
	t.Helper()
	body, err := tlv8.Marshal(struct {
		Method      byte   `tlv8:"0"`
		Identifier  string `tlv8:"1"`
		PublicKey   string `tlv8:"3"`
		State       byte   `tlv8:"6"`
		Permissions byte   `tlv8:"11"`
	}{method, id, string(public), hap.StateM1, perm})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://localhost/pairings", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := handlePairings(conn, req, srv)
	if err != nil {
		t.Fatal(err)
	}
	var m2 struct {
		State byte `tlv8:"6"`
		Error byte `tlv8:"7"`
	}
	if err = tlv8.UnmarshalReader(res.Body, res.ContentLength, &m2); err != nil {
		t.Fatal(err)
	}
	if m2.State != hap.StateM2 {
		t.Fatalf("state = %d", m2.State)
	}
	return res, m2.Error
}

func TestPairingsRequireAdmin(t *testing.T) {
	srv := newFakePairs()

	for _, conn := range []net.Conn{
		controllerConn(t, "member"),                        // paired, not admin
		controllerConn(t, ""),                              // no Pair Verify identity
		controllerConn(t, "stranger"),                      // not paired
		func() net.Conn { a, _ := net.Pipe(); return a }(), // not a HAP session
	} {
		for _, method := range []byte{hap.MethodDeletePairing, hap.MethodAddPairing, hap.MethodListPairings} {
			_, code := pairingsRequest(t, conn, srv, method, "owner", []byte{9}, hap.PermissionAdmin)
			if code != tlvErrorAuthentication {
				t.Fatalf("method %d: error = %d, want kTLVError_Authentication", method, code)
			}
		}
	}
	if len(srv.del) != 0 || len(srv.added) != 0 {
		t.Fatalf("non-admin changed pairings: del=%v add=%v", srv.del, srv.added)
	}
}

func TestPairingsAdminRemove(t *testing.T) {
	srv := newFakePairs()
	owner := controllerConn(t, "owner")

	res, code := pairingsRequest(t, owner, srv, hap.MethodDeletePairing, "member", nil, 0)
	if code != 0 || res.Close {
		t.Fatalf("remove other: error=%d close=%v", code, res.Close)
	}

	// Removing its own pairing ends the session after the response.
	res, code = pairingsRequest(t, owner, srv, hap.MethodDeletePairing, "owner", nil, 0)
	if code != 0 || !res.Close {
		t.Fatalf("remove self: error=%d close=%v", code, res.Close)
	}
	if len(srv.del) != 2 {
		t.Fatalf("del = %v", srv.del)
	}
}

func TestPairingsAddKeyMismatch(t *testing.T) {
	srv := newFakePairs()
	owner := controllerConn(t, "owner")

	if _, code := pairingsRequest(t, owner, srv, hap.MethodAddPairing, "member", []byte{7}, hap.PermissionAdmin); code != tlvErrorUnknown {
		t.Fatalf("error = %d, want kTLVError_Unknown", code)
	}
	if _, code := pairingsRequest(t, owner, srv, hap.MethodAddPairing, "member", []byte{2}, hap.PermissionAdmin); code != 0 || !srv.admin["member"] {
		t.Fatalf("permission update: error=%d admin=%v", code, srv.admin["member"])
	}
	if _, code := pairingsRequest(t, owner, srv, hap.MethodAddPairing, "new", []byte{3}, hap.PermissionUser); code != 0 || srv.keys["new"] == nil {
		t.Fatalf("add: error=%d", code)
	}
}
