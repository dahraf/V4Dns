package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const installDirectory = "/var/lib/v4dns/installs"
const installJournalPath = "/var/lib/v4dns/install.json"

var installIDPattern = regexp.MustCompile(`^[a-f0-9]{24}$`)

type TerminalInstallPlan struct {
	Current  string
	DNS      []string
	Security ResolvedSecurity
	Networkd *NetworkdInstallPlan
}

// ActiveResolvedDNS returns the effective global and per-link DNS lists.
func ActiveResolvedDNS(ctx context.Context) ([]string, error) {
	output, err := resolvedDNSOutput(ctx)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, record := range parseResolvedDNS(output) {
		servers := strings.Join(record.servers, " ")
		if servers == "" {
			servers = "none"
		}
		lines = append(lines, record.scope+": "+servers)
	}
	return lines, nil
}

// CheckResolvedLookup queries resolved with its cache disabled.
func CheckResolvedLookup(ctx context.Context) error {
	_, err := runResolvectl(ctx, "--cache=no", "--type=A", "query", "isc.org.")
	return err
}

type InstallBackup struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Paths   []string  `json:"paths"`
	Current bool      `json:"-"`
	Pending bool      `json:"-"`
}

type installChange struct {
	Path       string `json:"path"`
	Before     []byte `json:"before"`
	BeforeMode uint32 `json:"before_mode"`
	After      []byte `json:"after"`
	HadParent  bool   `json:"had_parent"`
}

type installRecord struct {
	Version  int                 `json:"version"`
	Backup   InstallBackup       `json:"backup"`
	Previous string              `json:"previous,omitempty"`
	Files    []installChange     `json:"files"`
	Plan     TerminalInstallPlan `json:"plan"`
	Security ResolvedSecurity    `json:"security"`
	Snapshot map[string]string   `json:"snapshot"`
}

type installJournal struct {
	Active  string `json:"active,omitempty"`
	Pending string `json:"pending,omitempty"`
}

func PlanTerminalInstall(ctx context.Context) (TerminalInstallPlan, error) {
	var plan TerminalInstallPlan
	journal, err := readInstallJournal()
	if err != nil {
		return plan, err
	}
	if journal.Pending != "" {
		return plan, errors.New("an installation needs recovery; open Backups and restore, or run v4dns rollback")
	}
	if _, err := os.Lstat(NetworkManagerStateFile); !errors.Is(err, os.ErrNotExist) {
		return plan, errors.New("a NetworkManager rollback record is present or could not be inspected")
	}
	output, err := inspectResolvedOwnership(ctx)
	if err != nil {
		return plan, err
	}
	plan.Current, err = checkResolvedGlobalConfiguration(output)
	if err != nil {
		return plan, err
	}
	plan.DNS = normalizedInstallDNS(output)
	if links := parseResolvedPerLinkDNS(output); len(links) != 0 {
		plan.Networkd, err = planNetworkdInstall(ctx, links)
		if err != nil {
			return plan, fmt.Errorf("%w: %w", ErrPerLinkDNSActive, err)
		}
	}
	plan.Security, err = ResolvedSecurityStatus(ctx)
	if err != nil {
		return plan, err
	}
	return plan, nil
}

func normalizedInstallDNS(output string) []string {
	var records []string
	for _, record := range parseResolvedDNS(output) {
		if len(record.servers) == 0 {
			continue
		}
		servers := append([]string(nil), record.servers...)
		slices.Sort(servers)
		scope := record.scope
		if strings.HasPrefix(scope, "Link ") {
			if _, iface, ok := strings.Cut(scope, " ("); ok {
				scope = "Link (" + iface
			}
		}
		records = append(records, scope+":"+strings.Join(servers, " "))
	}
	slices.Sort(records)
	return records
}

