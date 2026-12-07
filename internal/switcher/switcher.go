// Package switcher is the Alt+O session switcher popup: a paged grid of live
// previews of the notification bar's sessions. Arrow keys pick a tile, Enter
// switches the client to it, and quick keys answer a dialog in the selected
// session without leaving the current one.
package switcher

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// PageSize is the number of tiles shown at once (a 2x2 grid).
const PageSize = 4

const refreshEvery = 400 * time.Millisecond

// Session is one tile.
type Session struct {
	ID       string
	TmuxName string
	Status   string
	Title    string
}

// Backend is the tmux side of the switcher.
type Backend interface {
	// Sessions returns the tiles in bar order and the client's current
	// tmux session.
	Sessions() ([]Session, string, error)
	// Capture returns the visible screen of the session's active pane.
	Capture(tmuxName string) (string, error)
	// SendKeys sends tmux key names, or literal text when literal is set.
	SendKeys(tmuxName string, literal bool, keys ...string) error
	// Switch moves the client to the session and marks it seen.
	Switch(s Session) error
}

// Model is the bubbletea model of the popup.
type Model struct {
	be       Backend
	sessions []Session
	origin   string
	sel      int
	width    int
	height   int
	captures map[string]string
	typing   bool
	note     string
}

type tickMsg struct{}

type refreshMsg struct {
	sessions []Session
	origin   string
	captures map[string]string
	err      error
}

// New builds the model and does the first capture so the popup opens with
// content. The selection starts on the first session that is not the
// current one.
func New(be Backend) *Model {
	m := &Model{be: be, captures: map[string]string{}}
	sessions, origin, err := be.Sessions()
	if err != nil {
		m.note = err.Error()
		return m
	}
	m.sessions, m.origin = sessions, origin
	for k, s := range sessions {
		if s.TmuxName != origin {
			m.sel = k
			break
		}
	}
	m.apply(m.refresh())
	return m
}

func (m *Model) Init() tea.Cmd { return tick(refreshEvery) }

func tick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return tickMsg{} })
}

// refresh re-reads the session list and captures the tiles of the selected
// page (and only those: captures are what a refresh costs).
func (m *Model) refresh() refreshMsg {
	sessions, origin, err := m.be.Sessions()
	if err != nil {
		return refreshMsg{err: err}
	}
	idx := indexOf(sessions, m.selectedName(), m.sel)
	caps := map[string]string{}
	start := (idx / PageSize) * PageSize
	for k := start; k < start+PageSize && k < len(sessions); k++ {
		if out, err := m.be.Capture(sessions[k].TmuxName); err == nil {
			caps[sessions[k].TmuxName] = out
		}
	}
	return refreshMsg{sessions: sessions, origin: origin, captures: caps}
}

// indexOf finds a session by tmux name, falling back to the old index
// (clamped) when it has left the list.
func indexOf(sessions []Session, name string, fallback int) int {
	for k, s := range sessions {
		if s.TmuxName == name {
			return k
		}
	}
	if fallback >= len(sessions) {
		fallback = len(sessions) - 1
	}
	if fallback < 0 {
		fallback = 0
	}
	return fallback
}

func (m *Model) refreshCmd() tea.Cmd {
	return func() tea.Msg { return m.refresh() }
}

func (m *Model) apply(r refreshMsg) {
	if r.err != nil {
		m.note = r.err.Error()
		return
	}
	m.sel = indexOf(r.sessions, m.selectedName(), m.sel)
	m.sessions, m.origin = r.sessions, r.origin
	for k, c := range r.captures {
		m.captures[k] = c
	}
	if len(m.sessions) == 0 {
		m.typing = false
	}
}

func (m *Model) selectedName() string {
	if m.sel >= 0 && m.sel < len(m.sessions) {
		return m.sessions[m.sel].TmuxName
	}
	return ""
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		return m, tea.Batch(m.refreshCmd(), tick(refreshEvery))
	case refreshMsg:
		m.apply(msg)
	case tea.KeyMsg:
		return m, m.handleKey(msg)
	}
	return m, nil
}

func isClose(key string) bool {
	return key == "esc" || key == "q" || key == "ctrl+c" || key == "alt+o"
}

