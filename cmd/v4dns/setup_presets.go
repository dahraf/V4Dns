package main

import (
	"context"
	"os"
	"strings"

	"github.com/charmbracelet/huh"

	"github.com/dahraf/V4Dns/internal/profile"
)

const (
	resolverMixed      = "mixed"
	resolverGoogle     = "google"
	resolverCloudflare = "cloudflare"
	resolverKeep       = "keep"
	resolverCustom     = "custom"
	resolverBack       = "back"
)

func selectInstallResolvers(ctx context.Context, terminal *os.File, settings *setupSettings) (bool, error) {
	choice := currentResolverPreset(*settings)
	err := runFramedMenu(ctx, terminal, "", huh.NewGroup(huh.NewSelect[string]().
		Title("Choose DNS resolvers").
		Description(wrapDescription("Choose upstreams. IPv6, security and fallback policies are kept.")).
		Options(
			huh.NewOption("Google + Cloudflare", resolverMixed),
			huh.NewOption("Google", resolverGoogle),
			huh.NewOption("Cloudflare", resolverCloudflare),
			huh.NewOption("Custom DNS addresses", resolverCustom),
			huh.NewOption("Keep current resolver addresses", resolverKeep),
			huh.NewOption("Back to V4Dns menu", resolverBack),
		).Value(&choice)))
	if err != nil || choice == resolverBack {
		return false, err
	}
	switch choice {
	case resolverMixed, resolverGoogle, resolverCloudflare:
		settings.DNSv4, settings.DNSv6 = resolverPresetAddresses(choice, settings.DNSOverTLS == "yes")
	case resolverCustom:
		custom := *settings
		err := runTUIForm(ctx, terminal, huh.NewGroup(
			tuiInput("IPv4 resolvers", "Comma-separated. Strict DoT uses IP#certificate-hostname.", &custom.DNSv4),
			tuiInput("IPv6 resolvers", "Leave blank when IPv6 is disabled.", &custom.DNSv6),
		))
		if err != nil {
			return false, err
		}
		settings.DNSv4, settings.DNSv6 = custom.DNSv4, custom.DNSv6
	}
	return true, nil
}

func currentResolverPreset(settings setupSettings) string {
	for _, preset := range []string{resolverMixed, resolverGoogle, resolverCloudflare} {
		v4, v6 := resolverPresetAddresses(preset, settings.DNSOverTLS == "yes")
		if setupList(settings.DNSv4) == setupList(v4) &&
			(setupList(settings.DNSv6) == setupList(v6) || (settings.IPv6 == "off" && settings.DNSv6 == "")) {
			return preset
		}
	}
	return resolverKeep
}

func resolverPresetAddresses(preset string, strictTLS bool) (string, string) {
	defaults := profile.SecureDefault()
	var hostname string
	switch preset {
	case resolverGoogle:
		hostname = "dns.google"
	case resolverCloudflare:
		hostname = "one.one.one.one"
	}
	selectAddresses := func(endpoints []string) string {
		addresses := make([]string, 0, len(endpoints))
		for _, endpoint := range endpoints {
			_, name, _ := strings.Cut(endpoint, "#")
			if hostname == "" || name == hostname {
				addresses = append(addresses, endpoint)
			}
		}
		return adaptTUIEndpoints(strings.Join(addresses, ", "), strictTLS)
	}
	return selectAddresses(defaults.IPv4), selectAddresses(defaults.IPv6)
}
