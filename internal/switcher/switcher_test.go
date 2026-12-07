package switcher

import (
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

type fakeBackend struct {
	sessions []Session
	origin   string
	sent     [][]string
	switched []string
}

func (f *fakeBackend) Sessions() ([]Session, string, error) { return f.sessions, f.origin, nil }
func (f *fakeBackend) Capture(name string) (string, error) {
	return "line of " + name + "\n\n", nil
}
func (f *fakeBackend) SendKeys(name string, literal bool, keys ...string) error {
	mode := "key"
	if literal {
		mode = "lit"
	}
	f.sent = append(f.sent, append([]string{name, mode}, keys...))
	return nil
}
func (f *fakeBackend) Switch(s Session) error {
	f.switched = append(f.switched, s.TmuxName)
	return nil
}

func newFake() *fakeBackend {
	return &fakeBackend{
		sessions: []Session{{ID: "1", TmuxName: "a", Title: "A"}, {ID: "2", TmuxName: "b", Title: "B", Status: "waiting"}, {ID: "3", TmuxName: "c", Title: "C"}},
		origin:   "a",
	}
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEscape}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "shift+up":
		return tea.KeyMsg{Type: tea.KeyShiftUp}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestMove(t *testing.T) {
	cases := []struct {
		sel, n int
		key    string
		want   int
	}{
		{0, 3, "right", 1}, {2, 3, "right", 0}, {0, 3, "left", 2},
		{0, 6, "down", 2}, {2, 6, "down", 4}, {4, 6, "down", 4}, {1, 6, "up", 1},
		{1, 6, "pgdown", 4}, {5, 6, "pgup", 0}, {4, 6, "pgdown", 5},
	}
	for _, c := range cases {
		if got, ok := Move(c.sel, c.n, c.key); !ok || got != c.want {
			t.Errorf("Move(%d,%d,%s) = %d,%v want %d", c.sel, c.n, c.key, got, ok, c.want)
		}
	}
	if _, ok := Move(0, 3, "x"); ok {
		t.Error("x is not a navigation key")
	}
}

func TestPreviewLinesKeepsBottomAndResets(t *testing.T) {
	got := PreviewLines("one\ntwo\n\x1b[31mthree is long\n  \n\n", 5, 2)
	want := []string{"two\x1b[0m", "\x1b[31mthree\x1b[0m"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PreviewLines = %q, want %q", got, want)
	}
}

func TestStartsOnFirstOtherSession(t *testing.T) {
	m := New(newFake())
	if m.sel != 1 {
		t.Fatalf("sel = %d, want 1 (first session that is not the current one)", m.sel)
	}
	if !strings.Contains(m.captures["b"], "line of b") {
		t.Fatalf("first page not captured: %v", m.captures)
	}
}

func TestQuickRepliesGoToSelectedSession(t *testing.T) {
	f := newFake()
	m := New(f)
	m.handleKey(key("y"))
	m.handleKey(key("n"))
	m.handleKey(key("shift+up"))
	m.handleKey(key("2"))
	want := [][]string{{"b", "key", "Enter"}, {"b", "key", "Escape"}, {"b", "key", "Up"}, {"b", "lit", "2"}}
	if !reflect.DeepEqual(f.sent, want) {
		t.Fatalf("sent %v, want %v", f.sent, want)
	}
	if len(f.switched) != 0 {
		t.Fatal("quick replies must not switch the client")
	}
}

func TestTypeModeForwardsUntilEsc(t *testing.T) {
	f := newFake()
	m := New(f)
	m.handleKey(key("i"))
	m.handleKey(key("q"))
	m.handleKey(key("enter"))
	if cmd := m.handleKey(key("esc")); cmd != nil || m.typing {
		t.Fatal("esc leaves type mode without closing the popup")
	}
	want := [][]string{{"b", "lit", "q"}, {"b", "key", "Enter"}}
	if !reflect.DeepEqual(f.sent, want) || len(f.switched) != 0 {
		t.Fatalf("sent %v switched %v, want %v and no switch", f.sent, f.switched, want)
	}
}

func TestEnterSwitchesExceptToCurrent(t *testing.T) {
	f := newFake()
	m := New(f)
	if cmd := m.handleKey(key("enter")); cmd == nil || !reflect.DeepEqual(f.switched, []string{"b"}) {
		t.Fatalf("enter should switch to b and quit, switched %v", f.switched)
	}
	f.switched = nil
	m.sel = 0
	if cmd := m.handleKey(key("enter")); cmd == nil || len(f.switched) != 0 {
		t.Fatalf("enter on the current session only closes, switched %v", f.switched)
	}
}

func TestViewShowsTitlesAndPage(t *testing.T) {
	f := newFake()
	for _, n := range []string{"d", "e"} {
		f.sessions = append(f.sessions, Session{ID: n, TmuxName: n, Title: strings.ToUpper(n)})
	}
	m := New(f)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	v := m.View()
	for _, want := range []string{"A", "B · waiting", "(current)", "page 1/2", "line of b"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q", want)
		}
	}
	if lines := strings.Count(v, "\n") + 1; lines != 40 {
		t.Errorf("view is %d lines, want exactly the popup height 40", lines)
	}
}
