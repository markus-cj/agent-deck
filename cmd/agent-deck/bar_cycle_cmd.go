package main

import (
	"fmt"
	"strings"

	"github.com/asheshgoplani/agent-deck/internal/tmux"
)

// handleBarCycle is `agent-deck bar-cycle prev|next <client>`, bound to
// Alt+, / Alt+. in the tmux root table. It runs inside the tmux server's
// run-shell, so plain `tmux` reaches the right server via $TMUX.
func handleBarCycle(args []string) {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("Usage: agent-deck bar-cycle prev|next <tmux-client>")
		fmt.Println("\nSwitches the client to the previous/next notification bar session (Alt+, / Alt+.).")
		return
	}
	if len(args) != 2 || (args[0] != "prev" && args[0] != "next") || args[1] == "" {
		return
	}
	step := 1
	if args[0] == "prev" {
		step = -1
	}
	client := args[1]
	order, err := tmux.ReadBarCycle()
	if err != nil {
		return
	}
	out, err := tmuxOut("display-message", "-p", "-c", client, "#{session_name}")
	if err != nil {
		return
	}
	target, ok := tmux.BarCycleTarget(order, strings.TrimSpace(string(out)), step)
	if !ok {
		return
	}
	_ = switchClientTo(client, target.SessionID, target.TmuxName)
}
