package tmux

import (
	"os"
	"path/filepath"
	"strings"

	"al.essio.dev/pkg/shellescape"
)

// Alt+, / Alt+. step through the notification bar's sessions. The TUI writes
// the cycle order to a file on every bar sync; the root-table bindings run
// `agent-deck bar-cycle prev|next <client>`, which picks the neighbour of the
// client's current session, writes the ack signal and switches the client.
// Session names never pass through a shell.

const (
	BarCyclePrevKey = "M-,"
	BarCycleNextKey = "M-."
)

// BarCycleEntry is one session in the cycle order. Status and Title feed the
// session switcher popup; the cycle keys only need the first two fields.
type BarCycleEntry struct {
	SessionID string
	TmuxName  string
	Status    string
	Title     string
}

// BarCyclePath is the file holding the cycle order, next to the ack signal.
func BarCyclePath() (string, error) {
	ack, err := GetAckSignalPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(ack), "bar-cycle"), nil
}

// WriteBarCycle atomically replaces the cycle order file.
func WriteBarCycle(entries []BarCycleEntry) error {
	path, err := BarCyclePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	for _, e := range entries {
		if e.SessionID == "" || e.TmuxName == "" || strings.ContainsAny(e.SessionID+e.TmuxName, "\t\n") {
			continue
		}
		title := strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return ' '
			}
			return r
		}, e.Title)
		status := strings.Map(func(r rune) rune {
			if r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, e.Status)
		b.WriteString(e.SessionID + "\t" + e.TmuxName + "\t" + status + "\t" + title + "\n")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ReadBarCycle reads the cycle order file.
func ReadBarCycle() ([]BarCycleEntry, error) {
	path, err := BarCyclePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []BarCycleEntry
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) < 2 || f[0] == "" || f[1] == "" {
			continue
		}
		e := BarCycleEntry{SessionID: f[0], TmuxName: f[1]}
		if len(f) > 2 {
			e.Status = f[2]
		}
		if len(f) > 3 {
			e.Title = f[3]
		}
		out = append(out, e)
	}
	return out, nil
}

// BarCycleTarget returns the entry before (step -1) or after (step +1) the
// current session, wrapping around. From a session not in the order, next
// is the first entry and prev the last.
func BarCycleTarget(order []BarCycleEntry, currentTmuxName string, step int) (BarCycleEntry, bool) {
	n := len(order)
	if n == 0 {
		return BarCycleEntry{}, false
	}
	for k, e := range order {
		if e.TmuxName == currentTmuxName {
			t := order[((k+step)%n+n)%n]
			return t, t.TmuxName != currentTmuxName
		}
	}
	if step < 0 {
		return order[n-1], true
	}
	return order[0], true
}

// barCycleCommand is the run-shell command bound to a cycle key. tmux expands
// formats in it, so a literal '#' in the binary path is doubled; the client
// name is shell-quoted by the q: modifier.
func barCycleCommand(exe, direction string) string {
	return strings.ReplaceAll(shellescape.Quote(exe), "#", "##") + " bar-cycle " + direction + " #{q:client_name}"
}

// BindBarCycleKeys installs the root-table Alt+, / Alt+. bindings.
func BindBarCycleKeys(exe string) error {
	socket := DefaultSocketName()
	if err := runBoundedMutation(socket, "bind-key", "-n", BarCyclePrevKey, "run-shell", barCycleCommand(exe, "prev")); err != nil {
		return err
	}
	return runBoundedMutation(socket, "bind-key", "-n", BarCycleNextKey, "run-shell", barCycleCommand(exe, "next"))
}

// UnbindBarCycleKeys removes the cycle bindings.
func UnbindBarCycleKeys() {
	socket := DefaultSocketName()
	_ = runBoundedMutation(socket, "unbind-key", "-n", BarCyclePrevKey)
	_ = runBoundedMutation(socket, "unbind-key", "-n", BarCycleNextKey)
}
