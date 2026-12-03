package provider

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestVerifyResolvedSecurity(t *testing.T) {
	const good = "isc.org: 192.0.2.53\n-- Information acquired via protocol DNS in 4ms.\n-- Data is authenticated: yes; Data was acquired via local or encrypted transport: yes\n-- Data from: network\n"
	for _, tc := range []struct {
		name, tls, sec, positive, negative string
		negativeError, wantError           bool
	}{
		{"verified", "Global: yes", "Global: yes", good, "DNSSEC validation failed: missing-key", true, false},
		{"opportunistic TLS", "Global: opportunistic", "Global: yes", good, "", false, true},
		{"dnssec downgrade", "Global: yes", "Global: allow-downgrade", good, "", false, true},
		{"only a link says yes", "Link 2 (eth0): yes", "Global: yes", good, "", false, true},
		{"cache only", "Global: yes", "Global: yes", strings.Replace(good, "from: network", "from: cache", 1), "", false, true},
		{"unsigned", "Global: yes", "Global: yes", strings.Replace(good, "authenticated: yes", "authenticated: no", 1), "", false, true},
		{"plaintext", "Global: yes", "Global: yes", strings.Replace(good, "transport: yes", "transport: no", 1), "", false, true},
		{"dnssec bogus accepted", "Global: yes", "Global: yes", good, "", false, true},
		{"generic servfail", "Global: yes", "Global: yes", good, "server returned SERVFAIL", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(_ context.Context, args ...string) (string, error) {
				switch args[0] {
				case "dnsovertls":
					return tc.tls, nil
				case "dnssec":
					return tc.sec, nil
				}
				if args[len(args)-1] == "isc.org." {
					return tc.positive, nil
				}
				if tc.negativeError {
					return tc.negative, errors.New("exit status 1")
				}
				return tc.negative, nil
			}
			if err := verifyResolvedSecurity(context.Background(), run); (err != nil) != tc.wantError {
				t.Fatalf("got %v, wantError=%t", err, tc.wantError)
			}
		})
	}
}

func TestEffectiveDNSNormalizesIPv6WithTLSIdentity(t *testing.T) {
	if err := checkResolvedDNS("[Resolve]\nDNS=2001:db8::53#dns.example\n", "Global: 2001:db8:0:0:0:0:0:53#dns.example\n"); err != nil {
		t.Fatal(err)
	}
	if err := checkResolvedDNS("[Resolve]\nDNS=192.0.2.53#dns.example\n", "Global: 192.0.2.53\n"); err == nil {
		t.Fatal("effective DNS without required TLS identity unexpectedly matched")
	}
}
