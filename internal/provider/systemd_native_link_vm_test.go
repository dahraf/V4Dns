package provider

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestResolvedNativeLinkGuard(t *testing.T) {
	if os.Getenv("V4DNS_RESOLVED_VM") != "1" {
		t.Skip("requires native networkd links on a disposable VM")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Geteuid() != 0 {
		t.Fatal("refusing to alter DNS outside the disposable GitHub-hosted runner")
	}
	assertClean := func() {
		t.Helper()
		for _, path := range []string{ResolvedDropIn, StateFile} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected DNS configuration or rollback file %s: %v", path, err)
			}
		}
	}
	assertClean()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	config := managedMarker + "\n[Resolve]\nDNS=127.0.0.2#dns.fixture.test\nDNSOverTLS=yes\nDNSSEC=yes\n"
	err := ApplySystemdResolved(ctx, ApplyOptions{Config: config, Secure: true})
	if err == nil || !strings.Contains(err.Error(), "per-link DNS servers are active") ||
		!strings.Contains(err.Error(), "(v4dnsdhcp): 203.0.113.53") ||
		!strings.Contains(err.Error(), "(v4dnsstat): 198.51.100.53") {
		t.Fatalf("expected safe refusal of both native DNS sources, got %v", err)
	}
	assertClean()
	t.Log("Native DHCP-provided and static per-link DNS both blocked secure apply without writing managed configuration or state.")
}
