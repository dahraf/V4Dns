package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// The terminal setup runs as a sequence of short Bubble Tea programs that
// share one alternate screen and one frame: a header, a section sidebar on
// wide terminals (tabs on narrow ones), the page body and a key hint at the
// bottom. Each step keeps the original control flow, so the reviewed DNS
// transaction, locks and timeouts are unchanged.

const (
	sectionInstall  = "Install"
	sectionStatus   = "DNS status"
	sectionBackups  = "Backups"
	sectionAdvanced = "Advanced"
	frameSidebar    = 20
	frameMinWidth   = 40
	frameMinHeight  = 12
)

var (
	frameOK    = lipgloss.NewStyle().Foreground(lipgloss.Color("114")).Bold(true)
	frameFail  = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Bold(true)
	frameWarn  = lipgloss.NewStyle().Foreground(lipgloss.Color("179"))
	frameTitle = dashboardAccent
)

type tuiFrame struct {
	host    string
	section string
	notice  string
	failed  bool
	alt     bool
	out     io.Writer
	// epilogue is printed on the normal screen after the session ends.
	epilogue strings.Builder
}

var frame = &tuiFrame{}

// enter switches to the alternate screen once for the whole setup session.
func (f *tuiFrame) enter(out io.Writer) {
	f.out = out
	if !f.alt {
		fmt.Fprint(out, ansi.EnableAltScreenBuffer+ansi.HideCursor)
		f.alt = true
	}
}

// leave restores the normal screen so final messages stay visible.
func (f *tuiFrame) leave() {
	if f.alt && f.out != nil {
		fmt.Fprint(f.out, ansi.ShowCursor+ansi.DisableAltScreenBuffer)
		f.alt = false
	}
}

// flash shows a one-time result line on the next screen.
func (f *tuiFrame) flash(message string, failed bool) {
	f.notice, f.failed = message, failed
}

func (f *tuiFrame) takeNotice() (string, bool) {
	notice, failed := f.notice, f.failed
	f.notice, f.failed = "", false
	return notice, failed
}

func frameSize(width, height int) (int, int) {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	return max(width, frameMinWidth), max(height, frameMinHeight)
}

// frameBodyWidth is the space left for page content.
func frameBodyWidth(width int) int {
	if width >= dashboardWide {
		return width - frameSidebar
	}
	return width
}

// frameBodyHeight is the number of body lines between header and hint.
func frameBodyHeight(width, height int) int {
	used := 4 // header, blank, blank, hint
	if width < dashboardWide {
		used += 2 // section tabs and spacing
	}
	return max(1, height-used)
}

func (f *tuiFrame) render(width, height int, body, hint string) string {
	return f.renderFocus(width, height, body, hint, -1)
}

// renderFocus draws the frame; focus is the index of the section that has
// keyboard focus in the sidebar or tabs, or -1.
func (f *tuiFrame) renderFocus(width, height int, body, hint string, focus int) string {
	width, height = frameSize(width, height)
	header := dashboardAccent.Render("V4Dns")
	if f.host != "" {
		header += dashboardMuted.Render("  ·  " + f.host)
	}
	bodyHeight := frameBodyHeight(width, height)
	bodyLines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if len(bodyLines) > bodyHeight {
		bodyLines = bodyLines[:bodyHeight]
	}
	for len(bodyLines) < bodyHeight {
		bodyLines = append(bodyLines, "")
	}
	var lines []string
	lines = append(lines, header, "")
	if width >= dashboardWide {
		nav := append([]string{dashboardMuted.Render("SERVER DNS"), ""}, f.navItems(focus)...)
		for i, line := range bodyLines {
			left := ""
			if i < len(nav) {
				left = nav[i]
			}
			lines = append(lines, lipgloss.NewStyle().Width(frameSidebar).Render(ansi.Truncate(left, frameSidebar-1, ""))+line)
		}
	} else {
		lines = append(lines, f.tabs(width, focus), "")
		lines = append(lines, bodyLines...)
	}
	lines = append(lines, "", dashboardMuted.Render(hint))
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}

func (f *tuiFrame) navItems(focus int) []string {
	var items []string
	for i, page := range dashboardPages {
		if i == focus {
			items = append(items, dashboardFocus.Render("> "+page))
		} else if page == f.section {
			items = append(items, dashboardAccent.Render("▸ "+page))
		} else {
			items = append(items, "  "+page)
		}
	}
	return items
}

