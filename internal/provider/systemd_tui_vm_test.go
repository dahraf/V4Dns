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

type terminalTestDriver struct {
	output bytes.Buffer
	needle string
	sent   bool
	input  io.Writer
	keys   string
}

func (driver *terminalTestDriver) Write(data []byte) (int, error) {
	n, err := driver.output.Write(data)
	if !driver.sent && bytes.Contains(driver.output.Bytes(), []byte(driver.needle)) {
		driver.sent = true
		if _, sendErr := io.WriteString(driver.input, driver.keys); sendErr != nil {
			return n, sendErr
		}
	}
	return n, err
}

// Feed keys only after the actual prompt appears. Terminal initialization
// can consume input while negotiating tty capabilities.
func runSetupOnPTY(ctx context.Context, command, needle, keys string) (string, bool, error) {
	cmd := exec.CommandContext(ctx, "script", "-qefc", command, "/dev/null")
	cmd.Env = append(os.Environ(), "TERM=screen-256color", "COLORFGBG=15;0")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", false, err
	}
	defer stdin.Close()
	driver := &terminalTestDriver{needle: needle, input: stdin, keys: keys}
	cmd.Stdout, cmd.Stderr = driver, driver
	err = cmd.Run()
	return driver.output.String(), driver.sent, err
}

func verifyTerminalSetupOnVM(t *testing.T, ctx context.Context, binaryPath string) {
	t.Helper()
	command := "'" + strings.ReplaceAll(binaryPath, "'", "'\\''") + "' setup --ipv6 off --dns-v4 '127.0.0.2#dns.fixture.test'"
	run := func(keys string) string {
		t.Helper()
		out, sent, err := runSetupOnPTY(ctx, command, "Apply the reviewed DNS configuration", keys)
		if err != nil {
			t.Fatalf("TUI command: %v\n%s", err, out)
		}
		if !sent {
			t.Fatalf("TUI did not display an apply choice after review:\n%s", out)
		}
		return out
	}
	out := run("\r")
	if !strings.Contains(out, "Setup closed") || !strings.Contains(out, "DNSSEC=yes") {
		t.Fatalf("default option did not close the reviewed TUI:\n%s", out)
	}
	for _, path := range []string{ResolvedDropIn, StateFile} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("TUI exit unexpectedly wrote %s: %v", path, err)
		}
	}
	out = run("\x1b[B\r")
	if !strings.Contains(out, "DNS applied and verified") {
		t.Fatalf("selecting apply did not complete the reviewed TUI:\n%s", out)
	}
	config, err := os.ReadFile(ResolvedDropIn)
	if err != nil || !bytes.Contains(config, []byte("DNS=127.0.0.2#dns.fixture.test\n")) {
		t.Fatalf("TUI applied unexpected resolver settings: %q, %v", config, err)
	}
	if result, err := exec.CommandContext(ctx, binaryPath, "rollback").CombinedOutput(); err != nil {
		t.Fatalf("terminal setup rollback: %s (%v)", result, err)
	}
	t.Log("Terminal setup presented the exact secure configuration, canceled safely by default, then applied and rolled back after explicit selection.")
}
