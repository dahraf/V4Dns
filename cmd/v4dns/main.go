package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/dahraf/V4Dns/internal/profile"
	"github.com/dahraf/V4Dns/internal/provider"
	"github.com/dahraf/V4Dns/internal/system"
)

var version = "dev"
var commit = "unknown"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 && term.IsTerminal(os.Stdin.Fd()) {
		if os.Geteuid() == 0 && os.Getenv("TERM") != "dumb" && os.Getenv("TERM") != "" {
			return runSetup(nil)
		}
		return runStatus(nil)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printUsage()
		return nil
	}
	switch args[0] {
	case "version":
		fmt.Printf("v4dns %s (%s)\n", version, commit)
		return nil
	case "doctor":
		return runDoctor(args[1:])
	case "status":
		return runStatus(args[1:])
	case "plan":
		return runPlan(args[1:])
	case "apply":
		return runApply(args[1:])
	case "setup":
		return runSetup(args[1:])
	case "recover-pending-install":
		if len(args) != 2 {
			return errors.New("invalid recovery command")
		}
		lock, err := lockMutation()
		if err != nil {
			return err
		}
		defer lock.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
		return provider.RecoverPendingTerminalInstall(ctx, args[1])
	case "rollback":
		if len(args) != 1 {
			return errors.New("usage: v4dns rollback")
		}
		lock, err := lockMutation()
		if err != nil {
			return err
		}
		defer lock.Close()
		restore, stop := context.WithTimeout(context.Background(), 55*time.Second)
		handled, err := provider.RollbackTerminalInstall(restore, "")
		stop()
		if handled || err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, nmErr := os.Stat(provider.NetworkManagerStateFile)
		if nmErr == nil {
			_, resolvedErr := os.Stat(provider.StateFile)
			if resolvedErr == nil {
				return errors.New("rollback records exist for both resolver providers; inspect /var/lib/v4dns before selecting the configuration to recover")
			}
			if !os.IsNotExist(resolvedErr) {
				return fmt.Errorf("inspect systemd-resolved rollback state: %w", resolvedErr)
			}
			return provider.RollbackNetworkManager(ctx)
		}
		if !os.IsNotExist(nmErr) {
			return fmt.Errorf("inspect NetworkManager rollback state: %w", nmErr)
		}
		return provider.RollbackSystemdResolved(ctx)
	default:
		return fmt.Errorf("unknown command %q; run 'v4dns help'", args[0])
	}
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}
	report := struct {
		system.Snapshot
		PerLinkDNS                []string                   `json:"per_link_dns,omitempty"`
		PerLinkDNSError           string                     `json:"per_link_dns_error,omitempty"`
		NetworkManagerConnections []provider.NMConnection    `json:"networkmanager_connections,omitempty"`
		NetworkManagerError       string                     `json:"networkmanager_error,omitempty"`
		ResolvedSecurity          *provider.ResolvedSecurity `json:"resolved_security,omitempty"`
		ResolvedSecurityError     string                     `json:"resolved_security_error,omitempty"`
	}{Snapshot: snapshot}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	switch snapshot.ResolverManager {
	case system.ResolverSystemdResolved:
		links, err := provider.ResolvedPerLinkDNS(ctx)
		if err != nil {
			report.PerLinkDNSError = err.Error()
		} else {
			report.PerLinkDNS = links
		}
		security, err := provider.ResolvedSecurityStatus(ctx)
		if err != nil {
			report.ResolvedSecurityError = err.Error()
		} else {
			report.ResolvedSecurity = &security
		}
	case system.ResolverNetworkManager:
		connections, err := provider.ActiveNetworkManagerConnections(ctx)
		if err != nil {
			report.NetworkManagerError = err.Error()
		} else {
			for _, connection := range connections {
				if !strings.EqualFold(connection.Type, "loopback") && !strings.EqualFold(connection.Device, "lo") {
					report.NetworkManagerConnections = append(report.NetworkManagerConnections, connection)
				}
			}
		}
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	fmt.Printf("V4Dns Doctor — %s\n", version)
	fmt.Printf("OS:                 %s\n", valueOr(snapshot.OSName, "unknown"))
	fmt.Printf("OS ID / version:    %s / %s\n", valueOr(snapshot.OSID, "unknown"), valueOr(snapshot.OSVersion, "unknown"))
	fmt.Printf("Kernel / arch:      %s / %s\n", snapshot.Kernel, snapshot.Architecture)
	fmt.Printf("Init system:        %s\n", snapshot.InitSystem)
	fmt.Printf("DNS manager:        %s\n", snapshot.ResolverManager)
	fmt.Printf("systemd-networkd:   %t\n", snapshot.NetworkdActive)
	fmt.Printf("resolv.conf:        %s\n", snapshot.ResolvConfPath)
	if snapshot.ResolvConfIsSymlink {
		fmt.Printf("Symlink target:     %s\n", snapshot.ResolvConfTarget)
	}
	fmt.Printf("Current nameserver: %s\n", valueOr(strings.Join(snapshot.ResolvConfServers, ", "), "not detected"))
	fmt.Printf("IPv6 default route: %t\n", snapshot.IPv6DefaultRoute)
	fmt.Printf("Running as root:    %t\n", snapshot.IsRoot)
	switch snapshot.ResolverManager {
	case system.ResolverSystemdResolved:
		if report.ResolvedSecurityError != "" {
			fmt.Printf("DNS security:       unable to inspect: %s\n", report.ResolvedSecurityError)
		} else if report.ResolvedSecurity != nil {
			fmt.Printf("DNSOverTLS:         %s\nDNSSEC:             %s\n", report.ResolvedSecurity.DNSOverTLS, report.ResolvedSecurity.DNSSEC)
		}
		if report.PerLinkDNSError != "" {
			fmt.Printf("Per-link DNS:       unable to inspect: %s\n", report.PerLinkDNSError)
		} else if len(report.PerLinkDNS) == 0 {
			fmt.Println("Per-link DNS:       none detected")
		} else {
			fmt.Println("Per-link DNS:")
			for _, link := range report.PerLinkDNS {
				fmt.Printf("  %s\n", link)
			}
		}
	case system.ResolverNetworkManager:
		if report.NetworkManagerError != "" {
			fmt.Printf("NetworkManager profiles: unable to inspect: %s\n", report.NetworkManagerError)
		} else {
			fmt.Println("Active non-loopback NetworkManager connections:")
			for _, connection := range report.NetworkManagerConnections {
				fmt.Printf("  UUID: %s | Name: %s | Type: %s | Device: %s\n", connection.UUID, connection.Name, connection.Type, valueOr(connection.Device, "none"))
			}
			if len(report.NetworkManagerConnections) == 0 {
				fmt.Println("  none")
			}
		}
	}
	return nil
}

