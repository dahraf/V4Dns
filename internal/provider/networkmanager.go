package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const NetworkManagerStateFile = "/var/lib/v4dns/networkmanager-state.json"

var connectionUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89aAbB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)

type NMConnection struct {
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Device string `json:"device"`
}

type NMProfile struct {
	NMConnection
	IPv4DNS            []string
	IPv6DNS            []string
	IPv4IgnoreAutoDNS  bool
	IPv6IgnoreAutoDNS  bool
}

type nmCommandRunner interface {
	Run(context.Context, ...string) (string, error)
}

type execNMCommandRunner struct{}

func (execNMCommandRunner) Run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "nmcli", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("nmcli %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

type networkManagerState struct {
	Version       int       `json:"version"`
	Connection    NMConnection `json:"connection"`
	PreviousIPv4  []string  `json:"previous_ipv4_dns"`
	PreviousIPv6  []string  `json:"previous_ipv6_dns,omitempty"`
	AppliedIPv4   []string  `json:"applied_ipv4_dns"`
	AppliedIPv6   []string  `json:"applied_ipv6_dns,omitempty"`
	ChangedIPv6   bool      `json:"changed_ipv6"`
	Phase         string    `json:"phase"`
	AppliedAt     time.Time `json:"applied_at"`
}

type networkManager struct {
	runner    nmCommandRunner
	statePath string
	verify    func(context.Context) error
}

func newNetworkManager() *networkManager {
	return &networkManager{
		runner:    execNMCommandRunner{},
		statePath: NetworkManagerStateFile,
		verify:    verifySystemDNS,
	}
}

func ActiveNetworkManagerConnections(ctx context.Context) ([]NMConnection, error) {
	return newNetworkManager().activeConnections(ctx)
}

func InspectNetworkManager(ctx context.Context, uuid string) (NMProfile, error) {
	return newNetworkManager().inspect(ctx, uuid)
}

func ApplyNetworkManager(ctx context.Context, uuid string, ipv4, ipv6 []string) error {
	if os.Geteuid() != 0 {
		return errors.New("NetworkManager DNS changes require root; rerun with sudo")
	}
	return newNetworkManager().apply(ctx, uuid, ipv4, ipv6)
}

func RollbackNetworkManager(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("NetworkManager DNS rollback requires root; rerun with sudo")
	}
	return newNetworkManager().rollback(ctx)
}

func (m *networkManager) activeConnections(ctx context.Context) ([]NMConnection, error) {
	output, err := m.runner.Run(ctx, "--terse", "--escape", "yes", "--fields", "UUID,NAME,TYPE,DEVICE", "connection", "show", "--active")
	if err != nil {
		return nil, err
	}
	return parseActiveNMConnections(output)
}

func (m *networkManager) inspect(ctx context.Context, uuid string) (NMProfile, error) {
	if err := validateConnectionUUID(uuid); err != nil {
		return NMProfile{}, err
	}
	active, err := m.activeConnections(ctx)
	if err != nil {
		return NMProfile{}, err
	}
	// Some distributions expose the loopback profile in the active list.
	// It does not contribute an upstream resolver and must not make an
	// otherwise single-uplink host appear ambiguous.
	var effective []NMConnection
	for _, connection := range active {
		if strings.EqualFold(connection.Type, "loopback") || strings.EqualFold(connection.Device, "lo") {
			continue
		}
		effective = append(effective, connection)
	}
	if len(effective) != 1 {
		return NMProfile{}, fmt.Errorf("found %d active non-loopback NetworkManager connections; automatic DNS changes are disabled for multi-connection hosts to protect VPN and split-DNS routing", len(effective))
	}
	var selected *NMConnection
	for i := range effective {
		if strings.EqualFold(effective[i].UUID, uuid) {
			selected = &effective[i]
			break
		}
	}
	if selected == nil {
		return NMProfile{}, fmt.Errorf("connection UUID %s is not the sole active NetworkManager connection", uuid)
	}
	if selected.Device == "" {
		return NMProfile{}, errors.New("selected NetworkManager connection has no active device; no changes were made")
	}
	switch selected.Type {
	case "ethernet", "802-3-ethernet", "wifi", "802-11-wireless":
	default:
		return NMProfile{}, fmt.Errorf("connection type %q is not supported by the initial NetworkManager provider; only active Ethernet and Wi-Fi profiles are supported", selected.Type)
	}

	ipv4DNS, err := m.readProperty(ctx, uuid, "ipv4.dns")
	if err != nil {
		return NMProfile{}, err
	}
	ipv6DNS, err := m.readProperty(ctx, uuid, "ipv6.dns")
	if err != nil {
		return NMProfile{}, err
	}
	ipv4Ignore, err := m.readProperty(ctx, uuid, "ipv4.ignore-auto-dns")
	if err != nil {
		return NMProfile{}, err
	}
	ipv6Ignore, err := m.readProperty(ctx, uuid, "ipv6.ignore-auto-dns")
	if err != nil {
		return NMProfile{}, err
	}
	return NMProfile{
		NMConnection:      *selected,
		IPv4DNS:           parseNMList(ipv4DNS),
		IPv6DNS:           parseNMList(ipv6DNS),
		IPv4IgnoreAutoDNS: parseNMBool(ipv4Ignore),
		IPv6IgnoreAutoDNS: parseNMBool(ipv6Ignore),
	}, nil
}

