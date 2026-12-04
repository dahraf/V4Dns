package provider

import (
	"context"
	"fmt"
	"strings"
)

// ResolvedSecurity reports the live global policies, not values in a file.
type ResolvedSecurity struct {
	DNSOverTLS string `json:"dns_over_tls"`
	DNSSEC     string `json:"dnssec"`
}

func ResolvedSecurityStatus(ctx context.Context) (ResolvedSecurity, error) {
	return readResolvedSecurity(ctx, runResolvectl)
}

func readResolvedSecurity(ctx context.Context, run func(context.Context, ...string) (string, error)) (ResolvedSecurity, error) {
	var status ResolvedSecurity
	for _, setting := range []struct {
		command string
		result  *string
	}{
		{"dnsovertls", &status.DNSOverTLS}, {"dnssec", &status.DNSSEC},
	} {
		output, err := run(ctx, setting.command)
		if err != nil {
			return status, fmt.Errorf("inspect effective %s: %w", setting.command, err)
		}
		for _, line := range strings.Split(output, "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Global:"); ok {
				*setting.result = strings.TrimSpace(value)
				break
			}
		}
		if *setting.result == "" {
			return status, fmt.Errorf("resolvectl %s did not report a global setting", setting.command)
		}
	}
	return status, nil
}

func verifyResolvedSecurity(ctx context.Context, run func(context.Context, ...string) (string, error)) error {
	status, err := readResolvedSecurity(ctx, run)
	if err != nil {
		return err
	}
	if status.DNSOverTLS != "yes" || status.DNSSEC != "yes" {
		return fmt.Errorf("expected strict global DNSOverTLS=yes and DNSSEC=yes, got %q and %q", status.DNSOverTLS, status.DNSSEC)
	}

	query := func(name string) (string, error) {
		return run(ctx, "--cache=no", "--legend=yes", "--type=A", "query", name)
	}
	positive, err := query("isc.org.")
	if err != nil {
		return fmt.Errorf("signed DNS verification query failed: %w", err)
	}
	for _, proof := range []string{"Information acquired via protocol DNS", "Data is authenticated: yes", "Data was acquired via local or encrypted transport: yes", "Data from: network"} {
		if !strings.Contains(positive, proof) {
			return fmt.Errorf("signed DNS verification did not prove %q", proof)
		}
	}
	negative, err := query("dnssec-failed.org.")
	if ctx.Err() != nil {
		return fmt.Errorf("invalid-signature DNS verification timed out or was canceled: %w", ctx.Err())
	}
	if err == nil || !strings.Contains(negative, "DNSSEC validation failed") {
		return fmt.Errorf("invalid-signature DNS query was not explicitly rejected by local DNSSEC validation")
	}
	return nil
}
