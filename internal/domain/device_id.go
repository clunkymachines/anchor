package domain

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DeviceIDMaxLength is the maximum device ID size in bytes.
const DeviceIDMaxLength = 128

// ValidateDeviceID checks the ID of a device that does not exist yet. IDs become
// MQTT topic levels and URL path segments, so characters with a meaning there
// are refused. Devices created before this rule keep their ID.
func ValidateDeviceID(id string) error {
	if len(id) < 1 || len(id) > DeviceIDMaxLength {
		return errors.New("Device ID must be between 1 and 128 bytes.")
	}
	if !utf8.ValidString(id) {
		return errors.New("Device ID must be valid UTF-8.")
	}
	if id == "." || id == ".." {
		return errors.New(`Device ID cannot be "." or "..".`)
	}
	if strings.ContainsAny(id, "/+#") {
		return errors.New("Device ID cannot contain /, + or #.")
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("Device ID cannot contain whitespace or control characters.")
		}
	}
	return nil
}
