package profile

import (
	"fmt"
	"net/netip"
	"strings"
)

// Custom accepts an explicit resolver set without adding public defaults.
// Include only the address families that were explicitly supplied.
func Custom(v4, v6 string) (DNSProfile, error) {
	return custom(v4, v6, false)
}

// SecureCustom requires a certificate name for every IP.
func SecureCustom(v4, v6 string) (DNSProfile, error) {
	return custom(v4, v6, true)
}

func custom(v4, v6 string, secure bool) (DNSProfile, error) {
	ipv4, err := parseResolvers(v4, false, secure)
	if err != nil {
		return DNSProfile{}, fmt.Errorf("invalid --dns-v4: %w", err)
	}
	ipv6, err := parseResolvers(v6, true, secure)
	if err != nil {
		return DNSProfile{}, fmt.Errorf("invalid --dns-v6: %w", err)
	}
	if len(ipv4) == 0 && len(ipv6) == 0 {
		return DNSProfile{}, fmt.Errorf("a custom profile requires at least one DNS address")
	}
	if secure {
		return DNSProfile{Name: "custom", Secure: true, IPv4: ipv4, IPv6: ipv6}, nil
	}
	return DNSProfile{
		Name: "custom",
		IPv4: ipv4, IPv6: ipv6,
		FallbackIPv4: append([]string(nil), ipv4...),
		FallbackIPv6: append([]string(nil), ipv6...),
	}, nil
}

func parseResolvers(input string, ipv6, secure bool) ([]string, error) {
	if input == "" {
		return nil, nil
	}
	var result []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(input, ",") {
		input := strings.TrimSpace(raw)
		ip, name, hasName := strings.Cut(input, "#")
		if secure {
			name = strings.ToLower(strings.TrimSuffix(name, "."))
			if !hasName || !validTLSName(name) {
				return nil, fmt.Errorf("%q must use IP#certificate-hostname in secure mode", raw)
			}
		} else if hasName {
			return nil, fmt.Errorf("%q specifies a certificate hostname without --secure", raw)
		}
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.Is6() != ipv6 ||
			addr.IsUnspecified() || addr.IsMulticast() || addr.String() == "255.255.255.255" ||
			ipv6 && addr.IsLinkLocalUnicast() {
			return nil, fmt.Errorf("%q must be an unscoped unicast address of the matching IP family", raw)
		}
		endpoint := addr.String()
		if secure {
			endpoint += "#" + name
		}
		if !seen[endpoint] {
			result = append(result, endpoint)
			seen[endpoint] = true
		}
	}
	return result, nil
}

func validTLSName(name string) bool {
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	if _, err := netip.ParseAddr(name); err == nil {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
