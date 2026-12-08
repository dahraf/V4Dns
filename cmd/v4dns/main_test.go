package main

import (
	"strings"
	"testing"

	"github.com/dahraf/V4Dns/internal/profile"
)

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

func TestResolverProfileDoesNotMixPublicAndPrivateResolvers(t *testing.T) {
	p, err := selectResolverProfile("169.254.169.253", "fd00:ec2::253", "auto", true, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "custom" || len(p.IPv4) != 1 || p.IPv4[0] != "169.254.169.253" ||
		len(p.FallbackIPv4) != 1 || p.FallbackIPv4[0] != p.IPv4[0] ||
		len(p.FallbackIPv6) != 1 || p.FallbackIPv6[0] != "fd00:ec2::253" {
		t.Fatalf("unexpected profile: %+v", p)
	}
}

func TestResolverProfileRejectsAmbiguousOptions(t *testing.T) {
	for _, tt := range []struct {
		v4, v6, ipv6 string
		v4Set, v6Set bool
	}{
		{"", "fd00:ec2::253", "off", false, true},
		{"", "", "off", true, false},
		{"192.0.2.53", "", "on", true, false},
		{"192.0.2.53", "fd00:ec2::253", "off", true, true},
		{"192.0.2.53", "", "auto", true, true},
		{"192.0.2.53,", "", "auto", true, false},
		{"192.0.2.53\nDNS=8.8.8.8", "", "auto", true, false},
		{"::ffff:192.0.2.53", "", "auto", true, false},
		{"192.0.2.53", "fe80::53", "auto", true, true},
	} {
		if _, err := selectResolverProfile(tt.v4, tt.v6, tt.ipv6, tt.v4Set, tt.v6Set, false); err == nil {
			t.Errorf("expected options to be rejected: %+v", tt)
		}
	}
}

func TestResolvedIPv6OnlyProfile(t *testing.T) {
	p, err := selectResolverProfile("", "fd00:ec2::253", "on", false, true, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := profile.SystemdResolvedConfig(p, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.IPv4) != 0 || !strings.Contains(cfg, "\nDNS=fd00:ec2::253\n") ||
		!strings.Contains(cfg, "\nFallbackDNS=fd00:ec2::253\n") {
		t.Fatalf("unexpected IPv6-only drop-in: %s", cfg)
	}
}

func TestSecureProfileSelection(t *testing.T) {
	p, err := selectResolverProfile("", "", "auto", false, false, true)
	if err != nil || !p.Secure {
		t.Fatalf("secure defaults not selected: %+v, %v", p, err)
	}
	if _, err := selectResolverProfile("192.0.2.53", "", "off", true, false, true); err == nil {
		t.Fatal("strict custom profile must require certificate names")
	}
}
