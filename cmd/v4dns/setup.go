package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dahraf/V4Dns/internal/profile"
	"github.com/dahraf/V4Dns/internal/provider"
	"github.com/dahraf/V4Dns/internal/system"
)

func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	web := fs.Bool("web", false, "start a temporary loopback-only browser setup")
	plain := fs.Bool("plain", false, "use a text-only preview and confirmation prompt")
	review := fs.Bool("review", false, "start with the server checks and review in the terminal")
	port := fs.Int("port", 8765, "local port for --web")
	ipv6 := fs.String("ipv6", "auto", "IPv6 mode: auto, on, or off")
	v4 := fs.String("dns-v4", "", "comma-separated IPv4 IP#certificate-hostname endpoints")
	v6 := fs.String("dns-v6", "", "comma-separated IPv6 IP#certificate-hostname endpoints")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional argument %q", fs.Arg(0))
	}
	if err := validateIPv6Mode(*ipv6); err != nil {
		return err
	}
	p, err := profileFromFlags(fs, *v4, *v6, *ipv6, true)
	if err != nil {
		return err
	}
	if *web && *plain {
		return errors.New("--web and --plain cannot be combined")
	}
	if *review && (*web || *plain) {
		return errors.New("--review is available in terminal setup")
	}
	term := os.Getenv("TERM")
	if !*web && !*plain && term != "" && term != "dumb" {
		restoreExisting := true
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "dns-v4" || f.Name == "dns-v6" || f.Name == "ipv6" {
				restoreExisting = false
			}
		})
		return launchSetupTUI(p, *ipv6, restoreExisting, *review)
	}
	if !*web && !*plain {
		fmt.Println("Basic terminal detected. Using the text-only setup prompt.")
	}
	snapshot, err := setupHost()
	if err != nil {
		return err
	}
	if *web {
		return serveSetup(snapshot, p, *ipv6, *port)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	fmt.Printf("Checking %s (%s) with systemd-resolved.\n", valueOr(snapshot.OSName, "Linux"), snapshot.Architecture)
	current, err := inspectSetup(ctx)
	if err != nil {
		return err
	}
	fmt.Println("Checking authenticated DNS-over-TLS reachability on TCP/853.")
	selected, useIPv6, err := probeDNSProfile(ctx, snapshot, *ipv6, p)
	if err != nil {
		return err
	}
	config, err := profile.SystemdResolvedConfig(selected, useIPv6)
	if err != nil {
		return err
	}
	if current == config {
		if err := provider.VerifySystemdResolved(ctx, config, true); err != nil {
			return fmt.Errorf("existing secure DNS did not pass runtime verification: %w", err)
		}
		fmt.Println("Secure DNS is already configured and verified.")
		return nil
	}
	cancel()

	if len(selected.IPv4) < len(p.IPv4) || len(selected.IPv6) < len(p.IPv6) || !useIPv6 && *ipv6 != "off" && len(p.IPv6) > 0 {
		fmt.Println("Only reachable endpoints for the selected address families are included below.")
	}
	fmt.Printf("Proposed configuration for %s\n%s", provider.ResolvedDropIn, config)
	fmt.Println("V4Dns will restart systemd-resolved, verify live DNS and restore the previous settings if verification fails.")
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("setup requires an interactive terminal for approval; connect with a TTY")
	}
	defer terminal.Close()
	confirmed, err := confirmSetup(terminal, terminal)
	if err != nil {
		return err
	}
	if !confirmed {
		fmt.Println("Setup canceled. No DNS changes were made.")
		return nil
	}

	if err := commitSetup(context.Background(), current, provider.ApplyOptions{Config: config, Secure: true}); err != nil {
		return err
	}
	fmt.Println("Secure DNS applied and verified. To restore the previous DNS settings, run 'sudo v4dns rollback'.")
	return nil
}

func setupHost() (system.Snapshot, error) {
	snapshot, err := system.Detect("/")
	if err != nil {
		return snapshot, err
	}
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		return snapshot, fmt.Errorf("setup requires systemd-resolved ownership; detected %s. Run 'v4dns doctor' for details", snapshot.ResolverManager)
	}
	if !snapshot.IsRoot {
		return snapshot, errors.New("setup requires root; run 'sudo v4dns setup'")
	}
	return snapshot, nil
}

func inspectSetup(ctx context.Context) (string, error) {
	current, err := provider.CheckSystemdResolvedSetup(ctx)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(provider.NetworkManagerStateFile); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return "", fmt.Errorf("inspect existing NetworkManager rollback state: %w", err)
		}
		return "", errors.New("a NetworkManager rollback record exists; resolve it before setup")
	}
	return current, nil
}

func commitSetup(ctx context.Context, reviewedCurrent string, options provider.ApplyOptions) error {
	lock, err := lockMutation()
	if err != nil {
		return err
	}
	defer lock.Close()
	applyCtx, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	latest, err := inspectSetup(applyCtx)
	if err != nil {
		return err
	}
	if latest != reviewedCurrent {
		return errors.New("DNS configuration changed during review; rerun setup to review the current settings")
	}
	return provider.ApplySystemdResolved(applyCtx, options)
}

func confirmSetup(input io.Reader, output io.Writer) (bool, error) {
	if _, err := fmt.Fprint(output, "Apply these DNS settings? [y/N] "); err != nil {
		return false, fmt.Errorf("display setup confirmation: %w", err)
	}
	line, err := bufio.NewReader(input).ReadString('\n')
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read setup confirmation: %w", err)
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}
