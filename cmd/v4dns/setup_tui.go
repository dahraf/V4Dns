package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/term"

	"github.com/dahraf/V4Dns/internal/profile"
	"github.com/dahraf/V4Dns/internal/provider"
	"github.com/dahraf/V4Dns/internal/system"
)

func launchSetupTUI(p profile.DNSProfile, ipv6 string, restoreExisting, reviewNow bool) error {
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("terminal setup needs an interactive TTY with a terminal type; use 'v4dns setup --plain' for a basic prompt")
	}
	defer terminal.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = runSetupTUI(ctx, terminal, p, ipv6, restoreExisting, reviewNow)
	if errors.Is(err, huh.ErrUserAborted) || (err != nil && errors.Is(err, huh.ErrTimeout) && ctx.Err() != nil) || errors.Is(err, context.Canceled) {
		fmt.Fprintln(terminal, "Setup closed.")
		return nil
	}
	return err
}

func runSetupTUI(ctx context.Context, terminal *os.File, p profile.DNSProfile, ipv6 string, restoreExisting, reviewNow bool) error {
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}
	fmt.Fprintf(terminal, "\nV4Dns / Server DNS setup\n%s · %s · %s\n",
		valueOr(snapshot.OSName, "Linux"), snapshot.Architecture, snapshot.ResolverManager)
	if commit != "unknown" {
		fmt.Fprintf(terminal, "V4Dns build %s (%s)\n", version, commit)
	}
	fmt.Fprintln(terminal)
	if !snapshot.IsRoot {
		return errors.New("setup requires root; run 'sudo v4dns setup'")
	}
	version, err := detectSystemdVersion(ctx)
	if err != nil && snapshot.ResolverManager == system.ResolverSystemdResolved {
		return err
	}
	settings := initialSetupSettings(ctx, p, ipv6, restoreExisting)
	if reviewNow {
		done, err := installFromTUI(ctx, terminal, version, &settings)
		if err != nil || done {
			return err
		}
	}
	for {
		action := "install"
		if err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().
			Title("V4Dns menu").Options(
			huh.NewOption("Install / review DNS configuration", "install"),
			huh.NewOption("Backups and restore", "backups"),
			huh.NewOption("Advanced settings", "advanced"),
			huh.NewOption("DNS status and live test", "status"),
			huh.NewOption("Exit", "exit"),
		).Value(&action))); err != nil {
			return err
		}
		switch action {
		case "install":
			selected, err := selectInstallResolvers(ctx, terminal, &settings)
			if err != nil {
				return err
			}
			if !selected {
				continue
			}
			done, err := installFromTUI(ctx, terminal, version, &settings)
			if err != nil || done {
				return err
			}
		case "backups":
			if err := restoreFromTUI(ctx, terminal); err != nil {
				return err
			}
		case "advanced":
			if err := advancedTUI(ctx, terminal, version, &settings); err != nil {
				return err
			}
		case "status":
			printServerNetwork(ctx, terminal, snapshot)
			printDNSStatus(terminal, "Effective configuration", readDNSStatus(ctx, snapshot))
		case "exit":
			return nil
		}
	}
}

