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
	return nil
}

func runPlan(args []string) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	ipv6Mode := fs.String("ipv6", "auto", "IPv6 mode: auto, on, or off")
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
	fmt.Println("Protected: Netplan, Cloud-init, NetworkManager profiles, /etc/resolv.conf, Hiddify panel")
	fmt.Printf("IPv6 policy: %s\n", *ipv6Mode)
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		fmt.Println("Provider status: no supported provider detected for this host yet; no changes can be applied")
		return nil
	}
	fmt.Printf("Target: %s\n", provider.ResolvedDropIn)
	fmt.Println("Primary IPv4: 8.8.8.8, 1.1.1.1 (reachability checked during apply)")
	fmt.Println("Fallback IPv4: 8.8.4.4, 1.0.0.1 (reachability checked during apply)")
	if *ipv6Mode == "off" {
		fmt.Println("IPv6 resolvers: disabled")
	} else {
		fmt.Println("IPv6 resolvers: included only when direct DNS probes succeed")
	}
	fmt.Println("Safety: managed drop-in, timestamped backup, DNS verification, automatic rollback on failure")
	return nil
}

func runApply(args []string) error {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	ipv6Mode := fs.String("ipv6", "auto", "IPv6 mode: auto, on, or off")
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
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		return fmt.Errorf("detected DNS manager %q; the current release safely applies only to systemd-resolved hosts. No changes were made", snapshot.ResolverManager)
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

	probeCtx, probeCancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer probeCancel()
	p := profile.Default()
	p.IPv4 = provider.ReachableResolvers(probeCtx, p.IPv4)
	if len(p.IPv4) == 0 {
		return errors.New("neither primary IPv4 DNS resolver responded; refusing to change DNS")
	}
	p.FallbackIPv4 = provider.ReachableResolvers(probeCtx, p.FallbackIPv4)
	if len(p.FallbackIPv4) == 0 {
		p.FallbackIPv4 = append([]string{}, p.IPv4...)
	}

	useIPv6 := false
	if *ipv6Mode != "off" {
		if !snapshot.IPv6DefaultRoute {
			if *ipv6Mode == "on" {
				return errors.New("IPv6 was forced on but no IPv6 default route was detected; refusing to apply")
			}
		} else {
			p.IPv6 = provider.ReachableResolvers(probeCtx, p.IPv6)
			if len(p.IPv6) > 0 {
				p.FallbackIPv6 = provider.ReachableResolvers(probeCtx, p.FallbackIPv6)
				if len(p.FallbackIPv6) == 0 {
					p.FallbackIPv6 = append([]string{}, p.IPv6...)
				}
				useIPv6 = true
			} else if *ipv6Mode == "on" {
				return errors.New("IPv6 was forced on but no IPv6 DNS resolver responded; refusing to apply")
			}
		}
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
	fmt.Printf(`V4Dns — safe, cross-platform server DNS configuration

Usage:
  v4dns doctor [--json]          Inspect the host without changing anything
  v4dns plan [--ipv6 auto|on|off] Show the planned DNS configuration
  v4dns apply [--ipv6 MODE]       Preview only (safe default)
  v4dns apply --yes [--ipv6 MODE] Apply after preflight and reachability checks
  v4dns rollback                 Restore the previous managed configuration
  v4dns version                  Print build version

Current provider support: systemd-resolved on Linux.
Other resolver managers are detected but never modified by this release.
`)
}
