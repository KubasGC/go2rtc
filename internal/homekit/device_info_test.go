package homekit

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

type savedFields map[string]string

func (s savedFields) save(_, key, value string) error {
	s[key] = value
	return nil
}

func TestDetectDeviceInfoConfigWins(t *testing.T) {
	fetch := func(string) (deviceInfo, error) {
		return deviceInfo{
			Manufacturer: "HIKVISION", Model: "DS-2DE2A404IW-DE3",
			SerialNumber: "SN123456", Firmware: "V5.7.3 build 220112",
		}, nil
	}
	saved := savedFields{}
	current := deviceInfo{Manufacturer: "Hikvision", Firmware: "5.7"}

	got := detectDeviceInfo("cam1", "onvif://cam", current, fetch, saved.save, zerolog.Nop())

	want := map[string]string{"model": "DS-2DE2A404IW-DE3", "serial_number": "SN123456"}
	if len(got) != len(want) || len(saved) != len(want) {
		t.Fatalf("saved = %v, want %v", saved, want)
	}
	for k, v := range want {
		if saved[k] != v {
			t.Errorf("%s = %q, want %q", k, saved[k], v)
		}
	}
}

func TestDetectDeviceInfoNormalizes(t *testing.T) {
	fetch := func(string) (deviceInfo, error) {
		return deviceInfo{Manufacturer: "Acme", Model: "X", SerialNumber: "1", Firmware: "V5.7.3 build 220112"}, nil
	}
	saved := savedFields{}
	detectDeviceInfo("cam1", "onvif://cam", deviceInfo{}, fetch, saved.save, zerolog.Nop())

	if saved["firmware"] != "5.7.3" {
		t.Errorf("firmware = %q", saved["firmware"])
	}
	if _, ok := saved["serial_number"]; ok {
		t.Errorf("one-character serial number saved: %v", saved)
	}
}

func TestDetectDeviceInfoErrorKeepsSecrets(t *testing.T) {
	const rawURL = "onvif://admin:S3cretPass@10.0.0.9:80"
	var logs bytes.Buffer
	fetch := func(u string) (deviceInfo, error) {
		return deviceInfo{}, errors.New(`parse "` + u + `": failed, password S3cretPass`)
	}
	saved := savedFields{}

	if got := detectDeviceInfo("cam1", rawURL, deviceInfo{}, fetch, saved.save, zerolog.New(&logs)); got != nil || len(saved) != 0 {
		t.Fatalf("saved on error: %v", saved)
	}
	if strings.Contains(logs.String(), "S3cretPass") || !strings.Contains(logs.String(), "lookup failed") {
		t.Fatalf("log = %s", logs.String())
	}
}

func TestDetectDeviceInfoTimeout(t *testing.T) {
	old := deviceInfoTimeout
	deviceInfoTimeout = 50 * time.Millisecond
	t.Cleanup(func() { deviceInfoTimeout = old })

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fetch := func(string) (deviceInfo, error) {
		<-release
		return deviceInfo{Manufacturer: "late"}, nil
	}
	saved := savedFields{}

	start := time.Now()
	if got := detectDeviceInfo("cam1", "onvif://cam", deviceInfo{}, fetch, saved.save, zerolog.Nop()); got != nil {
		t.Fatalf("got %v", got)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
}

// TestOnvifDeviceInfo runs the real ONVIF requests against a fake camera.
func TestOnvifDeviceInfo(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case bytes.Contains(body, []byte("GetCapabilities")):
			_, _ = io.WriteString(w, `<s:Envelope><s:Body><tds:GetCapabilitiesResponse>
<tt:Media><tt:XAddr>http://cam/onvif/Media</tt:XAddr></tt:Media>
</tds:GetCapabilitiesResponse></s:Body></s:Envelope>`)
		case bytes.Contains(body, []byte("GetDeviceInformation")):
			_, _ = io.WriteString(w, `<s:Envelope><s:Body><tds:GetDeviceInformationResponse>
<tds:Manufacturer>HIKVISION</tds:Manufacturer>
<tds:Model>DS-2DE2A404IW-DE3</tds:Model>
<tds:FirmwareVersion>V5.7.3 build 220112</tds:FirmwareVersion>
<tds:SerialNumber>DS-2DE2A404IW-DE320230101</tds:SerialNumber>
<tds:HardwareId>88</tds:HardwareId>
</tds:GetDeviceInformationResponse></s:Body></s:Envelope>`)
		default:
			http.Error(w, "unexpected", http.StatusBadRequest)
		}
	}))
	defer ts.Close()

	info, err := onvifDeviceInfo("onvif://user:pass@" + strings.TrimPrefix(ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	want := deviceInfo{"HIKVISION", "DS-2DE2A404IW-DE3", "DS-2DE2A404IW-DE320230101", "V5.7.3 build 220112"}
	if info != want {
		t.Fatalf("info = %+v", info)
	}

	// An HTTP error is returned, not turned into empty values.
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	if _, err = onvifDeviceInfo("onvif://" + strings.TrimPrefix(ts.URL, "http://")); err == nil {
		t.Fatal("no error from a failing camera")
	}
}
