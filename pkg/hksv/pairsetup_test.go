package hksv

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AlexxIT/go2rtc/pkg/hap"
	"github.com/AlexxIT/go2rtc/pkg/hap/tlv8"
	"github.com/rs/zerolog"
)

// pairSetupM1 sends the first pair-setup message and returns the M2 reply.
func pairSetupM1(t *testing.T, srv *Server) (state, errCode byte, publicKey string) {
	t.Helper()

	ts := httptest.NewServer(http.HandlerFunc(srv.Handle))
	defer ts.Close()

	body, err := tlv8.Marshal(struct {
		Method byte `tlv8:"0"`
		State  byte `tlv8:"6"`
	}{Method: hap.MethodPair, State: hap.StateM1})
	if err != nil {
		t.Fatal(err)
	}

	res, err := http.Post(ts.URL+hap.PathPairSetup, hap.MimeTLV8, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	var m2 struct {
		State     byte   `tlv8:"6"`
		Error     byte   `tlv8:"7"`
		PublicKey string `tlv8:"3"`
		Salt      string `tlv8:"2"`
	}
	if err = tlv8.UnmarshalReader(res.Body, res.ContentLength, &m2); err != nil {
		t.Fatal(err)
	}
	return m2.State, m2.Error, m2.PublicKey
}

func TestPairSetupRefusedWhenPaired(t *testing.T) {
	srv, err := NewServer(Config{
		StreamName: "cam1",
		HKSV:       true,
		Pairings:   []string{"client_id=admin&client_public=0102&permissions=1"},
		Streams:    newMockStreamProvider(),
		Logger:     zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}

	state, code, public := pairSetupM1(t, srv)
	if state != hap.StateM2 || code != 6 || public != "" {
		t.Fatalf("got state=%d error=%d public=%d bytes, want M2 kTLVError_Unavailable", state, code, len(public))
	}
	if n := len(srv.pairings); n != 1 {
		t.Fatalf("pairings changed: %d", n)
	}
}

func TestPairSetupAllowedWhenUnpaired(t *testing.T) {
	srv, err := NewServer(Config{
		StreamName: "cam1",
		HKSV:       true,
		Streams:    newMockStreamProvider(),
		Logger:     zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}

	state, code, public := pairSetupM1(t, srv)
	if state != hap.StateM2 || code != 0 || public == "" {
		t.Fatalf("got state=%d error=%d public=%d bytes, want SRP M2", state, code, len(public))
	}
}
