package provider

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dahraf/V4Dns/internal/system"
)

const (
	ResolvedDropIn = "/etc/systemd/resolved.conf.d/60-v4dns.conf"
	StateFile      = "/var/lib/v4dns/state.json"
	BackupDir      = "/var/lib/v4dns/backups"
	managedMarker  = "# Managed by V4Dns."
)

// ErrPerLinkDNSActive indicates that interface-owned DNS must be reviewed before global DNS can be applied.
var ErrPerLinkDNSActive = errors.New("per-link DNS servers are active")

type ApplyOptions struct {
	Config   string
	DryRun   bool
	Secure   bool
	Security *ResolvedSecurity
}

type state struct {
	Version        int       `json:"version"`
	TargetPath     string    `json:"target_path"`
	BackupPath     string    `json:"backup_path,omitempty"`
	PreviousExists bool      `json:"previous_exists"`
	AppliedSHA256  string    `json:"applied_sha256"`
	AppliedAt      time.Time `json:"applied_at"`
}

// ApplySystemdResolved installs one dedicated drop-in. It refuses to modify an
// unmanaged file and keeps enough state for a guarded rollback.
func ApplySystemdResolved(ctx context.Context, opts ApplyOptions) error {
	if opts.DryRun {
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("apply requires root; rerun with sudo")
	}
	if journal, err := readInstallJournal(); err != nil {
		return err
	} else if journal.Active != "" || journal.Pending != "" {
		return errors.New("terminal setup manages this host; use v4dns setup or v4dns rollback")
	}
	if _, err := checkSystemdResolvedHost(ctx); err != nil {
		return err
	}
	return applyResolvedDropIn(ctx, resolvedFiles{ResolvedDropIn, StateFile, BackupDir}, opts.Config,
		restartResolved, func(ctx context.Context) error {
			if opts.Security != nil {
				return VerifySystemdResolvedPolicy(ctx, opts.Config, *opts.Security)
			}
			return VerifySystemdResolved(ctx, opts.Config, opts.Secure)
		})
}

// CheckSystemdResolvedSetup inspects resolver ownership and the active DNS
// lists without restarting services or writing rollback state. It returns
// the current managed drop-in for comparison after interactive review.
func CheckSystemdResolvedSetup(ctx context.Context) (string, error) {
	output, err := checkSystemdResolvedHost(ctx)
	if err != nil {
		return "", err
	}
	return checkResolvedGlobalConfiguration(output)
}

func checkResolvedGlobalConfiguration(output string) (string, error) {
	current, err := readManagedResolvedDropIn(ResolvedDropIn)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if len(current) > 0 {
		var global string
		for _, record := range parseResolvedDNS(output) {
			if record.scope == "Global" {
				global = "Global: " + strings.Join(record.servers, " ")
				break
			}
		}
		if err := checkResolvedDNS(string(current), global); err != nil {
			return "", fmt.Errorf("active DNS differs from the existing managed drop-in: %w", err)
		}
		return string(current), nil
	}
	for _, record := range parseResolvedDNS(output) {
		if record.scope != "Global" {
			continue
		}
		if len(record.servers) > 0 {
			return "", fmt.Errorf("unmanaged global DNS is active (%s); review existing resolved.conf settings before setup", strings.Join(record.servers, " "))
		}
		return "", nil
	}
	return "", errors.New("resolvectl did not report the global DNS record; refusing setup")
}

func checkSystemdResolvedHost(ctx context.Context) (string, error) {
	output, err := inspectResolvedOwnership(ctx)
	if err != nil {
		return "", err
	}
	if perLinkDNS := parseResolvedPerLinkDNS(output); len(perLinkDNS) > 0 {
		return "", fmt.Errorf("%w (%s); global DNS would coexist with them. No changes were made. Configure the owning network manager or remove the per-link DNS source first", ErrPerLinkDNSActive, strings.Join(perLinkDNS, "; "))
	}
	return output, nil
}

