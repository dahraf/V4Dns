package provider

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestResolvedSecureHostedVM(t *testing.T) {
	if os.Getenv("V4DNS_RESOLVED_VM") != "1" {
		t.Skip("requires the isolated systemd-resolved VM job")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Geteuid() != 0 {
		t.Fatal("refusing to alter DNS outside the disposable GitHub-hosted runner")
	}
	binaryPath := os.Getenv("V4DNS_VM_BIN")
	if binaryPath == "" {
		t.Fatal("V4DNS_VM_BIN must point to the compiled CLI")
	}
	for _, path := range []string{ResolvedDropIn, StateFile} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("secure test requires clean state at %s: %v", path, err)
		}
	}
	startSecureVMFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, binaryPath, args...).CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() {
		_ = os.Remove(ResolvedDropIn)
		_ = os.Remove(StateFile)
		recovery, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := restartResolved(recovery); err != nil {
			t.Errorf("secure test cleanup: %v", err)
		}
	})

	flags := []string{"apply", "--secure", "--ipv6", "off", "--dns-v4", "127.0.0.2#dns.fixture.test"}
	out, err := run(append(flags, "--dry-run")...)
	if err != nil || !strings.Contains(out, "DNSSEC=yes") || !strings.Contains(out, "DNSOverTLS=yes") {
		t.Fatalf("secure dry run: %s (%v)", out, err)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry run wrote a configuration: %v", err)
	}
	const override = "/run/systemd/resolved.conf.d/99-v4dns-ci-policy.conf"
	if _, err := os.Lstat(override); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("secure test requires clean state at %s: %v", override, err)
	}
	t.Cleanup(func() { _ = os.Remove(override) })
	if err := os.WriteFile(override, []byte("[Resolve]\nDNSSEC=no\n"), 0644); err != nil {
		t.Fatal(err)
	}
	out, err = run(append(flags, "--yes")...)
	if err == nil || !strings.Contains(out, "expected strict global DNSOverTLS=yes and DNSSEC=yes") ||
		!strings.Contains(out, "previous configuration was restored") {
		t.Fatalf("effective DNSSEC override did not trigger recovery: %s (%v)", out, err)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovery left the managed drop-in: %v", err)
	}
	if err := os.Remove(override); err != nil {
		t.Fatal(err)
	}
	runSetup := func(answer, resolver string) (string, error) {
		command := "'" + strings.ReplaceAll(binaryPath, "'", "'\\''") + "' setup --plain --ipv6 off --dns-v4 '" + resolver + "'"
		cmd := exec.CommandContext(ctx, "script", "-qefc", command, "/dev/null")
		cmd.Stdin = strings.NewReader(answer)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	const prompt = "Apply these DNS settings? [y/N]"
	const endpoint = "127.0.0.2#dns.fixture.test"
	out, err = runSetup("y\n", "127.0.0.2#wrong.fixture.test")
	if err == nil || strings.Contains(out, prompt) || !strings.Contains(out, "no changes made") {
		t.Fatalf("incompatible setup should stop before confirmation: %s (%v)", out, err)
	}
	out, err = runSetup("n\n", endpoint)
	if err != nil || strings.Count(out, prompt) != 1 || !strings.Contains(out, "Setup canceled") {
		t.Fatalf("guided setup decline: %s (%v)", out, err)
	}
	for _, path := range []string{ResolvedDropIn, StateFile} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("declining setup wrote %s: %v", path, err)
		}
	}
	out, err = runSetup("y\n", endpoint)
	if err != nil || strings.Count(out, prompt) != 1 || !strings.Contains(out, "Secure DNS applied and verified") {
		t.Fatalf("guided secure setup: %s (%v)", out, err)
	}
	t.Log(out)
	out, err = runSetup("n\n", endpoint)
	if err != nil || strings.Contains(out, prompt) || !strings.Contains(out, "already configured and verified") {
		t.Fatalf("repeated guided setup: %s (%v)", out, err)
	}
	out, err = run("doctor", "--json")
	if err != nil || !strings.Contains(out, `"dns_over_tls": "yes"`) || !strings.Contains(out, `"dnssec": "yes"`) {
		t.Fatalf("doctor omitted the effective policy: %s (%v)", out, err)
	}
	config, err := os.ReadFile(ResolvedDropIn)
	if err != nil {
		t.Fatal(err)
	}
	out, err = run("apply", "--secure", "--ipv6", "off", "--dns-v4", "127.0.0.2#wrong.fixture.test", "--yes")
	if err == nil || !strings.Contains(out, "no changes made") {
		t.Fatalf("certificate mismatch was not blocked: %s (%v)", out, err)
	}
	if got, err := os.ReadFile(ResolvedDropIn); err != nil || !bytes.Equal(got, config) {
		t.Fatalf("rejected apply modified secure config: %v", err)
	}
	if out, err = run("rollback"); err != nil {
		t.Fatalf("secure rollback: %s (%v)", out, err)
	}
	if _, err := os.Stat(ResolvedDropIn); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rollback did not restore the clean state: %v", err)
	}
	verifyBrowserSetupOnVM(t, ctx, binaryPath)
	verifyTerminalSetupOnVM(t, ctx, binaryPath)
}

