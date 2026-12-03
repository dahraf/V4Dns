package profile

import (
	"fmt"
	"net/netip"
	"strings"
)

// Custom accepts an explicit resolver set without adding public defaults.
// Include only the address families that were explicitly supplied.
func Custom(v4, v6 string) (DNSProfile, error) {
	ipv4, err := parseResolvers(v4, false)
	if err != nil {
		return DNSProfile{}, fmt.Errorf("invalid --dns-v4: %w", err)
	}
	ipv6, err := parseResolvers(v6, true)
	if err != nil {
		return DNSProfile{}, fmt.Errorf("invalid --dns-v6: %w", err)
	}
	if len(ipv4) == 0 && len(ipv6) == 0 {
		return DNSProfile{}, fmt.Errorf("a custom profile requires at least one DNS address")
	}
	return DNSProfile{
		Name: "custom",
		IPv4: ipv4, IPv6: ipv6,
		FallbackIPv4: append([]string(nil), ipv4...),
		FallbackIPv6: append([]string(nil), ipv6...),
	}, nil
}

func parseResolvers(input string, ipv6 bool) ([]string, error) {
	if input == "" {
		return nil, nil
	}
	var result []string
	seen := map[netip.Addr]bool{}
	for _, raw := range strings.Split(input, ",") {
		addr, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.Is6() != ipv6 ||
			addr.IsUnspecified() || addr.IsMulticast() || addr.String() == "255.255.255.255" ||
			ipv6 && addr.IsLinkLocalUnicast() {
			return nil, fmt.Errorf("%q must be an unscoped unicast address of the matching IP family", raw)
		}
		if !seen[addr] {
			result = append(result, addr.String())
			seen[addr] = true
		}
	}
	return result, nil
}
