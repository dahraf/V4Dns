package provider

import (
	"encoding/binary"
	"testing"
)

func TestDNSQueryBuildsValidQuestion(t *testing.T) {
	got, err := dnsQuery(0x1234, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(got[:2]) != 0x1234 {
		t.Fatal("transaction ID was not preserved")
	}
	if binary.BigEndian.Uint16(got[4:6]) != 1 {
		t.Fatal("expected one question")
	}
	if string(got[13:20]) != "example" {
		t.Fatalf("unexpected first label: %q", got[13:20])
	}
}

func TestDNSQueryRejectsInvalidLabels(t *testing.T) {
	if _, err := dnsQuery(1, "example."+string(make([]byte, 64))); err == nil {
		t.Fatal("expected invalid DNS label to fail")
	}
}

func TestValidateDNSResponse(t *testing.T) {
	valid := make([]byte, 12)
	binary.BigEndian.PutUint16(valid[:2], 0x1234)
	binary.BigEndian.PutUint16(valid[2:4], 0x8180)
	binary.BigEndian.PutUint16(valid[6:8], 1)
	if err := validateDNSResponse(valid, 0x1234); err != nil {
		t.Fatalf("valid response rejected: %v", err)
	}

	nonResponse := append([]byte{}, valid...)
	binary.BigEndian.PutUint16(nonResponse[2:4], 0x0180)
	serverFailure := append([]byte{}, valid...)
	binary.BigEndian.PutUint16(serverFailure[2:4], 0x8182)
	cases := []struct {
		name   string
		packet []byte
		id     uint16
	}{
		{"short header", []byte{1, 2}, 0x1234},
		{"wrong ID", valid, 0x4321},
		{"not a response", nonResponse, 0x1234},
		{"server failure", serverFailure, 0x1234},
	}
	noAnswer := append([]byte{}, valid...)
	binary.BigEndian.PutUint16(noAnswer[6:8], 0)
	cases = append(cases, struct {
		name   string
		packet []byte
		id     uint16
	}{"no answers", noAnswer, 0x1234})
	truncated := append([]byte{}, valid...)
	binary.BigEndian.PutUint16(truncated[2:4], 0x8380)
	cases = append(cases, struct {
		name   string
		packet []byte
		id     uint16
	}{"truncated", truncated, 0x1234})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateDNSResponse(tc.packet, tc.id); err == nil {
				t.Fatal("expected invalid DNS response to be rejected")
			}
		})
	}
}
