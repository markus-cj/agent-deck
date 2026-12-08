package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/asheshgoplani/agent-deck/internal/switcher"
	"github.com/asheshgoplani/agent-deck/internal/tmux"
)

// handleSwitcher is `agent-deck switcher <client>`, the Alt+O popup. It runs
// inside a tmux display-popup, so plain `tmux` reaches the right server via
// $TMUX.
func handleSwitcher(args []string) {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("Usage: agent-deck switcher <tmux-client>")
		fmt.Println("\nOpens the session switcher (bound to Alt+O inside tmux).")
		return
	}
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "Usage: agent-deck switcher <tmux-client>")
		os.Exit(2)
	}
	m := switcher.New(tmuxSwitcherBackend{client: args[0]})
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// tmuxOut runs a tmux command on the default server under the package's poll
// deadline, folding stderr into the error.
func tmuxOut(args ...string) ([]byte, error) {
	out, err := tmux.OutputBounded("", args...)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		err = fmt.Errorf("%s: %s", args[0], strings.TrimSpace(string(exitErr.Stderr)))
	}
	return out, err
}

type tmuxSwitcherBackend struct{ client string }

// exactPane targets the active pane of exactly this session (no prefix match).
func exactPane(name string) string { return "=" + name + ":" }

func (b tmuxSwitcherBackend) Sessions() ([]switcher.Session, string, error) {
	order, err := tmux.ReadBarCycle()
	if err != nil && !os.IsNotExist(err) {
		return nil, "", err
	}
	out, err := tmuxOut("list-sessions", "-F", "#{session_name}")
	if err != nil {
		return nil, "", fmt.Errorf("list sessions: %w", err)
	}
	live := map[string]bool{}
	for _, n := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		live[n] = true
	}
	origin := ""
	if o, err := tmuxOut("display-message", "-p", "-c", b.client, "#{session_name}"); err == nil {
		origin = strings.TrimSpace(string(o))
	}
	sessions := make([]switcher.Session, 0, len(order))
	for _, e := range order {
		if !live[e.TmuxName] {
			continue
		}
		title := e.Title
		if title == "" {
			title = e.TmuxName
		}
		sessions = append(sessions, switcher.Session{ID: e.SessionID, TmuxName: e.TmuxName, Status: e.Status, Title: title})
	}
	return sessions, origin, nil
}

func (b tmuxSwitcherBackend) Capture(name string) (string, error) {
	out, err := tmuxOut("capture-pane", "-p", "-e", "-t", exactPane(name))
	return string(out), err
}

func (b tmuxSwitcherBackend) SendKeys(name string, literal bool, keys ...string) error {
	args := []string{"send-keys", "-t", exactPane(name)}
	if literal {
		args = append(args, "-l", "--")
	}
	_, err := tmuxOut(append(args, keys...)...)
	return err
}

func (b tmuxSwitcherBackend) Switch(s switcher.Session) error {
	return switchClientTo(b.client, s.ID, s.TmuxName)
}

// switchClientTo moves a client to a bar session and marks it seen exactly
// like the prefix 1-6 keys do. Shared by bar-cycle and the switcher.
func switchClientTo(client, sessionID, tmuxName string) error {
	_ = tmux.WriteAckSignal(sessionID)
	_, err := tmuxOut("switch-client", "-c", client, "-t", "="+tmuxName)
	return err
}