func startSecureVMFixture(t *testing.T) {
	t.Helper()
	const caPath = "/usr/local/share/ca-certificates/v4dns-ci-fixture.crt"
	const anchorsPath = "/run/dnssec-trust-anchors.d/v4dns-ci.positive"
	for _, path := range []string{caPath, anchorsPath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("test fixture path already exists or could not be checked: %s (%v)", path, err)
		}
	}
	update := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "update-ca-certificates", "--fresh").CombinedOutput()
		if err != nil {
			return fmt.Errorf("update fixture CA: %s (%w)", out, err)
		}
		return nil
	}
	t.Cleanup(func() {
		_ = os.Remove(anchorsPath)
		_ = os.Remove(caPath)
		if err := update(); err != nil {
			t.Error(err)
		}
	})
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Disposable V4Dns VM CI root"},
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), DNSNames: []string{"dns.fixture.test"},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0644); err != nil {
		t.Fatal(err)
	}
	if err := update(); err != nil {
		t.Fatal(err)
	}

	e := big.NewInt(int64(key.E)).Bytes()
	public := append([]byte{byte(len(e))}, e...)
	public = append(public, key.N.Bytes()...)
	encoded := base64.StdEncoding.EncodeToString(public)
	dnskey := append([]byte{1, 1, 3, 8}, public...) // flags=257, protocol=3, RSA/SHA-256
	if err := os.MkdirAll("/run/dnssec-trust-anchors.d", 0755); err != nil {
		t.Fatal(err)
	}
	anchors := fmt.Sprintf("isc.org. IN DNSKEY 257 3 8 %s\ndnssec-failed.org. IN DNSKEY 257 3 8 %s\n", encoded, encoded)
	if err := os.WriteFile(anchorsPath, []byte(anchors), 0644); err != nil {
		t.Fatal(err)
	}
	records := map[string][]byte{}
	for _, zone := range []string{"isc.org", "dnssec-failed.org"} {
		for _, kind := range []uint16{1, 48} {
			rdata := dnskey
			if kind == 1 {
				rdata = []byte{192, 0, 2, 53}
			}
			rr, err := signFixtureRecord(key, now, zone, kind, rdata, dnskey)
			if err != nil {
				t.Fatal(err)
			}
			records[fmt.Sprintf("%s/%d", zone, kind)] = rr
		}
	}
	listener, err := tls.Listen("tcp4", "127.0.0.2:853", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER, caDER}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveFixtureDNS(conn, records)
		}
	}()
}

func signFixtureRecord(key *rsa.PrivateKey, now time.Time, zone string, kind uint16, rdata, dnskey []byte) ([]byte, error) {
	question, err := dnsQuery(0, zone)
	if err != nil {
		return nil, err
	}
	name := question[12 : len(question)-4]
	var sum uint32
	for i, b := range dnskey {
		sum += uint32(b) << (8 * uint(1-i%2))
	}
	tag := uint16(sum + (sum >> 16))
	prefix := binary.BigEndian.AppendUint16(nil, kind)
	prefix = append(prefix, 8, 2) // RSA/SHA-256; both fixture zones have two labels.
	prefix = binary.BigEndian.AppendUint32(prefix, 60)
	prefix = binary.BigEndian.AppendUint32(prefix, uint32(now.Add(time.Hour).Unix()))
	prefix = binary.BigEndian.AppendUint32(prefix, uint32(now.Add(-time.Hour).Unix()))
	prefix = binary.BigEndian.AppendUint16(prefix, tag)
	prefix = append(prefix, name...)

	record := func(dst []byte, rrType uint16, data []byte) []byte {
		dst = append(dst, name...)
		dst = binary.BigEndian.AppendUint16(dst, rrType)
		dst = binary.BigEndian.AppendUint16(dst, 1) // IN
		dst = binary.BigEndian.AppendUint32(dst, 60)
		dst = binary.BigEndian.AppendUint16(dst, uint16(len(data)))
		return append(dst, data...)
	}

	rr := record(nil, kind, rdata)
	digest := sha256.Sum256(append(bytes.Clone(prefix), rr...))
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, digest[:])
	if err != nil {
		return nil, err
	}
	if zone == "dnssec-failed.org" && kind == 1 {
		sig[len(sig)-1] ^= 1
	}
	return record(rr, 46, append(prefix, sig...)), nil // RRSIG
}

func serveFixtureDNS(conn net.Conn, records map[string][]byte) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	for {
		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(conn, q); err != nil || len(q) < 17 || binary.BigEndian.Uint16(q[4:6]) != 1 {
			return
		}
		end := 12
		var labels []string
		for end < len(q) && q[end] > 0 && q[end] <= 63 {
			next := end + 1 + int(q[end])
			if next >= len(q) {
				return
			}
			labels = append(labels, strings.ToLower(string(q[end+1:next])))
			end = next
		}
		if end+5 > len(q) || q[end] != 0 {
			return
		}
		kind := binary.BigEndian.Uint16(q[end+1 : end+3])
		response := q[:end+5]
		hasEDNS := binary.BigEndian.Uint16(q[10:12]) != 0
		clear(response[6:12])
		binary.BigEndian.PutUint16(response[2:4], 0x8580) // QR, authoritative, RD, RA; no AD
		if rr := records[fmt.Sprintf("%s/%d", strings.Join(labels, "."), kind)]; rr != nil {
			binary.BigEndian.PutUint16(response[6:8], 2)
			response = append(response, rr...)
		}
		if hasEDNS {
			binary.BigEndian.PutUint16(response[10:12], 1)
			response = append(response, 0, 0, 41, 4, 208, 0, 0, 128, 0, 0, 0)
		}
		frame := append(binary.BigEndian.AppendUint16(nil, uint16(len(response))), response...)
		if _, err := conn.Write(frame); err != nil {
			return
		}
	}
}
