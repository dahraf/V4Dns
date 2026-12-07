package main

import (
	"context"
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dahraf/V4Dns/internal/profile"
	"github.com/dahraf/V4Dns/internal/provider"
	"github.com/dahraf/V4Dns/internal/system"
)

type setupSettings struct {
	IPv6       string            `json:"ipv6"`
	DNSv4      string            `json:"dns_v4"`
	DNSv6      string            `json:"dns_v6"`
	DNSOverTLS string            `json:"dns_over_tls"`
	DNSSEC     string            `json:"dnssec"`
	Fallback   string            `json:"fallback"`
	FallbackV4 string            `json:"fallback_v4"`
	FallbackV6 string            `json:"fallback_v6"`
	Advanced   map[string]string `json:"advanced"`
}

type resolvedOption struct {
	Key        string   `json:"key"`
	Hint       string   `json:"hint"`
	Choices    []string `json:"choices,omitempty"`
	MinVersion int      `json:"min_version"`
}

var resolvedOptions = []resolvedOption{
	{Key: "Domains", Hint: "دامنه‌های جست‌وجو یا مسیریابی، مثل example.org یا ~example.org", MinVersion: 229},
	{Key: "LLMNR", Hint: "پرس‌وجو و پاسخ نام در شبکهٔ محلی", Choices: []string{"yes", "no", "resolve"}, MinVersion: 216},
	{Key: "MulticastDNS", Hint: "نام‌یابی Multicast در شبکهٔ محلی", Choices: []string{"yes", "no", "resolve"}, MinVersion: 234},
	{Key: "Cache", Hint: "کش پاسخ‌های DNS. حالت no-negative فقط پاسخ‌های مثبت را نگه می‌دارد.", Choices: []string{"yes", "no", "no-negative"}, MinVersion: 231},
	{Key: "CacheFromLocalhost", Hint: "کش کردن پاسخ‌هایی که از resolver محلی دریافت می‌شوند", Choices: []string{"yes", "no"}, MinVersion: 248},
	{Key: "DNSStubListener", Hint: "شنوندهٔ DNS محلی. اگر سیستم از stub اصلی استفاده کند، خاموش‌کردن UDP مسدود است.", Choices: []string{"yes", "no", "udp", "tcp"}, MinVersion: 232},
	{Key: "DNSStubListenerExtra", Hint: "شنوندهٔ اضافهٔ loopback با پورت ۱۰۲۴ به بالا، مثل 127.0.0.1:1053 یا tcp:[::1]:1053", MinVersion: 247},
	{Key: "ReadEtcHosts", Hint: "خواندن نام‌ها از /etc/hosts", Choices: []string{"yes", "no"}, MinVersion: 240},
	{Key: "ResolveUnicastSingleLabel", Hint: "در حالت روشن، نام‌های بدون نقطه هم ممکن است به resolver ارسال شوند.", Choices: []string{"yes", "no"}, MinVersion: 246},
	{Key: "StaleRetentionSec", Hint: "مدت نگهداری پاسخ منقضی در صورت اختلال upstream، برحسب ثانیه", MinVersion: 254},
	{Key: "RefuseRecordTypes", Hint: "انواع رکوردی که resolve نمی‌شوند، مثل ANY یا HTTPS. چند مقدار را با فاصله جدا کنید.", MinVersion: 258},
}

var domainLabel = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
var refuseRRs = strings.Fields("A AAAA ANY AFSDB APL AVC CAA CDNSKEY CDS CERT CNAME CSYNC DHCID DLV DNAME DNSKEY DS EUI48 EUI64 HINFO HIP HTTPS IPSECKEY KEY KX LOC MX NAPTR NS NSEC NSEC3 NSEC3PARAM OPENPGPKEY PTR RP RRSIG SMIMEA SOA SRV SSHFP SVCB TA TKEY TLSA TSIG TXT URI ZONEMD")

const (
	noticeIPv6Omitted = "IPv6 was omitted because a usable route or reachable resolver could not be verified."
	noticeFiltered    = "The plan includes only the resolvers that passed preflight."
)

type setupPlan struct {
	config   string
	current  string
	security provider.ResolvedSecurity
	notice   string
}

func initialSetupSettings(parent context.Context, p profile.DNSProfile, ipv6 string, restoreExisting bool) setupSettings {
	initial := setupSettings{
		IPv6: ipv6, DNSv4: strings.Join(p.IPv4, ", "), DNSv6: strings.Join(p.IPv6, ", "),
		DNSOverTLS: "yes", DNSSEC: "yes", Fallback: "none", Advanced: map[string]string{},
	}
	if restoreExisting {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		if current, err := inspectSetup(ctx); err == nil && current != "" {
			if security, err := provider.ResolvedSecurityStatus(ctx); err == nil {
				return settingsFromManagedConfig(current, security)
			}
		}
	}
	return initial
}

