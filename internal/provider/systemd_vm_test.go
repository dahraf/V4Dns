package provider

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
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
	second := managedMarker + "\n[Resolve]\nDNS=127.0.0.3\n"
	apply := func(config string) error {
		return ApplySystemdResolved(ctx, ApplyOptions{Config: config})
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
	if err := apply(first); err != nil {
		t.Fatalf("initial apply: %v", err)
	}
	assertDNS(first)
	originalState, err := os.ReadFile(StateFile)
	if err != nil {
		t.Fatal(err)
	}
	conflictingConfig := []byte("[Resolve]\nDNS=127.0.0.4\n")
	if err := os.WriteFile(conflict, conflictingConfig, 0644); err != nil {
		t.Fatal(err)
	}
	if err := apply(second); err == nil || !strings.Contains(err.Error(), "effective global DNS differs") ||
		!strings.Contains(err.Error(), "previous configuration was restored") {
		t.Fatalf("expected runtime mismatch with successful recovery, got %v", err)
	}
	if got, err := os.ReadFile(ResolvedDropIn); err != nil || string(got) != first {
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
	if err := RollbackSystemdResolved(ctx); err != nil {
		t.Fatalf("previous rollback: %v", err)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected clean host after rollback, got %v", err)
	}
}

func runNXDomainFixture(t *testing.T, address string) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", address)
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
			_, _ = conn.WriteTo(buf[:end+5], client)
		}
	}()
}