func runPlan(args []string) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	ipv6Mode := fs.String("ipv6", "auto", "IPv6 mode: auto, on, or off")
	connectionUUID := fs.String("connection", "", "active NetworkManager connection UUID")
	dnsV4 := fs.String("dns-v4", "", "comma-separated custom IPv4 resolvers")
	dnsV6 := fs.String("dns-v6", "", "comma-separated custom IPv6 resolvers")
	secure := fs.Bool("secure", false, "require authenticated DNS-over-TLS and DNSSEC (systemd-resolved only)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional argument %q", fs.Arg(0))
	}
	if err := validateIPv6Mode(*ipv6Mode); err != nil {
		return err
	}
	p, err := profileFromFlags(fs, *dnsV4, *dnsV6, *ipv6Mode, *secure)
	if err != nil {
		return err
	}
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}
	if p.Secure && snapshot.ResolverManager != system.ResolverSystemdResolved {
		return fmt.Errorf("--secure requires a supported systemd-resolved host; detected %s (no changes made)", snapshot.ResolverManager)
	}
	fmt.Printf("Detected DNS manager: %s\n", snapshot.ResolverManager)
	fmt.Printf("Platform: %s (%s)\n", valueOr(snapshot.OSName, "unknown OS"), snapshot.Architecture)
	fmt.Println("Planned scope: system DNS only")
	fmt.Println("Protected: Netplan, Cloud-init, firewall, VPN routes, Hiddify panel")
	fmt.Printf("IPv6 policy: %s\n", *ipv6Mode)
	if p.Secure {
		fmt.Println("Security: authenticated DNS-over-TLS on TCP/853 and strict DNSSEC; no plaintext fallback.")
	}
	switch snapshot.ResolverManager {
	case system.ResolverSystemdResolved:
		if *connectionUUID != "" {
			return errors.New("--connection is only valid for NetworkManager hosts")
		}
		fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
		fmt.Printf("Primary IPv4: %s\n", valueOr(strings.Join(p.IPv4, ", "), "not configured"))
		fmt.Printf("Fallback IPv4: %s\n", valueOr(strings.Join(p.FallbackIPv4, ", "), "not configured"))
		printPlannedIPv6("IPv6 resolvers", *ipv6Mode, p.IPv6, "not configured")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		links, inspectErr := provider.ResolvedPerLinkDNS(ctx)
		if inspectErr != nil {
			return fmt.Errorf("cannot inspect per-link DNS: %w", inspectErr)
		}
		if len(links) > 0 {
			fmt.Println("Per-link DNS detected:")
			for _, link := range links {
				fmt.Printf("  %s\n", link)
			}
			fmt.Println("Apply is blocked while per-link DNS is active; global DNS would coexist with these servers.")
			if snapshot.NetworkdActive {
				fmt.Println("systemd-networkd is active; inspect the link's active network configuration with 'networkctl status <interface>'. No network configuration is edited.")
			}
		} else {
			fmt.Println("Per-link DNS: none detected")
			fmt.Println("Safety: managed drop-in, timestamped backup, DNS verification, automatic rollback")
		}
		return nil
	case system.ResolverNetworkManager:
		if len(p.IPv4) == 0 {
			return errors.New("the NetworkManager provider does not yet support IPv6-only profiles")
		}
		if *connectionUUID == "" {
			fmt.Println("NetworkManager requires an explicit active connection UUID.")
			fmt.Println("Run 'v4dns doctor' to list active connection UUIDs, then:")
			fmt.Println("  v4dns plan --connection UUID")
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		selected, err := provider.InspectNetworkManager(ctx, *connectionUUID)
		if err != nil {
			return err
		}
		fmt.Printf("Target profile: %s (%s) on %s\n", selected.Name, selected.UUID, selected.Device)
		fmt.Printf("Current IPv4 DNS: %s\n", valueOr(strings.Join(selected.IPv4DNS, ", "), "not set"))
		fmt.Printf("Current IPv6 DNS: %s\n", valueOr(strings.Join(selected.IPv6DNS, ", "), "not set"))
		fmt.Printf("DHCP IPv4 DNS ignored: %t\n", selected.IPv4IgnoreAutoDNS)
		fmt.Printf("DHCP IPv6 DNS ignored: %t\n", selected.IPv6IgnoreAutoDNS)
		fmt.Printf("Proposed IPv4 DNS: %s\n", strings.Join(p.IPv4, ", "))
		printPlannedIPv6("Proposed IPv6 DNS", *ipv6Mode, p.IPv6, "unchanged")
		fmt.Println("Other active connections are not supported; V4Dns refuses multi-connection profiles to protect VPN and split-DNS routing.")
		fmt.Println("DHCP DNS policy and DNS priorities are preserved; DHCP-provided resolvers may remain active.")
		return nil
	default:
		if *connectionUUID != "" {
			return errors.New("--connection can only be used with NetworkManager")
		}
		fmt.Println("No writable DNS provider is available for this host yet; no changes can be applied.")
		return nil
	}
}

