package profile

import (
	"fmt"
	"strings"
)

// DNSProfile describes the resolver addresses V4Dns may configure.
// IPv6 servers are included only after a successful direct connectivity probe.
type DNSProfile struct {
	Name         string
	Secure       bool
	IPv4         []string
	IPv6         []string
	FallbackIPv4 []string
	FallbackIPv6 []string
}

// Default returns the balanced profile used by V4Dns. Google and Cloudflare
// are intentionally both present to avoid depending on a single provider.
func Default() DNSProfile {
	return DNSProfile{
		Name:         "balanced",
		IPv4:         []string{"8.8.8.8", "1.1.1.1"},
		IPv6:         []string{"2001:4860:4860::8888", "2606:4700:4700::1111"},
		FallbackIPv4: []string{"8.8.4.4", "1.0.0.1"},
		FallbackIPv6: []string{"2001:4860:4860::8844", "2606:4700:4700::1001"},
	}
}

// SecureDefault reproduces the authenticated resolver endpoints used on the
// reference servers. No plaintext addresses or compiled-in fallback are used.
func SecureDefault() DNSProfile {
	return DNSProfile{
		Name:   "secure",
		Secure: true,
		IPv4:   []string{"8.8.8.8#dns.google", "1.1.1.1#one.one.one.one"},
		IPv6:   []string{"2001:4860:4860::8888#dns.google", "2606:4700:4700::1111#one.one.one.one"},
	}
}

// SystemdResolvedConfig renders a managed drop-in. It does not modify the
// main resolved.conf, Netplan, Cloud-init, NetworkManager, or resolv.conf.
func SystemdResolvedConfig(p DNSProfile, ipv6 bool) (string, error) {
	if p.Secure {
		if ipv6 && len(p.IPv6) == 0 {
			return "", fmt.Errorf("IPv6 requested but the secure profile has no IPv6 resolvers")
		}
		active := append([]string(nil), p.IPv4...)
		if ipv6 {
			active = append(active, p.IPv6...)
		}
		if len(active) == 0 {
			return "", fmt.Errorf("at least one secure DNS resolver is required")
		}
		return "# Managed by V4Dns. Local changes may be replaced by a future V4Dns apply.\n" +
			"[Resolve]\nDNS=" + strings.Join(active, " ") + "\nFallbackDNS=\nDNSOverTLS=yes\nDNSSEC=yes\n", nil
	}
	if (len(p.IPv4) == 0) != (len(p.FallbackIPv4) == 0) {
		return "", fmt.Errorf("IPv4 primary and fallback resolvers must be configured together")
	}
	if len(p.IPv4) == 0 && !ipv6 {
		return "", fmt.Errorf("at least one active DNS address family is required")
	}
	primary := append([]string{}, p.IPv4...)
	fallback := append([]string{}, p.FallbackIPv4...)
	if ipv6 {
		if len(p.IPv6) == 0 || len(p.FallbackIPv6) == 0 {
			return "", fmt.Errorf("IPv6 requested but profile has no IPv6 resolvers")
		}
		primary = append(primary, p.IPv6...)
		fallback = append(fallback, p.FallbackIPv6...)
	}
	return "# Managed by V4Dns. Local changes may be replaced by a future V4Dns apply.\n" +
		"[Resolve]\n" +
		"DNS=" + strings.Join(primary, " ") + "\n" +
		"FallbackDNS=" + strings.Join(fallback, " ") + "\n", nil
}