func (f *tuiFrame) tabs(width, focus int) string {
	var items []string
	for i, page := range dashboardPages {
		if i == focus {
			items = append(items, dashboardFocus.Render("> "+page))
		} else if focus < 0 && page == f.section {
			items = append(items, dashboardFocus.Render(page))
		} else {
			items = append(items, dashboardMuted.Render(page))
		}
	}
	line := strings.Join(items, "  ")
	if ansi.StringWidth(line) > width {
		if focus >= 0 {
			return dashboardFocus.Render("> " + dashboardPages[focus])
		}
		if f.section != "" {
			return dashboardFocus.Render(f.section)
		}
	}
	return line
}

// navigateTo asks the setup loop to open another section. It travels up as
// an error so every step unwinds without applying anything.
type navigateTo struct{ section string }

func (n navigateTo) Error() string { return "open " + n.section }

// sectionNav lets Tab move focus to the sidebar (or tabs) and Enter open a
// section. It is only used on menu screens, where Tab has no other role.
type sectionNav struct {
	enabled bool
	focused bool
	index   int
	jump    string
}

func (n *sectionNav) focus() int {
	if n.enabled && n.focused {
		return n.index
	}
	return -1
}

// handle returns true when the key belonged to the section navigation.
func (n *sectionNav) handle(message tea.Msg) bool {
	key, ok := message.(tea.KeyMsg)
	if !n.enabled || !ok {
		return false
	}
	switch key.String() {
	case "tab", "shift+tab":
		n.focused = !n.focused
		n.index = 0
		for i, page := range dashboardPages {
			if page == frame.section {
				n.index = i
			}
		}
		return true
	}
	if !n.focused {
		return false
	}
	switch key.String() {
	case "up", "left", "k", "h":
		n.index = max(0, n.index-1)
	case "down", "right", "j", "l":
		n.index = min(len(dashboardPages)-1, n.index+1)
	case "enter":
		n.jump = dashboardPages[n.index]
	case "esc":
		n.focused = false
	case "ctrl+c":
		return false
	}
	return true
}

func (n *sectionNav) hint(base string) string {
	switch {
	case !n.enabled:
		return base
	case n.focused:
		return "↑↓ section  enter: open  tab: back to page"
	}
	return "tab: sections  " + base
}

func noticeLine(notice string, failed bool) string {
	if notice == "" {
		return ""
	}
	if failed {
		return frameFail.Render("✗ ") + notice
	}
	return frameOK.Render("✓ ") + notice
}

// clipLines keeps the first lines that fit and says how many were hidden.
func clipLines(text string, limit int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if limit <= 0 {
		return ""
	}
	if len(lines) <= limit {
		return strings.Join(lines, "\n")
	}
	hidden := len(lines) - limit + 1
	return strings.Join(append(lines[:limit-1], dashboardMuted.Render(fmt.Sprintf("… %d more line(s)", hidden))), "\n")
}

func terminalSize(terminal *os.File) (int, int) {
	width, height, err := term.GetSize(terminal.Fd())
	if err != nil {
		return 0, 0
	}
	return width, height
}

func runFrameProgram(ctx context.Context, terminal *os.File, model tea.Model) (tea.Model, error) {
	frame.enter(terminal)
	result, err := tea.NewProgram(model, tea.WithInput(terminal), tea.WithOutput(terminal), tea.WithContext(ctx)).Run()
	if err != nil && ctx.Err() != nil {
		return result, ctx.Err()
	}
	return result, err
}

// formScreen hosts a huh form inside the frame. The preface shows context
// such as a status table above the form and is clipped to fit.
type formScreen struct {
	form    *huh.Form
	nav     sectionNav
	preface string
	notice  string
	failed  bool
	width   int
	height  int
	done    bool
}

func (m formScreen) Init() tea.Cmd {
	return tea.Batch(tea.ClearScreen, m.form.Init())
}

func (m formScreen) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if size, ok := message.(tea.WindowSizeMsg); ok {
		// The form keeps its natural width: huh wraps long lines outside
		// the field border, so descriptions are wrapped by wrapDescription
		// and the frame truncates anything wider than the body.
		m.width, m.height = size.Width, size.Height
		return m, nil
	}
	if m.nav.handle(message) {
		if m.nav.jump != "" {
			m.done = true
			return m, tea.Quit
		}
		return m, nil
	}
	model, command := m.form.Update(message)
	if form, ok := model.(*huh.Form); ok {
		m.form = form
	}
	if m.form.State != huh.StateNormal {
		m.done = true
		return m, tea.Quit
	}
	return m, command
}