func applyReviewedSetup(snapshot system.Snapshot, plan setupPlan) error {
	actual, err := setupHost()
	if err != nil {
		return err
	}
	if actual.ResolvConfTarget != snapshot.ResolvConfTarget {
		return fmt.Errorf("the resolver symlink changed; restart setup")
	}
	// A browser disconnect must not interrupt a resolver transaction.
	return commitSetup(context.Background(), plan.current, provider.ApplyOptions{
		Config: plan.config, Security: &plan.security,
	})
}

func settingsFromManagedConfig(config string, security provider.ResolvedSecurity) setupSettings {
	settings := setupSettings{
		IPv6: "auto", DNSOverTLS: security.DNSOverTLS, DNSSEC: security.DNSSEC,
		Fallback: "system", Advanced: map[string]string{},
	}
	for _, line := range strings.Split(config, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "DNS":
			settings.DNSv4, settings.DNSv6 = splitSetupEndpoints(value)
		case "FallbackDNS":
			if strings.TrimSpace(value) == "" {
				settings.Fallback = "none"
			} else {
				settings.Fallback = "custom"
				settings.FallbackV4, settings.FallbackV6 = splitSetupEndpoints(value)
			}
		case "DNSOverTLS":
			settings.DNSOverTLS = value
		case "DNSSEC":
			settings.DNSSEC = value
		default:
			if slices.ContainsFunc(resolvedOptions, func(option resolvedOption) bool { return option.Key == key }) {
				settings.Advanced[key] = value
			}
		}
	}
	if settings.DNSv6 == "" {
		settings.IPv6 = "off"
	}
	if settings.DNSv4 == "" && settings.DNSv6 != "" {
		settings.IPv6 = "on"
	}
	return settings
}

func splitSetupEndpoints(value string) (string, string) {
	var ipv4, ipv6 []string
	for _, endpoint := range strings.Fields(value) {
		ip, _, _ := strings.Cut(endpoint, "#")
		if address, err := netip.ParseAddr(ip); err == nil && address.Is6() {
			ipv6 = append(ipv6, endpoint)
		} else {
			ipv4 = append(ipv4, endpoint)
		}
	}
	return strings.Join(ipv4, ", "), strings.Join(ipv6, ", ")
}

func prepareSetupPlan(ctx context.Context, snapshot system.Snapshot, systemdVersion int, form setupSettings) (setupPlan, error) {
	current, err := inspectSetup(ctx)
	if err != nil {
		return setupPlan{}, err
	}
	plan, err := buildSetupPlan(ctx, snapshot, systemdVersion, form)
	plan.current = current
	return plan, err
}

func buildSetupPlan(ctx context.Context, snapshot system.Snapshot, systemdVersion int, form setupSettings) (setupPlan, error) {
	return buildSetupPlanWithReport(ctx, snapshot, systemdVersion, form, nil)
}

func buildSetupPlanWithReport(ctx context.Context, snapshot system.Snapshot, systemdVersion int, form setupSettings, report func(string, string, error)) (setupPlan, error) {
	var plan setupPlan
	plan.security = provider.ResolvedSecurity{DNSOverTLS: form.DNSOverTLS, DNSSEC: form.DNSSEC}
	if !slices.Contains([]string{"yes", "no", "opportunistic"}, form.DNSOverTLS) ||
		!slices.Contains([]string{"yes", "no", "allow-downgrade"}, form.DNSSEC) {
		return plan, fmt.Errorf("select a valid DNSOverTLS and DNSSEC policy")
	}
	if err := validateIPv6Mode(form.IPv6); err != nil {
		return plan, err
	}
	advanced, err := renderAdvancedSettings(form.Advanced, snapshot.ResolvConfTarget, systemdVersion)
	if err != nil {
		return plan, err
	}
	strictTLS := form.DNSOverTLS == "yes"
	ipv4, ipv6 := setupList(form.DNSv4), setupList(form.DNSv6)
	if form.IPv6 == "off" {
		ipv6 = ""
	}
	if form.IPv6 == "on" && ipv6 == "" {
		return plan, fmt.Errorf("provide at least one IPv6 resolver when IPv6 is required")
	}
	p, err := parseSetupEndpoints(ipv4, ipv6, strictTLS)
	if err != nil {
		return plan, err
	}
	selected, useIPv6, err := probeDNSProfileWithReport(ctx, snapshot, form.IPv6, p, report)
	if err != nil {
		return plan, err
	}
	active := append([]string(nil), selected.IPv4...)
	if useIPv6 {
		active = append(active, selected.IPv6...)
	}
	if !useIPv6 && ipv6 != "" {
		plan.notice = noticeIPv6Omitted
	} else if len(selected.IPv4) < len(p.IPv4) || len(selected.IPv6) < len(p.IPv6) {
		plan.notice = noticeFiltered
	}
	fallback, err := renderFallback(ctx, snapshot, form, strictTLS, useIPv6, report)
	if err != nil {
		return plan, err
	}
	const header = "# Managed by V4Dns. Local changes may be replaced by a future V4Dns apply.\n[Resolve]\n"
	plan.config = header + "DNS=" + strings.Join(active, " ") + "\n" + fallback +
		"DNSOverTLS=" + form.DNSOverTLS + "\nDNSSEC=" + form.DNSSEC + "\n" + advanced
	return plan, nil
}

