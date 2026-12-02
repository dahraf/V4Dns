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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	ResolvedDropIn = "/etc/systemd/resolved.conf.d/60-v4dns.conf"
	StateFile      = "/var/lib/v4dns/state.json"
	BackupDir      = "/var/lib/v4dns/backups"
	managedMarker  = "# Managed by V4Dns."
)

type ApplyOptions struct {
	Config string
	DryRun bool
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
	if err := requireActiveService("systemd-resolved"); err != nil {
		return err
	}
	if serviceActive("NetworkManager") {
		return errors.New("NetworkManager is active; this provider will not override per-connection DNS. NetworkManager support is not enabled yet")
	}
	link, err := os.Readlink("/etc/resolv.conf")
	if err != nil {
		return fmt.Errorf("cannot verify /etc/resolv.conf symlink: %w", err)
	}
	if !strings.Contains(link, "/systemd/resolve/") {
		return fmt.Errorf("/etc/resolv.conf points to %q, not systemd-resolved; refusing to change an inactive resolver", link)
	}
	perLinkDNS, err := ResolvedPerLinkDNS(ctx)
	if err != nil {
		return fmt.Errorf("cannot inspect systemd-resolved per-link DNS; refusing to apply global DNS settings: %w", err)
	}
	if len(perLinkDNS) > 0 {
		return fmt.Errorf("per-link DNS servers are active (%s); global DNS would coexist with them. No changes were made. Configure the owning network manager or remove the per-link DNS source first", strings.Join(perLinkDNS, "; "))
	}

	if err := os.MkdirAll(filepath.Dir(ResolvedDropIn), 0755); err != nil {
		return fmt.Errorf("create systemd drop-in directory: %w", err)
	}
	if err := os.MkdirAll(BackupDir, 0700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(StateFile), 0700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}

	var previous []byte
	previousExists := false
	if b, readErr := os.ReadFile(ResolvedDropIn); readErr == nil {
		previous = b
		previousExists = true
		if !strings.HasPrefix(string(b), managedMarker) {
			return fmt.Errorf("%s already exists and is not managed by V4Dns; refusing to overwrite it", ResolvedDropIn)
		}
		if string(b) == opts.Config {
			return nil
		}
	} else if !os.IsNotExist(readErr) {
		return fmt.Errorf("read existing drop-in: %w", readErr)
	}

	var backupPath string
	if previousExists {
		backupPath = filepath.Join(BackupDir, "60-v4dns-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".bak")
		if err := writeAtomic(backupPath, previous, 0600); err != nil {
			return fmt.Errorf("backup existing V4Dns drop-in: %w", err)
		}
	}
	sum := sha256.Sum256([]byte(opts.Config))
	st := state{Version: 1, TargetPath: ResolvedDropIn, BackupPath: backupPath, PreviousExists: previousExists, AppliedSHA256: hex.EncodeToString(sum[:]), AppliedAt: time.Now().UTC()}
	stateBytes, _ := json.MarshalIndent(st, "", "  ")
	if err := writeAtomic(StateFile, append(stateBytes, '\n'), 0600); err != nil {
		return fmt.Errorf("write rollback state: %w", err)
	}

	if err := writeAtomic(ResolvedDropIn, []byte(opts.Config), 0644); err != nil {
		_ = os.Remove(StateFile)
		return fmt.Errorf("write systemd-resolved drop-in: %w", err)
	}
	if err := runSystemctl(ctx, "restart", "systemd-resolved"); err != nil {
		rollbackErr := restoreStateFile(st)
		if rollbackErr != nil {
			return fmt.Errorf("restart systemd-resolved failed: %v; automatic rollback also failed: %w", err, rollbackErr)
		}
		_ = os.Remove(StateFile)
		if restartErr := runSystemctl(context.Background(), "restart", "systemd-resolved"); restartErr != nil {
			return fmt.Errorf("restart failed (%v); previous file was restored, but the recovery restart also failed: %w", err, restartErr)
		}
		return fmt.Errorf("restart systemd-resolved failed; previous configuration was restored: %w", err)
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if err := verifySystemDNS(verifyCtx); err != nil {
		rollbackErr := restoreStateFile(st)
		if rollbackErr != nil {
			return fmt.Errorf("DNS verification failed: %v; automatic rollback also failed: %w", err, rollbackErr)
		}
		_ = os.Remove(StateFile)
		if restartErr := runSystemctl(context.Background(), "restart", "systemd-resolved"); restartErr != nil {
			return fmt.Errorf("DNS verification failed (%v); previous file was restored, but the recovery restart failed: %w", err, restartErr)
		}
		return fmt.Errorf("DNS verification failed; previous configuration was restored: %w", err)
	}
	return nil
}

func RollbackSystemdResolved(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("rollback requires root; rerun with sudo")
	}
	b, err := os.ReadFile(StateFile)
	if err != nil {
		return fmt.Errorf("read V4Dns state: %w", err)
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return fmt.Errorf("parse V4Dns state: %w", err)
	}
	if st.Version != 1 || st.TargetPath != ResolvedDropIn {
		return errors.New("unsupported or invalid V4Dns state; refusing rollback")
	}
	if err := restoreStateFile(st); err != nil {
		return err
	}
	if err := os.Remove(StateFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("configuration restored but rollback state could not be removed: %w", err)
	}
	if err := runSystemctl(ctx, "restart", "systemd-resolved"); err != nil {
		return fmt.Errorf("configuration file was restored, but systemd-resolved restart failed: %w", err)
	}
	return nil
}

func restoreStateFile(st state) error {
	current, err := os.ReadFile(st.TargetPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read current managed file: %w", err)
	}
	if err == nil {
		sum := sha256.Sum256(current)
		if hex.EncodeToString(sum[:]) != st.AppliedSHA256 {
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
	cmd := exec.CommandContext(ctx, "resolvectl", "dns")
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("resolvectl dns: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	return parseResolvedPerLinkDNS(string(output)), nil
}

func parseResolvedPerLinkDNS(output string) []string {
	var links []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Link ") {
			continue
		}
		_, servers, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(servers) != "" {
			links = append(links, line)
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
