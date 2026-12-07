package tmux

import (
	"strings"

	"al.essio.dev/pkg/shellescape"
)

// SwitcherKey opens the session switcher popup: a grid of live previews of
// the bar's sessions (`agent-deck switcher <client>`). Outside agent-deck
// sessions the key passes through to the pane.
const SwitcherKey = "M-o"

// switcherCommand is the run-shell command bound to SwitcherKey. display-popup
// does not expand formats in its command, so run-shell (which does) starts
// the popup with the client name already filled in. The client and session
// names are shell-quoted by the q: modifier and a literal '#' in the binary
// path is doubled.
func switcherCommand(exe string) string {
	q := strings.ReplaceAll(shellescape.Quote(exe), "#", "##")
	return "case #{q:session_name} in agentdeck_*) " +
		"tmux display-popup -c #{q:client_name} -E -B -w 100% -h 100% " + q + " switcher #{q:client_name} ;; " +
		"*) tmux send-keys -t #{q:pane_id} " + SwitcherKey + " ;; esac"
}

// BindSwitcherKey installs the root-table switcher binding.
func BindSwitcherKey(exe string) error {
	return runBoundedMutation(DefaultSocketName(), "bind-key", "-n", SwitcherKey, "run-shell", "-b", switcherCommand(exe))
}

// UnbindSwitcherKey removes the switcher binding.
func UnbindSwitcherKey() {
	_ = runBoundedMutation(DefaultSocketName(), "unbind-key", "-n", SwitcherKey)
}
