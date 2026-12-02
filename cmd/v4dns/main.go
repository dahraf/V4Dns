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
	case "plan":
		return runPlan(args[1:])
	case "apply":
		return runApply(args[1:])
	case "rollback":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := os.Stat(provider.NetworkManagerStateFile); err == nil {
			return provider.RollbackNetworkManager(ctx)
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
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(snapshot)
	}
	fmt.Printf("V4Dns Doctor — %s\n", version)
	fmt.Printf("OS:                 %s\n", valueOr(snapshot.OSName, "unknown"))
	fmt.Printf("OS ID / version:    %s / %s\n", valueOr(snapshot.OSID, "unknown"), valueOr(snapshot.OSVersion, "unknown"))
	fmt.Printf("Kernel / arch:      %s / %s\n", snapshot.Kernel, snapshot.Architecture)
	fmt.Printf("Init system:        %s\n", snapshot.InitSystem)
	fmt.Printf("DNS manager:        %s\n", snapshot.ResolverManager)
	fmt.Printf("resolv.conf:        %s\n", snapshot.ResolvConfPath)
	if snapshot.ResolvConfIsSymlink {
		fmt.Printf("Symlink target:     %s\n", snapshot.ResolvConfTarget)
	}
	fmt.Printf("Current nameserver: %s\n", valueOr(strings.Join(snapshot.ResolvConfServers, ", "), "not detected"))
	fmt.Printf("IPv6 default route: %t\n", snapshot.IPv6DefaultRoute)
	fmt.Printf("Running as root:    %t\n", snapshot.IsRoot)
	if snapshot.ResolverManager == system.ResolverSystemdResolved {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		links, err := provider.ResolvedPerLinkDNS(ctx)
		if err != nil {
			fmt.Printf("Per-link DNS:       unable to inspect: %v\n", err)
		} else if len(links) == 0 {
			fmt.Println("Per-link DNS:       none detected")
		} else {
			fmt.Println("Per-link DNS:")
			for _, link := range links {
				fmt.Printf("  %s\n", link)
			}
		}
	}
	if snapshot.ResolverManager == system.ResolverNetworkManager {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		connections, err := provider.ActiveNetworkManagerConnections(ctx)
		if err != nil {
			fmt.Printf("NetworkManager profiles: unable to inspect: %v\n", err)
		} else {
			fmt.Println("Active non-loopback NetworkManager connections:")
			shown := 0
			for _, connection := range connections {
				if strings.EqualFold(connection.Type, "loopback") || strings.EqualFold(connection.Device, "lo") {
					continue
				}
				fmt.Printf("  UUID: %s | Name: %s | Type: %s | Device: %s\n", connection.UUID, connection.Name, connection.Type, valueOr(connection.Device, "none"))
				shown++
			}
			if shown == 0 {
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
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := validateIPv6Mode(*ipv6Mode); err != nil {
		return err
	}
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}
	fmt.Printf("Detected DNS manager: %s\n", snapshot.ResolverManager)
	fmt.Printf("Platform: %s (%s)\n", valueOr(snapshot.OSName, "unknown OS"), snapshot.Architecture)
	fmt.Println("Planned scope: system DNS only")
	fmt.Println("Protected: Netplan, Cloud-init, firewall, VPN routes, Hiddify panel")
	fmt.Printf("IPv6 policy: %s\n", *ipv6Mode)

	switch snapshot.ResolverManager {
	case system.ResolverSystemdResolved:
		if *connectionUUID != "" {
			return errors.New("--connection is only valid for NetworkManager hosts")
		}
		fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
		fmt.Println("Primary IPv4: 8.8.8.8, 1.1.1.1 (reachability checked during apply)")
		fmt.Println("Fallback IPv4: 8.8.4.4, 1.0.0.1")
		fmt.Println("IPv6 resolvers: included only when direct DNS probes succeed")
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
		} else {
			fmt.Println("Per-link DNS: none detected")
			fmt.Println("Safety: managed drop-in, timestamped backup, DNS verification, automatic rollback")
		}
		return nil
	case system.ResolverNetworkManager:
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
		fmt.Println("Proposed IPv4 DNS: 8.8.8.8, 1.1.1.1")
		if *ipv6Mode == "off" {
			fmt.Println("Proposed IPv6 DNS: unchanged")
		} else {
			fmt.Println("Proposed IPv6 DNS: included only after a successful direct DNS probe")
		}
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
	yes := fs.Bool("yes", false, "apply the displayed plan; without this flag apply is preview-only")
	dryRun := fs.Bool("dry-run", false, "preview only; do not modify the host")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := validateIPv6Mode(*ipv6Mode); err != nil {
		return err
	}
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}

	if snapshot.ResolverManager == system.ResolverNetworkManager {
		if *connectionUUID == "" {
			return errors.New("NetworkManager requires --connection UUID; run 'v4dns doctor' to list the active connection")
		}
		return applyNetworkManager(*connectionUUID, *ipv6Mode, *yes && !*dryRun, snapshot)
	}
	if *connectionUUID != "" {
		return errors.New("--connection is only valid for NetworkManager hosts")
	}
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		return fmt.Errorf("detected DNS manager %q; this host has no writable V4Dns provider yet. No changes were made", snapshot.ResolverManager)
	}
	if !*yes || *dryRun {
		p := profile.Default()
		previewIPv6 := *ipv6Mode == "on"
		config, err := profile.SystemdResolvedConfig(p, previewIPv6)
		if err != nil {
			return err
		}
		fmt.Printf("DNS manager: %s\n", snapshot.ResolverManager)
		fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
		fmt.Println("Preview only — no network probes and no changes were made.")
		if *ipv6Mode == "auto" {
			fmt.Println("IPv6: automatic reachability check will run only when applying with --yes.")
		} else if *ipv6Mode == "off" {
			fmt.Println("IPv6: disabled.")
		} else {
			fmt.Println("IPv6: requested; route and direct DNS reachability will be verified before applying.")
		}
		fmt.Println("Configuration preview:")
		fmt.Print(config)
		fmt.Println("To run preflight checks and apply: sudo v4dns apply --yes")
		return nil
	}
	if !snapshot.IsRoot {
		return errors.New("apply requires root; rerun with sudo v4dns apply --yes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	p, useIPv6, err := probeDNSProfile(ctx, snapshot, *ipv6Mode)
	if err != nil {
		return err
	}
	config, err := profile.SystemdResolvedConfig(p, useIPv6)
	if err != nil {
		return err
	}
	fmt.Printf("DNS manager: %s\n", snapshot.ResolverManager)
	fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
	fmt.Printf("IPv4 resolvers: %s\n", strings.Join(p.IPv4, ", "))
	if useIPv6 {
		fmt.Printf("IPv6 resolvers: %s\n", strings.Join(p.IPv6, ", "))
	} else {
		fmt.Println("IPv6 resolvers: not enabled (no confirmed direct IPv6 DNS reachability)")
	}
	fmt.Println("Configuration preview:")
	fmt.Print(config)
	applyCtx, applyCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer applyCancel()
	if err := provider.ApplySystemdResolved(applyCtx, provider.ApplyOptions{Config: config}); err != nil {
		return err
	}
	fmt.Println("DNS configuration applied and system resolver verification passed.")
	fmt.Println("Rollback command: sudo v4dns rollback")
	return nil
}

func applyNetworkManager(uuid, ipv6Mode string, confirmed bool, snapshot system.Snapshot) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	selected, err := provider.InspectNetworkManager(ctx, uuid)
	if err != nil {
		return err
	}
	if !confirmed {
		fmt.Printf("NetworkManager profile: %s (%s) on %s\n", selected.Name, selected.UUID, selected.Device)
		fmt.Println("Preview only — no network probes and no changes were made.")
		fmt.Println("IPv4 DNS to set: 8.8.8.8, 1.1.1.1")
		if ipv6Mode == "off" {
			fmt.Println("IPv6 DNS: unchanged")
		} else {
			fmt.Println("IPv6 DNS: added only if direct IPv6 DNS probes succeed")
		}
		fmt.Printf("Existing DHCP DNS behavior is preserved (IPv4 ignore-auto-dns=%t, IPv6 ignore-auto-dns=%t).\n", selected.IPv4IgnoreAutoDNS, selected.IPv6IgnoreAutoDNS)
		fmt.Println("Only this active connection profile is changed; other active profiles are not supported.")
		fmt.Println("To apply after reviewing: sudo v4dns apply --connection " + uuid + " --yes")
		return nil
	}
	if !snapshot.IsRoot {
		return errors.New("NetworkManager apply requires root; rerun with sudo")
	}
	p, useIPv6, err := probeDNSProfile(ctx, snapshot, ipv6Mode)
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

func probeDNSProfile(ctx context.Context, snapshot system.Snapshot, ipv6Mode string) (profile.DNSProfile, bool, error) {
	p := profile.Default()
	p.IPv4 = provider.ReachableResolvers(ctx, p.IPv4)
	if len(p.IPv4) == 0 {
		return p, false, errors.New("neither primary IPv4 DNS resolver responded; refusing to change DNS")
	}
	p.FallbackIPv4 = provider.ReachableResolvers(ctx, p.FallbackIPv4)
	if len(p.FallbackIPv4) == 0 {
		p.FallbackIPv4 = append([]string{}, p.IPv4...)
	}
	useIPv6 := false
	if ipv6Mode != "off" {
		if !snapshot.IPv6DefaultRoute {
			if ipv6Mode == "on" {
				return p, false, errors.New("IPv6 was forced on but no IPv6 default route was detected; refusing to apply")
			}
		} else {
			p.IPv6 = provider.ReachableResolvers(ctx, p.IPv6)
			if len(p.IPv6) > 0 {
				p.FallbackIPv6 = provider.ReachableResolvers(ctx, p.FallbackIPv6)
				if len(p.FallbackIPv6) == 0 {
					p.FallbackIPv6 = append([]string{}, p.IPv6...)
				}
				useIPv6 = true
			} else if ipv6Mode == "on" {
				return p, false, errors.New("IPv6 was forced on but no IPv6 DNS resolver responded; refusing to apply")
			}
		}
	}
	return p, useIPv6, nil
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
`)
}
