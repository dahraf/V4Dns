package provider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseActiveNMConnections(t *testing.T) {
	input := "9a7f2c1e-1111-4222-8333-123456789abc:Primary\\: uplink:802-3-ethernet:ens3\n" +
		"9a7f2c1e-1111-4222-8333-123456789abd:Wi-Fi:wifi:wlan0\n"
	got, err := parseActiveNMConnections(input)
	if err != nil {
		t.Fatal(err)
	}
	want := []NMConnection{
		{UUID: "9a7f2c1e-1111-4222-8333-123456789abc", Name: "Primary: uplink", Type: "802-3-ethernet", Device: "ens3"},
		{UUID: "9a7f2c1e-1111-4222-8333-123456789abd", Name: "Wi-Fi", Type: "wifi", Device: "wlan0"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestParseNMList(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{"", nil},
		{"--", nil},
		{"8.8.8.8, 1.1.1.1", []string{"8.8.8.8", "1.1.1.1"}},
		{"8.8.8.8\n1.1.1.1\n", []string{"8.8.8.8", "1.1.1.1"}},
		{"2001:4860:4860::8888,2606:4700:4700::1111", []string{"2001:4860:4860::8888", "2606:4700:4700::1111"}},
	}
	for _, tt := range tests {
		got := parseNMList(tt.input)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseNMList(%q) = %#v, want %#v", tt.input, got, tt.want)
		}
	}
}

func TestParseNMBool(t *testing.T) {
	for _, value := range []string{"yes", "true", "on", "1"} {
		if !parseNMBool(value) {
			t.Errorf("parseNMBool(%q) should be true", value)
		}
	}
	for _, value := range []string{"no", "false", "off", "", "--"} {
		if parseNMBool(value) {
			t.Errorf("parseNMBool(%q) should be false", value)
		}
	}
}

func TestValidateConnectionUUID(t *testing.T) {
	if err := validateConnectionUUID("9a7f2c1e-1111-4222-8333-123456789abc"); err != nil {
		t.Fatalf("valid UUID rejected: %v", err)
	}
	for _, invalid := range []string{"", "eth0", "9a7f2c1e-1111-4222-8333-1234"} {
		if err := validateConnectionUUID(invalid); err == nil {
			t.Errorf("expected %q to be rejected", invalid)
		}
	}
}

func TestValidateResolverAddresses(t *testing.T) {
	if err := validateResolverAddresses([]string{"8.8.8.8", "1.1.1.1"}, false); err != nil {
		t.Fatalf("valid IPv4 resolvers rejected: %v", err)
	}
	if err := validateResolverAddresses([]string{"2001:4860:4860::8888"}, true); err != nil {
		t.Fatalf("valid IPv6 resolver rejected: %v", err)
	}
	if err := validateResolverAddresses([]string{"2001:4860:4860::8888"}, false); err == nil {
		t.Fatal("IPv6 address accepted in IPv4 resolver list")
	}
	if err := validateResolverAddresses([]string{"not-an-ip"}, false); err == nil {
		t.Fatal("invalid address accepted")
	}
}

type fakeNMRunner struct {
	activeOutput string
	properties   map[string]string
	calls        [][]string
	reapplyErr         error
	reapplyFailures    int
	modifyErr          error
	modifyFailures     int
	modifyAfterFirst   bool
}

func (f *fakeNMRunner) Run(_ context.Context, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string(nil), args...))
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "connection show --active") {
		return f.activeOutput, nil
	}
	if len(args) >= 5 && args[0] == "--get-values" {
		return f.properties[args[1]], nil
	}
	if len(args) >= 6 && args[0] == "connection" && args[1] == "modify" {
		if f.modifyFailures > 0 {
			f.modifyFailures--
			if f.modifyAfterFirst && len(args) >= 6 {
				f.properties[args[4]] = args[5]
			}
			return "", f.modifyErr
		}
		for i := 4; i+1 < len(args); i += 2 {
			f.properties[args[i]] = args[i+1]
		}
		return "success", nil
	}
	if len(args) >= 3 && args[0] == "device" && args[1] == "reapply" {
		if f.reapplyFailures > 0 {
			f.reapplyFailures--
			return "", f.reapplyErr
		}
		return "reapplied", nil
	}
	return "", errors.New("unexpected fake nmcli command: " + joined)
}

