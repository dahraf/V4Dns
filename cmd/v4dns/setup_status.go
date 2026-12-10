package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dahraf/V4Dns/internal/provider"
	"github.com/dahraf/V4Dns/internal/system"
)

type dnsStatus struct {
	servers string
	tls     string
	dnssec  string
	lookup  string
}

func readDNSStatus(ctx context.Context, snapshot system.Snapshot) dnsStatus {
	status := dnsStatus{tls: "unavailable", dnssec: "unavailable", lookup: "unavailable"}
	if snapshot.ResolverManager != system.ResolverSystemdResolved {
		status.servers = valueOr(strings.Join(snapshot.ResolvConfServers, ", "), "unavailable")
		return status
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	servers, err := provider.ActiveResolvedDNS(ctx)
	if err != nil {
		status.servers = "unavailable (" + err.Error() + ")"
	} else {
		status.servers = valueOr(strings.Join(servers, "\n    "), "none listed")
	}
	if security, err := provider.ResolvedSecurityStatus(ctx); err == nil {
		status.tls, status.dnssec = security.DNSOverTLS, security.DNSSEC
	}
	status.lookup = "passed (uncached A query for isc.org)"
	if err := provider.CheckResolvedLookup(ctx); err != nil {
		status.lookup = "needs review (" + err.Error() + ")"
	}
	return status
}

func printDNSStatus(w io.Writer, label string, status dnsStatus) {
	fmt.Fprintf(w, "\n%s\n  DNS: %s\n  DoT: %s    DNSSEC: %s\n  Lookup: %s\n",
		label, status.servers, status.tls, status.dnssec, status.lookup)
}

func printServerNetwork(ctx context.Context, w io.Writer, snapshot system.Snapshot) {
	fmt.Fprintf(w, "  Resolver: %s    Init: %s    networkd: %t\n", snapshot.ResolverManager, snapshot.InitSystem, snapshot.NetworkdActive)
	fmt.Fprintf(w, "  resolv.conf: %s\n", valueOr(snapshot.ResolvConfTarget, snapshot.ResolvConfPath))
	fmt.Fprintf(w, "  IPv6 default route detected: %t\n", snapshot.IPv6DefaultRoute)
	for _, family := range []string{"-4", "-6"} {
		command := exec.CommandContext(ctx, "ip", family, "route", "show", "default")
		if output, err := command.Output(); err == nil {
			routes := strings.ReplaceAll(strings.TrimSpace(string(output)), "\n", "\n    ")
			fmt.Fprintf(w, "  IPv%s default routes: %s\n", family[1:], valueOr(routes, "none"))
		}
	}
	if interfaces, err := net.Interfaces(); err == nil {
		for _, iface := range interfaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			if addresses, err := iface.Addrs(); err == nil && len(addresses) > 0 {
				fmt.Fprintf(w, "  %s addresses: %v\n", iface.Name, addresses)
			}
		}
	}
}

func runStatus(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: v4dns status")
	}
	snapshot, err := system.Detect("/")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	fmt.Fprintf(os.Stdout, "V4Dns / DNS status · %s · %s\n", valueOr(snapshot.OSName, "Linux"), snapshot.Architecture)
	printServerNetwork(ctx, os.Stdout, snapshot)
	printDNSStatus(os.Stdout, "Effective configuration", readDNSStatus(ctx, snapshot))
	return nil
}

// statusFromTUI runs the live DNS test inside the frame and shows the result
// as a scrollable page that can be run again.
func statusFromTUI(ctx context.Context, terminal *os.File, snapshot system.Snapshot) error {
	frame.section = sectionStatus
	for {
		var report strings.Builder
		_, err := runFramedTask(ctx, terminal, "Testing live DNS", "ctrl+c: cancel", func(progress func(string)) error {
			writeLiveStatus(ctx, &report, snapshot, progress)
			return nil
		})
		if err != nil {
			return err
		}
		again, err := showFramedText(ctx, terminal, "DNS status and live test", report.String(), true)
		if err != nil || !again {
			return err
		}
	}
}

func writeLiveStatus(ctx context.Context, w io.Writer, snapshot system.Snapshot, progress func(string)) {
	status := readDNSStatus(ctx, snapshot)
	progress("Read resolver state")
	mark := func(value string) string {
		switch {
		case value == "yes" || strings.HasPrefix(value, "passed"):
			return frameOK.Render("✓ ") + value
		case value == "no" || strings.HasPrefix(value, "needs review"):
			return frameFail.Render("✗ ") + value
		}
		return frameWarn.Render("• ") + value
	}
	fmt.Fprintf(w, "%-10s %s\n%-10s %s\n%-10s %s\n\n", "DoT", mark(status.tls), "DNSSEC", mark(status.dnssec), "Lookup", mark(status.lookup))

	fmt.Fprintln(w, dashboardAccent.Render("Resolvers"))
	fmt.Fprintf(w, "  %s\n", strings.ReplaceAll(status.servers, "\n    ", "\n  "))
	endpoints := liveEndpoints(status.servers)
	if len(endpoints) > 0 {
		fmt.Fprintf(w, "\n  %s %s %s\n", padANSI(dashboardMuted.Render("Address"), 28), padANSI(dashboardMuted.Render("DNS (UDP/53)"), 16), dashboardMuted.Render("DoT (TCP/853)"))
	}
	for _, endpoint := range endpoints {
		address, name, hasName := strings.Cut(endpoint, "#")
		udp := timedProbe(ctx, func(ctx context.Context) error { return provider.ProbeDNS(ctx, address) })
		dot := dashboardMuted.Render("no name")
		if hasName && name != "" {
			dot = timedProbe(ctx, func(ctx context.Context) error { return provider.ProbeDoTEndpoint(ctx, endpoint) })
		}
		fmt.Fprintf(w, "  %s %s %s\n", padANSI(address, 28), padANSI(udp, 16), dot)
		progress("Probed " + address)
	}

	fmt.Fprintln(w, "\n"+dashboardAccent.Render("Server network"))
	printServerNetwork(ctx, w, snapshot)
}

// liveEndpoints extracts unique resolver endpoints from resolvectl output.
func liveEndpoints(servers string) []string {
	seen := map[string]bool{}
	var endpoints []string
	for _, field := range strings.Fields(strings.ReplaceAll(servers, ",", " ")) {
		address, _, _ := strings.Cut(field, "#")
		if net.ParseIP(address) == nil || seen[field] {
			continue
		}
		seen[field] = true
		endpoints = append(endpoints, field)
	}
	return endpoints
}

func timedProbe(ctx context.Context, probe func(context.Context) error) string {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	started := time.Now()
	if err := probe(ctx); err != nil {
		return frameFail.Render("✗ failed")
	}
	return frameOK.Render("✓ ") + fmt.Sprintf("%d ms", max(1, time.Since(started).Milliseconds()))
}

// padANSI pads styled text to a visible width.
func padANSI(text string, width int) string {
	return text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text)))
}
