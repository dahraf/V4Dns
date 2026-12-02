package provider

import (
	"reflect"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreStateFileRestoresPreviousManagedContent(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "60-v4dns.conf")
	backup := filepath.Join(dir, "previous.bak")
	previous := []byte("# previous managed content\n[Resolve]\nDNS=9.9.9.9\n")
	applied := []byte("# Managed by V4Dns. test\n[Resolve]\nDNS=8.8.8.8\n")
	if err := os.WriteFile(backup, previous, 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(target, applied, 0644); err != nil { t.Fatal(err) }
	sum := sha256.Sum256(applied)
	st := state{Version: 1, TargetPath: target, BackupPath: backup, PreviousExists: true, AppliedSHA256: hex.EncodeToString(sum[:])}
	if err := restoreStateFile(st); err != nil { t.Fatal(err) }
	got, err := os.ReadFile(target)
	if err != nil { t.Fatal(err) }
	if string(got) != string(previous) { t.Fatalf("got %q, want %q", got, previous) }
}

func TestRestoreStateFileRefusesToOverwriteLaterChanges(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "60-v4dns.conf")
	backup := filepath.Join(dir, "previous.bak")
	if err := os.WriteFile(backup, []byte("previous"), 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(target, []byte("administrator edit"), 0644); err != nil { t.Fatal(err) }
	st := state{Version: 1, TargetPath: target, BackupPath: backup, PreviousExists: true, AppliedSHA256: "not-the-current-hash"}
	if err := restoreStateFile(st); err == nil { t.Fatal("expected guarded rollback to refuse a modified file") }
	got, err := os.ReadFile(target)
	if err != nil { t.Fatal(err) }
	if string(got) != "administrator edit" { t.Fatalf("later edit was changed: %q", got) }
}

func TestRestoreStateFileRemovesNewManagedDropIn(t *testing.T) {
	target := filepath.Join(t.TempDir(), "60-v4dns.conf")
	applied := []byte("# Managed by V4Dns. test\n[Resolve]\nDNS=8.8.8.8\n")
	if err := os.WriteFile(target, applied, 0644); err != nil { t.Fatal(err) }
	sum := sha256.Sum256(applied)
	st := state{Version: 1, TargetPath: target, PreviousExists: false, AppliedSHA256: hex.EncodeToString(sum[:])}
	if err := restoreStateFile(st); err != nil { t.Fatal(err) }
	if _, err := os.Stat(target); !os.IsNotExist(err) { t.Fatalf("expected managed file to be removed, stat err=%v", err) }
}


func TestParseResolvedPerLinkDNS(t *testing.T) {
	input := "Global: 8.8.8.8 1.1.1.1\n" +
		"Link 2 (ens3): 192.0.2.53 192.0.2.54\n" +
		"Link 3 (lo):\n"
	got := parseResolvedPerLinkDNS(input)
	want := []string{"Link 2 (ens3): 192.0.2.53 192.0.2.54"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestParseResolvedPerLinkDNSAllowsGlobalOnly(t *testing.T) {
	input := "Global: 8.8.8.8 1.1.1.1\nLink 2 (ens3):\n"
	if got := parseResolvedPerLinkDNS(input); len(got) != 0 {
		t.Fatalf("expected no per-link DNS, got %#v", got)
	}
}
