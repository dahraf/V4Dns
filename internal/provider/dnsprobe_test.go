package provider

import (
	"encoding/binary"
	"testing"
)

func TestDNSQueryBuildsValidQuestion(t *testing.T) {
	got, err := dnsQuery(0x1234, "example.com")
	if err != nil { t.Fatal(err) }
	if binary.BigEndian.Uint16(got[:2]) != 0x1234 { t.Fatal("transaction ID was not preserved") }
	if binary.BigEndian.Uint16(got[4:6]) != 1 { t.Fatal("expected one question") }
	if string(got[13:20]) != "example" { t.Fatalf("unexpected first label: %q", got[13:20]) }
}

func TestDNSQueryRejectsInvalidLabels(t *testing.T) {
	if _, err := dnsQuery(1, "example."+string(make([]byte, 64))); err == nil { t.Fatal("expected invalid DNS label to fail") }
}
