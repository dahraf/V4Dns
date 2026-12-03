package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// ReachableDoTResolvers uses only authenticated DNS-over-TLS, and never
// falls back to UDP/53. A successful handshake alone is not enough.
func ReachableDoTResolvers(ctx context.Context, endpoints []string) []string {
	var reachable []string
	for _, endpoint := range endpoints {
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		ip, name, ok := strings.Cut(endpoint, "#")
		if ok && net.ParseIP(ip) != nil && name != "" {
			if err := probeDoT(probeCtx, net.JoinHostPort(ip, "853"), &tls.Config{
				ServerName: name,
				MinVersion: tls.VersionTLS12,
			}); err == nil {
				reachable = append(reachable, endpoint)
			}
		}
		cancel()
	}
	return reachable
}

func probeDoT(ctx context.Context, address string, config *tls.Config) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	dialer := tls.Dialer{Config: config}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("authenticate DNS-over-TLS endpoint: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	var randomID [2]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		return err
	}
	id := binary.BigEndian.Uint16(randomID[:])
	query, err := dnsQuery(id, "isc.org")
	if err != nil {
		return err
	}
	frame := binary.BigEndian.AppendUint16(nil, uint16(len(query)))
	if _, err := conn.Write(append(frame, query...)); err != nil {
		return fmt.Errorf("send DNS-over-TLS query: %w", err)
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return fmt.Errorf("read DNS-over-TLS frame: %w", err)
	}
	response := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, response); err != nil {
		return fmt.Errorf("read DNS-over-TLS answer: %w", err)
	}
	if err := validateDNSResponse(response, id); err != nil {
		return err
	}
	if len(response) <= len(query) || binary.BigEndian.Uint16(response[4:6]) != 1 ||
		!bytes.EqualFold(response[12:len(query)], query[12:]) {
		return fmt.Errorf("DNS-over-TLS response did not answer the original question")
	}
	return nil
}
