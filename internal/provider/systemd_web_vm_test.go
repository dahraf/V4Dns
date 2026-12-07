package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func verifyBrowserSetupOnVM(t *testing.T, ctx context.Context, binaryPath string) {
	t.Helper()
	port, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, number, err := net.SplitHostPort(port.Addr().String())
	port.Close()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, "setup", "--web", "--port", number)
	var errorsOut bytes.Buffer
	cmd.Stderr = &errorsOut
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	scanner := bufio.NewScanner(stdout)
	var address *url.URL
	for scanner.Scan() {
		raw, ok := strings.CutPrefix(scanner.Text(), "Open in your local browser: ")
		if ok {
			address, err = url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if address == nil || address.Fragment == "" {
		t.Fatal("browser setup did not publish its local session URL")
	}
	host := "http://" + address.Host
	do := func(method, path, body string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, host+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+address.Fragment)
		req.Header.Set("Origin", host)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s %s: %v, status %d, body %s", method, path, err, resp.StatusCode, data)
		}
		return data
	}
	page := do(http.MethodGet, "/", "", http.StatusOK)
	if !bytes.Contains(page, []byte("/setup.js")) {
		t.Fatal("the embedded setup page is missing")
	}
	out := do(http.MethodPost, "/api/review",
		`{"ipv6":"off","dns_v4":"127.0.0.2#dns.fixture.test","dns_over_tls":"yes","dnssec":"yes","fallback":"none","advanced":{"Cache":"no-negative"}}`, http.StatusOK)
	var review struct {
		ID     string `json:"id"`
		Config string `json:"config"`
	}
	if err := json.Unmarshal(out, &review); err != nil || review.ID == "" || !strings.Contains(review.Config, "Cache=no-negative\n") {
		t.Fatalf("advanced setting absent from browser preview: %s (%v)", out, err)
	}
	for _, path := range []string{ResolvedDropIn, StateFile} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("browser review wrote %s: %v", path, err)
		}
	}
	do(http.MethodPost, "/api/apply", `{"id":"`+review.ID+`"}`, http.StatusOK)
	applied, err := os.ReadFile(ResolvedDropIn)
	if err != nil || string(applied) != review.Config {
		t.Fatalf("browser applied a different configuration: %s (%v)", applied, err)
	}
	do(http.MethodPost, "/api/close", "{}", http.StatusOK)
	if result, err := exec.CommandContext(ctx, binaryPath, "rollback").CombinedOutput(); err != nil {
		t.Fatalf("browser setup rollback: %s (%v)", result, err)
	}
	t.Log("Browser setup generated a review, applied exactly that review, verified strict DNS, and rolled back.")
}