func inspectResolvedOwnership(ctx context.Context) (string, error) {
	if err := requireActiveService("systemd-resolved"); err != nil {
		return "", err
	}
	if serviceActive("NetworkManager") {
		return "", errors.New("NetworkManager is active; the systemd-resolved provider will not override per-connection DNS")
	}
	link, err := os.Readlink("/etc/resolv.conf")
	if err != nil {
		return "", fmt.Errorf("cannot verify /etc/resolv.conf symlink: %w", err)
	}
	if !system.IsSystemdResolvedTarget(link) {
		return "", fmt.Errorf("/etc/resolv.conf points to %q, not systemd-resolved; refusing to change an inactive resolver", link)
	}
	output, err := resolvedDNSOutput(ctx)
	if err != nil {
		return "", fmt.Errorf("cannot inspect systemd-resolved per-link DNS; refusing to apply global DNS settings: %w", err)
	}
	return output, nil
}

func VerifySystemdResolved(ctx context.Context, config string, secure bool) error {
	if err := verifyEffectiveResolvedDNS(ctx, config); err != nil {
		return err
	}
	if secure {
		return verifyResolvedSecurity(ctx, runResolvectl)
	}
	return verifySystemDNS(ctx)
}

func VerifySystemdResolvedPolicy(ctx context.Context, config string, security ResolvedSecurity) error {
	if err := verifyEffectiveResolvedDNS(ctx, config); err != nil {
		return err
	}
	return verifyResolvedPolicy(ctx, runResolvectl, security)
}

func verifyEffectiveResolvedDNS(ctx context.Context, config string) error {
	output, err := resolvedDNSOutput(ctx)
	if err != nil {
		return err
	}
	return checkResolvedDNS(config, output)
}

type resolvedFiles struct {
	target, state, backups string
}

func restartResolved(ctx context.Context) error {
	return restartResolvedWithSystemctl(ctx, func(ctx context.Context, args ...string) (string, error) {
		return installCommand(ctx, "systemctl", args...)
	})
}

func restartResolvedWithSystemctl(ctx context.Context, control func(context.Context, ...string) (string, error)) error {
	const service = "systemd-resolved.service"
	_, restartErr := control(ctx, "restart", service)
	if restartErr == nil || ctx.Err() != nil {
		return restartErr
	}
	result, err := control(ctx, "show", "--property=Result", "--value", service)
	if err != nil || strings.TrimSpace(result) != "start-limit-hit" {
		return restartErr
	}
	// A confirmed apply or rollback can run soon after an earlier one.
	// Clear this unit's rate limit once, while preserving other failures.
	if _, err := control(ctx, "reset-failed", service); err != nil {
		return errors.Join(restartErr, err)
	}
	if _, err := control(ctx, "restart", service); err != nil {
		return errors.Join(restartErr, err)
	}
	return nil
}

