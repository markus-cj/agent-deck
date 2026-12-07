package main

import (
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
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "usage: agent-deck switcher <tmux-client>")
		os.Exit(2)
	}
	m := switcher.New(tmuxSwitcherBackend{client: args[0]})
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type tmuxSwitcherBackend struct{ client string }

// exactPane targets the active pane of exactly this session (no prefix match).
func exactPane(name string) string { return "=" + name + ":" }

func (b tmuxSwitcherBackend) Sessions() ([]switcher.Session, string, error) {
	order, err := tmux.ReadBarCycle()
	if err != nil && !os.IsNotExist(err) {
		return nil, "", err
	}
	out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return nil, "", fmt.Errorf("list sessions: %w", err)
	}
	live := map[string]bool{}
	for _, n := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		live[n] = true
	}
	origin := ""
	if o, err := exec.Command("tmux", "display-message", "-p", "-c", b.client, "#{session_name}").Output(); err == nil {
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
	out, err := exec.Command("tmux", "capture-pane", "-p", "-e", "-t", exactPane(name)).Output()
	return string(out), err
}

func (b tmuxSwitcherBackend) SendKeys(name string, literal bool, keys ...string) error {
	args := []string{"send-keys", "-t", exactPane(name)}
	if literal {
		args = append(args, "-l", "--")
	}
	if out, err := exec.Command("tmux", append(args, keys...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("send-keys: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (b tmuxSwitcherBackend) Switch(s switcher.Session) error {
	return switchClientTo(b.client, s.ID, s.TmuxName)
}

// switchClientTo moves a client to a bar session and marks it seen exactly
// like the prefix 1-6 keys do. Shared by bar-cycle and the switcher.
func switchClientTo(client, sessionID, tmuxName string) error {
	_ = tmux.WriteAckSignal(sessionID)
	if out, err := exec.Command("tmux", "switch-client", "-c", client, "-t", "="+tmuxName).CombinedOutput(); err != nil {
		return fmt.Errorf("switch-client: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
