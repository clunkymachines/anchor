package domain

import (
	"strings"
	"testing"
)

func TestValidateDeviceID(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"a", "device-001", "AA:BB:CC", "urn:dev:ops:32473", "capteur-été", "...", "a?b", strings.Repeat("x", 128)} {
		if err := ValidateDeviceID(id); err != nil {
			t.Errorf("ValidateDeviceID(%q) = %v, want nil", id, err)
		}
	}
	for _, id := range []string{"", ".", "..", "+", "#", "a+b", "a/b", "a b", "a\tb", "a\u00a0b", "a\x00b", "a\x7fb", "\xff", strings.Repeat("x", 129)} {
		if err := ValidateDeviceID(id); err == nil {
			t.Errorf("ValidateDeviceID(%q) = nil, want an error", id)
		}
	}
}