func (m *Model) handleKey(k tea.KeyMsg) tea.Cmd {
	key := k.String()
	if len(m.sessions) == 0 {
		if isClose(key) {
			return tea.Quit
		}
		return nil
	}
	cur := m.sessions[m.sel]
	if m.typing {
		if key == "esc" {
			m.typing = false
			return nil
		}
		literal, keys := TypingKeys(k)
		if len(keys) == 0 {
			return nil
		}
		return m.send(cur, literal, keys...)
	}
	m.note = ""
	if isClose(key) {
		return tea.Quit
	}
	switch key {
	case "enter":
		if cur.TmuxName != m.origin {
			if err := m.be.Switch(cur); err != nil {
				m.note = err.Error()
				return nil
			}
		}
		return tea.Quit
	case "i":
		m.typing = true
		return nil
	case "y":
		return m.send(cur, false, "Enter")
	case "n":
		return m.send(cur, false, "Escape")
	case "shift+up":
		return m.send(cur, false, "Up")
	case "shift+down":
		return m.send(cur, false, "Down")
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		return m.send(cur, true, key)
	}
	if next, ok := Move(m.sel, len(m.sessions), key); ok {
		before := m.sel / PageSize
		m.sel = next
		if m.sel/PageSize != before {
			return m.refreshCmd()
		}
	}
	return nil
}

// send forwards keys to a session and refreshes soon after so the tile
// shows the reaction.
func (m *Model) send(s Session, literal bool, keys ...string) tea.Cmd {
	if err := m.be.SendKeys(s.TmuxName, literal, keys...); err != nil {
		m.note = err.Error()
		return nil
	}
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return m.refresh() })
}

// Move returns the selection after a navigation key. Left/right step one
// tile and wrap; up/down move a grid row and stop at the ends; page keys
// move a whole page.
func Move(sel, n int, key string) (int, bool) {
	if n == 0 {
		return sel, false
	}
	clamp := func(v int) int {
		return max(0, min(v, n-1))
	}
	switch key {
	case "right", "l", "tab":
		return (sel + 1) % n, true
	case "left", "h", "shift+tab":
		return (sel - 1 + n) % n, true
	case "down", "j":
		if sel+2 < n {
			return sel + 2, true
		}
		return sel, true
	case "up", "k":
		if sel-2 >= 0 {
			return sel - 2, true
		}
		return sel, true
	case "pgdown", "]":
		return clamp((sel/PageSize + 1) * PageSize), true
	case "pgup", "[":
		return clamp((sel/PageSize - 1) * PageSize), true
	case "home":
		return 0, true
	case "end":
		return n - 1, true
	}
	return sel, false
}

// TypingKeys maps a key typed in type mode to what tmux send-keys sends:
// printable text literally, everything else as a tmux key name.
func TypingKeys(k tea.KeyMsg) (literal bool, keys []string) {
	switch k.Type {
	case tea.KeyRunes:
		if k.Alt {
			return false, []string{"M-" + string(k.Runes)}
		}
		return true, []string{string(k.Runes)}
	case tea.KeySpace:
		return true, []string{" "}
	case tea.KeyEnter:
		return false, []string{"Enter"}
	case tea.KeyBackspace:
		return false, []string{"BSpace"}
	case tea.KeyDelete:
		return false, []string{"DC"}
	case tea.KeyTab:
		return false, []string{"Tab"}
	case tea.KeyShiftTab:
		return false, []string{"BTab"}
	case tea.KeyUp:
		return false, []string{"Up"}
	case tea.KeyDown:
		return false, []string{"Down"}
	case tea.KeyLeft:
		return false, []string{"Left"}
	case tea.KeyRight:
		return false, []string{"Right"}
	case tea.KeyHome:
		return false, []string{"Home"}
	case tea.KeyEnd:
		return false, []string{"End"}
	}
	if s := k.String(); strings.HasPrefix(s, "ctrl+") && len(s) == len("ctrl+x") {
		return false, []string{"C-" + s[5:]}
	}
	return false, nil
}

// Grid returns the columns and rows used for a page with n tiles.
func Grid(n int) (cols, rows int) {
	switch {
	case n <= 1:
		return 1, 1
	case n == 2:
		return 2, 1
	default:
		return 2, 2
	}
}

var (
	accent    = lipgloss.Color("#7aa2f7")
	dim       = lipgloss.Color("#565f89")
	textColor = lipgloss.Color("#c0caf5")
	typingCol = lipgloss.Color("#e0af68")
)

// statusStyle matches the notification bar's colours and icons.
func statusStyle(status string) (lipgloss.Color, string) {
	switch status {
	case "running":
		return "#9ece6a", "●"
	case "waiting":
		return "#e0af68", "◐"
	case "error":
		return "#f7768e", "✕"
	case "stopped":
		return "#787fa0", "■"
	default:
		return "#787fa0", "○"
	}
}

