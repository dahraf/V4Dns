package provider

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const networkOverrideName = "99-v4dns-dns.conf"
const NetworkdDNSOverride = "# Managed by V4Dns.\n[Network]\nDNS=\n[DHCPv4]\nUseDNS=no\n[DHCPv6]\nUseDNS=no\n[IPv6AcceptRA]\nUseDNS=no\n"

var linkNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)
var networkFilenamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.network$`)

type NetworkdInstallPlan struct {
	Interface string
	Source    string
	Target    string
	SourceSum [32]byte
	Network   installNetworkState
}

type installNetworkState struct {
	Addresses []string `json:"addresses"`
	Defaults  []string `json:"defaults"`
}

func planNetworkdInstall(ctx context.Context, links []string) (*NetworkdInstallPlan, error) {
	if len(links) != 1 || !serviceActive("systemd-networkd") {
		return nil, errors.New("automatic link DNS setup requires one DNS-supplying link managed by systemd-networkd")
	}
	scope, _, _ := strings.Cut(links[0], ": ")
	_, iface, found := strings.Cut(scope, " (")
	iface, closed := strings.CutSuffix(iface, ")")
	if !found || !closed || !strings.HasPrefix(scope, "Link ") || !linkNamePattern.MatchString(iface) {
		return nil, errors.New("could not identify the networkd DNS link")
	}
	source, err := networkdSource(ctx, iface)
	if err != nil {
		return nil, err
	}
	content, err := readResolvedDropIn(source)
	if err != nil {
		return nil, fmt.Errorf("read active networkd file: %w", err)
	}
	effective, err := installCommand(ctx, "networkctl", "--no-pager", "cat", "@"+iface)
	if err != nil {
		return nil, err
	}
	if !hasExactNetworkMatch(effective, iface) {
		return nil, fmt.Errorf("active networkd file %s does not contain an exact Name=%s match", source, iface)
	}
	domains, err := runResolvectl(ctx, "domain", iface)
	if err != nil {
		return nil, err
	}
	_, domainList, ok := strings.Cut(strings.TrimSpace(domains), "):")
	if !ok || strings.TrimSpace(domainList) != "" {
		return nil, fmt.Errorf("DNS domains on %s need manual review before changing its resolver ownership", iface)
	}
	state, err := captureInstallNetwork(ctx, iface)
	if err != nil {
		return nil, err
	}
	target := filepath.Join("/etc/systemd/network", filepath.Base(source)+".d", networkOverrideName)
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("existing or unreadable networkd override: %s", target)
	}
	return &NetworkdInstallPlan{Interface: iface, Source: source, Target: target, SourceSum: sha256.Sum256(append(content, []byte(effective)...)), Network: state}, nil
}

func networkdSource(ctx context.Context, iface string) (string, error) {
	output, err := installCommand(ctx, "networkctl", "--no-pager", "status", iface)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(output, "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "Network File:")
		if !ok {
			continue
		}
		path := strings.TrimSpace(value)
		switch filepath.Dir(path) {
		case "/run/systemd/network", "/etc/systemd/network", "/usr/lib/systemd/network", "/lib/systemd/network":
			if clean := filepath.Clean(path); clean == path && networkFilenamePattern.MatchString(filepath.Base(path)) {
				return path, nil
			}
		}
	}
	return "", fmt.Errorf("could not identify an active networkd file for %s", iface)
}

func hasExactNetworkMatch(config, iface string) bool {
	inMatch := false
	matched := false
	for _, line := range strings.Split(config, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inMatch = line == "[Match]"
		}
		key, value, ok := strings.Cut(line, "=")
		if inMatch && ok && strings.TrimSpace(key) == "Name" {
			if matched || strings.TrimSpace(value) != iface {
				return false
			}
			matched = true
		}
	}
	return matched
}

func captureInstallNetwork(ctx context.Context, iface string) (installNetworkState, error) {
	state := installNetworkState{}
	link, err := net.InterfaceByName(iface)
	if err != nil {
		return state, err
	}
	addrs, err := link.Addrs()
	if err != nil {
		return state, err
	}
	for _, addr := range addrs {
		state.Addresses = append(state.Addresses, addr.String())
	}
	if len(state.Addresses) == 0 {
		return state, fmt.Errorf("no addresses found for %s", iface)
	}
	slices.Sort(state.Addresses)
	for _, family := range []string{"-4", "-6"} {
		output, err := installCommand(ctx, "ip", "-j", family, "route", "show", "default")
		if err != nil {
			return state, err
		}
		var routes []map[string]any
		if err := json.Unmarshal([]byte(output), &routes); err != nil {
			return state, fmt.Errorf("decode default routes: %w", err)
		}
		for _, route := range routes {
			if route["dev"] != iface {
				return state, fmt.Errorf("default routes also use another link; refusing to reconfigure %s", iface)
			}
			delete(route, "expires")
			delete(route, "cache")
			data, _ := json.Marshal(route)
			state.Defaults = append(state.Defaults, family+" "+string(data))
		}
	}
	if len(state.Defaults) == 0 {
		return state, fmt.Errorf("no default route found for %s", iface)
	}
	slices.Sort(state.Defaults)
	return state, nil
}

func waitForDNSInstall(ctx context.Context, condition func() error) error {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := condition()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-ticker.C:
		}
	}
}

func installCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "SYSTEMD_COLORS=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
