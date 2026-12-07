package provider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oldResolvedConfig = managedMarker + "\n[Resolve]\nDNS=8.8.8.8\n"
const newResolvedConfig = managedMarker + "\n[Resolve]\nDNS=1.1.1.1\n"

func TestCheckResolvedDNS(t *testing.T) {
	cfg := managedMarker + "\n[Resolve]\nDNS=8.8.8.8 2606:4700:4700::1111\n"
	for _, tc := range []struct {
		name, output string
		wantError    bool
	}{
		{"matches", "Global: 8.8.8.8 2606:4700:4700:0:0:0:0:1111\nLink 2 (eth0):\n", false},
		{"extra global", "Global: 9.9.9.9 8.8.8.8 2606:4700:4700::1111", true},
		{"missing IPv6", "Global: 8.8.8.8", true},
		{"missing global record", "Link 2 (eth0):\n", true},
		{"per-link DNS returned", "Global: 8.8.8.8 2606:4700:4700::1111\nLink 2 (eth0): 192.0.2.1\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkResolvedDNS(cfg, tc.output); (err != nil) != tc.wantError {
				t.Fatalf("got %v, wantError=%t", err, tc.wantError)
			}
		})
	}
}

func TestCheckResolvedDNSWrappedLists(t *testing.T) {
	config := "[Resolve]\nDNS=8.8.8.8#dns.google 1.1.1.1#one.one.one 2001:4860:4860::8888#dns.google 2606:4700:4700::1111#one.one.one\n"
	output := "Global: 8.8.8.8#dns.google 1.1.1.1#one.one.one\n" +
		"        2001:4860:4860::8888#dns.google 2606:4700:4700::1111#one.one.one\n"
	if err := checkResolvedDNS(config, output+"Link 2 (eth0):\n"); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"Link 2 (eth0)", "Delegate vpn"} {
		withLink := output + scope + ":\n        2001:db8::53\n"
		if err := checkResolvedDNS(config, withLink); err == nil || !strings.Contains(err.Error(), scope+": 2001:db8::53") {
			t.Fatalf("expected wrapped DNS for %s to be reported, got %v", scope, err)
		}
	}
}

func TestResolvedFailurePreservesPreviousRollback(t *testing.T) {
	for _, failure := range []string{"restart", "verification"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			files := resolvedFiles{
				target:  filepath.Join(dir, "drop-in", "60-v4dns.conf"),
				state:   filepath.Join(dir, "state", "state.json"),
				backups: filepath.Join(dir, "state", "backups"),
			}
			ctx := context.Background()
			okay := func(context.Context) error { return nil }
			if err := applyResolvedDropIn(ctx, files, oldResolvedConfig, okay, okay); err != nil {
				t.Fatal(err)
			}
			oldState, err := os.ReadFile(files.state)
			if err != nil {
				t.Fatal(err)
			}
			restarts := 0
			restart := func(ctx context.Context) error {
				restarts++
				if restarts == 1 && failure == "restart" {
					return errors.New("test restart failure")
				}
				return ctx.Err()
			}
			verify := func(context.Context) error {
				return checkResolvedDNS(newResolvedConfig, "Global: 9.9.9.9 1.1.1.1\n")
			}
			err = applyResolvedDropIn(ctx, files, newResolvedConfig, restart, verify)
			if err == nil || !strings.Contains(err.Error(), "previous configuration was restored") {
				t.Fatalf("expected a recovered failure, got %v", err)
			}
			if restarts != 2 {
				t.Fatalf("got %d restarts, want 2", restarts)
			}
			if got, err := os.ReadFile(files.target); err != nil || string(got) != oldResolvedConfig {
				t.Fatalf("previous config not restored: %q, %v", got, err)
			}
			if got, err := os.ReadFile(files.state); err != nil || string(got) != string(oldState) {
				t.Fatalf("previous rollback state not preserved: %q, %v", got, err)
			}
			if err := rollbackResolvedDropIn(ctx, files, okay); err != nil {
				t.Fatalf("previous rollback no longer works: %v", err)
			}
			if _, err := os.Stat(files.target); !os.IsNotExist(err) {
				t.Fatalf("expected original no-drop-in state, got %v", err)
			}
		})
	}
}

func TestResolvedUnchangedConfigIsVerified(t *testing.T) {
	dir := t.TempDir()
	files := resolvedFiles{target: filepath.Join(dir, "dns.conf"), state: filepath.Join(dir, "state.json"), backups: filepath.Join(dir, "backup")}
	okay := func(context.Context) error { return nil }
	if err := applyResolvedDropIn(context.Background(), files, oldResolvedConfig, okay, okay); err != nil {
		t.Fatal(err)
	}
	noRestart := func(context.Context) error { t.Fatal("identical configuration triggered a restart"); return nil }
	verify := func(context.Context) error { return errors.New("runtime DNS differs") }
	if err := applyResolvedDropIn(context.Background(), files, oldResolvedConfig, noRestart, verify); err == nil {
		t.Fatal("identical file must not skip runtime verification")
	}
}

func TestResolvedManualRollbackCanRetryRestart(t *testing.T) {
	dir := t.TempDir()
	files := resolvedFiles{target: filepath.Join(dir, "dns.conf"), state: filepath.Join(dir, "state.json"), backups: filepath.Join(dir, "backup")}
	ctx := context.Background()
	okay := func(context.Context) error { return nil }
	for _, config := range []string{oldResolvedConfig, newResolvedConfig} {
		if err := applyResolvedDropIn(ctx, files, config, okay, okay); err != nil {
			t.Fatal(err)
		}
	}
	failedRestart := func(context.Context) error { return errors.New("test restart failure") }
	if err := rollbackResolvedDropIn(ctx, files, failedRestart); err == nil {
		t.Fatal("expected a restart failure")
	}
	if _, err := os.Stat(files.state); err != nil {
		t.Fatalf("rollback state was not retained: %v", err)
	}
	if err := rollbackResolvedDropIn(ctx, files, okay); err != nil {
		t.Fatalf("restart retry failed: %v", err)
	}
	if got, err := os.ReadFile(files.target); err != nil || string(got) != oldResolvedConfig {
		t.Fatalf("previous config not restored: %q, %v", got, err)
	}
	if _, err := os.Stat(files.state); !os.IsNotExist(err) {
		t.Fatalf("successful rollback should clear its state, got %v", err)
	}
}

func TestResolvedApplyRefusesDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	files := resolvedFiles{
		target:  filepath.Join(dir, "60-v4dns.conf"),
		state:   filepath.Join(dir, "state.json"),
		backups: filepath.Join(dir, "backups"),
	}
	missing := filepath.Join(dir, "missing.conf")
	if err := os.Symlink(missing, files.target); err != nil {
		t.Fatal(err)
	}
	unexpected := func(context.Context) error {
		t.Fatal("restart or verification ran despite an unmanaged symlink")
		return nil
	}
	if err := applyResolvedDropIn(context.Background(), files, managedMarker, unexpected, unexpected); err == nil {
		t.Fatal("expected a refusal for an unmanaged symlink")
	}
	if target, err := os.Readlink(files.target); err != nil || target != missing {
		t.Fatalf("symlink changed: %q, %v", target, err)
	}
	if _, err := os.Stat(files.state); !os.IsNotExist(err) {
		t.Fatalf("rollback state should be absent, got %v", err)
	}
}
