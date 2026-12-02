package main

import "testing"

func TestValidateIPv6Mode(t *testing.T) {
	for _, mode := range []string{"auto", "on", "off"} {
		if err := validateIPv6Mode(mode); err != nil {
			t.Errorf("mode %q should be valid: %v", mode, err)
		}
	}
	if err := validateIPv6Mode("maybe"); err == nil {
		t.Fatal("expected invalid mode to fail")
	}
}