func (m *networkManager) apply(ctx context.Context, uuid string, ipv4, ipv6 []string) error {
	if err := validateResolverAddresses(ipv4, false); err != nil {
		return fmt.Errorf("IPv4 DNS: %w", err)
	}
	if len(ipv6) > 0 {
		if err := validateResolverAddresses(ipv6, true); err != nil {
			return fmt.Errorf("IPv6 DNS: %w", err)
		}
	}
	profile, err := m.inspect(ctx, uuid)
	if err != nil {
		return err
	}
	if _, err := os.Stat(m.statePath); err == nil {
		return fmt.Errorf("an earlier NetworkManager change is still tracked at %s; run 'v4dns rollback' before applying another change", m.statePath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect NetworkManager rollback state: %w", err)
	}

	st := networkManagerState{
		Version:      1,
		Connection:   profile.NMConnection,
		PreviousIPv4: append([]string(nil), profile.IPv4DNS...),
		PreviousIPv6: append([]string(nil), profile.IPv6DNS...),
		AppliedIPv4:  append([]string(nil), ipv4...),
		AppliedIPv6:  append([]string(nil), ipv6...),
		ChangedIPv6:  len(ipv6) > 0,
		Phase:        "applying",
		AppliedAt:    time.Now().UTC(),
	}
	if err := m.writeState(st); err != nil {
		return fmt.Errorf("write NetworkManager rollback state: %w", err)
	}

	if err := m.modifyDNS(ctx, st.Connection.UUID, st.AppliedIPv4, st.AppliedIPv6, st.ChangedIPv6); err != nil {
		restoreErr := m.restoreProfile(ctx, st)
		if restoreErr != nil {
			return fmt.Errorf("modify NetworkManager profile failed: %v; partial-change recovery failed: %w; rollback state retained at %s", err, restoreErr, m.statePath)
		}
		if _, reapplyErr := m.runner.Run(ctx, "device", "reapply", st.Connection.Device); reapplyErr != nil {
			return fmt.Errorf("modify NetworkManager profile failed: %v; original DNS properties were restored but device reapply failed: %w; rollback state retained at %s", err, reapplyErr, m.statePath)
		}
		_ = os.Remove(m.statePath)
		return fmt.Errorf("modify NetworkManager profile failed; original DNS settings were restored: %w", err)
	}
	st.Phase = "applied"
	if err := m.writeState(st); err != nil {
		rollbackErr := m.restoreProfile(ctx, st)
		if rollbackErr != nil {
			return fmt.Errorf("save rollback state failed: %v; profile restore also failed: %w", err, rollbackErr)
		}
		_ = os.Remove(m.statePath)
		return fmt.Errorf("save rollback state: %w", err)
	}

	if _, err := m.runner.Run(ctx, "device", "reapply", st.Connection.Device); err != nil {
		return m.rollbackAfterFailure(ctx, st, fmt.Errorf("NetworkManager could not reapply DNS on device %s: %w", st.Connection.Device, err))
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := m.verify(verifyCtx); err != nil {
		return m.rollbackAfterFailure(ctx, st, fmt.Errorf("system DNS verification failed: %w", err))
	}
	return nil
}

func (m *networkManager) rollbackAfterFailure(ctx context.Context, st networkManagerState, cause error) error {
	if err := m.restoreProfile(ctx, st); err != nil {
		return fmt.Errorf("%v; automatic profile rollback failed: %w; rollback state retained at %s", cause, err, m.statePath)
	}
	if _, err := m.runner.Run(ctx, "device", "reapply", st.Connection.Device); err != nil {
		return fmt.Errorf("%v; original DNS profile values were restored but device reapply failed: %w; run 'sudo v4dns rollback' after checking NetworkManager", cause, err)
	}
	_ = os.Remove(m.statePath)
	return fmt.Errorf("%v; original DNS settings were restored", cause)
}

func (m *networkManager) rollback(ctx context.Context) error {
	b, err := os.ReadFile(m.statePath)
	if err != nil {
		return fmt.Errorf("read NetworkManager rollback state: %w", err)
	}
	var st networkManagerState
	if err := json.Unmarshal(b, &st); err != nil {
		return fmt.Errorf("parse NetworkManager rollback state: %w", err)
	}
	if st.Version != 1 || validateConnectionUUID(st.Connection.UUID) != nil || st.Phase != "applied" && st.Phase != "applying" {
		return errors.New("unsupported or invalid NetworkManager rollback state; refusing to change connection profiles")
	}
	if err := m.restoreProfile(ctx, st); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "device", "reapply", st.Connection.Device); err != nil {
		return fmt.Errorf("DNS profile values were restored but device reapply failed: %w; rollback state retained at %s", err, m.statePath)
	}
	if err := os.Remove(m.statePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("DNS settings restored but rollback state could not be removed: %w", err)
	}
	return nil
}

func (m *networkManager) restoreProfile(ctx context.Context, st networkManagerState) error {
	current4Raw, err := m.readProperty(ctx, st.Connection.UUID, "ipv4.dns")
	if err != nil {
		return err
	}
	current4 := parseNMList(current4Raw)
	if !equalStrings(current4, st.PreviousIPv4) && !equalStrings(current4, st.AppliedIPv4) {
		return errors.New("NetworkManager IPv4 DNS changed after V4Dns applied it; refusing to overwrite newer administrator changes")
	}
	current6 := []string(nil)
	if st.ChangedIPv6 {
		current6Raw, err := m.readProperty(ctx, st.Connection.UUID, "ipv6.dns")
		if err != nil {
			return err
		}
		current6 = parseNMList(current6Raw)
		if !equalStrings(current6, st.PreviousIPv6) && !equalStrings(current6, st.AppliedIPv6) {
			return errors.New("NetworkManager IPv6 DNS changed after V4Dns applied it; refusing to overwrite newer administrator changes")
		}
	}
	isPrevious := equalStrings(current4, st.PreviousIPv4) && (!st.ChangedIPv6 || equalStrings(current6, st.PreviousIPv6))
	if isPrevious {
		return nil
	}
	return m.modifyDNS(ctx, st.Connection.UUID, st.PreviousIPv4, st.PreviousIPv6, st.ChangedIPv6)
}

func (m *networkManager) modifyDNS(ctx context.Context, uuid string, ipv4, ipv6 []string, changeIPv6 bool) error {
	args := []string{"connection", "modify", "uuid", uuid, "ipv4.dns", strings.Join(ipv4, ",")}
	if changeIPv6 {
		args = append(args, "ipv6.dns", strings.Join(ipv6, ","))
	}
	_, err := m.runner.Run(ctx, args...)
	return err
}

func (m *networkManager) readProperty(ctx context.Context, uuid, property string) (string, error) {
	output, err := m.runner.Run(ctx, "--get-values", property, "connection", "show", "uuid", uuid)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

func (m *networkManager) writeState(st networkManagerState) error {
	if err := os.MkdirAll(filepath.Dir(m.statePath), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(m.statePath, append(data, '\n'), 0600)
}

func parseActiveNMConnections(output string) ([]NMConnection, error) {
	var connections []NMConnection
	for lineNumber, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields, err := splitNMCLIFields(line)
		if err != nil {
			return nil, fmt.Errorf("parse nmcli active connection line %d: %w", lineNumber+1, err)
		}
		if len(fields) != 4 {
			return nil, fmt.Errorf("parse nmcli active connection line %d: expected 4 fields, got %d", lineNumber+1, len(fields))
		}
		if err := validateConnectionUUID(fields[0]); err != nil {
			return nil, fmt.Errorf("parse nmcli active connection line %d: %w", lineNumber+1, err)
		}
		connections = append(connections, NMConnection{UUID: fields[0], Name: fields[1], Type: fields[2], Device: fields[3]})
	}
	return connections, nil
}

func splitNMCLIFields(line string) ([]string, error) {
	var fields []string
	var current strings.Builder
	escaped := false
	for _, r := range line {
		if escaped {
			current.WriteRune(r)
			escaped = false
			continue
		}
		switch r {
		case '\\':
			escaped = true
		case ':':
			fields = append(fields, current.String())
			current.Reset()
		default:
			current.WriteRune(r)
		}
	}
	if escaped {
		return nil, errors.New("unterminated escape sequence")
	}
	fields = append(fields, current.String())
	return fields, nil
}

func parseNMBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "yes", "true", "on", "1":
		return true
	default:
		return false
	}
}

func parseNMList(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" || value == "--" {
		return nil
	}
	var values []string
	for _, item := range strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r'
	}) {
		item = strings.TrimSpace(item)
		if item != "" && item != "--" {
			values = append(values, item)
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

func validateConnectionUUID(uuid string) error {
	if !connectionUUIDPattern.MatchString(uuid) {
		return fmt.Errorf("invalid NetworkManager connection UUID %q; use the UUID from 'nmcli -g UUID connection show --active'", uuid)
	}
	return nil
}

func validateResolverAddresses(addresses []string, ipv6 bool) error {
	if len(addresses) == 0 {
		return errors.New("at least one resolver address is required")
	}
	for _, address := range addresses {
		ip := net.ParseIP(address)
		if ip == nil || ipv6 && ip.To4() != nil || !ipv6 && ip.To4() == nil {
			return fmt.Errorf("%q is not a valid IPv%d resolver address", address, map[bool]int{true: 6, false: 4}[ipv6])
		}
	}
	return nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
