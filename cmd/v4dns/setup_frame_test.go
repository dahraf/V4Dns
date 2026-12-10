package main

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/x/ansi"
)

func TestFrameFitsEveryWidth(t *testing.T) {
	saved := *frame
	defer func() { frame.host, frame.section = saved.host, saved.section }()
	frame.host, frame.section = "Ubuntu 26.04.1 LTS · amd64 · systemd-resolved", sectionBackups
	body := strings.Repeat("a long body line that does not fit in a narrow terminal ", 3) + "\nsecond"
	for _, width := range []int{20, 45, 64, 80, 96, 140} {
		view := ansi.Strip(frame.render(width, 18, body, "ctrl+c: exit"))
		lines := strings.Split(view, "\n")
		if len(lines) != max(18, frameMinHeight) {
			t.Fatalf("width %d: frame has %d lines, want the full height", width, len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > max(width, frameMinWidth) {
				t.Fatalf("width %d overflow: %q", width, line)
			}
		}
		if !strings.Contains(view, "Backups") || !strings.HasSuffix(view, "ctrl+c: exit") {
			t.Fatalf("width %d lost the section or hint:\n%s", width, view)
		}
		if (width >= dashboardWide) != strings.Contains(view, "SERVER DNS") {
			t.Fatalf("width %d chose the wrong layout:\n%s", width, view)
		}
	}
}

func TestFormScreenReportsCompletionAndAbort(t *testing.T) {
	newScreen := func(value *string) formScreen {
		form := huh.NewForm(huh.NewGroup(huh.NewSelect[string]().Title("V4Dns menu").Options(
			huh.NewOption("Install / review DNS configuration", "install"),
			huh.NewOption("Exit", "exit"),
		).Value(value)))
		m := formScreen{form: form, preface: "Current DNS   8.8.8.8", notice: "restored and verified.", width: 100, height: 24}
		m.Init()
		return m
	}
	value := "install"
	m := newScreen(&value)
	view := ansi.Strip(m.View())
	for _, want := range []string{"✓ restored and verified.", "Current DNS", "Install / review DNS configuration", "SERVER DNS"} {
		if !strings.Contains(view, want) {
			t.Fatalf("form screen is missing %q:\n%s", want, view)
		}
	}
	var model tea.Model = m
	for _, key := range []tea.KeyMsg{{Type: tea.KeyDown}, {Type: tea.KeyEnter}} {
		model = deliver(model, key, 4)
	}
	if !model.(formScreen).done || model.(formScreen).form.State != huh.StateCompleted || value != "exit" {
		t.Fatalf("selection did not complete the form: %q %v", value, model.(formScreen).form.State)
	}
	if model.View() != "" {
		t.Fatal("a finished form must not leave a frame behind")
	}

	model, _ = newScreen(&value).Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if model.(formScreen).form.State != huh.StateAborted {
		t.Fatal("ctrl+c must abort the form")
	}
}

// deliver updates the model and feeds back the messages its commands
// produce, as the Bubble Tea runtime would.
func deliver(model tea.Model, message tea.Msg, depth int) tea.Model {
	model, command := model.Update(message)
	if command == nil || depth == 0 {
		return model
	}
	switch result := command().(type) {
	case tea.BatchMsg:
		for _, next := range result {
			if next != nil {
				if msg := next(); msg != nil {
					model = deliver(model, msg, depth-1)
				}
			}
		}
	case tea.QuitMsg, nil:
	default:
		model = deliver(model, result, depth-1)
	}
	return model
}

func TestTaskScreenShowsLatestProgress(t *testing.T) {
	var model tea.Model = taskScreen{title: "Applying and verifying DNS", width: 80, height: 14}
	for i := 0; i < 20; i++ {
		model, _ = model.Update(taskLine(progressLine("Backup saved: step")))
	}
	model, _ = model.Update(taskLine(progressLine("Live DNS verification passed.")))
	view := ansi.Strip(model.View())
	if !strings.Contains(view, "✓ Live DNS verification passed.") {
		t.Fatalf("newest progress line is not visible:\n%s", view)
	}
	model, _ = model.Update(taskDone{err: errors.New("verification failed")})
	if view := ansi.Strip(model.View()); !strings.Contains(view, "✗ Applying and verifying DNS") {
		t.Fatalf("failure is not shown:\n%s", view)
	}
}

func TestProgressAndEndpointHelpers(t *testing.T) {
	for message, mark := range map[string]string{
		"Configuration written: /etc/x": "✓",
		"Live DNS verification failed":  "✗",
		"DNS backup was restored":       "↺",
	} {
		if got := ansi.Strip(progressLine(message)); !strings.HasPrefix(got, mark+" ") {
			t.Fatalf("%q got %q", message, got)
		}
	}
	got := liveEndpoints("Global: 8.8.8.8#dns.google 2001:4860:4860::8888#dns.google\nLink 2 (eth0): 185.12.64.1, 8.8.8.8#dns.google none")
	want := []string{"8.8.8.8#dns.google", "2001:4860:4860::8888#dns.google", "185.12.64.1"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("endpoints %v, want %v", got, want)
	}
	if wrapped := wrapDescription(strings.Repeat("word ", 30)); strings.Contains(wrapped, "\n") == false {
		t.Fatal("long descriptions must wrap")
	}
}

func TestSidebarOpensAnotherSection(t *testing.T) {
	saved := frame.section
	defer func() { frame.section = saved }()
	frame.section = sectionInstall
	value := "install"
	form := huh.NewForm(huh.NewGroup(huh.NewSelect[string]().Title("Choose DNS resolvers").Options(
		huh.NewOption("Google", "google"), huh.NewOption("Back", "back")).Value(&value)))
	var model tea.Model = formScreen{form: form, nav: sectionNav{enabled: true}, width: 110, height: 24}
	model.Init()
	model = deliver(model, tea.KeyMsg{Type: tea.KeyTab}, 2)
	if view := ansi.Strip(model.View()); !strings.Contains(view, "> Install") || !strings.Contains(view, "enter: open") {
		t.Fatalf("Tab did not focus the sidebar:\n%s", view)
	}
	model = deliver(model, tea.KeyMsg{Type: tea.KeyDown}, 2)
	model = deliver(model, tea.KeyMsg{Type: tea.KeyEnter}, 2)
	screen := model.(formScreen)
	if screen.nav.jump != sectionStatus || !screen.done || screen.form.State != huh.StateNormal {
		t.Fatalf("sidebar Enter must open DNS status without submitting the form: %+v", screen.nav)
	}
	if section, ok := sectionAction(navigateTo{screen.nav.jump}); !ok || section != "status" {
		t.Fatalf("jump mapped to %q", section)
	}

	plain := formScreen{form: huh.NewForm(huh.NewGroup(huh.NewInput().Title("IPv4 resolvers"))), width: 110, height: 24}
	plain.Init()
	if plain.nav.handle(tea.KeyMsg{Type: tea.KeyTab}) {
		t.Fatal("input forms must keep Tab for their own fields")
	}
}

func TestNextInstallAndFailureReports(t *testing.T) {
	summary := ansi.Strip(nextInstallSummary(setupSettings{
		DNSv4: "8.8.8.8#dns.google, 1.1.1.1#cloudflare-dns.com", DNSOverTLS: "yes", DNSSEC: "yes", IPv6: "auto",
		Advanced: map[string]string{"Cache": "no-negative", "Domains": ""},
	}))
	for _, want := range []string{"8.8.8.8 (+1)", "DoT yes", "IPv6 auto", "1 advanced option(s)"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary %q lacks %q", summary, want)
		}
	}
	restored := ansi.Strip(applyFailureReport(errors.New("installation failed and the DNS backup was restored: x"), []string{"Restoring the DNS backup…", "DNS backup restored and verified."}))
	if !strings.Contains(restored, "✓ The previous DNS configuration was restored") || !strings.Contains(restored, "↺ Restoring the DNS backup") {
		t.Fatalf("restored failure report:\n%s", restored)
	}
	pending := ansi.Strip(applyFailureReport(errors.New("boom\nrecovery pending; run v4dns rollback: x"), nil))
	if !strings.Contains(pending, "✗ Automatic recovery did not finish") {
		t.Fatalf("pending failure report:\n%s", pending)
	}
}
