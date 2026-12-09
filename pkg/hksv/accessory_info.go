package hksv

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rs/zerolog"
)

// Accessory Information defaults, used when the config sets nothing.
const (
	DefaultManufacturer = "AlexxIT"
	DefaultModel        = "go2rtc"
	DefaultSerialNumber = "-"
)

// maxInfoLen is the HAP maximum length of Manufacturer, Model and Serial
// Number (HAP R1 8.21, 8.22, 8.31), in bytes of UTF-8.
const maxInfoLen = 64

// AccessoryInfo holds the values of the Accessory Information service.
type AccessoryInfo struct {
	Manufacturer string
	Model        string
	SerialNumber string
	Firmware     string
}

// resolveAccessoryInfo applies the configured values over the defaults.
// A value HAP would not accept is fixed when that is safe (trimmed,
// shortened, firmware reduced to x[.y[.z]]) or ignored, with a warning
// either way, so the hub never gets an invalid value.
func resolveAccessoryInfo(cfg Config, log zerolog.Logger) AccessoryInfo {
	info := AccessoryInfo{
		Manufacturer: DefaultManufacturer,
		Model:        DefaultModel,
		SerialNumber: DefaultSerialNumber,
		Firmware:     cfg.Version,
	}

	warn := func(field, value, msg string) {
		log.Warn().Str("stream", cfg.StreamName).Str("field", field).Str("value", value).Msg("[hksv] accessory info: " + msg)
	}

	set := func(dst *string, field, value string, minLen int) {
		if value == "" {
			return
		}
		v, ok := cleanInfoString(value)
		switch {
		case len(v) < minLen:
			warn(field, value, "too short, ignored")
			return
		case !ok:
			warn(field, value, "shortened to "+strconv.Itoa(maxInfoLen)+" bytes")
		}
		*dst = v
	}

	set(&info.Manufacturer, "manufacturer", cfg.Manufacturer, 1)
	set(&info.Model, "model", cfg.Model, 1)
	// HAP R1 8.31: the serial number length must be greater than 1.
	set(&info.SerialNumber, "serial_number", cfg.SerialNumber, 2)

	if cfg.Firmware != "" {
		if v, ok := NormalizeRevision(cfg.Firmware); !ok {
			warn("firmware", cfg.Firmware, "not a version number, ignored")
		} else {
			if v != strings.TrimSpace(cfg.Firmware) {
				warn("firmware", cfg.Firmware, "normalized to "+v)
			}
			info.Firmware = v
		}
	}

	return info
}

// cleanInfoString trims spaces, drops control characters and cuts the value
// to maxInfoLen bytes on a character boundary. ok is false if it was cut.
func cleanInfoString(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) <= maxInfoLen {
		return s, true
	}
	cut := maxInfoLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]), false
}

var revisionRe = regexp.MustCompile(`\d+(?:\.\d+){0,2}`)

// NormalizeRevision turns a vendor version string into the HAP revision
// format x[.y[.z]] (HAP R1 8.10): the first run of up to three dot
// separated numbers, without leading zeros, e.g. "V5.7.3 build 220112" ->
// "5.7.3". ok is false if there is no number or a part does not fit uint32.
func NormalizeRevision(s string) (string, bool) {
	m := revisionRe.FindString(s)
	if m == "" {
		return "", false
	}
	parts := strings.Split(m, ".")
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return "", false
		}
		parts[i] = strconv.FormatUint(n, 10)
	}
	return strings.Join(parts, "."), true
}
