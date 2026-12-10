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
	frame.leave()
	fmt.Fprint(terminal, frame.epilogue.String())
	frame.epilogue.Reset()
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
	frame.host = valueOr(snapshot.OSName, "Linux") + " · " + snapshot.Architecture + " · " + string(snapshot.ResolverManager)
	if commit != "unknown" {
		frame.host += " · " + version
	}
	if !snapshot.IsRoot {
		return errors.New("setup requires root; run 'sudo v4dns setup'")
	}
	version, err := detectSystemdVersion(ctx)
	if err != nil && snapshot.ResolverManager == system.ResolverSystemdResolved {
		return err
	}
	settings := initialSetupSettings(ctx, p, ipv6, restoreExisting)
	next := ""
	if reviewNow {
		next = "review"
	}
	for {
		action := next
		next = ""
		if action == "" {
			frame.section = ""
			action = "install"
			if err := runFramedMenu(ctx, terminal, homeOverview(ctx, snapshot, settings), huh.NewGroup(huh.NewSelect[string]().
				Title("V4Dns menu").Options(
				huh.NewOption("Install / review DNS configuration", "install"),
				huh.NewOption("DNS status and live test", "status"),
				huh.NewOption("Backups and restore", "backups"),
				huh.NewOption("Advanced settings", "advanced"),
				huh.NewOption("Exit", "exit"),
			).Value(&action))); err != nil {
				if section, ok := sectionAction(err); ok {
					next = section
					continue
				}
				return err
			}
		}
		done, err := runSetupAction(ctx, terminal, action, snapshot, version, &settings)
		if section, ok := sectionAction(err); ok {
			next = section
			continue
		}
		if err != nil || done {
			return err
		}
	}
}

// sectionAction maps a sidebar jump to the menu action that opens it.
func sectionAction(err error) (string, bool) {
	var jump navigateTo
	if !errors.As(err, &jump) {
		return "", false
	}
	switch jump.section {
	case sectionStatus:
		return "status", true
	case sectionBackups:
		return "backups", true
	case sectionAdvanced:
		return "advanced", true
	}
	return "install", true
}

func runSetupAction(ctx context.Context, terminal *os.File, action string, snapshot system.Snapshot, version int, settings *setupSettings) (bool, error) {
	switch action {
	case "review":
		return installFromTUI(ctx, terminal, version, settings)
	case "install":
		frame.section = sectionInstall
		selected, err := selectInstallResolvers(ctx, terminal, settings)
		if err != nil || !selected {
			return false, err
		}
		return installFromTUI(ctx, terminal, version, settings)
	case "backups":
		return false, restoreFromTUI(ctx, terminal)
	case "advanced":
		return false, advancedTUI(ctx, terminal, version, settings)
	case "status":
		return false, statusFromTUI(ctx, terminal, snapshot)
	}
	return true, nil
}

// homeOverview summarises the live DNS state above the main menu without
// running a network lookup, so the menu opens quickly.
func homeOverview(ctx context.Context, snapshot system.Snapshot, settings setupSettings) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	servers := strings.Join(snapshot.ResolvConfServers, " ")
	tls, dnssec := "unavailable", "unavailable"
	if snapshot.ResolverManager == system.ResolverSystemdResolved {
		if active, err := provider.ActiveResolvedDNS(ctx); err == nil {
			servers = strings.Join(active, " ")
		}
		if security, err := provider.ResolvedSecurityStatus(ctx); err == nil {
			tls, dnssec = security.DNSOverTLS, security.DNSSEC
		}
	}
	backup := "none"
	if backups, err := provider.ListInstallBackups(); err == nil {
		for _, item := range backups {
			if item.Current || item.Pending {
				backup = item.ID
				break
			}
		}
	}
	return fmt.Sprintf("%-13s %s\n%-13s DoT %s · DNSSEC %s\n%-13s %s\n\n%s",
		"Current DNS", valueOr(dashboardResolverSummary(servers), "none listed"),
		"Security", securityValue(tls), securityValue(dnssec),
		"Active backup", backup, nextInstallSummary(settings))
}

