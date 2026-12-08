package main

import (
	"io"
	"strings"
	"testing"
)

func TestSetupRequiresExplicitConfirmation(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  bool
	}{
		{"y\n", true},
		{" YES \n", true},
		{"\n", false},
		{"n\n", false},
		{"yes", false},
		{"", false},
	} {
		got, err := confirmSetup(strings.NewReader(tt.input), io.Discard)
		if err != nil || got != tt.want {
			t.Errorf("confirmation %q = %t, %v; want %t", tt.input, got, err, tt.want)
		}
	}
}
