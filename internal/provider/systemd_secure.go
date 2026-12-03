package provider

import (
	"context"
	"fmt"
	"strings"
)

func verifyResolvedSecurity(ctx context.Context, run func(context.Context, ...string) (string, error)) error {
	for _, setting := range []string{"dnsovertls", "dnssec"} {
		output, err := run(ctx, setting)
		if err != nil {
			return fmt.Errorf("inspect effective %s: %w", setting, err)
		}
		global := ""
		for _, line := range strings.Split(output, "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Global:"); ok {
				global = strings.TrimSpace(value)
				break
			}
		}
		if global != "yes" {
			return fmt.Errorf("expected strict global %s=yes, got %q", setting, global)
		}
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