func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	if len(m.sessions) == 0 {
		msg := "No sessions on the notification bar.\n\nesc close"
		if m.note != "" {
			msg = m.note + "\n\n" + msg
		}
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, msg)
	}
	page := m.sel / PageSize
	pages := (len(m.sessions) + PageSize - 1) / PageSize
	start := page * PageSize
	end := min(start+PageSize, len(m.sessions))
	cols, rows := Grid(end - start)

	header := lipgloss.NewStyle().Bold(true).Foreground(accent).Render(" agent-deck sessions")
	if pages > 1 {
		header += lipgloss.NewStyle().Foreground(dim).Render(fmt.Sprintf("   page %d/%d  (pgup/pgdn)", page+1, pages))
	}

	tileW, tileH := m.width/cols, (m.height-2)/rows
	rowViews := make([]string, 0, rows)
	for r := 0; r < rows; r++ {
		tiles := make([]string, 0, cols)
		for c := 0; c < cols; c++ {
			k := start + r*cols + c
			if k >= end {
				tiles = append(tiles, lipgloss.NewStyle().Width(tileW).Height(tileH).Render(""))
				continue
			}
			tiles = append(tiles, m.tile(k, tileW, tileH))
		}
		rowViews = append(rowViews, lipgloss.JoinHorizontal(lipgloss.Top, tiles...))
	}
	return lipgloss.JoinVertical(lipgloss.Left, append(append([]string{header}, rowViews...), m.footer())...)
}

func (m *Model) footer() string {
	key := lipgloss.NewStyle().Foreground(accent).Bold(true)
	desc := lipgloss.NewStyle().Foreground(dim)
	var out string
	if m.typing {
		out = lipgloss.NewStyle().Foreground(typingCol).Bold(true).Render(" TYPING") +
			desc.Render(" into "+m.sessions[m.sel].Title+": every key goes to the session · ") +
			key.Render("esc") + desc.Render(" stop typing")
	} else {
		parts := []string{
			key.Render("←↑↓→") + desc.Render(" select"),
			key.Render("enter") + desc.Render(" go to"),
			key.Render("y") + desc.Render(" accept"),
			key.Render("n") + desc.Render(" deny (esc)"),
			key.Render("⇧↑↓") + desc.Render(" choose"),
			key.Render("1-9") + desc.Render(" option"),
			key.Render("i") + desc.Render(" type"),
			key.Render("esc") + desc.Render(" close"),
		}
		out = " " + strings.Join(parts, desc.Render(" · "))
	}
	if m.note != "" {
		out += lipgloss.NewStyle().Foreground(lipgloss.Color("#f7768e")).Render("  " + m.note)
	}
	return ansi.Truncate(out, m.width, "")
}

func (m *Model) tile(k, w, h int) string {
	s := m.sessions[k]
	border, bc := lipgloss.RoundedBorder(), dim
	if k == m.sel {
		border, bc = lipgloss.ThickBorder(), accent
		if m.typing {
			bc = typingCol
		}
	}
	// Border takes two columns and rows, padding two columns, the title a row.
	innerW, innerH := w-4, h-3
	if innerW < 1 || innerH < 0 {
		return lipgloss.NewStyle().Width(w).Height(h).Render("")
	}
	color, icon := statusStyle(s.Status)
	title := lipgloss.NewStyle().Foreground(color).Render(icon) + " " +
		lipgloss.NewStyle().Bold(true).Foreground(textColor).Render(s.Title)
	if s.Status != "" {
		title += lipgloss.NewStyle().Foreground(color).Render(" · " + s.Status)
	}
	if s.TmuxName == m.origin {
		title += lipgloss.NewStyle().Foreground(dim).Render(" (current)")
	}
	lines := append([]string{ansi.Truncate(title, innerW, "…")}, PreviewLines(m.captures[s.TmuxName], innerW, innerH)...)
	return lipgloss.NewStyle().
		Border(border).BorderForeground(bc).
		Padding(0, 1).
		Width(w - 2).Height(h - 2).MaxHeight(h).
		Render(strings.Join(lines, "\n"))
}

// PreviewLines returns the bottom n lines of a pane capture, without the
// trailing blank rows, cropped to width w. Each line ends with an SGR reset
// so colours never bleed into the tile border.
func PreviewLines(capture string, w, n int) []string {
	if n <= 0 || capture == "" {
		return nil
	}
	lines := strings.Split(strings.TrimRight(capture, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]string, len(lines))
	for k, l := range lines {
		out[k] = ansi.Truncate(l, w, "") + "\x1b[0m"
	}
	return out
}
