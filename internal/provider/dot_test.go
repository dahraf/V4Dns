package provider

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"math/big"
	"testing"
	"time"
)

func TestDoTProbeAuthenticatesNameAndRequiresDNSAnswer(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"dns.fixture.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	for _, tc := range []struct {
		name, serverName  string
		answer, wantError bool
	}{
		{"authenticated DNS exchange", "dns.fixture.test", true, false},
		{"wrong certificate hostname", "other.fixture.test", true, true},
		{"handshake but no DNS response", "dns.fixture.test", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
				Certificates: []tls.Certificate{{Certificate: [][]byte{certDER}, PrivateKey: key}},
				MinVersion:   tls.VersionTLS12,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c, err := l.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				var size [2]byte
				if _, err := io.ReadFull(c, size[:]); err != nil {
					return
				}
				q := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(c, q); err != nil || !tc.answer || len(q) < 12 {
					return
				}
				binary.BigEndian.PutUint16(q[2:4], 0x8180)
				binary.BigEndian.PutUint16(q[6:8], 1)
				q = append(q, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 30, 0, 4, 192, 0, 2, 53)
				_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...))
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err = probeDoT(ctx, l.Addr().String(), &tls.Config{ServerName: tc.serverName, RootCAs: roots, MinVersion: tls.VersionTLS12})
			if (err != nil) != tc.wantError {
				t.Fatalf("got %v, wantError=%t", err, tc.wantError)
			}
			<-done
		})
	}
}