// ApplyTerminalInstall is called with the host mutation lock held.
func ApplyTerminalInstall(ctx context.Context, reviewed TerminalInstallPlan, config string, security ResolvedSecurity, progress func(string)) (string, error) {
	if os.Geteuid() != 0 {
		return "", errors.New("terminal install requires root")
	}
	latest, err := PlanTerminalInstall(ctx)
	if err != nil {
		return "", err
	}
	if !reflect.DeepEqual(latest, reviewed) {
		return "", errors.New("DNS configuration changed during review; review the new state before installing")
	}
	journal, err := readInstallJournal()
	if err != nil {
		return "", err
	}
	var files []installChange
	if reviewed.Networkd != nil {
		change, err := captureInstallChange(reviewed.Networkd.Target, []byte(NetworkdDNSOverride))
		if err != nil {
			return "", err
		}
		files = append(files, change)
	}
	drop, err := captureInstallChange(ResolvedDropIn, []byte(config))
	if err != nil {
		return "", err
	}
	if string(drop.Before) != reviewed.Current {
		return "", errors.New("the resolver drop-in changed during review")
	}
	files = append(files, drop)
	record, err := writeInstallBackup(ctx, reviewed, files, journal.Active)
	if err != nil {
		return "", fmt.Errorf("save DNS backup before install: %w", err)
	}
	id := record.Backup.ID
	var log strings.Builder
	emit := progress
	progress = func(message string) {
		fmt.Fprintf(&log, "%s  %s\n", time.Now().UTC().Format(time.RFC3339), message)
		emit(message)
	}
	defer func() {
		if err := writeAtomic(filepath.Join(installPath(id), "install.log"), []byte(log.String()), 0600); err != nil {
			emit("Could not save the installation log: " + err.Error())
		}
	}()
	progress("Backup saved: " + InstallBackupPath(id))
	if err := armInstallRecovery(ctx, id); err != nil {
		progress("Could not arm DNS recovery: " + err.Error())
		return id, fmt.Errorf("arm DNS recovery before install: %w", err)
	}
	if err := writeInstallJournal(installJournal{Active: journal.Active, Pending: id}); err != nil {
		progress("Could not record pending DNS installation: " + err.Error())
		return id, fmt.Errorf("record pending DNS installation: %w", err)
	}
	if err := applyInstallFiles(ctx, record, security, progress); err != nil {
		progress("Installation check failed: " + err.Error())
		progress("Restoring the DNS backup…")
		recovery, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if restoreErr := restoreInstall(recovery, record); restoreErr != nil {
			progress("DNS recovery is pending: " + restoreErr.Error())
			return id, errors.Join(err, fmt.Errorf("recovery pending; run v4dns rollback: %w", restoreErr))
		}
		progress("DNS backup restored and verified.")
		return id, fmt.Errorf("installation failed and the DNS backup was restored: %w", err)
	}
	if err := writeInstallJournal(installJournal{Active: id}); err != nil {
		progress("DNS verification passed, but the installation journal could not be completed: " + err.Error())
		return id, fmt.Errorf("could not seal DNS installation; pending recovery will check backup %s: %w", id, err)
	}
	disarmInstallRecovery(id)
	progress("Live DNS verification passed.")
	return id, nil
}

func applyInstallFiles(ctx context.Context, record installRecord, security ResolvedSecurity, progress func(string)) error {
	for _, change := range record.Files {
		if err := checkInstallChange(change, true); err != nil {
			return err
		}
	}
	for _, change := range record.Files {
		if err := checkInstallChange(change, true); err != nil {
			return err
		}
		if err := ensureInstallDir(filepath.Dir(change.Path), 0755); err != nil {
			return err
		}
		if err := writeAtomic(change.Path, change.After, 0644); err != nil {
			return fmt.Errorf("write %s: %w", change.Path, err)
		}
		progress("Configuration written: " + change.Path)
	}
	if networkd := record.Plan.Networkd; networkd != nil {
		progress("Reloading systemd-networkd and checking " + networkd.Interface + "…")
		if _, err := installCommand(ctx, "networkctl", "reload"); err != nil {
			return err
		}
		if err := waitForDNSInstall(ctx, func() error {
			output, err := inspectResolvedOwnership(ctx)
			if err != nil {
				return err
			}
			if len(parseResolvedPerLinkDNS(output)) != 0 {
				return errors.New("interface DNS is still active")
			}
			return verifyInstallNetwork(ctx, networkd)
		}); err != nil {
			return err
		}
	}
	if err := restartResolved(ctx); err != nil {
		return err
	}
	progress("Checking live DNS and resolver security…")
	config := record.Files[len(record.Files)-1].After
	if err := VerifySystemdResolvedPolicy(ctx, string(config), security); err != nil {
		return err
	}
	if networkd := record.Plan.Networkd; networkd != nil {
		if err := verifyInstallNetwork(ctx, networkd); err != nil {
			return err
		}
		progress("Addresses and default routes verified on " + networkd.Interface + ".")
	}
	return nil
}

