package homekit

import (
	"errors"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/AlexxIT/go2rtc/internal/app"
	"github.com/AlexxIT/go2rtc/pkg/creds"
	"github.com/AlexxIT/go2rtc/pkg/hksv"
	"github.com/AlexxIT/go2rtc/pkg/onvif"
	"github.com/rs/zerolog"
)

// deviceInfo holds the Accessory Information values kept in the config.
type deviceInfo struct {
	Manufacturer string
	Model        string
	SerialNumber string
	Firmware     string
}

func (d deviceInfo) missing() bool {
	return d.Manufacturer == "" || d.Model == "" || d.SerialNumber == "" || d.Firmware == ""
}

// deviceInfoTimeout bounds the ONVIF lookup. It runs in the background, so
// it never delays the start; a camera that does not answer in time keeps
// the current values until the next start.
var deviceInfoTimeout = 10 * time.Second

// onvifDeviceInfo reads ONVIF GetDeviceInformation.
func onvifDeviceInfo(rawURL string) (deviceInfo, error) {
	client, err := onvif.NewClient(rawURL)
	if err != nil {
		return deviceInfo{}, err
	}
	b, err := client.DeviceRequest(onvif.DeviceGetDeviceInformation)
	if err != nil {
		return deviceInfo{}, err
	}
	tag := func(name string) string {
		return strings.TrimSpace(html.UnescapeString(onvif.FindTagValue(b, name)))
	}
	return deviceInfo{
		Manufacturer: tag("Manufacturer"),
		Model:        tag("Model"),
		SerialNumber: tag("SerialNumber"),
		Firmware:     tag("FirmwareVersion"),
	}, nil
}

func saveDeviceInfo(stream, key, value string) error {
	return app.PatchConfig([]string{"homekit", stream, key}, value)
}

// detectDeviceInfo fills the empty Accessory Information fields from ONVIF
// and writes them to the config next to the pairings. The running accessory
// keeps its current values: they feed the HAP config number (c#), and
// changing them only on a restart, once, after a successful lookup means the
// hub never sees the accessory alternate between two sets of values when the
// camera is sometimes unreachable at start. Once saved, the fields are set,
// so the lookup does not run again; values in the config always win.
// Returns the saved fields.
func detectDeviceInfo(
	stream, rawURL string, current deviceInfo,
	fetch func(rawURL string) (deviceInfo, error),
	save func(stream, key, value string) error,
	log zerolog.Logger,
) map[string]string {
	type result struct {
		info deviceInfo
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		info, err := fetch(rawURL)
		ch <- result{info, err}
	}()

	var r result
	select {
	case r = <-ch:
	case <-time.After(deviceInfoTimeout):
		r.err = errors.New("timeout")
	}
	if r.err != nil {
		log.Warn().Str("stream", stream).Str("error", redactURL(r.err.Error(), rawURL)).
			Msg("[homekit] onvif device info: lookup failed, accessory info unchanged")
		return nil
	}

	firmware := r.info.Firmware
	if firmware != "" {
		var ok bool
		if firmware, ok = hksv.NormalizeRevision(firmware); !ok {
			firmware = ""
		}
	}
	if len(r.info.SerialNumber) < 2 { // HAP: longer than 1
		r.info.SerialNumber = ""
	}

	saved := map[string]string{}
	for _, f := range []struct{ key, current, found string }{
		{"manufacturer", current.Manufacturer, r.info.Manufacturer},
		{"model", current.Model, r.info.Model},
		{"serial_number", current.SerialNumber, r.info.SerialNumber},
		{"firmware", current.Firmware, firmware},
	} {
		if f.current != "" || f.found == "" {
			continue
		}
		if err := save(stream, f.key, f.found); err != nil {
			log.Warn().Err(err).Str("stream", stream).Str("field", f.key).
				Msg("[homekit] onvif device info: cannot save to config")
			continue
		}
		saved[f.key] = f.found
	}

	if len(saved) > 0 {
		log.Info().Str("stream", stream).Interface("saved", saved).
			Msg("[homekit] onvif device info saved to config, used after the next restart")
	}
	return saved
}

// redactURL keeps the ONVIF URL and its password out of an error message.
func redactURL(msg, rawURL string) string {
	if rawURL != "" {
		msg = strings.ReplaceAll(msg, rawURL, "<onvif_url>")
		if u, err := url.Parse(rawURL); err == nil && u.User != nil {
			if pass, ok := u.User.Password(); ok && pass != "" {
				msg = strings.ReplaceAll(msg, pass, "***")
			}
		}
	}
	return creds.SecretString(msg)
}