func runApply(args []string) error {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	ipv6Mode := fs.String("ipv6", "auto", "IPv6 mode: auto, on, or off")
	connectionUUID := fs.String("connection", "", "active NetworkManager connection UUID")
	dnsV4 := fs.String("dns-v4", "", "comma-separated custom IPv4 resolvers")
	dnsV6 := fs.String("dns-v6", "", "comma-separated custom IPv6 resolvers")
	secure := fs.Bool("secure", false, "require authenticated DNS-over-TLS and DNSSEC (systemd-resolved only)")
	yes := fs.Bool("yes", false, "apply the displayed plan; without this flag apply is preview-only")
	dryRun := fs.Bool("dry-run", false, "preview only; do not modify the host")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional argument %q", fs.Arg(0))
	}
	if err := validateIPv6Mode(*ipv6Mode); err != nil {
		return err
	}
	p, err := profileFromFlags(fs, *dnsV4, *dnsV6, *ipv6Mode, *secure)
	if err != nil {
		return err
	}
	if *yes && !*dryRun {
		lock, err := lockMutation()
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}
	if p.Secure && snapshot.ResolverManager != system.ResolverSystemdResolved {
		return fmt.Errorf("--secure requires a supported systemd-resolved host; detected %s (no changes made)", snapshot.ResolverManager)
	}

	if snapshot.ResolverManager == system.ResolverNetworkManager {
		if len(p.IPv4) == 0 {
			return errors.New("the NetworkManager provider does not yet support IPv6-only profiles")
		}
		if *connectionUUID == "" {
			return errors.New("NetworkManager requires --connection UUID; run 'v4dns doctor' to list the active connection")
		}
		return applyNetworkManager(*connectionUUID, *ipv6Mode, *yes && !*dryRun, snapshot, p)
	}
	if *connectionUUID != "" {
		return errors.New("--connection is only valid for NetworkManager hosts")
	}
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		return fmt.Errorf("detected DNS manager %q; this host has no writable V4Dns provider yet. No changes were made", snapshot.ResolverManager)
	}
	if !*yes || *dryRun {
		previewIPv6 := *ipv6Mode == "on" || len(p.IPv4) == 0
		config, err := profile.SystemdResolvedConfig(p, previewIPv6)
		if err != nil {
			return err
		}
		fmt.Printf("DNS manager: %s\n", snapshot.ResolverManager)
		fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
		fmt.Println("Preview only — no network probes and no changes were made.")
		if *ipv6Mode == "auto" {
			printPlannedIPv6("IPv6 candidates", *ipv6Mode, p.IPv6, "not configured")
		} else if *ipv6Mode == "off" {
			fmt.Println("IPv6: disabled.")
		} else {
			fmt.Println("IPv6: requested; route and direct DNS reachability will be verified before applying.")
		}
		fmt.Println("Configuration preview:")
		fmt.Print(config)
		fmt.Println("To run preflight checks and apply, rerun with sudo and add --yes (remove --dry-run if present).")
		return nil
	}
	if !snapshot.IsRoot {
		return errors.New("apply requires root; rerun with sudo v4dns apply --yes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	p, useIPv6, err := probeDNSProfile(ctx, snapshot, *ipv6Mode, p)
	if err != nil {
		return err
	}
	config, err := profile.SystemdResolvedConfig(p, useIPv6)
	if err != nil {
		return err
	}
	fmt.Printf("DNS manager: %s\n", snapshot.ResolverManager)
	fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
	fmt.Printf("IPv4 resolvers: %s\n", valueOr(strings.Join(p.IPv4, ", "), "not configured"))
	if useIPv6 {
		fmt.Printf("IPv6 resolvers: %s\n", strings.Join(p.IPv6, ", "))
	} else {
		fmt.Println("IPv6 resolvers: not enabled (no confirmed direct IPv6 DNS reachability)")
	}
	fmt.Println("Configuration preview:")
	fmt.Print(config)
	applyCtx, applyCancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer applyCancel()
	if err := provider.ApplySystemdResolved(applyCtx, provider.ApplyOptions{Config: config, Secure: p.Secure}); err != nil {
		return err
	}
	fmt.Println("DNS configuration applied and system resolver verification passed.")
	if p.Secure {
		fmt.Println("Verified: authenticated DNS-over-TLS and strict local DNSSEC validation.")
	}
	fmt.Println("Rollback command: sudo v4dns rollback")
	return nil
}

func applyNetworkManager(uuid, ipv6Mode string, confirmed bool, snapshot system.Snapshot, p profile.DNSProfile) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	selected, err := provider.InspectNetworkManager(ctx, uuid)
	if err != nil {
		return err
	}
	if !confirmed {
		fmt.Printf("NetworkManager profile: %s (%s) on %s\n", selected.Name, selected.UUID, selected.Device)
		fmt.Println("Preview only — no network probes and no changes were made.")
		fmt.Printf("IPv4 DNS to set: %s\n", strings.Join(p.IPv4, ", "))
		printPlannedIPv6("IPv6 DNS", ipv6Mode, p.IPv6, "unchanged")
		fmt.Printf("Existing DHCP DNS behavior is preserved (IPv4 ignore-auto-dns=%t, IPv6 ignore-auto-dns=%t).\n", selected.IPv4IgnoreAutoDNS, selected.IPv6IgnoreAutoDNS)
		fmt.Println("Only this active connection profile is changed; other active profiles are not supported.")
		fmt.Println("To apply after reviewing, rerun with sudo and add --yes (remove --dry-run if present).")
		return nil
	}
	if !snapshot.IsRoot {
		return errors.New("NetworkManager apply requires root; rerun with sudo")
	}
	p, useIPv6, err := probeDNSProfile(ctx, snapshot, ipv6Mode, p)
	if err != nil {
		return err
	}
	if !useIPv6 {
		p.IPv6 = nil
	}
	fmt.Printf("Applying DNS to NetworkManager profile %s (%s) on %s\n", selected.Name, selected.UUID, selected.Device)
	fmt.Printf("IPv4 DNS: %s\n", strings.Join(p.IPv4, ", "))
	if useIPv6 {
		fmt.Printf("IPv6 DNS: %s\n", strings.Join(p.IPv6, ", "))
	} else {
		fmt.Println("IPv6 DNS: existing profile value will remain unchanged")
	}
	if err := provider.ApplyNetworkManager(ctx, uuid, p.IPv4, p.IPv6); err != nil {
		return err
	}
	fmt.Println("NetworkManager profile updated, device reapply and DNS verification passed.")
	fmt.Println("Rollback command: sudo v4dns rollback")
	return nil
}