func (m formScreen) View() string {
	if m.done {
		return ""
	}
	width, height := frameSize(m.width, m.height)
	var formLines []string
	for _, line := range strings.Split(strings.TrimRight(m.form.View(), "\n"), "\n") {
		formLines = append(formLines, strings.TrimRight(line, " "))
	}
	formView := strings.Join(formLines, "\n")
	var parts []string
	if line := noticeLine(m.notice, m.failed); line != "" {
		parts = append(parts, line, "")
	}
	if m.preface != "" {
		room := frameBodyHeight(width, height) - len(parts) - strings.Count(formView, "\n") - 2
		wrapped := ansi.Wrap(strings.Trim(m.preface, "\n"), frameBodyWidth(width)-1, "")
		if preface := clipLines(wrapped, room); preface != "" {
			parts = append(parts, preface, "")
		}
	}
	parts = append(parts, formView)
	return frame.renderFocus(width, height, strings.Join(parts, "\n"), m.nav.hint("ctrl+c: exit"), m.nav.focus())
}

// runFramedMenu shows a menu whose sidebar can open other sections.
func runFramedMenu(ctx context.Context, terminal *os.File, preface string, group *huh.Group) error {
	return runFramedScreen(ctx, terminal, preface, true, group)
}

func runFramedForm(ctx context.Context, terminal *os.File, preface string, groups ...*huh.Group) error {
	return runFramedScreen(ctx, terminal, preface, false, groups...)
}

func runFramedScreen(ctx context.Context, terminal *os.File, preface string, navigable bool, groups ...*huh.Group) error {
	theme := huh.ThemeCharm()
	theme.Focused.Description = theme.Focused.UnselectedOption
	form := huh.NewForm(groups...).WithTheme(theme).WithShowHelp(true)
	width, height := terminalSize(terminal)
	notice, failed := frame.takeNotice()
	result, err := runFrameProgram(ctx, terminal, formScreen{form: form, nav: sectionNav{enabled: navigable}, preface: preface, notice: notice, failed: failed, width: width, height: height})
	if err != nil {
		return err
	}
	if jump := result.(formScreen).nav.jump; jump != "" {
		return navigateTo{jump}
	}
	if result.(formScreen).form.State == huh.StateAborted {
		return huh.ErrUserAborted
	}
	return nil
}

// wrapDescription keeps form descriptions inside the narrowest body that
// still shows the field border.
func wrapDescription(text string) string {
	return ansi.Wordwrap(text, 58, "")
}

// textScreen is a scrollable read-only page.
type textScreen struct {
	nav      sectionNav
	title    string
	text     string
	width    int
	height   int
	viewport viewport.Model
	refresh  bool
	canRerun bool
}

func newTextScreen(title, text string, width, height int, canRerun, navigable bool) textScreen {
	m := textScreen{nav: sectionNav{enabled: navigable}, title: title, text: text, canRerun: canRerun}
	m.resize(width, height)
	return m
}

func (m *textScreen) resize(width, height int) {
	m.width, m.height = width, height
	width, height = frameSize(width, height)
	m.viewport = viewport.New(frameBodyWidth(width)-1, max(1, frameBodyHeight(width, height)-2))
	m.viewport.SetContent(ansi.Wrap(m.text, frameBodyWidth(width)-1, ""))
}

func (m textScreen) Init() tea.Cmd { return tea.ClearScreen }

func (m textScreen) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyMsg:
		if m.nav.handle(msg) {
			if m.nav.jump != "" {
				return m, tea.Quit
			}
			return m, nil
		}
		switch msg.String() {
		case "ctrl+c", "q", "esc", "enter", "b", "backspace":
			return m, tea.Quit
		case "r":
			if m.canRerun {
				m.refresh = true
				return m, tea.Quit
			}
		}
	}
	var command tea.Cmd
	m.viewport, command = m.viewport.Update(message)
	return m, command
}

func (m textScreen) View() string {
	width, height := frameSize(m.width, m.height)
	hint := "↑↓ scroll  enter: back"
	if !m.nav.enabled {
		hint = "↑↓ scroll  enter: close"
	}
	if m.canRerun {
		hint += "  r: test again"
	}
	return frame.renderFocus(width, height, frameTitle.Render(m.title)+"\n\n"+m.viewport.View(), m.nav.hint(hint), m.nav.focus())
}