func installFromTUI(ctx context.Context, terminal *os.File, version int, settings *setupSettings) (bool, error) {
	snapshot, err := system.Detect("/")
	if err != nil {
		return false, err
	}
	fmt.Fprintln(terminal, "\nChecking resolver ownership, security policy and DNS reachability…")
	var details, probes strings.Builder
	fmt.Fprintln(&details, "Server checks")
	if version > 0 {
		fmt.Fprintf(&details, "  systemd version: %d\n", version)
	}
	inspect, stopInspection := context.WithTimeout(ctx, 5*time.Second)
	printServerNetwork(inspect, &details, snapshot)
	before := readDNSStatus(inspect, snapshot)
	stopInspection()
	printDNSStatus(&details, "Before installation", before)
	fmt.Fprintln(&probes, "Resolver probes")
	preflight, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	reviewed, planErr := provider.PlanTerminalInstall(preflight)
	var plan setupPlan
	var passed, checks int
	if planErr == nil {
		plan, planErr = buildSetupPlanWithReport(preflight, snapshot, version, *settings, func(address, protocol string, err error) {
			checks++
			if err != nil {
				fmt.Fprintf(&probes, "  %s · %s · %s\n", address, protocol, err)
			} else {
				passed++
				fmt.Fprintf(&probes, "  %s · %s · passed\n", address, protocol)
			}
		})
	}
	alreadyActive := planErr == nil && reviewed.Networkd == nil && plan.config == reviewed.Current
	if alreadyActive {
		if err := provider.VerifySystemdResolvedPolicy(preflight, plan.config, plan.security); err != nil {
			planErr = fmt.Errorf("existing DNS did not pass runtime verification: %w", err)
		}
	}
	cancel()
	if err := ctx.Err(); err != nil {
		return false, err
	}

	choices := []huh.Option[string]{huh.NewOption("Exit without applying", "exit"), huh.NewOption("Back to V4Dns menu", "back")}
	title, description := "Review complete", ""
	action := "exit"
	if planErr != nil {
		title = "Setup blocked"
		description, _, _ = strings.Cut(planErr.Error(), "\n")
		if errors.Is(planErr, provider.ErrPerLinkDNSActive) {
			fmt.Fprintln(terminal, "  "+description)
			description = "An interface already supplies DNS.\nInspect active DNS to see the source."
		}
		choices = append(choices, huh.NewOption("Inspect active DNS and exit", "diagnostics"))
	} else if alreadyActive {
		title = "DNS configuration is active and verified"
	} else {
		var changes strings.Builder
		fmt.Fprintf(&changes, "Proposed configuration for %s\n\n%s\n", provider.ResolvedDropIn, plan.config)
		files := 1
		var notices []string
		if plan.notice != "" {
			notices = append(notices, plan.notice)
		}
		if link := reviewed.Networkd; link != nil {
			files++
			fmt.Fprintf(&changes, "Networkd DNS-only override for %s at %s\n\n%s\n", link.Interface, link.Target, provider.NetworkdDNSOverride)
			notices = append(notices, "Reloading networkd may briefly reconfigure "+link.Interface+".")
		}
		fmt.Fprintf(&changes, "Backup location: %s\n\n", provider.InstallBackupPath("<id>"))
		var proposedServers string
		for _, line := range strings.Split(plan.config, "\n") {
			if servers, found := strings.CutPrefix(line, "DNS="); found {
				proposedServers = servers
				break
			}
		}
		action, err = runReviewDashboard(ctx, terminal, dashboardReview{
			host:     valueOr(snapshot.OSName, "Linux") + " · " + snapshot.Architecture + " · " + string(snapshot.ResolverManager),
			current:  before,
			proposed: dnsStatus{servers: proposedServers, tls: plan.security.DNSOverTLS, dnssec: plan.security.DNSSEC},
			notice:   strings.Join(notices, "\n"), details: changes.String() + probes.String() + "\n" + details.String(),
			files: files, passed: passed, checks: checks,
		})
		if err != nil {
			return false, err
		}
	}
	if planErr != nil || alreadyActive {
		fmt.Fprint(terminal, details.String())
		fmt.Fprintln(terminal, probes.String())
		if err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().
			Title(title).Description(description).Options(choices...).Value(&action))); err != nil {
			return false, err
		}
	}
	switch action {
	case "back":
		return false, nil
	case "status":
		printServerNetwork(ctx, terminal, snapshot)
		printDNSStatus(terminal, "Effective configuration", readDNSStatus(ctx, snapshot))
		return false, nil
	case "backups":
		return false, restoreFromTUI(ctx, terminal)
	case "advanced":
		return false, advancedTUI(ctx, terminal, version, settings)
	case "diagnostics":
		fmt.Fprintf(terminal, "\nSetup blocked: %s\n\n", planErr)
		return true, runDoctor(nil)
	case "apply":
		if planErr != nil {
			return false, planErr
		}
		lock, err := lockMutation()
		if err != nil {
			return false, err
		}
		fmt.Fprintln(terminal, "\n3 / Apply and verify")
		applyCtx, stop := context.WithTimeout(context.Background(), 55*time.Second)
		id, err := provider.ApplyTerminalInstall(applyCtx, reviewed, plan.config, plan.security, func(message string) {
			fmt.Fprintln(terminal, "  "+message)
		})
		stop()
		lock.Close()
		if err != nil {
			return false, err
		}
		executable, err := os.Executable()
		if err != nil {
			executable = "v4dns"
		}
		fmt.Fprintf(terminal, "DNS applied and verified. Backup %s. Restore from Backups or run %q rollback.\n", id, executable)
		printDNSStatus(terminal, "Before installation", before)
		printDNSStatus(terminal, "After installation (live)", readDNSStatus(ctx, snapshot))
		fmt.Fprintf(terminal, "  Backup: %s\n", provider.InstallBackupPath(id))
		for {
			next := "done"
			err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().Title("Installation complete").Options(
				huh.NewOption("Done", "done"),
				huh.NewOption("Test live DNS again", "test"),
				huh.NewOption("View installation log", "log"),
				huh.NewOption("Back to V4Dns menu", "menu"),
			).Value(&next)))
			if err != nil {
				return next != "menu", err
			}
			switch next {
			case "test":
				printDNSStatus(terminal, "Effective configuration", readDNSStatus(ctx, snapshot))
			case "log":
				printInstallLog(terminal, id)
			default:
				return next != "menu", nil
			}
		}
	default:
		fmt.Fprintln(terminal, "Setup closed. No DNS changes were made.")
		return true, nil
	}
}