func verifyInstallNetwork(ctx context.Context, plan *NetworkdInstallPlan) error {
	current, err := captureInstallNetwork(ctx, plan.Interface)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, plan.Network) {
		return fmt.Errorf("addresses or default routes changed on %s", plan.Interface)
	}
	return nil
}

// RollbackTerminalInstall restores the top of the installation chain. A
// pending operation may be resumed after a crash. The caller holds the lock.
func RollbackTerminalInstall(ctx context.Context, id string) (bool, error) {
	if os.Geteuid() != 0 {
		return false, errors.New("terminal rollback requires root")
	}
	journal, err := readInstallJournal()
	if err != nil {
		return true, err
	}
	active := journal.Active
	if journal.Pending != "" {
		active = journal.Pending
	}
	if active == "" {
		return false, nil
	}
	if id != "" && active != id {
		return true, errors.New("only the latest active DNS backup can be restored; reopen Backups")
	}
	record, err := readInstallRecord(active)
	if err != nil {
		return true, err
	}
	if journal.Pending == "" {
		for _, change := range record.Files {
			if err := checkInstallApplied(change); err != nil {
				return true, err
			}
		}
		if err := armInstallRecovery(ctx, active); err != nil {
			return true, err
		}
		if err := writeInstallJournal(installJournal{Active: active, Pending: active}); err != nil {
			return true, err
		}
	}
	return true, restoreInstall(ctx, record)
}

func RecoverPendingTerminalInstall(ctx context.Context, id string) error {
	journal, err := readInstallJournal()
	if err != nil || journal.Pending == "" || journal.Pending != id {
		return err
	}
	_, err = RollbackTerminalInstall(ctx, id)
	return err
}

func restoreInstall(ctx context.Context, record installRecord) error {
	var recoveryErrors error
	for i := len(record.Files) - 1; i >= 0; i-- {
		change := record.Files[i]
		if err := checkInstallChange(change, false); err != nil {
			recoveryErrors = errors.Join(recoveryErrors, err)
			continue
		}
		if change.Before != nil {
			recoveryErrors = errors.Join(recoveryErrors, writeAtomic(change.Path, change.Before, os.FileMode(change.BeforeMode)))
		} else {
			recoveryErrors = errors.Join(recoveryErrors, removeInstallFile(change.Path))
			if !change.HadParent {
				_ = os.Remove(filepath.Dir(change.Path)) // only if still empty
			}
		}
	}
	if record.Plan.Networkd != nil {
		if _, err := installCommand(ctx, "networkctl", "reload"); err != nil {
			recoveryErrors = errors.Join(recoveryErrors, err)
		}
	}
	if err := restartResolved(ctx); err != nil {
		recoveryErrors = errors.Join(recoveryErrors, err)
	}
	if recoveryErrors != nil {
		return recoveryErrors
	}
	if err := waitForDNSInstall(ctx, func() error {
		out, err := inspectResolvedOwnership(ctx)
		if err != nil {
			return err
		}
		if !slices.Equal(record.Plan.DNS, normalizedInstallDNS(out)) {
			return errors.New("active DNS does not yet match the backup")
		}
		security, err := ResolvedSecurityStatus(ctx)
		if err != nil {
			return err
		}
		if security != record.Security {
			return errors.New("active DNS security settings do not yet match the backup")
		}
		if record.Plan.Networkd != nil {
			return verifyInstallNetwork(ctx, record.Plan.Networkd)
		}
		return nil
	}); err != nil {
		return err
	}
	if record.Snapshot["baseline lookup"] == "ok" {
		if err := verifySystemDNS(ctx); err != nil {
			return fmt.Errorf("restored DNS failed the baseline lookup: %w", err)
		}
	}
	if err := writeInstallJournal(installJournal{Active: record.Previous}); err != nil {
		return err
	}
	disarmInstallRecovery(record.Backup.ID)
	return nil
}

