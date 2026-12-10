package main

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestReviewDashboardRequiresExplicitApply(t *testing.T) {
	m := newReviewDashboard(dashboardReview{details: "DNSSEC=yes"})
	result, command := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if result.(reviewDashboard).result != "back" || command == nil {
		t.Fatal("Enter on the initial review must go back")
	}

	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'d'}},
		{Type: tea.KeyEnter},
		{Type: tea.KeyEscape},
		{Type: tea.KeyRight},
		{Type: tea.KeyRight},
	} {
		result, command = m.Update(key)
		m = result.(reviewDashboard)
		if m.result == "apply" || command != nil {
			t.Fatalf("unexpected action while navigating: %q", m.result)
		}
	}
	result, command = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if result.(reviewDashboard).result != "apply" || command == nil {
		t.Fatal("confirmation on Apply changes must start the reviewed action")
	}
}

func TestReviewDashboardResponsiveLayout(t *testing.T) {
	m := newReviewDashboard(dashboardReview{
		host:     "Ubuntu · amd64 · systemd-resolved",
		current:  dnsStatus{servers: "Link (eth0): 185.12.64.1 2a01:4ff:ff00::add:1", tls: "no", dnssec: "no"},
		proposed: dnsStatus{servers: "8.8.8.8#dns.google 2001:4860:4860::8888#dns.google", tls: "yes", dnssec: "yes"},
		details:  "Proposed drop-in\nDNSSEC=yes",
		files:    2,
	})
	for _, width := range []int{45, 80, 110} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		layout := next.(reviewDashboard)
		view := ansi.Strip(layout.View())
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("width %d overflow: %q", width, line)
			}
		}
		if (width >= dashboardWide) != strings.Contains(view, "SERVER DNS") ||
			!strings.Contains(view, "> Back") || !strings.Contains(view, "Apply changes") {
			t.Fatalf("unexpected review at width %d:\n%s", width, view)
		}
		next, _ = layout.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
		if detail := ansi.Strip(next.(reviewDashboard).View()); !strings.Contains(detail, "DNSSEC=yes") {
			t.Fatalf("details unavailable at width %d:\n%s", width, detail)
		}
	}
}
