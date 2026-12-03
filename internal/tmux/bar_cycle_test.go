package tmux

import "testing"

func TestBarCycleTarget(t *testing.T) {
	order := []BarCycleEntry{{"a", "ad_a"}, {"b", "ad_b"}, {"c", "ad_c"}}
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
