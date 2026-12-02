package provider

import (
	"reflect"
	"testing"
)

func TestParseActiveNMConnections(t *testing.T) {
	input := "9a7f2c1e-1111-4222-8333-123456789abc:Primary\\: uplink:802-3-ethernet:ens3\n" +
		"9a7f2c1e-1111-4222-8333-123456789abd:Wi-Fi:wifi:wlan0\n"
	got, err := parseActiveNMConnections(input)
	if err != nil {
		t.Fatal(err)
	}
	want := []NMConnection{
		{UUID: "9a7f2c1e-1111-4222-8333-123456789abc", Name: "Primary: uplink", Type: "802-3-ethernet", Device: "ens3"},
		{UUID: "9a7f2c1e-1111-4222-8333-123456789abd", Name: "Wi-Fi", Type: "wifi", Device: "wlan0"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestParseNMList(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{"", nil},
		{"--", nil},
		{"8.8.8.8, 1.1.1.1", []string{"8.8.8.8", "1.1.1.1"}},
		{"2001:4860:4860::8888,2606:4700:4700::1111", []string{"2001:4860:4860::8888", "2606:4700:4700::1111"}},
	}
	for _, tt := range tests {
		got := parseNMList(tt.input)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseNMList(%q) = %#v, want %#v", tt.input, got, tt.want)
		}
	}
}

func TestValidateConnectionUUID(t *testing.T) {
	if err := validateConnectionUUID("9a7f2c1e-1111-4222-8333-123456789abc"); err != nil {
		t.Fatalf("valid UUID rejected: %v", err)
	}
	for _, invalid := range []string{"", "eth0", "9a7f2c1e-1111-4222-8333-1234"} {
		if err := validateConnectionUUID(invalid); err == nil {
			t.Errorf("expected %q to be rejected", invalid)
		}
	}
}

func TestValidateResolverAddresses(t *testing.T) {
	if err := validateResolverAddresses([]string{"8.8.8.8", "1.1.1.1"}, false); err != nil {
		t.Fatalf("valid IPv4 resolvers rejected: %v", err)
	}
	if err := validateResolverAddresses([]string{"2001:4860:4860::8888"}, true); err != nil {
		t.Fatalf("valid IPv6 resolver rejected: %v", err)
	}
	if err := validateResolverAddresses([]string{"2001:4860:4860::8888"}, false); err == nil {
		t.Fatal("IPv6 address accepted in IPv4 resolver list")
	}
	if err := validateResolverAddresses([]string{"not-an-ip"}, false); err == nil {
		t.Fatal("invalid address accepted")
	}
}