func restoreFromTUI(ctx context.Context, terminal *os.File) error {
	backups, err := provider.ListInstallBackups()
	if err != nil {
		return err
	}
	var active *provider.InstallBackup
	for _, backup := range backups {
		status := "history"
		if backup.Pending {
			status = "recovery pending"
			latest := backup
			active = &latest
		} else if backup.Current {
			status = "active"
			if active == nil {
				latest := backup
				active = &latest
			}
		}
		fmt.Fprintf(terminal, "%s  %s  %s\n", backup.Time.Local().Format(time.RFC3339), backup.ID, status)
		for _, path := range backup.Paths {
			fmt.Fprintf(terminal, "  %s\n", path)
		}
	}
	choices := []huh.Option[string]{huh.NewOption("Back to V4Dns menu", "back")}
	description := "No active V4Dns installation backup. Older setup state can be restored using v4dns rollback."
	if active != nil {
		description = "Restore replaces the managed files with the versions recorded in backup " + active.ID + "."
		choices = append(choices, huh.NewOption("Restore the latest DNS backup", "restore"))
	}
	if len(backups) > 0 {
		choices = append(choices, huh.NewOption("View newest installation log", "log"))
	}
	action := "back"
	if err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().
		Title("V4Dns backups").Description(description).Options(choices...).Value(&action))); err != nil {
		return err
	}
	if action == "log" {
		printInstallLog(terminal, backups[0].ID)
		return nil
	}
	if action != "restore" || active == nil {
		return nil
	}
	lock, err := lockMutation()
	if err != nil {
		return err
	}
	defer lock.Close()
	restore, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	handled, err := provider.RollbackTerminalInstall(restore, active.ID)
	if err != nil {
		return err
	}
	if !handled {
		return errors.New("active backup changed; reopen Backups")
	}
	fmt.Fprintf(terminal, "DNS backup %s restored and verified.\n", active.ID)
	return nil
}

func printInstallLog(terminal *os.File, id string) {
	if log, err := provider.InstallLog(id); err == nil {
		fmt.Fprintf(terminal, "\nInstallation log for %s\n%s\n", id, log)
	} else if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(terminal, "No installation log was saved for this backup.")
	} else {
		fmt.Fprintf(terminal, "Could not read log for %s: %v\n", id, err)
	}
}