func probeDNSProfile(ctx context.Context, snapshot system.Snapshot, ipv6Mode string, p profile.DNSProfile) (profile.DNSProfile, bool, error) {
	return probeDNSProfileWithReport(ctx, snapshot, ipv6Mode, p, nil)
}

func probeDNSProfileWithReport(ctx context.Context, snapshot system.Snapshot, ipv6Mode string, p profile.DNSProfile, report func(string, string, error)) (profile.DNSProfile, bool, error) {
	probeDNS := provider.ProbeDNS
	probeType := "DNS (UDP/53)"
	if p.Secure {
		probeDNS, probeType = provider.ProbeDoTEndpoint, "authenticated DNS-over-TLS (TCP/853)"
	}
	probe := func(ctx context.Context, addresses []string) []string {
		var reachable []string
		for _, address := range addresses {
			probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			err := probeDNS(probeCtx, address)
			cancel()
			if report != nil {
				report(address, probeType, err)
			}
			if err == nil {
				reachable = append(reachable, address)
			}
		}
		return reachable
	}
	ipv4Configured := len(p.IPv4) > 0
	var ipv4Err error
	if ipv4Configured {
		p.IPv4 = probe(ctx, p.IPv4)
		if len(p.IPv4) == 0 {
			ipv4Err = fmt.Errorf("no configured IPv4 resolver passed the %s probe; no changes made", probeType)
			if report == nil {
				return p, false, ipv4Err
			}
		}
		if !p.Secure && p.Name != "custom" {
			p.FallbackIPv4 = provider.ReachableResolvers(ctx, p.FallbackIPv4)
		}
		if !p.Secure && (p.Name == "custom" || len(p.FallbackIPv4) == 0) {
			p.FallbackIPv4 = append([]string(nil), p.IPv4...)
		}
	}

	useIPv6 := false
	ipv6Required := ipv6Mode == "on" || !ipv4Configured
	if ipv6Mode != "off" && len(p.IPv6) > 0 {
		if !snapshot.IPv6DefaultRoute {
			if report != nil {
				for _, endpoint := range p.IPv6 {
					report(endpoint, probeType, errors.New("skipped: no usable IPv6 default route"))
				}
			}
			if ipv6Required {
				return p, false, errors.Join(ipv4Err, errors.New("IPv6 is required but no IPv6 default route was detected; refusing to apply"))
			}
		} else {
			p.IPv6 = probe(ctx, p.IPv6)
			if len(p.IPv6) > 0 {
				if !p.Secure {
					if p.Name != "custom" {
						p.FallbackIPv6 = provider.ReachableResolvers(ctx, p.FallbackIPv6)
					}
					if p.Name == "custom" || len(p.FallbackIPv6) == 0 {
						p.FallbackIPv6 = append([]string(nil), p.IPv6...)
					}
				}
				useIPv6 = true
			} else if ipv6Required {
				return p, false, errors.Join(ipv4Err, fmt.Errorf("IPv6 is required but no resolver passed the %s probe; no changes made", probeType))
			}
		}
	}
	return p, useIPv6, ipv4Err
}