func applyResolvedDropIn(ctx context.Context, files resolvedFiles, config string, restart, verify func(context.Context) error) error {
	var previous []byte
	previousExists := false
	if b, err := readManagedResolvedDropIn(files.target); err == nil {
		previous, previousExists = b, true
		if string(b) == config {
			verifyCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			if err := verify(verifyCtx); err != nil {
				return fmt.Errorf("existing drop-in did not pass runtime DNS verification; no changes were made: %w", err)
			}
			return nil
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read existing drop-in: %w", err)
	}

	previousState, err := os.ReadFile(files.state)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read previous rollback state: %w", err)
	}
	restorePreviousState := func() error {
		if previousState != nil {
			return writeAtomic(files.state, previousState, 0600)
		}
		if err := os.Remove(files.state); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	for _, dir := range []struct {
		path string
		mode os.FileMode
	}{
		{filepath.Dir(files.target), 0755},
		{files.backups, 0700},
		{filepath.Dir(files.state), 0700},
	} {
		if err := os.MkdirAll(dir.path, dir.mode); err != nil {
			return fmt.Errorf("create directory %s: %w", dir.path, err)
		}
	}

	var backupPath string
	if previousExists {
		backupPath = filepath.Join(files.backups, "60-v4dns-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".bak")
		if err := writeAtomic(backupPath, previous, 0600); err != nil {
			return fmt.Errorf("backup existing V4Dns drop-in: %w", err)
		}
	}
	sum := sha256.Sum256([]byte(config))
	st := state{Version: 1, TargetPath: files.target, BackupPath: backupPath, PreviousExists: previousExists, AppliedSHA256: hex.EncodeToString(sum[:]), AppliedAt: time.Now().UTC()}
	stateBytes, _ := json.MarshalIndent(st, "", "  ")
	if err := writeAtomic(files.state, append(stateBytes, '\n'), 0600); err != nil {
		return withStateRecovery(fmt.Errorf("write rollback state: %w", err), restorePreviousState())
	}

	recoverChange := func(cause error) error {
		if err := restoreStateFile(st); err != nil {
			return errors.Join(cause, fmt.Errorf("automatic rollback could not restore the previous file: %w", err))
		}
		// The recovery restart must still run if the original command timed out.
		recoveryCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		stateErr := restorePreviousState()
		if err := restart(recoveryCtx); err != nil {
			return withStateRecovery(errors.Join(cause, fmt.Errorf("previous file was restored, but the recovery restart failed: %w", err)), stateErr)
		}
		return withStateRecovery(fmt.Errorf("previous configuration was restored: %w", cause), stateErr)
	}

	if err := writeAtomic(files.target, []byte(config), 0644); err != nil {
		cause := fmt.Errorf("write systemd-resolved drop-in: %w", err)
		// A directory sync can fail after rename; inspect before discarding the new rollback record.
		current, readErr := readResolvedDropIn(files.target)
		switch {
		case readErr == nil && string(current) == config:
			return recoverChange(cause)
		case readErr == nil && previousExists && string(current) == string(previous), os.IsNotExist(readErr) && !previousExists:
			return withStateRecovery(cause, restorePreviousState())
		default:
			return fmt.Errorf("%w; could not confirm the previous drop-in, rollback state retained", cause)
		}
	}
	if err := restart(ctx); err != nil {
		return recoverChange(fmt.Errorf("restart systemd-resolved: %w", err))
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := verify(verifyCtx); err != nil {
		return recoverChange(fmt.Errorf("DNS verification failed: %w", err))
	}
	return nil
}

func withStateRecovery(cause, stateErr error) error {
	if stateErr != nil {
		return errors.Join(cause, fmt.Errorf("could not restore the previous rollback state: %w", stateErr))
	}
	return cause
}

func RollbackSystemdResolved(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("rollback requires root; rerun with sudo")
	}
	return rollbackResolvedDropIn(ctx, resolvedFiles{ResolvedDropIn, StateFile, BackupDir}, restartResolved)
}

func rollbackResolvedDropIn(ctx context.Context, files resolvedFiles, restart func(context.Context) error) error {
	b, err := os.ReadFile(files.state)
	if err != nil {
		return fmt.Errorf("read V4Dns state: %w", err)
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return fmt.Errorf("parse V4Dns state: %w", err)
	}
	if st.Version != 1 || st.TargetPath != files.target {
		return errors.New("unsupported or invalid V4Dns state; refusing rollback")
	}
	if err := restoreStateFile(st); err != nil {
		return err
	}
	if err := restart(ctx); err != nil {
		return fmt.Errorf("configuration file was restored, but systemd-resolved restart failed; rollback state retained: %w", err)
	}
	if err := os.Remove(files.state); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("configuration restored but rollback state could not be removed: %w", err)
	}
	return nil
}

func readManagedResolvedDropIn(path string) ([]byte, error) {
	config, err := readResolvedDropIn(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(string(config), managedMarker) {
		return nil, fmt.Errorf("%s already exists and is not managed by V4Dns; refusing to overwrite it", path)
	}
	return config, nil
}

func readResolvedDropIn(path string) ([]byte, error) {
	fileInfo, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fileInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file; refusing to manage it", path)
	}
	return os.ReadFile(path)
}

func restoreStateFile(st state) error {
	current, err := readResolvedDropIn(st.TargetPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read current managed file: %w", err)
	}
	if err == nil {
		sum := sha256.Sum256(current)
		if hex.EncodeToString(sum[:]) != st.AppliedSHA256 {
			if st.PreviousExists {
				previous, backupErr := os.ReadFile(st.BackupPath)
				if backupErr == nil && string(current) == string(previous) {
					return nil // The file was already restored; a service restart can be retried.
				}
			}
			return errors.New("managed file changed after V4Dns applied it; refusing to overwrite newer changes")
		}
	}
	if st.PreviousExists {
		previous, err := os.ReadFile(st.BackupPath)
		if err != nil {
			return fmt.Errorf("read backup %q: %w", st.BackupPath, err)
		}
		if err := writeAtomic(st.TargetPath, previous, 0644); err != nil {
			return fmt.Errorf("restore backup: %w", err)
		}
	} else {
		if err := os.Remove(st.TargetPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove V4Dns drop-in: %w", err)
		}
	}
	return nil
}

// ResolvedPerLinkDNS reports DNS servers currently assigned to individual
// links. Global DNS settings are sent alongside suitable per-link servers,
// so the provider refuses to apply a global-only profile while these exist.
func ResolvedPerLinkDNS(ctx context.Context) ([]string, error) {
	output, err := resolvedDNSOutput(ctx)
	if err != nil {
		return nil, err
	}
	return parseResolvedPerLinkDNS(output), nil
}

func resolvedDNSOutput(ctx context.Context) (string, error) {
	return runResolvectl(ctx, "dns")
}

func runResolvectl(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "resolvectl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "SYSTEMD_COLORS=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("resolvectl %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

func checkResolvedDNS(config, output string) error {
	var expected, effective []string
	for _, line := range strings.Split(config, "\n") {
		if value, ok := strings.CutPrefix(line, "DNS="); ok {
			expected = strings.Fields(value)
			break
		}
	}
	for _, record := range parseResolvedDNS(output) {
		if record.scope == "Global" {
			effective = record.servers
			break
		}
	}
	for _, list := range [][]string{expected, effective} {
		for i, value := range list {
			ip, name, hasName := strings.Cut(value, "#")
			if address, err := netip.ParseAddr(ip); err == nil {
				list[i] = address.String()
				if hasName {
					list[i] += "#" + strings.ToLower(strings.TrimSuffix(name, "."))
				}
			}
		}
	}
	if len(expected) == 0 || !slices.Equal(expected, effective) {
		return fmt.Errorf("effective global DNS differs from the plan (wanted %v, got %v); check other resolved.conf settings", expected, effective)
	}
	if links := parseResolvedPerLinkDNS(output); len(links) > 0 {
		return fmt.Errorf("per-link DNS became active: %s", strings.Join(links, "; "))
	}
	return nil
}

type resolvedDNSRecord struct {
	scope   string
	servers []string
}

func parseResolvedDNS(output string) []resolvedDNSRecord {
	var records []resolvedDNSRecord
	var current *resolvedDNSRecord
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		// resolvectl wraps long lists at the terminal width and indents
		// continued server addresses to match the first global entry.
		if strings.HasPrefix(line, "        ") && current != nil {
			current.servers = append(current.servers, strings.Fields(line)...)
			continue
		}
		current = nil
		scope, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || (scope != "Global" && !strings.HasPrefix(scope, "Link ") && !strings.HasPrefix(scope, "Delegate ")) {
			continue
		}
		records = append(records, resolvedDNSRecord{scope, strings.Fields(value)})
		current = &records[len(records)-1]
	}
	return records
}

func parseResolvedPerLinkDNS(output string) []string {
	var links []string
	for _, record := range parseResolvedDNS(output) {
		if record.scope != "Global" && len(record.servers) > 0 {
			links = append(links, record.scope+": "+strings.Join(record.servers, " "))
		}
	}
	return links
}

func verifySystemDNS(ctx context.Context) error {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return fmt.Errorf("generate uncached DNS verification name: %w", err)
	}
	name := fmt.Sprintf("v4dns-check-%x.example.com", nonce[:])
	resolver := net.Resolver{}
	_, err := resolver.LookupHost(ctx, name)
	if err == nil {
		return nil
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return nil // An uncached NXDOMAIN still proves that the DNS exchange worked.
	}
	return fmt.Errorf("system resolver lookup failed: %w", err)
}

func writeAtomic(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".v4dns-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	dirHandle, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer dirHandle.Close()
	return dirHandle.Sync()
}

func requireActiveService(service string) error {
	if !serviceActive(service) {
		return fmt.Errorf("%s is not active; no changes were made", service)
	}
	return nil
}
func serviceActive(service string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", service).Run() == nil
}
func runSystemctl(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}
