package provider

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

type terminalPrompt struct{ needle, keys string }

type terminalTestDriver struct {
	output  bytes.Buffer
	offset  int
	input   io.Writer
	prompts []terminalPrompt
}

func (driver *terminalTestDriver) Write(data []byte) (int, error) {
	n, err := driver.output.Write(data)
	for len(driver.prompts) > 0 {
		prompt := driver.prompts[0]
		match := bytes.Index(driver.output.Bytes()[driver.offset:], []byte(prompt.needle))
		if match < 0 {
			break
		}
		driver.offset += match + len(prompt.needle)
		driver.prompts = driver.prompts[1:]
		if prompt.keys == "" {
			continue
		}
		if _, sendErr := io.WriteString(driver.input, prompt.keys); sendErr != nil {
			return n, sendErr
		}
	}
	return n, err
}

// Feed keys only after the actual prompt appears. Terminal initialization
// can consume input while negotiating tty capabilities.
func runSetupOnPTY(ctx context.Context, command, needle, keys string) (string, bool, error) {
	return runSetupStepsOnPTY(ctx, command, terminalPrompt{needle, keys})
}

func runSetupStepsOnPTY(ctx context.Context, command string, prompts ...terminalPrompt) (string, bool, error) {
	cmd := exec.CommandContext(ctx, "script", "-qefc", command, "/dev/null")
	cmd.Env = append(os.Environ(), "TERM=screen-256color", "COLORFGBG=15;0")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", false, err
	}
	defer stdin.Close()
	driver := &terminalTestDriver{input: stdin, prompts: prompts}
	cmd.Stdout, cmd.Stderr = driver, driver
	err = cmd.Run()
	return driver.output.String(), len(driver.prompts) == 0, err
}

func verifyTerminalSetupOnVM(t *testing.T, ctx context.Context, binaryPath string) {
	t.Helper()
	command := "'" + strings.ReplaceAll(binaryPath, "'", "'\\''") + "' setup --ipv6 off --dns-v4 '127.0.0.2#dns.fixture.test'"
	run := func(result ...terminalPrompt) (string, error) {
		t.Helper()
		prompts := []terminalPrompt{
			{"Install / review DNS configuration", "\r"},
			{"Keep current resolver addresses", "\r"},
		}
		out, sent, err := runSetupStepsOnPTY(ctx, command, append(prompts, result...)...)
		if !sent {
			t.Fatalf("TUI did not display an apply choice after review: %v\n%s", err, out)
		}
		return out, err
	}
	out, sent, err := runSetupStepsOnPTY(ctx, command+" --review",
		terminalPrompt{"Apply changes", "\r"},
		terminalPrompt{"DNS status and live test", "\x1b[B\x1b[B\x1b[B\x1b[B\r"},
	)
	if err != nil || !sent || !strings.Contains(out, "V4Dns menu") {
		t.Fatalf("default review action did not return to the menu: %v\n%s", err, out)
	}
	for _, path := range []string{ResolvedDropIn, installJournalPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("TUI exit unexpectedly wrote %s: %v", path, err)
		}
	}
	out, err = run(
		terminalPrompt{"Apply changes", "d"},
		terminalPrompt{"Proposed configuration for", ""},
		terminalPrompt{"TCP/853) · passed", "d"},
		terminalPrompt{"Apply changes", "\x1b[C\x1b[C\r"},
		terminalPrompt{"Installation complete", "\r"},
	)
	if err != nil || !strings.Contains(out, "After installation (live)") {
		t.Fatalf("selecting apply did not complete the reviewed TUI: %v\n%s", err, out)
	}
	backupAt := strings.Index(out, "Backup saved:")
	writeAt := strings.Index(out, "Configuration written:")
	if backupAt < 0 || writeAt <= backupAt || !strings.Contains(out, "TCP/853) · passed") {
		t.Fatalf("TUI output did not show a passed probe and backup before writes:\n%s", out)
	}
	config, err := os.ReadFile(ResolvedDropIn)
	if err != nil || !bytes.Contains(config, []byte("DNS=127.0.0.2#dns.fixture.test\n")) {
		t.Fatalf("TUI applied unexpected resolver settings: %q, %v", config, err)
	}
	journal, err := readInstallJournal()
	if err != nil || journal.Active == "" || journal.Pending != "" {
		t.Fatalf("missing active backup: %+v %v", journal, err)
	}
	record, err := readInstallRecord(journal.Active)
	if err != nil || len(record.Files) != 1 || record.Files[0].Before != nil || record.Snapshot["/etc/resolv.conf symlink"] == "" {
		t.Fatalf("incomplete DNS backup: %v", err)
	}
	log, err := InstallLog(journal.Active)
	if err != nil || !bytes.Contains(log, []byte("Live DNS verification passed.")) {
		t.Fatalf("saved installation log is incomplete: %v\n%s", err, log)
	}
	out, sent, err = runSetupStepsOnPTY(ctx, command,
		terminalPrompt{"Backups and restore", "\x1b[B\x1b[B\r"},
		terminalPrompt{"Restore the latest DNS backup", "\x1b[B\r"},
		terminalPrompt{"restored and verified.", ""},
		terminalPrompt{"Exit", "\x1b[B\x1b[B\x1b[B\x1b[B\r"},
	)
	if err != nil || !sent || !strings.Contains(out, journal.Active) {
		t.Fatalf("restore from Backups failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore left a managed drop-in: %v", err)
	}
	journal, err = readInstallJournal()
	if err != nil || journal.Active != "" || journal.Pending != "" {
		t.Fatalf("restore did not close the recovery journal: %+v %v", journal, err)
	}

	const override = "/run/systemd/resolved.conf.d/99-v4dns-ci-install-failure.conf"
	if _, err := os.Lstat(override); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failure fixture already exists: %v", err)
	}
	if err := os.WriteFile(override, []byte("[Resolve]\nDNSSEC=no\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(override) })
	out, err = run(
		terminalPrompt{"Apply changes", "\x1b[C\x1b[C\r"},
		terminalPrompt{"DNS change failed", ""},
		terminalPrompt{"previous DNS configuration was restored", "\r"},
	)
	if err == nil || !strings.Contains(out, "DNS backup was restored") {
		t.Fatalf("verification failure did not restore backup: %v\n%s", err, out)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("automatic recovery left a managed drop-in: %v", err)
	}
	t.Log("Terminal install saved a backup, restored it through the Backups menu, and automatically recovered from failed DNS verification.")
}
