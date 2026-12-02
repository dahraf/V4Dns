package profile

import (
	"strings"
	"testing"
)

func TestSystemdResolvedConfigIPv4Only(t *testing.T) {
	got, err := SystemdResolvedConfig(Default(), false)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(got, "DNS=8.8.8.8 1.1.1.1\n") { t.Fatalf("missing IPv4 primary DNS: %s", got) }
	if strings.Contains(got, "2001:") || strings.Contains(got, "2606:") { t.Fatalf("IPv6 resolvers unexpectedly included: %s", got) }
}

func TestSystemdResolvedConfigWithIPv6(t *testing.T) {
	got, err := SystemdResolvedConfig(Default(), true)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(got, "2001:4860:4860::8888") || !strings.Contains(got, "2606:4700:4700::1111") { t.Fatalf("IPv6 resolvers missing: %s", got) }
}

func TestSystemdResolvedConfigRejectsIncompleteIPv6Profile(t *testing.T) {
	p := Default()
	p.IPv6 = nil
	if _, err := SystemdResolvedConfig(p, true); err == nil { t.Fatal("expected incomplete IPv6 profile to fail") }
}