func profileFromFlags(fs *flag.FlagSet, v4, v6, ipv6Mode string, secure bool) (profile.DNSProfile, error) {
	var v4Set, v6Set bool
	fs.Visit(func(f *flag.Flag) {
		v4Set = v4Set || f.Name == "dns-v4"
		v6Set = v6Set || f.Name == "dns-v6"
	})
	return selectResolverProfile(v4, v6, ipv6Mode, v4Set, v6Set, secure)
}

func selectResolverProfile(v4, v6, ipv6Mode string, v4Set, v6Set, secure bool) (profile.DNSProfile, error) {
	if !v4Set && !v6Set {
		if secure {
			return profile.SecureDefault(), nil
		}
		return profile.Default(), nil
	}
	if v4Set && v4 == "" {
		return profile.DNSProfile{}, errors.New("--dns-v4 must be nonempty when supplied")
	}
	if v6Set && (v6 == "" || ipv6Mode == "off") {
		return profile.DNSProfile{}, errors.New("--dns-v6 must be nonempty and cannot be used with --ipv6 off")
	}
	if ipv6Mode == "on" && !v6Set {
		return profile.DNSProfile{}, errors.New("--ipv6 on with a custom profile requires --dns-v6")
	}
	if secure {
		return profile.SecureCustom(v4, v6)
	}
	return profile.Custom(v4, v6)
}