func advancedTUI(ctx context.Context, terminal *os.File, version int, settings *setupSettings) error {
	for {
		action := "back"
		if err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().Title("Advanced settings").Options(
			huh.NewOption("Back to V4Dns menu", "back"),
			huh.NewOption("Edit resolvers, DoT, DNSSEC and IPv6", "dns"),
			huh.NewOption("Advanced resolved.conf settings", "resolved"),
		).Value(&action))); err != nil {
			return err
		}
		switch action {
		case "dns":
			if err := editTUISettings(ctx, terminal, settings); err != nil {
				return err
			}
		case "resolved":
			if err := editTUIAdvanced(ctx, terminal, version, settings); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

func runTUIForm(ctx context.Context, terminal *os.File, groups ...*huh.Group) error {
	theme := huh.ThemeCharm()
	theme.Focused.Description = theme.Focused.UnselectedOption
	form := huh.NewForm(groups...).WithInput(terminal).WithOutput(terminal).WithTheme(theme)
	if width, height, err := term.GetSize(terminal.Fd()); err != nil || width <= 0 || height <= 0 {
		// A PTY started without a window size still needs a visible review menu.
		form.WithWidth(80).WithHeight(24)
	}
	return form.RunWithContext(ctx)
}

func tuiInput(title, description string, value *string) *huh.Input {
	return huh.NewInput().Title(title).Description(description).CharLimit(4096).Value(value)
}

func editTUISettings(ctx context.Context, terminal *os.File, settings *setupSettings) error {
	previousTLS := settings.DNSOverTLS
	err := runTUIForm(ctx, terminal,
		huh.NewGroup(
			huh.NewSelect[string]().Title("DNS-over-TLS").Options(
				huh.NewOption("Authenticated TLS (strict)", "yes"),
				huh.NewOption("Opportunistic TLS", "opportunistic"),
				huh.NewOption("Off", "no"),
			).Value(&settings.DNSOverTLS),
			huh.NewSelect[string]().Title("DNSSEC").Options(
				huh.NewOption("Strict validation", "yes"),
				huh.NewOption("Allow downgrade", "allow-downgrade"),
				huh.NewOption("Off", "no"),
			).Value(&settings.DNSSEC),
		),
		huh.NewGroup(
			huh.NewSelect[string]().Title("IPv6 policy").Options(
				huh.NewOption("Auto when reachable", "auto"),
				huh.NewOption("Require IPv6", "on"),
				huh.NewOption("Off", "off"),
			).Value(&settings.IPv6),
			tuiInput("IPv4 resolvers", "Comma-separated. Strict DoT uses IP#certificate-hostname.", &settings.DNSv4),
			tuiInput("IPv6 resolvers", "Leave blank when IPv6 is disabled.", &settings.DNSv6),
		),
		huh.NewGroup(huh.NewSelect[string]().Title("Fallback DNS").Options(
			huh.NewOption("Empty", "none"),
			huh.NewOption("Custom endpoints", "custom"),
			huh.NewOption("System default (requires non-strict DoT)", "system"),
		).Value(&settings.Fallback)),
		huh.NewGroup(
			tuiInput("Fallback IPv4", "Comma-separated resolvers.", &settings.FallbackV4),
			tuiInput("Fallback IPv6", "Comma-separated resolvers.", &settings.FallbackV6),
		).WithHideFunc(func() bool { return settings.Fallback != "custom" }),
	)
	if err != nil {
		return err
	}
	if previousTLS != settings.DNSOverTLS {
		for _, field := range []*string{&settings.DNSv4, &settings.DNSv6, &settings.FallbackV4, &settings.FallbackV6} {
			*field = adaptTUIEndpoints(*field, settings.DNSOverTLS == "yes")
		}
	}
	return nil
}

func adaptTUIEndpoints(input string, secure bool) string {
	standard := profile.SecureDefault()
	endpoints := strings.Fields(strings.ReplaceAll(input, ",", " "))
	for i, endpoint := range endpoints {
		address, _, hasName := strings.Cut(endpoint, "#")
		if !secure {
			endpoints[i] = address
			continue
		}
		if !hasName {
			for _, candidate := range append(standard.IPv4, standard.IPv6...) {
				if strings.HasPrefix(candidate, address+"#") {
					endpoints[i] = candidate
					break
				}
			}
		}
	}
	return strings.Join(endpoints, ", ")
}

func editTUIAdvanced(ctx context.Context, terminal *os.File, version int, settings *setupSettings) error {
	for {
		choices := []huh.Option[string]{huh.NewOption("Return to automatic review", "")}
		for _, option := range resolvedOptions {
			if version >= option.MinVersion {
				label := option.Key + "  [" + valueOr(settings.Advanced[option.Key], "system default") + "]"
				choices = append(choices, huh.NewOption(label, option.Key))
			}
		}
		var key string
		if err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().
			Title("Advanced settings").Description(fmt.Sprintf("Options supported by systemd %d", version)).
			Options(choices...).Height(8).Value(&key))); err != nil {
			return err
		}
		if key == "" {
			return nil
		}
		for _, option := range resolvedOptions {
			if option.Key != key {
				continue
			}
			value := settings.Advanced[key]
			var field huh.Field
			if len(option.Choices) == 0 {
				description := "Leave blank to inherit the system default."
				switch key {
				case "Domains":
					description += " Separate names with spaces. Use ~example.com for a routing domain."
				case "DNSStubListenerExtra":
					description += " Use loopback with an explicit port, e.g. 127.0.0.1:1053."
				case "StaleRetentionSec":
					description += " Enter seconds as an integer."
				case "RefuseRecordTypes":
					description += " Separate record types with spaces, e.g. ANY."
				}
				field = tuiInput(key, description, &value)
			} else {
				values := []huh.Option[string]{huh.NewOption("System default", "")}
				for _, choice := range option.Choices {
					values = append(values, huh.NewOption(choice, choice))
				}
				field = huh.NewSelect[string]().Title(key).Options(values...).Value(&value)
			}
			if err := runTUIForm(ctx, terminal, huh.NewGroup(field)); err != nil {
				return err
			}
			settings.Advanced[key] = value
			break
		}
	}
}
