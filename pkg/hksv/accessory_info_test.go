package hksv

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AlexxIT/go2rtc/pkg/hap"
	"github.com/rs/zerolog"
)

func newInfoServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	cfg.Streams = newMockStreamProvider()
	if cfg.Version == "" {
		cfg.Version = "1.9.14"
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func accessoryHash(t *testing.T, srv *Server) string {
	t.Helper()
	b, err := json.Marshal(srv.accessory)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// TestAccessoryInfoDefaultsUnchanged pins the accessory database and c# of
// configs without the new fields to the values produced before they
// existed (commit 8616a7c7), so upgrading changes nothing for a paired hub.
func TestAccessoryInfoDefaultsUnchanged(t *testing.T) {
	for _, tt := range []struct {
		cfg  Config
		c    string
		hash string
	}{
		{Config{StreamName: "cam1", HKSV: true, Version: "1.9.14"},
			"19155", "4ad214dcae9725807ef67744ecd5b033b103b1bee7f8087f3f0c2e4e9a30ea64"},
		{Config{StreamName: "door", HKSV: true, CategoryID: "doorbell", Version: "1.9.14"},
			"37032", "90a77d51199e46975d1a7ba8c063a400c47a00b5a9155e18bd1cfb9d5e5c81f0"},
		{Config{StreamName: "plain", Version: "1.9.14+dev.abc"},
			"57335", "dff6c94f907fc192d266c40f833de91b3940fb10ca8a0b68cb12cecd4eb5e902"},
	} {
		srv := newInfoServer(t, tt.cfg)
		if got := srv.mdns.GetInfo(hap.TXTConfigNumber); got != tt.c {
			t.Errorf("%s: c# = %s, want %s", tt.cfg.StreamName, got, tt.c)
		}
		if got := accessoryHash(t, srv); got != tt.hash {
			t.Errorf("%s: accessory JSON changed: %s", tt.cfg.StreamName, got)
		}
	}
}

func infoValues(srv *Server) map[string]any {
	svc := srv.accessory.GetService("3E")
	m := map[string]any{}
	for _, typ := range []string{"20", "21", "23", "30", "52"} {
		m[typ] = svc.GetCharacter(typ).Value
	}
	return m
}

func TestAccessoryInfoStatic(t *testing.T) {
	for _, hksv := range []bool{true, false} {
		base := newInfoServer(t, Config{StreamName: "cam1", HKSV: hksv})
		srv := newInfoServer(t, Config{
			StreamName:   "cam1",
			HKSV:         hksv,
			Manufacturer: "Hikvision",
			Model:        "DS-2DE2A404IW-DE3",
			SerialNumber: "DS-2DE2A404IW-DE320230101AAWR123456789",
			Firmware:     "V5.7.3 build 220112",
		})
		got := infoValues(srv)
		want := map[string]any{
			"20": "Hikvision", "21": "DS-2DE2A404IW-DE3", "23": infoValues(base)["23"],
			"30": "DS-2DE2A404IW-DE320230101AAWR123456789", "52": "5.7.3",
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("hksv=%v char %s = %v, want %v", hksv, k, got[k], v)
			}
		}
		if srv.mdns.GetInfo(hap.TXTConfigNumber) == base.mdns.GetInfo(hap.TXTConfigNumber) {
			t.Errorf("hksv=%v: c# did not change", hksv)
		}
		// Identity does not depend on the accessory information.
		for _, key := range []string{hap.TXTDeviceID, hap.TXTSetupHash} {
			if srv.mdns.GetInfo(key) != base.mdns.GetInfo(key) {
				t.Errorf("hksv=%v: %s changed", hksv, key)
			}
		}
		if !bytes.Equal(srv.hap.DevicePrivate, base.hap.DevicePrivate) {
			t.Errorf("hksv=%v: device key changed", hksv)
		}
	}
}

func TestAccessoryInfoValidation(t *testing.T) {
	var logs bytes.Buffer
	long := strings.Repeat("ż", 40) // 80 bytes
	srv := newInfoServer(t, Config{
		StreamName:   "cam1",
		HKSV:         true,
		Manufacturer: "  Acme\t ",
		Model:        long,
		SerialNumber: "X",     // HAP: must be longer than 1
		Firmware:     "build", // no number
		Logger:       zerolog.New(&logs),
	})
	got := infoValues(srv)
	if got["20"] != "Acme" {
		t.Errorf("manufacturer = %q", got["20"])
	}
	model := got["21"].(string)
	if len(model) > 64 || !strings.HasPrefix(long, model) || len(model) != 64 {
		t.Errorf("model = %q (%d bytes)", model, len(model))
	}
	if got["30"] != DefaultSerialNumber || got["52"] != "1.9.14" {
		t.Errorf("serial = %q, firmware = %q, want defaults", got["30"], got["52"])
	}
	for _, field := range []string{"model", "serial_number", "firmware"} {
		if !strings.Contains(logs.String(), `"field":"`+field+`"`) {
			t.Errorf("no warning for %s: %s", field, logs.String())
		}
	}
}

func TestNormalizeRevision(t *testing.T) {
	for in, want := range map[string]string{
		"1":                    "1",
		"1.2":                  "1.2",
		"100.1.1":              "100.1.1",
		"V5.7.3 build 220112":  "5.7.3",
		"V5.5.800build 230101": "5.5.800",
		"2.800.0000000.25.R":   "2.800.0",
		"1.9.14+dev.6361dcb":   "1.9.14",
		"firmware 07.01":       "7.1",
		"":                     "",
		"build":                "",
		"99999999999.1":        "",
	} {
		got, ok := NormalizeRevision(in)
		if got != want || ok != (want != "") {
			t.Errorf("NormalizeRevision(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}
