package provider

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"time"
)

// ProbeDNS sends a small DNS A query directly to the given resolver. A
// successful UDP dial alone is not enough: a valid DNS response is required.
func ProbeDNS(ctx context.Context, address string) error {
	ip := net.ParseIP(address)
	if ip == nil {
		return fmt.Errorf("invalid resolver IP %q", address)
	}
	network := "udp4"
	if ip.To4() == nil {
		network = "udp6"
	}

	var idBytes [2]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return fmt.Errorf("generate DNS query ID: %w", err)
	}
	id := binary.BigEndian.Uint16(idBytes[:])
	query, err := dnsQuery(id, "example.com")
	if err != nil {
		return err
	}

	dialer := net.Dialer{Timeout: 2500 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(address, "53"))
	if err != nil {
		return fmt.Errorf("connect to %s: %w", address, err)
	}
	defer conn.Close()
	deadline := time.Now().Add(3500 * time.Millisecond)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write(query); err != nil {
		return fmt.Errorf("send DNS query to %s: %w", address, err)
	}
	response := make([]byte, 1500)
	n, err := conn.Read(response)
	if err != nil {
		return fmt.Errorf("read DNS response from %s: %w", address, err)
	}
	if err := validateDNSResponse(response[:n], id); err != nil {
		return fmt.Errorf("resolver %s: %w", address, err)
	}
	return nil
}

func ReachableResolvers(ctx context.Context, addresses []string) []string {
	var reachable []string
	for _, address := range addresses {
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		err := ProbeDNS(probeCtx, address)
		cancel()
		if err == nil {
			reachable = append(reachable, address)
		}
	}
	return reachable
}

func dnsQuery(id uint16, name string) ([]byte, error) {
	name = strings.TrimSuffix(name, ".")
	query := make([]byte, 12)
	binary.BigEndian.PutUint16(query[0:2], id)
	binary.BigEndian.PutUint16(query[2:4], 0x0100) // recursion desired
	binary.BigEndian.PutUint16(query[4:6], 1)      // one question
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("invalid DNS query name %q", name)
		}
		query = append(query, byte(len(label)))
		query = append(query, label...)
	}
	query = append(query, 0, 0, 1, 0, 1) // root, A, IN
	return query, nil
}

func validateDNSResponse(response []byte, id uint16) error {
	if len(response) < 12 {
		return fmt.Errorf("truncated DNS header")
	}
	if binary.BigEndian.Uint16(response[:2]) != id {
		return fmt.Errorf("mismatched DNS transaction ID")
	}
	flags := binary.BigEndian.Uint16(response[2:4])
	if flags&0x8000 == 0 {
		return fmt.Errorf("non-response DNS packet")
	}
	if flags&0x0200 != 0 {
		return fmt.Errorf("truncated DNS response")
	}
	if rcode := flags & 0x000f; rcode != 0 {
		return fmt.Errorf("DNS RCODE %d", rcode)
	}
	if binary.BigEndian.Uint16(response[6:8]) == 0 {
		return fmt.Errorf("DNS response contains no answers")
	}
	return nil
}
