package provider

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestResolvedHostedVM(t *testing.T) {
	if os.Getenv("V4DNS_RESOLVED_VM") != "1" {
		t.Skip("requires the isolated systemd-resolved VM job")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Geteuid() != 0 {
		t.Fatal("refusing to alter DNS outside the disposable GitHub-hosted runner")
	}
	const conflict = "/run/systemd/resolved.conf.d/99-v4dns-ci-conflict.conf"
	for _, path := range []string{ResolvedDropIn, StateFile, conflict} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("test needs a clean host, existing or inaccessible path %s: %v", path, err)
		}
	}
	t.Cleanup(func() {
		for _, path := range []string{conflict, ResolvedDropIn, StateFile} {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("cleanup %s: %v", path, err)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := restartResolved(ctx); err != nil {
			t.Errorf("cleanup restart: %v", err)
		}
	})

	// This fixture guarantees a real UDP DNS response without external DNS.
	for _, address := range []string{"127.0.0.2:53", "127.0.0.3:53"} {
		runNXDomainFixture(t, address)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	defer cancel()
	first := managedMarker + "\n[Resolve]\nDNS=127.0.0.2\n"
	binaryPath := os.Getenv("V4DNS_VM_BIN")
	if binaryPath == "" {
		t.Fatal("V4DNS_VM_BIN must point to the compiled CLI")
	}
	run := func(args ...string) error {
		out, err := exec.CommandContext(ctx, binaryPath, args...).CombinedOutput()
		if err != nil {
			return errors.New(strings.TrimSpace(string(out)) + ": " + err.Error())
		}
		t.Logf("%s", out)
		return nil
	}
	assertDNS := func(config string) {
		t.Helper()
		output, err := resolvedDNSOutput(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkResolvedDNS(config, output); err != nil {
			t.Fatalf("%v\n%s", err, output)
		}
	}
	if err := run("apply", "--dns-v4", "127.0.0.2", "--ipv6", "off", "--dry-run"); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry run unexpectedly wrote a configuration: %v", err)
	}
	if err := run("apply", "--dns-v4", "127.0.0.2", "--ipv6", "off", "--yes"); err != nil {
		t.Fatalf("initial apply: %v", err)
	}
	assertDNS(first)
	originalConfig, err := os.ReadFile(ResolvedDropIn)
	if err != nil {
		t.Fatal(err)
	}
	originalState, err := os.ReadFile(StateFile)
	if err != nil {
		t.Fatal(err)
	}
	conflictingConfig := []byte("[Resolve]\nDNS=127.0.0.4\n")
	if err := os.WriteFile(conflict, conflictingConfig, 0644); err != nil {
		t.Fatal(err)
	}
	if err := run("apply", "--dns-v4", "127.0.0.3", "--ipv6", "off", "--yes"); err == nil || !strings.Contains(err.Error(), "effective global DNS differs") ||
		!strings.Contains(err.Error(), "previous configuration was restored") {
		t.Fatalf("expected runtime mismatch with successful recovery, got %v", err)
	}
	if got, err := os.ReadFile(ResolvedDropIn); err != nil || !bytes.Equal(got, originalConfig) {
		t.Fatalf("managed drop-in changed: %q, %v", got, err)
	}
	if got, err := os.ReadFile(StateFile); err != nil || !bytes.Equal(got, originalState) {
		t.Fatalf("previous rollback record was not preserved: %v", err)
	}
	if got, err := os.ReadFile(conflict); err != nil || !bytes.Equal(got, conflictingConfig) {
		t.Fatalf("administrator drop-in changed: %q, %v", got, err)
	}

	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	if err := restartResolved(ctx); err != nil {
		t.Fatal(err)
	}
	assertDNS(first)
	if err := run("rollback"); err != nil {
		t.Fatalf("previous rollback: %v", err)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected clean host after rollback, got %v", err)
	}
}

func TestResolvedIPv6HostedVM(t *testing.T) {
	if os.Getenv("V4DNS_RESOLVED_VM") != "1" {
		t.Skip("requires the isolated systemd-resolved VM job")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Geteuid() != 0 {
		t.Fatal("refusing to alter DNS outside the disposable GitHub-hosted runner")
	}
	const upstream = "fd42:1745:57::53"
	for _, path := range []string{ResolvedDropIn, StateFile} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("test needs a clean host, existing or inaccessible path %s: %v", path, err)
		}
	}
	t.Cleanup(func() {
		for _, path := range []string{ResolvedDropIn, StateFile} {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("cleanup %s: %v", path, err)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := restartResolved(ctx); err != nil {
			t.Errorf("cleanup restart: %v", err)
		}
	})
	runNXDomainFixture(t, net.JoinHostPort(upstream, "53"))
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	binaryPath := os.Getenv("V4DNS_VM_BIN")
	run := func(args ...string) {
		t.Helper()
		output, err := exec.CommandContext(ctx, binaryPath, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("v4dns %v: %v\n%s", args, err, output)
		}
		t.Logf("%s", output)
	}
	run("apply", "--dns-v6", upstream, "--ipv6", "on", "--yes")
	output, err := resolvedDNSOutput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkResolvedDNS("[Resolve]\nDNS="+upstream+"\n", output); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	run("rollback")
	for _, path := range []string{ResolvedDropIn, StateFile} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be absent after rollback: %v", path, err)
		}
	}
}

func runNXDomainFixture(t *testing.T, address string) {
	t.Helper()
	conn, err := net.ListenPacket("udp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, client, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 17 || binary.BigEndian.Uint16(buf[4:6]) != 1 {
				continue
			}
			// Preserve the full question but strip any EDNS additional records.
			end := 12
			for end < n && buf[end] > 0 && buf[end] <= 63 {
				end += 1 + int(buf[end])
			}
			if end+5 > n || buf[end] != 0 {
				continue
			}
			binary.BigEndian.PutUint16(buf[2:4], 0x8183) // response, recursion available, NXDOMAIN
			clear(buf[6:12])
			response := buf[:end+5]
			if bytes.Equal(buf[12:end+1], []byte("\x07example\x03com\x00")) &&
				binary.BigEndian.Uint16(buf[end+1:end+3]) == 1 {
				binary.BigEndian.PutUint16(buf[2:4], 0x8180)
				binary.BigEndian.PutUint16(buf[6:8], 1)
				// One A answer: owner points at the question, TTL 30, documentation IP.
				response = append(response, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 30, 0, 4, 192, 0, 2, 53)
			}
			_, _ = conn.WriteTo(response, client)
		}
	}()
}
