package system

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type ResolverManager string

const (
	ResolverSystemdResolved ResolverManager = "systemd-resolved"
	ResolverNetworkManager  ResolverManager = "NetworkManager"
	ResolverResolvconf      ResolverManager = "resolvconf"
	ResolverStatic          ResolverManager = "static-resolv.conf"
	ResolverUnknown         ResolverManager = "unknown"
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
	NetworkdActive      bool            `json:"systemd_networkd_active"`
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
	if root == "" {
		root = "/"
	}
	osRelease, err := parseOSRelease(joinRoot(root, "etc/os-release"))
	if os.IsNotExist(err) {
		osRelease, err = parseOSRelease(joinRoot(root, "usr/lib/os-release"))
	}
	if err != nil && !os.IsNotExist(err) {
		return Snapshot{}, fmt.Errorf("read OS metadata: %w", err)
	}

	resolvPath := joinRoot(root, "etc/resolv.conf")
	linkTarget, linkErr := os.Readlink(resolvPath)
	isLink := linkErr == nil
	servers := parseResolvConf(resolvPath)
	resolvedActive := root == "/" && commandActive("systemd-resolved")
	nmActive := root == "/" && networkManagerIsActive()
	networkdActive := root == "/" && commandActive("systemd-networkd")
	info, statErr := os.Lstat(resolvPath)
	regular := statErr == nil && info.Mode().IsRegular()
	generatedBy := resolvConfMarker(resolvPath, regular)
	manager := chooseResolverManager(resolvedActive, nmActive, regular, cleanResolvTarget(linkTarget), generatedBy)

	initSystem := "unknown"
	if fileExists(joinRoot(root, "run/systemd/system")) {
		initSystem = "systemd"
	}
	if initSystem == "unknown" && fileExists(joinRoot(root, "run/openrc")) {
		initSystem = "openrc"
	}

	return Snapshot{
		OSName: osRelease["PRETTY_NAME"], OSVersion: osRelease["VERSION_ID"],
		OSID: osRelease["ID"], OSLike: osRelease["ID_LIKE"],
		Architecture: runtime.GOARCH, Kernel: runtime.GOOS, InitSystem: initSystem,
		ResolverManager: manager, NetworkdActive: networkdActive, ResolvConfPath: "/etc/resolv.conf",
		ResolvConfTarget: linkTarget, ResolvConfIsSymlink: isLink,
		ResolvConfServers: servers, IPv6DefaultRoute: hasIPv6DefaultRoute(joinRoot(root, "proc/net/ipv6_route")),
		IsRoot: os.Geteuid() == 0,
	}, nil
}

func chooseResolverManager(resolvedActive, nmActive, regular bool, target string, generatedBy ResolverManager) ResolverManager {
	switch target {
	case "/run/systemd/resolve/stub-resolv.conf", "/run/systemd/resolve/resolv.conf":
		if !resolvedActive {
			return ResolverUnknown
		}
		if nmActive {
			return ResolverNetworkManager
		}
		return ResolverSystemdResolved
	case "/usr/lib/systemd/resolv.conf":
		// This static stub can be valid, but the writer does not yet support it.
		return ResolverUnknown
	case "/run/NetworkManager/resolv.conf":
		if nmActive {
			return ResolverNetworkManager
		}
		return ResolverUnknown
	case "/run/resolvconf/resolv.conf":
		return ResolverResolvconf
	}
	if regular {
		switch generatedBy {
		case ResolverNetworkManager:
			if nmActive {
				return ResolverNetworkManager
			}
			return ResolverUnknown
		case ResolverResolvconf:
			return ResolverResolvconf
		}
		if nmActive {
			return ResolverUnknown // Service presence does not establish file ownership.
		}
		return ResolverStatic
	}
	return ResolverUnknown
}

func cleanResolvTarget(target string) string {
	if target == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join("/etc", target)
	}
	target = filepath.Clean(target)
	if suffix, ok := strings.CutPrefix(target, "/var/run/"); ok {
		return "/run/" + suffix
	}
	return target
}

// IsSystemdResolvedTarget recognizes the two generated resolver files.
func IsSystemdResolvedTarget(target string) bool {
	clean := cleanResolvTarget(target)
	return clean == "/run/systemd/resolve/stub-resolv.conf" || clean == "/run/systemd/resolve/resolv.conf"
}

func resolvConfMarker(path string, regular bool) ResolverManager {
	if !regular {
		return ResolverUnknown
	}
	f, err := os.Open(path)
	if err != nil {
		return ResolverUnknown
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for i := 0; i < 10 && s.Scan(); i++ {
		line := strings.ToLower(strings.TrimSpace(s.Text()))
		switch {
		case strings.HasPrefix(line, "# generated by networkmanager"):
			return ResolverNetworkManager
		case strings.HasPrefix(line, "# generated by resolvconf"), strings.HasPrefix(line, "# generated by openresolv"):
			return ResolverResolvconf
		}
	}
	return ResolverUnknown
}

func parseOSRelease(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values := make(map[string]string)
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, "\"'")
		values[strings.TrimSpace(key)] = value
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

func parseResolvConf(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var servers []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			servers = append(servers, fields[1])
		}
	}
	return servers
}

func hasIPv6DefaultRoute(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 10 {
			continue
		}
		if fields[0] != strings.Repeat("0", 32) || fields[1] != "00" || fields[9] == "lo" {
			continue
		}
		flags, err := strconv.ParseUint(fields[8], 16, 32)
		const routeUp, routeReject = 0x1, 0x200
		if err == nil && flags&routeUp != 0 && flags&routeReject == 0 {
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
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	return exec.Command("systemctl", "is-active", "--quiet", service).Run() == nil
}
func commandExists(name string) bool { _, err := exec.LookPath(name); return err == nil }
func fileExists(path string) bool    { _, err := os.Stat(path); return err == nil }
func joinRoot(root, path string) string {
	return strings.TrimRight(root, "/") + "/" + strings.TrimLeft(path, "/")
}