func removeInstallFile(path string) error {
	if err := os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func captureInstallChange(path string, after []byte) (installChange, error) {
	change := installChange{Path: path, After: after}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	switch {
	case err == nil && info.IsDir():
		change.HadParent = true
	case !errors.Is(err, os.ErrNotExist):
		return change, fmt.Errorf("unsafe drop-in directory: %s", dir)
	}
	info, err = os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return change, nil
	}
	if err != nil {
		return change, err
	}
	change.Before, err = readManagedResolvedDropIn(path)
	change.BeforeMode = uint32(info.Mode().Perm())
	return change, err
}

func checkInstallChange(change installChange, beforeOnly bool) error {
	if err := ensureInstallDir(filepath.Dir(change.Path), 0); err != nil {
		return err
	}
	info, err := os.Lstat(change.Path)
	if errors.Is(err, os.ErrNotExist) && change.Before == nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", change.Path, err)
	}
	mode := uint32(info.Mode().Perm())
	current, err := readResolvedDropIn(change.Path)
	if err != nil {
		return err
	}
	if change.Before != nil && mode == change.BeforeMode && bytes.Equal(current, change.Before) {
		return nil
	}
	if !beforeOnly && mode == 0644 && bytes.Equal(current, change.After) {
		return nil
	}
	return fmt.Errorf("%s changed since review; refusing to overwrite newer edits", change.Path)
}

func checkInstallApplied(change installChange) error {
	if err := ensureInstallDir(filepath.Dir(change.Path), 0); err != nil {
		return err
	}
	info, err := os.Lstat(change.Path)
	if err != nil || info.Mode().Perm() != 0644 {
		return fmt.Errorf("%s changed after install; refusing to overwrite newer edits", change.Path)
	}
	current, err := readResolvedDropIn(change.Path)
	if err != nil || !bytes.Equal(current, change.After) {
		return fmt.Errorf("%s changed after install; refusing to overwrite newer edits", change.Path)
	}
	return nil
}

func writeInstallBackup(ctx context.Context, reviewed TerminalInstallPlan, files []installChange, previous string) (installRecord, error) {
	record := installRecord{Version: 1, Previous: previous, Files: files, Plan: reviewed, Snapshot: map[string]string{}}
	var entropy [12]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return record, err
	}
	record.Backup = InstallBackup{ID: hex.EncodeToString(entropy[:]), Time: time.Now().UTC()}
	for _, file := range files {
		record.Backup.Paths = append(record.Backup.Paths, file.Path)
	}
	paths := []string{"/etc/systemd/resolved.conf", "/etc/resolv.conf"}
	if reviewed.Networkd != nil {
		paths = append(paths, reviewed.Networkd.Source)
		config, err := installCommand(ctx, "networkctl", "--no-pager", "cat", "@"+reviewed.Networkd.Interface)
		if err != nil {
			return record, fmt.Errorf("capture effective networkd configuration: %w", err)
		}
		record.Snapshot["effective networkd configuration"] = config
	}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return record, err
		}
		if err == nil {
			record.Snapshot[path] = string(content)
		}
	}
	link, err := os.Readlink("/etc/resolv.conf")
	if err != nil {
		return record, err
	}
	record.Snapshot["/etc/resolv.conf symlink"] = link
	status, err := runResolvectl(ctx, "--no-pager", "status")
	if err != nil {
		return record, err
	}
	record.Snapshot["resolvectl status"] = status
	record.Security, err = ResolvedSecurityStatus(ctx)
	if err != nil {
		return record, err
	}
	if record.Security != reviewed.Security {
		return record, errors.New("effective DNS security changed during review")
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	if verifySystemDNS(probe) == nil {
		record.Snapshot["baseline lookup"] = "ok"
	}
	cancel()
	dir := installPath(record.Backup.ID)
	if err := ensureInstallDir(dir, 0700); err != nil {
		return record, err
	}
	return record, writeInstallJSON(filepath.Join(dir, "backup.json"), record)
}