func setupList(value string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(value, ",", " ")), ",")
}

func parseSetupEndpoints(ipv4, ipv6 string, strictTLS bool) (profile.DNSProfile, error) {
	if strictTLS {
		return profile.SecureCustom(ipv4, ipv6)
	}
	return profile.Custom(ipv4, ipv6)
}

func renderFallback(ctx context.Context, snapshot system.Snapshot, form setupSettings, strictTLS, useIPv6 bool, report func(string, string, error)) (string, error) {
	switch form.Fallback {
	case "system":
		if strictTLS {
			return "", fmt.Errorf("select no fallback or verified custom fallback endpoints for strict DoT")
		}
		return "", nil
	case "none":
		return "FallbackDNS=\n", nil
	case "custom":
		v4, v6 := setupList(form.FallbackV4), setupList(form.FallbackV6)
		if !useIPv6 {
			v6 = ""
		}
		p, err := parseSetupEndpoints(v4, v6, strictTLS)
		if err != nil {
			return "", fmt.Errorf("fallback DNS: %w", err)
		}
		before := len(p.IPv4) + len(p.IPv6)
		p, _, err = probeDNSProfileWithReport(ctx, snapshot, "auto", p, report)
		if err != nil {
			return "", fmt.Errorf("fallback DNS: %w", err)
		}
		if len(p.IPv4)+len(p.IPv6) != before {
			return "", fmt.Errorf("one or more custom fallback resolvers did not pass the reachability check")
		}
		return "FallbackDNS=" + strings.Join(append(p.IPv4, p.IPv6...), " ") + "\n", nil
	default:
		return "", fmt.Errorf("select a valid fallback DNS policy")
	}
}

func renderAdvancedSettings(values map[string]string, target string, systemdVersion int) (string, error) {
	for key := range values {
		if !slices.ContainsFunc(resolvedOptions, func(option resolvedOption) bool { return option.Key == key }) {
			return "", fmt.Errorf("unsupported resolved.conf option %q", key)
		}
	}
	var out strings.Builder
	for _, option := range resolvedOptions {
		value := strings.TrimSpace(values[option.Key])
		if value == "" {
			continue
		}
		if systemdVersion < option.MinVersion {
			return "", fmt.Errorf("%s requires systemd %d or newer", option.Key, option.MinVersion)
		}
		if len(option.Choices) > 0 && !slices.Contains(option.Choices, value) {
			return "", fmt.Errorf("invalid value for %s", option.Key)
		}
		switch option.Key {
		case "Domains":
			for _, entry := range strings.Fields(value) {
				domain := strings.TrimPrefix(entry, "~")
				if domain == "." {
					continue
				}
				if len(domain) > 254 {
					return "", fmt.Errorf("invalid Domains entry %q", entry)
				}
				for _, label := range strings.Split(strings.TrimSuffix(domain, "."), ".") {
					if !domainLabel.MatchString(label) {
						return "", fmt.Errorf("invalid Domains entry %q", entry)
					}
				}
			}
			value = strings.Join(strings.Fields(value), " ")
		case "DNSStubListener":
			if (value == "no" || value == "tcp") && filepath.Base(target) == "stub-resolv.conf" {
				return "", fmt.Errorf("the system stub symlink requires the primary UDP listener")
			}
		case "DNSStubListenerExtra":
			list := strings.Fields(value)
			for _, entry := range list {
				endpoint := strings.TrimPrefix(strings.TrimPrefix(entry, "tcp:"), "udp:")
				addr, err := netip.ParseAddrPort(endpoint)
				if err != nil || !addr.Addr().IsLoopback() || addr.Port() < 1024 {
					return "", fmt.Errorf("DNSStubListenerExtra requires loopback and an explicit port of 1024 or higher: %q", entry)
				}
			}
			value = strings.Join(list, " ")
		case "StaleRetentionSec":
			if _, err := strconv.ParseUint(value, 10, 32); err != nil {
				return "", fmt.Errorf("StaleRetentionSec must be a nonnegative integer in seconds")
			}
		case "RefuseRecordTypes":
			types := strings.Fields(strings.ToUpper(value))
			for _, recordType := range types {
				if !slices.Contains(refuseRRs, recordType) {
					return "", fmt.Errorf("unsupported DNS record type %q", recordType)
				}
			}
			value = strings.Join(types, " ")
		}
		out.WriteString(option.Key + "=" + value + "\n")
	}
	return out.String(), nil
}
