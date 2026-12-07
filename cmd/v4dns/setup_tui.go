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

func launchSetupTUI(p profile.DNSProfile, ipv6 string, restoreExisting bool) error {
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("terminal setup needs an interactive TTY with a terminal type; use 'v4dns setup --plain' for a basic prompt")
	}
	defer terminal.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = runSetupTUI(ctx, terminal, p, ipv6, restoreExisting)
	if errors.Is(err, huh.ErrUserAborted) || (err != nil && errors.Is(err, huh.ErrTimeout) && ctx.Err() != nil) || errors.Is(err, context.Canceled) {
		fmt.Fprintln(terminal, "Setup canceled. No DNS changes were made.")
		return nil
	}
	return err
}

func runSetupTUI(ctx context.Context, terminal *os.File, p profile.DNSProfile, ipv6 string, restoreExisting bool) error {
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
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		fmt.Fprintln(terminal, "Guided setup requires systemd-resolved ownership. Run 'v4dns doctor' to inspect this host.")
		return fmt.Errorf("DNS setup unavailable with %s", snapshot.ResolverManager)
	}
	if !snapshot.IsRoot {
		return errors.New("setup requires root; run 'sudo v4dns setup'")
	}
	version, err := detectSystemdVersion(ctx)
	if err != nil {
		return err
	}
	settings := initialSetupSettings(ctx, p, ipv6, restoreExisting)
	for {
		fmt.Fprintln(terminal, "Checking resolver ownership, security policy and DNS reachability…")
		preflight, cancel := context.WithTimeout(ctx, 35*time.Second)
		plan, planErr := prepareSetupPlan(preflight, snapshot, version, settings)
		alreadyActive := planErr == nil && plan.config == plan.current
		if alreadyActive {
			if err := provider.VerifySystemdResolvedPolicy(preflight, plan.config, plan.security); err != nil {
				planErr = fmt.Errorf("existing DNS did not pass runtime verification: %w", err)
			}
		}
		cancel()

		if err := ctx.Err(); err != nil {
			return err
		}
		choices := []huh.Option[string]{huh.NewOption("Exit without applying", "exit")}
		title, description := "Review complete", ""
		if planErr != nil {
			title = "Setup blocked"
			description, _, _ = strings.Cut(planErr.Error(), "\n")
			if errors.Is(planErr, provider.ErrPerLinkDNSActive) {
				description = "An interface already supplies DNS.\nInspect active DNS to see the source."
			}
			choices = append(choices,
				huh.NewOption("Inspect active DNS and exit", "diagnostics"),
				huh.NewOption("Run the checks again", "review"),
			)
		} else if alreadyActive {
			title = "DNS configuration is active and verified"
		} else {
			fmt.Fprintf(terminal, "\nProposed configuration for %s\n\n%s\n", provider.ResolvedDropIn, plan.config)
			if plan.notice != "" {
				fmt.Fprintln(terminal, plan.notice)
			}
			fmt.Fprintln(terminal, "Applying restarts systemd-resolved and verifies DNS. Failed verification restores the previous settings.")
			choices = append(choices, huh.NewOption("Apply the reviewed DNS configuration", "apply"))
		}
		choices = append(choices, huh.NewOption("Edit resolvers and security", "edit"), huh.NewOption("Advanced resolved.conf settings", "advanced"))
		action := "exit"
		if err := runTUIForm(ctx, terminal, huh.NewGroup(huh.NewSelect[string]().
			Title(title).Description(description).Options(choices...).Value(&action))); err != nil {
			return err
		}
		switch action {
		case "apply":
			if planErr != nil {
				return planErr
			}
			if err := applyReviewedSetup(snapshot, plan); err != nil {
				return err
			}
			executable, err := os.Executable()
			if err != nil {
				executable = "v4dns"
			}
			fmt.Fprintf(terminal, "DNS applied and verified. To restore the previous settings, run %q rollback.\n", executable)
			return nil
		case "exit":
			fmt.Fprintln(terminal, "Setup closed. No DNS changes were made.")
			return nil
		case "diagnostics":
			fmt.Fprintf(terminal, "\nSetup blocked: %s\n\n", planErr)
			return runDoctor(nil)
		case "edit":
			if err := editTUISettings(ctx, terminal, &settings); err != nil {
				return err
			}
		case "advanced":
			if err := editTUIAdvanced(ctx, terminal, version, &settings); err != nil {
				return err
			}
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
