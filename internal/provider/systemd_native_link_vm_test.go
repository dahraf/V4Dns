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
	binary := os.Getenv("V4DNS_VM_BIN")
	if binary == "" {
		t.Fatal("terminal guard test requires the V4Dns CLI path")
	}
	command := "'" + strings.ReplaceAll(binary, "'", "'\\''") + "' setup --ipv6 off"
	out, sent, err := runSetupStepsOnPTY(ctx, command,
		terminalPrompt{"Install / review DNS configuration", "\r"},
		terminalPrompt{"Keep current resolver addresses", "\r"},
		terminalPrompt{"Inspect active DNS and exit", "\x1b[B\x1b[B\r"},
	)
	if err != nil || !sent {
		t.Fatalf("inspect active DNS from blocked setup: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Setup blocked", "An interface already supplies DNS.",
		"(v4dnsdhcp): 203.0.113.53", "(v4dnsstat): 198.51.100.53",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("terminal setup did not show %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Apply the reviewed DNS configuration") {
		t.Fatalf("blocked setup exposed apply:\n%s", out)
	}
	assertClean()
	t.Log("Native DHCP and static link DNS blocked secure apply. The TUI displayed the reason and offered read-only diagnostics.")
}