func newFakeNetworkManager(t *testing.T) (*networkManager, *fakeNMRunner) {
	t.Helper()
	runner := &fakeNMRunner{
		activeOutput: "9a7f2c1e-1111-4222-8333-123456789abc:Primary uplink:ethernet:ens3\n",
		properties: map[string]string{
			"ipv4.dns": "9.9.9.9",
			"ipv6.dns": "2001:4860:4860::8844",
			"ipv4.ignore-auto-dns": "yes",
			"ipv6.ignore-auto-dns": "no",
		},
	}
	manager := &networkManager{
		runner: runner,
		statePath: filepath.Join(t.TempDir(), "state.json"),
		verify: func(context.Context) error { return nil },
	}
	return manager, runner
}

func TestNetworkManagerInspectReportsDHCPDNSPolicy(t *testing.T) {
	manager, _ := newFakeNetworkManager(t)
	got, err := manager.inspect(context.Background(), "9a7f2c1e-1111-4222-8333-123456789abc")
	if err != nil {
		t.Fatal(err)
	}
	if !got.IPv4IgnoreAutoDNS || got.IPv6IgnoreAutoDNS {
		t.Fatalf("unexpected DHCP DNS policy: IPv4=%t IPv6=%t", got.IPv4IgnoreAutoDNS, got.IPv6IgnoreAutoDNS)
	}
}

func TestNetworkManagerApplyAndRollbackRestoresDNS(t *testing.T) {
	manager, runner := newFakeNetworkManager(t)
	uuid := "9a7f2c1e-1111-4222-8333-123456789abc"
	if err := manager.apply(context.Background(), uuid, []string{"8.8.8.8", "1.1.1.1"}, []string{"2001:4860:4860::8888"}); err != nil {
		t.Fatal(err)
	}
	if runner.properties["ipv4.dns"] != "8.8.8.8,1.1.1.1" {
		t.Fatalf("IPv4 DNS not applied: %q", runner.properties["ipv4.dns"])
	}
	if runner.properties["ipv6.dns"] != "2001:4860:4860::8888" {
		t.Fatalf("IPv6 DNS not applied: %q", runner.properties["ipv6.dns"])
	}
	if err := manager.rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runner.properties["ipv4.dns"] != "9.9.9.9" {
		t.Fatalf("previous IPv4 DNS not restored: %q", runner.properties["ipv4.dns"])
	}
	if runner.properties["ipv6.dns"] != "2001:4860:4860::8844" {
		t.Fatalf("previous IPv6 DNS not restored: %q", runner.properties["ipv6.dns"])
	}
	if _, err := os.Stat(manager.statePath); !os.IsNotExist(err) {
		t.Fatalf("rollback state should be removed after successful rollback, stat err=%v", err)
	}
}

func TestNetworkManagerApplyLeavesIPv6UntouchedWhenNotRequested(t *testing.T) {
	manager, runner := newFakeNetworkManager(t)
	uuid := "9a7f2c1e-1111-4222-8333-123456789abc"
	if err := manager.apply(context.Background(), uuid, []string{"8.8.8.8"}, nil); err != nil {
		t.Fatal(err)
	}
	if runner.properties["ipv6.dns"] != "2001:4860:4860::8844" {
		t.Fatalf("IPv6 DNS changed despite IPv6 not being requested: %q", runner.properties["ipv6.dns"])
	}
}

func TestNetworkManagerRollbackRefusesLaterAdminChanges(t *testing.T) {
	manager, runner := newFakeNetworkManager(t)
	uuid := "9a7f2c1e-1111-4222-8333-123456789abc"
	if err := manager.apply(context.Background(), uuid, []string{"8.8.8.8"}, nil); err != nil {
		t.Fatal(err)
	}
	runner.properties["ipv4.dns"] = "4.4.4.4"
	if err := manager.rollback(context.Background()); err == nil {
		t.Fatal("expected rollback to reject a later administrator change")
	}
	if runner.properties["ipv4.dns"] != "4.4.4.4" {
		t.Fatalf("administrator DNS change was overwritten: %q", runner.properties["ipv4.dns"])
	}
	if _, err := os.Stat(manager.statePath); err != nil {
		t.Fatalf("rollback state should remain available after conflict: %v", err)
	}
}

