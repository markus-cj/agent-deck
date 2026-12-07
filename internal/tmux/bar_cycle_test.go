package tmux

import (
	"strings"
	"testing"
)

func TestBarCycleTarget(t *testing.T) {
	order := []BarCycleEntry{{SessionID: "a", TmuxName: "ad_a"}, {SessionID: "b", TmuxName: "ad_b"}, {SessionID: "c", TmuxName: "ad_c"}}
	cases := []struct {
		cur  string
		step int
		want string
	}{
		{"ad_b", 1, "ad_c"},
		{"ad_c", 1, "ad_a"},
		{"ad_a", -1, "ad_c"},
		{"ad_b", -1, "ad_a"},
		{"elsewhere", 1, "ad_a"},
		{"elsewhere", -1, "ad_c"},
	}
	for _, c := range cases {
		got, ok := BarCycleTarget(order, c.cur, c.step)
		if !ok || got.TmuxName != c.want {
			t.Errorf("from %s step %d = %v/%v, want %s", c.cur, c.step, got.TmuxName, ok, c.want)
		}
	}
	if _, ok := BarCycleTarget(order[:1], "ad_a", 1); ok {
		t.Error("a lone current session has nowhere to go")
	}
}

func TestBarCycleCommandKeepsPathLiteral(t *testing.T) {
	got := barCycleCommand("/opt/a#b/agent-deck", "next")
	if want := "'/opt/a##b/agent-deck' bar-cycle next #{q:client_name}"; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestBarCycleFileRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	in := []BarCycleEntry{
		{SessionID: "a", TmuxName: "ad_a", Status: "waiting", Title: "fix\tthe bar"},
		{SessionID: "b", TmuxName: "ad_b"},
	}
	if err := WriteBarCycle(in); err != nil {
		t.Fatal(err)
	}
	got, err := ReadBarCycle()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Status != "waiting" || got[0].Title != "fix the bar" || got[1].TmuxName != "ad_b" || got[1].Title != "" {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestSwitcherCommandOpensPopupOnlyInAgentDeckSessions(t *testing.T) {
	got := switcherCommand("/opt/a#b/agent-deck")
	for _, want := range []string{
		"case #{q:session_name} in agentdeck_*)",
		"display-popup -c #{q:client_name} -E -B -w 100% -h 100% '/opt/a##b/agent-deck' switcher #{q:client_name}",
		"*) tmux send-keys -t #{q:pane_id} M-o",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("command %q lacks %q", got, want)
		}
	}
}
