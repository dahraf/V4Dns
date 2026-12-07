package provider

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNetworkManagerHostedVM(t *testing.T) {
	if os.Getenv("V4DNS_NETWORKMANAGER_VM") != "1" {
		t.Skip("requires the isolated NetworkManager VM job")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Geteuid() != 0 {
		t.Fatal("refusing to alter DNS outside the disposable GitHub-hosted runner")
	}

	const oldDNS = "192.0.2.2"
	const newDNS = "192.0.2.3"
	const dhcpDNS = "192.0.2.1"
	const device = "v4dnsnm"
	uuid, binaryPath := os.Getenv("V4DNS_NM_UUID"), os.Getenv("V4DNS_VM_BIN")
	if err := validateConnectionUUID(uuid); err != nil || binaryPath == "" {
		t.Fatalf("requires the fixture's UUID and CLI path: %v", err)
	}
	for _, path := range []string{NetworkManagerStateFile, StateFile, ResolvedDropIn} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("test needs a clean host, existing or inaccessible path %s: %v", path, err)
		}
	}
	for _, address := range []string{oldDNS, newDNS, dhcpDNS} {
		runNXDomainFixture(t, address+":53")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	run := func(binary string, args ...string) string {
		t.Helper()
		output, err := exec.CommandContext(ctx, binary, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", binary, args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	profile := func(property string) string {
		t.Helper()
		return run("nmcli", "-g", property, "connection", "show", "uuid", uuid)
	}
	activeDNS := func(expected string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			raw := run("resolvectl", "dns", device)
			_, values, ok := strings.Cut(raw, ":")
			servers := strings.Fields(values)
			if ok && len(servers) == 2 && slices.Contains(servers, expected) && slices.Contains(servers, dhcpDNS) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected manual DNS %s and DHCP DNS %s, got %q", expected, dhcpDNS, raw)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	before := run("nmcli", "-g", "IP4.ADDRESS", "device", "show", device)
	if !strings.HasPrefix(before, "192.0.2.") || !strings.HasSuffix(before, "/24") {
		t.Fatalf("expected a DHCP lease on the fixture, got %q", before)
	}
	policy := profile("ipv4.ignore-auto-dns,ipv4.dns-priority,ipv4.dns-search,ipv4.method,ipv4.never-default,ipv6.method")
	activeDNS(oldDNS)
	args := []string{"apply", "--connection", uuid, "--dns-v4", newDNS, "--ipv6", "off"}
	t.Log(run(binaryPath, append(args, "--dry-run")...))
	if got := profile("ipv4.dns"); got != oldDNS {
		t.Fatalf("preview changed the DNS profile: %q", got)
	}
	if _, err := os.Lstat(NetworkManagerStateFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview wrote the rollback record: %v", err)
	}

	t.Log(run(binaryPath, append(args, "--yes")...))
	if got := profile("ipv4.dns"); got != newDNS {
		t.Fatalf("apply did not update the DNS profile: %q", got)
	}
	activeDNS(newDNS)

	const externalDNS = "192.0.2.4"
	run("nmcli", "connection", "modify", "uuid", uuid, "ipv4.dns", externalDNS)
	output, err := exec.CommandContext(ctx, binaryPath, "rollback").CombinedOutput()
	if err == nil || !strings.Contains(string(output), "changed") {
		t.Fatalf("rollback should refuse an external profile edit: %v\n%s", err, output)
	}
	if got := profile("ipv4.dns"); got != externalDNS {
		t.Fatalf("conflicted rollback overwrote the external edit: %q", got)
	}

	run("nmcli", "connection", "modify", "uuid", uuid, "ipv4.dns", newDNS)
	t.Log(run(binaryPath, "rollback"))
	if got := profile("ipv4.dns"); got != oldDNS {
		t.Fatalf("rollback did not restore the DNS profile: %q", got)
	}
	activeDNS(oldDNS)
	if _, err := os.Lstat(NetworkManagerStateFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback record should be gone: %v", err)
	}
	if got := profile("ipv4.ignore-auto-dns,ipv4.dns-priority,ipv4.dns-search,ipv4.method,ipv4.never-default,ipv6.method"); got != policy {
		t.Fatalf("connection policy changed: before %q, after %q", policy, got)
	}
	if got := run("nmcli", "-g", "IP4.ADDRESS", "device", "show", device); got != before {
		t.Fatalf("DHCP lease address changed: before %q, after %q", before, got)
	}
}
