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