// nextInstallSummary shows what Install will propose, including settings
// changed under Advanced, before anything is reviewed.
func nextInstallSummary(settings setupSettings) string {
	servers := strings.TrimSpace(strings.ReplaceAll(settings.DNSv4+" "+settings.DNSv6, ",", " "))
	line := fmt.Sprintf("%-13s %s · DoT %s · DNSSEC %s · IPv6 %s",
		"Next install", valueOr(dashboardResolverSummary(servers), "current resolvers"),
		settings.DNSOverTLS, settings.DNSSEC, settings.IPv6)
	changed := 0
	for _, value := range settings.Advanced {
		if value != "" {
			changed++
		}
	}
	if changed > 0 {
		line += fmt.Sprintf(" · %d advanced option(s)", changed)
	}
	return dashboardMuted.Render(line)
}

func securityValue(value string) string {
	switch value {
	case "yes":
		return frameOK.Render(value)
	case "no":
		return frameWarn.Render(value)
	}
	return value
}

func installFromTUI(ctx context.Context, terminal *os.File, version int, settings *setupSettings) (bool, error) {
	frame.section = sectionInstall
	snapshot, err := system.Detect("/")
	if err != nil {
		return false, err
	}
	var details, probes strings.Builder
	var before dnsStatus
	var reviewed provider.TerminalInstallPlan
	var plan setupPlan
	var planErr error
	var passed, checks int
	var alreadyActive bool
	_, err = runFramedTask(ctx, terminal, "Checking resolver ownership, security policy and DNS reachability", "ctrl+c: cancel", func(report func(string)) error {
		fmt.Fprintln(&details, "Server checks")
		if version > 0 {
			fmt.Fprintf(&details, "  systemd version: %d\n", version)
		}
		inspect, stopInspection := context.WithTimeout(ctx, 5*time.Second)
		printServerNetwork(inspect, &details, snapshot)
		before = readDNSStatus(inspect, snapshot)
		stopInspection()
		printDNSStatus(&details, "Before installation", before)
		report("Read current DNS, addresses and routes")
		fmt.Fprintln(&probes, "Resolver probes")
		preflight, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		reviewed, planErr = provider.PlanTerminalInstall(preflight)
		if planErr == nil {
			report("Resolver ownership checked")
			plan, planErr = buildSetupPlanWithReport(preflight, snapshot, version, *settings, func(address, protocol string, err error) {
				checks++
				if err != nil {
					line := fmt.Sprintf("%s · %s · %s", address, protocol, err)
					fmt.Fprintln(&probes, "  "+line)
					report("Probe failed: " + line)
				} else {
					passed++
					line := fmt.Sprintf("%s · %s · passed", address, protocol)
					fmt.Fprintln(&probes, "  "+line)
					report(line)
				}
			})
		}
		alreadyActive = planErr == nil && reviewed.Networkd == nil && plan.config == reviewed.Current
		if alreadyActive {
			if err := provider.VerifySystemdResolvedPolicy(preflight, plan.config, plan.security); err != nil {
				planErr = fmt.Errorf("existing DNS did not pass runtime verification: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	choices := []huh.Option[string]{huh.NewOption("Exit without applying", "exit"), huh.NewOption("Back to V4Dns menu", "back")}
	title, description := "Review complete", ""
	action := "exit"
	var preface strings.Builder
	if planErr != nil {
		title = "Setup blocked"
		description, _, _ = strings.Cut(planErr.Error(), "\n")
		fmt.Fprintln(&preface, frameFail.Render("✗ ")+description)
		if errors.Is(planErr, provider.ErrPerLinkDNSActive) {
			description = "An interface already supplies DNS.\nInspect active DNS to see the source."
		}
		choices = append(choices, huh.NewOption("Inspect active DNS and exit", "diagnostics"))
	} else if alreadyActive {
		title = "DNS configuration is active and verified"
		fmt.Fprintln(&preface, frameOK.Render("✓ ")+"The selected DNS is already active and passed live verification.")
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
			host:     frame.host,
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
		if checks > 0 {
			fmt.Fprintf(&preface, "\n%s", probes.String())
		}
		fmt.Fprintf(&preface, "\n%s", details.String())
		if err := runFramedMenu(ctx, terminal, preface.String(), huh.NewGroup(huh.NewSelect[string]().
			Title(title).Description(wrapDescription(description)).Options(choices...).Value(&action))); err != nil {
			return false, err
		}
	}
	switch action {
	case "back":
		return false, nil
	case "status":
		return false, statusFromTUI(ctx, terminal, snapshot)
	case "backups":
		return false, restoreFromTUI(ctx, terminal)
	case "advanced":
		return false, advancedTUI(ctx, terminal, version, settings)
	case "diagnostics":
		frame.leave()
		fmt.Fprint(terminal, details.String())
		fmt.Fprintln(terminal, probes.String())
		fmt.Fprintf(terminal, "\nSetup blocked: %s\n\n", planErr)
		return true, runDoctor(nil)
	case "apply":
		if planErr != nil {
			return false, planErr
		}
		return applyFromTUI(ctx, terminal, snapshot, reviewed, plan, before)
	default:
		fmt.Fprintln(&frame.epilogue, "Setup closed. No DNS changes were made.")
		return true, nil
	}
}

func applyFromTUI(ctx context.Context, terminal *os.File, snapshot system.Snapshot, reviewed provider.TerminalInstallPlan, plan setupPlan, before dnsStatus) (bool, error) {
	lock, err := lockMutation()
	if err != nil {
		return false, err
	}
	var id string
	log, err := runFramedTask(ctx, terminal, "Applying and verifying DNS", "Keep this terminal open until verification finishes", func(report func(string)) error {
		// The transaction keeps its own deadline: an interrupt must not stop
		// it between backup, write, verification and recovery.
		applyCtx, stop := context.WithTimeout(context.Background(), 55*time.Second)
		defer stop()
		var applyErr error
		id, applyErr = provider.ApplyTerminalInstall(applyCtx, reviewed, plan.config, plan.security, report)
		return applyErr
	})
	lock.Close()
	fmt.Fprintln(&frame.epilogue, "Apply and verify")
	for _, line := range log {
		fmt.Fprintln(&frame.epilogue, "  "+line)
	}
	if err != nil {
		// Stay in the frame long enough to say what state the server is in.
		if showErr := showFramedOutcome(ctx, terminal, "DNS change failed", applyFailureReport(err, log)); showErr != nil {
			return true, errors.Join(err, showErr)
		}
		return true, err
	}
	executable, err := os.Executable()
	if err != nil {
		executable = "v4dns"
	}
	after := readDNSStatus(ctx, snapshot)
	var result strings.Builder
	printDNSStatus(&result, "After installation (live)", after)
	printDNSStatus(&result, "Before installation", before)
	fmt.Fprintf(&result, "\nBackup %s\n  %s\n  Restore it from Backups or run %q rollback.\n", id, provider.InstallBackupPath(id), executable)
	fmt.Fprintf(&frame.epilogue, "DNS applied and verified. Backup %s. Restore from Backups or run %q rollback.\n", id, executable)
	fmt.Fprint(&frame.epilogue, result.String())
	frame.flash("DNS applied and verified", false)
	for {
		next := "done"
		err := runFramedMenu(ctx, terminal, result.String(), huh.NewGroup(huh.NewSelect[string]().Title("Installation complete").Options(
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
			if err := statusFromTUI(ctx, terminal, snapshot); err != nil {
				return true, err
			}
			frame.section = sectionInstall
		case "log":
			if err := showInstallLog(ctx, terminal, id); err != nil {
				return true, err
			}
		default:
			return next != "menu", nil
		}
	}
}

func restoreFromTUI(ctx context.Context, terminal *os.File) error {
	frame.section = sectionBackups
	backups, err := provider.ListInstallBackups()
	if err != nil {
		return err
	}
	var active *provider.InstallBackup
	var listing strings.Builder
	if len(backups) == 0 {
		fmt.Fprintln(&listing, dashboardMuted.Render("No installation backups yet."))
	}
	for _, backup := range backups {
		status := dashboardMuted.Render("history")
		if backup.Pending {
			status = frameWarn.Render("recovery pending")
			latest := backup
			active = &latest
		} else if backup.Current {
			status = frameOK.Render("active")
			if active == nil {
				latest := backup
				active = &latest
			}
		}
		fmt.Fprintf(&listing, "%s  %s  %s\n", backup.Time.Local().Format("2006-01-02 15:04"), backup.ID, status)
		for _, path := range backup.Paths {
			fmt.Fprintln(&listing, dashboardMuted.Render("    "+path))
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
	if err := runFramedMenu(ctx, terminal, listing.String(), huh.NewGroup(huh.NewSelect[string]().
		Title("V4Dns backups").Description(wrapDescription(description)).Options(choices...).Value(&action))); err != nil {
		return err
	}
	if action == "log" {
		return showInstallLog(ctx, terminal, backups[0].ID)
	}
	if action != "restore" || active == nil {
		return nil
	}
	lock, err := lockMutation()
	if err != nil {
		return err
	}
	defer lock.Close()
	var handled bool
	_, err = runFramedTask(ctx, terminal, "Restoring DNS backup "+active.ID, "Keep this terminal open until verification finishes", func(report func(string)) error {
		restore, cancel := context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
		var restoreErr error
		handled, restoreErr = provider.RollbackTerminalInstall(restore, active.ID)
		if restoreErr == nil && handled {
			report("Managed files restored and DNS verified")
		}
		return restoreErr
	})
	if err != nil {
		return err
	}
	if !handled {
		return errors.New("active backup changed; reopen Backups")
	}
	frame.flash(fmt.Sprintf("DNS backup %s restored and verified.", active.ID), false)
	fmt.Fprintf(&frame.epilogue, "DNS backup %s restored and verified.\n", active.ID)
	return nil
}

func showInstallLog(ctx context.Context, terminal *os.File, id string) error {
	text := ""
	if log, err := provider.InstallLog(id); err == nil {
		text = string(log)
	} else if errors.Is(err, os.ErrNotExist) {
		text = "No installation log was saved for this backup."
	} else {
		text = fmt.Sprintf("Could not read log for %s: %v", id, err)
	}
	_, err := showFramedText(ctx, terminal, "Installation log · "+id, text, false)
	return err
}

func advancedTUI(ctx context.Context, terminal *os.File, version int, settings *setupSettings) error {
	frame.section = sectionAdvanced
	for {
		action := "back"
		if err := runFramedMenu(ctx, terminal, nextInstallSummary(*settings), huh.NewGroup(huh.NewSelect[string]().Title("Advanced settings").Options(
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
			frame.flash("Saved for the next install. Open Install to review and apply.", false)
		case "resolved":
			if err := editTUIAdvanced(ctx, terminal, version, settings); err != nil {
				return err
			}
			frame.flash("Saved for the next install. Open Install to review and apply.", false)
		default:
			return nil
		}
	}
}

func runTUIForm(ctx context.Context, terminal *os.File, groups ...*huh.Group) error {
	return runFramedForm(ctx, terminal, "", groups...)
}

func tuiInput(title, description string, value *string) *huh.Input {
	return huh.NewInput().Title(title).Description(wrapDescription(description)).CharLimit(4096).Value(value)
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
			Title("Advanced settings").Description(wrapDescription(fmt.Sprintf("Options supported by systemd %d", version))).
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

// applyFailureReport explains the outcome of a failed apply before the
// error is returned and the session ends.
func applyFailureReport(err error, log []string) string {
	var report strings.Builder
	message := err.Error()
	switch {
	case strings.Contains(message, "recovery pending"):
		fmt.Fprintln(&report, frameFail.Render("✗ ")+"Automatic recovery did not finish. Open Backups and restore, or run v4dns rollback.")
	case strings.Contains(message, "DNS backup was restored"):
		fmt.Fprintln(&report, frameOK.Render("✓ ")+"The previous DNS configuration was restored and verified. No change is active.")
	default:
		fmt.Fprintln(&report, frameFail.Render("✗ ")+"The change stopped before completion. Check the steps below, then DNS status.")
	}
	fmt.Fprintf(&report, "\n%s\n", dashboardAccent.Render("Error"))
	fmt.Fprintf(&report, "  %s\n", message)
	if len(log) > 0 {
		fmt.Fprintf(&report, "\n%s\n", dashboardAccent.Render("Steps"))
		for _, line := range log {
			fmt.Fprintln(&report, "  "+progressLine(line))
		}
	}
	fmt.Fprintln(&report, "\n"+dashboardMuted.Render("Press Enter to close. The steps are also printed after exit."))
	return report.String()
}
