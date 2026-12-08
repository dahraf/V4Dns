package profile

import (
	"strings"
	"testing"
)

func TestStrictResolvedConfig(t *testing.T) {
	got, err := SystemdResolvedConfig(SecureDefault(), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"DNS=8.8.8.8#dns.google 1.1.1.1#one.one.one.one 2001:4860:4860::8888#dns.google 2606:4700:4700::1111#one.one.one.one\n",
		"\nFallbackDNS=\n", "\nDNSOverTLS=yes\n", "\nDNSSEC=yes\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("missing %q in %s", line, got)
		}
	}
	plain, err := SystemdResolvedConfig(Default(), false)
	if err != nil || strings.Contains(plain, "DNSOverTLS=") || strings.Contains(plain, "DNSSEC=") {
		t.Fatalf("plain profile should preserve policy: %s (%v)", plain, err)
	}
}

func TestSecureCustomRequiresExplicitTLSIdentity(t *testing.T) {
	p, err := SecureCustom("192.0.2.53#DNS.Provider.Example", "2001:db8:0::53#dns.provider.example")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Secure || p.IPv4[0] != "192.0.2.53#dns.provider.example" || p.IPv6[0] != "2001:db8::53#dns.provider.example" {
		t.Fatalf("unexpected secure profile: %+v", p)
	}
	for _, input := range []string{"192.0.2.53", "192.0.2.53#", "192.0.2.53#-dns.example", "192.0.2.53#1.2.3.4", "192.0.2.53#dns.example\nDNSSEC=no", "192.0.2.53#*.example", "192.0.2.53#dns.example#other.example"} {
		if _, err := SecureCustom(input, ""); err == nil {
			t.Errorf("accepted insecure/invalid endpoint %q", input)
		}
	}
	if _, err := Custom("192.0.2.53#dns.example", ""); err == nil {
		t.Fatal("TLS identity without --secure must not imply plaintext")
	}
}
