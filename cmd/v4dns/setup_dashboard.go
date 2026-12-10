package main

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const dashboardWide = 96

var (
	dashboardAccent = lipgloss.NewStyle().Foreground(lipgloss.Color("117")).Bold(true)
	dashboardMuted  = lipgloss.NewStyle().Foreground(lipgloss.Color("246"))
	dashboardFocus  = lipgloss.NewStyle().Foreground(lipgloss.Color("117")).Bold(true).Underline(true)
)

var dashboardActions = []string{"Back", "Details", "Apply changes"}
var dashboardPages = []string{"Install", "DNS status", "Backups", "Advanced"}

type dashboardReview struct {
	host     string
	current  dnsStatus
	proposed dnsStatus
	notice   string
	details  string
	files    int
	passed   int
	checks   int
}

type reviewDashboard struct {
	review   dashboardReview
	width    int
	height   int
	action   int
	page     int
	sidebar  bool
	inDetail bool
	result   string
	viewport viewport.Model
}

func runReviewDashboard(ctx context.Context, tty *os.File, review dashboardReview) (string, error) {
	model := newReviewDashboard(review)
	result, err := tea.NewProgram(model, tea.WithInput(tty), tea.WithOutput(tty), tea.WithContext(ctx)).
		Run()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	return result.(reviewDashboard).result, nil
}

func newReviewDashboard(review dashboardReview) reviewDashboard {
	m := reviewDashboard{review: review, width: 80, height: 24, result: "exit", viewport: viewport.New(80, 16)}
	m.resize()
	return m
}

func (m reviewDashboard) Init() tea.Cmd { return nil }

func (m reviewDashboard) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 && msg.Height > 0 {
			m.width, m.height = msg.Width, msg.Height
			m.resize()
		}
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "esc":
			if m.inDetail {
				m.inDetail = false
				return m, nil
			}
			m.result = "back"
			return m, tea.Quit
		case "d":
			if !m.inDetail {
				m.viewport.GotoTop()
			}
			m.inDetail = !m.inDetail
			return m, nil
		}
		if m.inDetail {
			var command tea.Cmd
			m.viewport, command = m.viewport.Update(msg)
			return m, command
		}
		switch msg.String() {
		case "tab", "shift+tab":
			m.sidebar = !m.sidebar
		case "left", "up", "right", "down":
			step := 1
			if msg.String() == "left" || msg.String() == "up" {
				step = -1
			}
			if m.sidebar {
				m.page = max(0, min(len(dashboardPages)-1, m.page+step))
			} else {
				m.action = max(0, min(len(dashboardActions)-1, m.action+step))
			}
		case "enter":
			if m.sidebar {
				m.result = []string{"back", "status", "backups", "advanced"}[m.page]
				return m, tea.Quit
			}
			switch m.action {
			case 1:
				m.inDetail = true
				m.viewport.GotoTop()
				return m, nil
			case 2:
				m.result = "apply"
			default:
				m.result = "back"
			}
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *reviewDashboard) resize() {
	width := m.width
	if width >= dashboardWide {
		width -= 20
	}
	m.viewport.Width = width
	m.viewport.Height = max(1, m.height-5)
	m.viewport.SetContent(ansi.Hardwrap(ansi.Strip(m.review.details), width, true))
}

func (m reviewDashboard) View() string {
	var nav []string
	for i, item := range dashboardPages {
		line := dashboardItem(item, m.page == i && m.sidebar)
		if i == 0 && !m.sidebar {
			line = dashboardAccent.Render("  " + item)
		}
		nav = append(nav, line)
	}

	body := m.summary()
	hint := "Tab: menu  ↑↓←→: select  Enter: confirm  d: details"
	if m.width < 64 {
		hint = "Tab menu  d details  Enter select"
	}
	if m.inDetail {
		body = dashboardAccent.Render("Configuration details") + "\n" + m.viewport.View()
		hint = "↑ ↓ scroll  Esc or d back"
	}
	if m.width >= dashboardWide {
		left := dashboardMuted.Render("SERVER DNS") + "\n\n" + strings.Join(nav, "\n")
		body = lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(20).Render(left), body)
	} else if m.sidebar && !m.inDetail {
		body = strings.Join(nav, "  ") + "\n" + body
	}

	header := dashboardAccent.Render("V4Dns") + dashboardMuted.Render("  ·  "+m.review.host)
	lines := strings.Split(header+"\n\n"+body+"\n\n"+dashboardMuted.Render(hint+"  q: exit"), "\n")
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, m.width, "…")
	}
	return strings.Join(lines, "\n")
}

func (m reviewDashboard) summary() string {
	lines := []string{dashboardAccent.Render("Review DNS changes")}
	if m.review.checks > 0 {
		lines = append(lines, dashboardMuted.Render(fmt.Sprintf("%d of %d resolver checks passed", m.review.passed, m.review.checks)))
	}
	lines = append(lines, "")
	if m.width >= dashboardWide {
		width := (m.width - 35) / 2
		row := func(label, before, after string) string {
			return fmt.Sprintf("%-11s ", label) +
				lipgloss.NewStyle().Width(width).Render(ansi.Truncate(before, width-1, "…")) +
				ansi.Truncate(after, width, "…")
		}
		lines = append(lines, dashboardMuted.Render(row("Setting", "Current", "Proposed")),
			row("DNS", dashboardResolverSummary(m.review.current.servers), dashboardResolverSummary(m.review.proposed.servers)),
			row("DoT", m.review.current.tls, m.review.proposed.tls),
			row("DNSSEC", m.review.current.dnssec, m.review.proposed.dnssec))
	} else {
		lines = append(lines,
			"Current DNS   "+dashboardResolverSummary(m.review.current.servers),
			"Proposed DNS  "+dashboardResolverSummary(m.review.proposed.servers),
			fmt.Sprintf("DoT %s → %s   DNSSEC %s → %s", m.review.current.tls, m.review.proposed.tls, m.review.current.dnssec, m.review.proposed.dnssec))
	}
	if m.review.notice != "" {
		lines = append(lines, dashboardMuted.Render(m.review.notice))
	}
	lines = append(lines, "", fmt.Sprintf("Backup before write · %d managed file(s)", m.review.files))
	var actions []string
	for i, item := range dashboardActions {
		actions = append(actions, dashboardItem(item, m.action == i && !m.sidebar))
	}
	actionLine := strings.Join(actions, "   ")
	if ansi.StringWidth(actionLine) > m.width {
		actionLine = strings.Join(actions, "\n")
	}
	return strings.Join(append(lines, "", actionLine), "\n")
}

func dashboardResolverSummary(servers string) string {
	fields := strings.Fields(ansi.Strip(servers))
	var addresses []string
	for _, field := range fields {
		address, _, _ := strings.Cut(field, "#")
		if _, err := netip.ParseAddr(address); err == nil {
			addresses = append(addresses, address)
		}
	}
	switch len(addresses) {
	case 0:
		return strings.Join(fields, " ")
	case 1:
		return addresses[0]
	default:
		return fmt.Sprintf("%s (+%d)", addresses[0], len(addresses)-1)
	}
}

func dashboardItem(item string, selected bool) string {
	if selected {
		return dashboardFocus.Render("> " + item)
	}
	return "  " + item
}