func TestNetworkManagerRestoreHandlesPartiallyAppliedDNSProperties(t *testing.T) {
	manager, runner := newFakeNetworkManager(t)
	uuid := "9a7f2c1e-1111-4222-8333-123456789abc"
	st := networkManagerState{
		Version: 1,
		Connection: NMConnection{UUID: uuid, Device: "ens3"},
		PreviousIPv4: []string{"9.9.9.9"},
		PreviousIPv6: []string{"2001:4860:4860::8844"},
		AppliedIPv4: []string{"8.8.8.8"},
		AppliedIPv6: []string{"2001:4860:4860::8888"},
		ChangedIPv6: true,
		Phase: "applying",
	}
	runner.properties["ipv4.dns"] = "8.8.8.8"
	// Simulate a partial native-manager update: IPv4 changed, IPv6 did not.
	runner.properties["ipv6.dns"] = "2001:4860:4860::8844"
	if err := manager.restoreProfile(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	if runner.properties["ipv4.dns"] != "9.9.9.9" || runner.properties["ipv6.dns"] != "2001:4860:4860::8844" {
		t.Fatalf("partial update was not restored safely: %#v", runner.properties)
	}
}

func TestNetworkManagerIgnoresActiveLoopbackConnection(t *testing.T) {
	manager, _ := newFakeNetworkManager(t)
	manager.runner.(*fakeNMRunner).activeOutput += "9a7f2c1e-1111-4222-8333-123456789abd:lo:loopback:lo\n"
	got, err := manager.inspect(context.Background(), "9a7f2c1e-1111-4222-8333-123456789abc")
	if err != nil {
		t.Fatalf("loopback should not make a single Ethernet profile ambiguous: %v", err)
	}
	if got.Type != "ethernet" || got.Device != "ens3" {
		t.Fatalf("unexpected selected profile: %+v", got.NMConnection)
	}
}

func TestNetworkManagerRefusesMultipleActiveConnections(t *testing.T) {
	manager, _ := newFakeNetworkManager(t)
	manager.runner.(*fakeNMRunner).activeOutput += "9a7f2c1e-1111-4222-8333-123456789abd:VPN:vpn:tun0\n"
	_, err := manager.inspect(context.Background(), "9a7f2c1e-1111-4222-8333-123456789abc")
	if err == nil || !strings.Contains(err.Error(), "multi-connection") {
		t.Fatalf("expected multi-connection safety refusal, got %v", err)
	}
}

func TestNetworkManagerApplyRecoversPartialProfileModification(t *testing.T) {
	manager, runner := newFakeNetworkManager(t)
	runner.modifyErr = errors.New("simulated partial nmcli update")
	runner.modifyFailures = 1
	runner.modifyAfterFirst = true
	err := manager.apply(context.Background(), "9a7f2c1e-1111-4222-8333-123456789abc", []string{"8.8.8.8"}, []string{"2001:4860:4860::8888"})
	if err == nil || !strings.Contains(err.Error(), "original DNS settings were restored") {
		t.Fatalf("expected partial profile update to be rolled back, got %v", err)
	}
	if runner.properties["ipv4.dns"] != "9.9.9.9" || runner.properties["ipv6.dns"] != "2001:4860:4860::8844" {
		t.Fatalf("partial update left DNS properties changed: %#v", runner.properties)
	}
	if _, err := os.Stat(manager.statePath); !os.IsNotExist(err) {
		t.Fatalf("rollback state should be removed after successful recovery, stat err=%v", err)
	}
}

func TestNetworkManagerApplyRollsBackWhenDeviceReapplyFails(t *testing.T) {
	manager, runner := newFakeNetworkManager(t)
	runner.reapplyErr = errors.New("reapply unsupported")
	runner.reapplyFailures = 1
	err := manager.apply(context.Background(), "9a7f2c1e-1111-4222-8333-123456789abc", []string{"8.8.8.8"}, nil)
	if err == nil || !strings.Contains(err.Error(), "original DNS settings were restored") {
		t.Fatalf("expected apply failure with automatic rollback, got %v", err)
	}
	if runner.properties["ipv4.dns"] != "9.9.9.9" {
		t.Fatalf("DNS was not restored after reapply failure: %q", runner.properties["ipv4.dns"])
	}
}
