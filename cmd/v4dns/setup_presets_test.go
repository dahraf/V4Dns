package main

import "testing"

func TestResolverPresetAddresses(t *testing.T) {
	tests := []struct {
		preset string
		strict bool
		ipv4   string
		ipv6   string
	}{
		{resolverMixed, true, "8.8.8.8#dns.google, 1.1.1.1#one.one.one.one", "2001:4860:4860::8888#dns.google, 2606:4700:4700::1111#one.one.one.one"},
		{resolverGoogle, true, "8.8.8.8#dns.google", "2001:4860:4860::8888#dns.google"},
		{resolverCloudflare, true, "1.1.1.1#one.one.one.one", "2606:4700:4700::1111#one.one.one.one"},
		{resolverGoogle, false, "8.8.8.8", "2001:4860:4860::8888"},
		{resolverCloudflare, false, "1.1.1.1", "2606:4700:4700::1111"},
	}
	for _, tt := range tests {
		v4, v6 := resolverPresetAddresses(tt.preset, tt.strict)
		if v4 != tt.ipv4 || v6 != tt.ipv6 {
			t.Errorf("%s (strict=%t): got %q and %q, want %q and %q", tt.preset, tt.strict, v4, v6, tt.ipv4, tt.ipv6)
		}
	}
}

func TestCurrentResolverPresetPreservesExistingAddresses(t *testing.T) {
	tests := []struct {
		settings setupSettings
		want     string
	}{
		{setupSettings{DNSv4: "8.8.8.8#dns.google", DNSOverTLS: "yes", IPv6: "off"}, resolverGoogle},
		{setupSettings{DNSv4: "1.1.1.1", DNSv6: "2606:4700:4700::1111", DNSOverTLS: "no"}, resolverCloudflare},
		{setupSettings{DNSv4: "127.0.0.2#dns.fixture.test", DNSOverTLS: "yes", IPv6: "off"}, resolverKeep},
		{setupSettings{DNSv4: "8.8.8.8#dns.google", DNSOverTLS: "yes", IPv6: "auto"}, resolverKeep},
		{setupSettings{DNSv6: "2001:4860:4860::8888#dns.google", DNSOverTLS: "yes", IPv6: "on"}, resolverKeep},
	}
	for _, tt := range tests {
		if got := currentResolverPreset(tt.settings); got != tt.want {
			t.Errorf("currentResolverPreset(%+v) = %q, want %q", tt.settings, got, tt.want)
		}
	}
}
