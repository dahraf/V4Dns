package system

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

type ResolverManager string

const (
	ResolverSystemdResolved ResolverManager = "systemd-resolved"
	ResolverNetworkManager ResolverManager = "NetworkManager"
	ResolverResolvconf     ResolverManager = "resolvconf"
	ResolverStatic         ResolverManager = "static-resolv.conf"
	ResolverUnknown        ResolverManager = "unknown"
)

type Snapshot struct {
	OSName              string          `json:"os_name"`
	OSVersion           string          `json:"os_version"`
	OSID                string          `json:"os_id"`
	OSLike              string          `json:"os_like"`
	Architecture        string          `json:"architecture"`
	Kernel              string          `json:"kernel"`
	InitSystem          string          `json:"init_system"`
	ResolverManager     ResolverManager `json:"resolver_manager"`
	ResolvConfPath      string          `json:"resolv_conf_path"`
	ResolvConfTarget    string          `json:"resolv_conf_target,omitempty"`
	ResolvConfIsSymlink bool            `json:"resolv_conf_is_symlink"`
	ResolvConfServers   []string        `json:"resolv_conf_servers,omitempty"`
	IPv6DefaultRoute    bool            `json:"ipv6_default_route"`
	IsRoot              bool            `json:"is_root"`
}

// Detect gathers read-only host information. root is normally "/" and exists
// primarily to make filesystem detection deterministic in tests.
func Detect(root string) (Snapshot, error) {
	if root == "" { root = "/" }
	osRelease, err := parseOSRelease(joinRoot(root, "etc/os-release"))
	if err != nil { return Snapshot{}, fmt.Errorf("read /etc/os-release: %w", err) }

	resolvPath := joinRoot(root, "etc/resolv.conf")
	linkTarget, linkErr := os.Readlink(resolvPath)
	isLink := linkErr == nil
	servers := parseResolvConf(resolvPath)
	resolvedActive := root == "/" && commandActive("systemd-resolved")
	nmActive := root == "/" && networkManagerIsActive()
	resolvconfPresent := root == "/" && commandExists("resolvconf")
	manager := chooseResolverManager(resolvedActive, nmActive, resolvconfPresent, isLink, linkTarget)

	initSystem := "unknown"
	if fileExists(joinRoot(root, "run/systemd/system")) { initSystem = "systemd" }
	if initSystem == "unknown" && fileExists(joinRoot(root, "run/openrc")) { initSystem = "openrc" }

	return Snapshot{
		OSName: osRelease["PRETTY_NAME"], OSVersion: osRelease["VERSION_ID"],
		OSID: osRelease["ID"], OSLike: osRelease["ID_LIKE"],
		Architecture: runtime.GOARCH, Kernel: runtime.GOOS, InitSystem: initSystem,
		ResolverManager: manager, ResolvConfPath: "/etc/resolv.conf",
		ResolvConfTarget: linkTarget, ResolvConfIsSymlink: isLink,
		ResolvConfServers: servers, IPv6DefaultRoute: hasIPv6DefaultRoute(joinRoot(root, "proc/net/ipv6_route")),
		IsRoot: os.Geteuid() == 0,
	}, nil
}

func chooseResolverManager(resolvedActive, nmActive, resolvconfPresent, isLink bool, target string) ResolverManager {
	if nmActive { return ResolverNetworkManager }
	if resolvedActive && isSystemdResolvedTarget(target) { return ResolverSystemdResolved }
	if resolvconfPresent { return ResolverResolvconf }
	if isLink && isSystemdResolvedTarget(target) { return ResolverSystemdResolved }
	if !isLink { return ResolverStatic }
	return ResolverUnknown
}

func isSystemdResolvedTarget(target string) bool {
	return strings.Contains(target, "/systemd/resolve/")
}

func parseOSRelease(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil { return nil, err }
	defer f.Close()
	values := make(map[string]string)
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") { continue }
		key, value, ok := strings.Cut(line, "=")
		if !ok { continue }
		value = strings.TrimSpace(value)
		value = strings.Trim(value, "\"'")
		values[strings.TrimSpace(key)] = value
	}
	if err := s.Err(); err != nil { return nil, err }
	return values, nil
}

func parseResolvConf(path string) []string {
	f, err := os.Open(path)
	if err != nil { return nil }
	defer f.Close()
	var servers []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" { servers = append(servers, fields[1]) }
	}
	return servers
}

func hasIPv6DefaultRoute(path string) bool {
	f, err := os.Open(path)
	if err != nil { return false }
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 10 { continue }
		if fields[0] == strings.Repeat("0", 32) && fields[1] == "00" {
			return true
		}
	}
	return false
}

func networkManagerRunning(output string) bool {
	return strings.EqualFold(strings.TrimSpace(output), "running")
}

func networkManagerIsActive() bool {
	if commandExists("nmcli") {
		cmd := exec.Command("nmcli", "-t", "-f", "RUNNING", "general")
		cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
		if output, err := cmd.Output(); err == nil && networkManagerRunning(string(output)) {
			return true
		}
	}
	return commandActive("NetworkManager")
}

func commandActive(service string) bool {
	if _, err := exec.LookPath("systemctl"); err != nil { return false }
	return exec.Command("systemctl", "is-active", "--quiet", service).Run() == nil
}
func commandExists(name string) bool { _, err := exec.LookPath(name); return err == nil }
func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }
func joinRoot(root, path string) string { return strings.TrimRight(root, "/") + "/" + strings.TrimLeft(path, "/") }