func printPlannedIPv6(label, mode string, resolvers []string, absent string) {
	if mode == "off" || len(resolvers) == 0 {
		fmt.Printf("%s: %s\n", label, absent)
		return
	}
	fmt.Printf("%s: %s (included only after successful DNS probes)\n", label, strings.Join(resolvers, ", "))
}

func validateIPv6Mode(mode string) error {
	if mode != "auto" && mode != "on" && mode != "off" {
		return fmt.Errorf("invalid --ipv6 value %q; use auto, on, or off", mode)
	}
	return nil
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func printUsage() {
	fmt.Printf(`V4Dns — safe, repeatable server DNS configuration

Usage:
  v4dns setup [--ipv6 auto|on|off]            Open guided terminal setup
  v4dns setup --review                        Start with checks and preview
  v4dns setup --web [--port 8765]             Open temporary browser setup over SSH
  v4dns status                               Show current DNS and test a live query
  v4dns doctor [--json]                       Inspect host and active DNS manager
  v4dns plan [--ipv6 auto|on|off]              Preview the DNS configuration
  v4dns plan --connection UUID                 Inspect a NetworkManager profile
  v4dns apply [--ipv6 MODE]                    Preview only (safe default)
  v4dns apply --yes [--ipv6 MODE]              Apply systemd-resolved DNS
  v4dns apply --connection UUID --yes          Apply NetworkManager DNS
  v4dns rollback                              Restore the previous DNS settings
  v4dns version                               Print build version

Providers:
  systemd-resolved
  NetworkManager (single active Ethernet/Wi-Fi profile only)

NetworkManager changes preserve DHCP DNS policy and require an explicit connection UUID.
Use --dns-v4 IP[,IP] and/or --dns-v6 IP[,IP] with plan and apply to use a custom
profile without automatically adding public DNS servers. IPv6-only custom
profiles are supported by systemd-resolved; NetworkManager still needs IPv4.
Use --secure to require authenticated DNS-over-TLS and DNSSEC on systemd-resolved.
In secure mode, custom endpoints use IP#certificate-hostname.
`)
}