func ListInstallBackups() ([]InstallBackup, error) {
	journal, err := readInstallJournal()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(installDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var backups []InstallBackup
	for _, entry := range entries {
		if !entry.IsDir() || !installIDPattern.MatchString(entry.Name()) {
			continue
		}
		record, err := readInstallRecord(entry.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		backup := record.Backup
		backup.Current = journal.Active == backup.ID
		backup.Pending = journal.Pending == backup.ID
		backups = append(backups, backup)
	}
	slices.SortFunc(backups, func(a, b InstallBackup) int { return b.Time.Compare(a.Time) })
	return backups, nil
}

func readInstallRecord(id string) (installRecord, error) {
	var record installRecord
	if !installIDPattern.MatchString(id) {
		return record, errors.New("invalid DNS backup ID")
	}
	if err := readInstallJSON(filepath.Join(installPath(id), "backup.json"), &record); err != nil {
		return record, err
	}
	if record.Version != 1 || record.Backup.ID != id ||
		(record.Previous != "" && !installIDPattern.MatchString(record.Previous)) ||
		len(record.Files) < 1 || len(record.Files) > 2 || record.Files[len(record.Files)-1].Path != ResolvedDropIn {
		return record, errors.New("invalid DNS backup record")
	}
	if len(record.Files) == 2 {
		file := record.Files[0].Path
		subdir := filepath.Base(filepath.Dir(file))
		link := record.Plan.Networkd
		if link == nil || !linkNamePattern.MatchString(link.Interface) || link.Target != file ||
			file != filepath.Join("/etc/systemd/network", subdir, networkOverrideName) ||
			!networkFilenamePattern.MatchString(strings.TrimSuffix(subdir, ".d")) || !strings.HasSuffix(subdir, ".d") {
			return record, errors.New("invalid networkd override in DNS backup")
		}
	} else if record.Plan.Networkd != nil {
		return record, errors.New("backup is missing its networkd change")
	}
	return record, nil
}

func readInstallJournal() (installJournal, error) {
	var journal installJournal
	err := readInstallJSON(installJournalPath, &journal)
	if errors.Is(err, os.ErrNotExist) {
		return journal, nil
	}
	if err != nil {
		return journal, err
	}
	for _, id := range []string{journal.Active, journal.Pending} {
		if id != "" && !installIDPattern.MatchString(id) {
			return journal, errors.New("invalid DNS installation journal")
		}
	}
	return journal, nil
}

func writeInstallJournal(journal installJournal) error {
	return writeInstallJSON(installJournalPath, journal)
}

func installPath(id string) string { return filepath.Join(installDirectory, id) }

func InstallBackupPath(id string) string { return filepath.Join(installPath(id), "backup.json") }

func InstallLog(id string) ([]byte, error) {
	if !installIDPattern.MatchString(id) {
		return nil, errors.New("invalid DNS backup ID")
	}
	return readResolvedDropIn(filepath.Join(installPath(id), "install.log"))
}

func readInstallJSON(path string, out any) error {
	data, err := readResolvedDropIn(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	return nil
}

func writeInstallJSON(path string, data any) error {
	content, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(content, '\n'), 0600)
}

func ensureInstallDir(path string, mode os.FileMode) error {
	if path == "/" {
		return nil
	}
	if err := ensureInstallDir(filepath.Dir(path), mode); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if mode == 0 {
			return nil
		}
		return os.Mkdir(path, mode)
	}
	if err != nil {
		return err
	}
	ownership, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || ownership.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("directory is not root-owned and protected: %s", path)
	}
	return nil
}

func armInstallRecovery(ctx context.Context, id string) error {
	// Copy the running binary into root-only storage. Its original location
	// can be a checkout writable by the administrator who invoked sudo.
	self, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		return err
	}
	agent := filepath.Join(installPath(id), "recovery-agent")
	if err := writeAtomic(agent, self, 0700); err != nil {
		return err
	}
	_, err = installCommand(ctx, "systemd-run", "--quiet", "--collect", "--unit=v4dns-recover-"+id, "--on-active=120s",
		"--timer-property=AccuracySec=1s", "--property=Restart=on-failure", "--property=RestartSec=15s",
		agent, "recover-pending-install", id)
	return err
}

func disarmInstallRecovery(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = runSystemctl(ctx, "stop", "v4dns-recover-"+id+".timer")
	_ = os.Remove(filepath.Join(installPath(id), "recovery-agent"))
}