// showFramedText returns true when the person asked to run the page again.
func showFramedText(ctx context.Context, terminal *os.File, title, text string, canRerun bool) (bool, error) {
	return showTextScreen(ctx, terminal, newTextScreen(title, text, 0, 0, canRerun, true))
}

// showFramedOutcome shows a final result that must be read before the
// session ends, so it offers no navigation.
func showFramedOutcome(ctx context.Context, terminal *os.File, title, text string) error {
	_, err := showTextScreen(ctx, terminal, newTextScreen(title, text, 0, 0, false, false))
	return err
}

func showTextScreen(ctx context.Context, terminal *os.File, screen textScreen) (bool, error) {
	screen.resize(terminalSize(terminal))
	result, err := runFrameProgram(ctx, terminal, screen)
	if err != nil {
		return false, err
	}
	if jump := result.(textScreen).nav.jump; jump != "" {
		return false, navigateTo{jump}
	}
	return result.(textScreen).refresh, nil
}

// taskScreen runs work in the background and shows its progress lines.
type taskScreen struct {
	title   string
	hint    string
	spinner spinner.Model
	lines   []string
	width   int
	height  int
	done    bool
	err     error
}

type taskLine string
type taskDone struct{ err error }

func (m taskScreen) Init() tea.Cmd { return tea.Batch(tea.ClearScreen, m.spinner.Tick) }

func (m taskScreen) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case taskLine:
		m.lines = append(m.lines, string(msg))
	case taskDone:
		m.done, m.err = true, msg.err
		return m, tea.Quit
	case spinner.TickMsg:
		var command tea.Cmd
		m.spinner, command = m.spinner.Update(msg)
		return m, command
	}
	return m, nil
}

func (m taskScreen) View() string {
	width, height := frameSize(m.width, m.height)
	status := m.spinner.View() + " " + frameTitle.Render(m.title)
	if m.done && m.err == nil {
		status = frameOK.Render("✓ ") + frameTitle.Render(m.title)
	} else if m.done {
		status = frameFail.Render("✗ ") + frameTitle.Render(m.title)
	}
	room := frameBodyHeight(width, height) - 2
	lines := m.lines
	if len(lines) > room {
		lines = lines[len(lines)-room:]
	}
	return frame.render(width, height, status+"\n\n"+strings.Join(lines, "\n"), m.hint)
}

// progressLine colours a reported step by its outcome.
func progressLine(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "fail") || strings.Contains(lower, "error") || strings.Contains(lower, "timed out") || strings.Contains(lower, "pending") || strings.Contains(lower, "could not"):
		return frameFail.Render("✗ ") + message
	case strings.Contains(lower, "restor") || strings.Contains(lower, "rollback") || strings.Contains(lower, "retry"):
		return frameWarn.Render("↺ ") + message
	default:
		return frameOK.Render("✓ ") + message
	}
}

// runFramedTask runs work while the frame shows a spinner and every report
// line. The returned lines are the full log for printing afterwards.
func runFramedTask(ctx context.Context, terminal *os.File, title, hint string, work func(report func(string)) error) ([]string, error) {
	width, height := terminalSize(terminal)
	model := taskScreen{title: title, hint: hint, spinner: spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(dashboardAccent)), width: width, height: height}
	frame.enter(terminal)
	program := tea.NewProgram(model, tea.WithInput(nil), tea.WithOutput(terminal), tea.WithContext(ctx))
	var (
		mutex sync.Mutex
		log   []string
	)
	report := func(message string) {
		mutex.Lock()
		log = append(log, message)
		mutex.Unlock()
		program.Send(taskLine(progressLine(message)))
	}
	var workErr error
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		workErr = work(report)
		program.Send(taskDone{err: workErr})
	}()
	_, runErr := program.Run()
	<-finished
	// Leave the final state on screen briefly so the result can be read.
	if runErr == nil && workErr == nil {
		time.Sleep(150 * time.Millisecond)
	}
	mutex.Lock()
	defer mutex.Unlock()
	if workErr != nil {
		return log, workErr
	}
	if runErr != nil && !errors.Is(runErr, tea.ErrProgramKilled) {
		return log, runErr
	}
	return log, ctx.Err()
}
