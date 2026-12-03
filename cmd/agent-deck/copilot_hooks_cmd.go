package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/asheshgoplani/agent-deck/internal/session"
)

func handleCopilotHooks(args []string) {
	if len(args) == 0 {
		printCopilotHooksUsage(os.Stderr)
		exitCLI(1)
	}
	if hooksHelpRequested(args) {
		printCopilotHooksUsage(os.Stdout)
		return
	}
	switch args[0] {
	case "help", "--help", "-h":
		printCopilotHooksUsage(os.Stdout)
	case "install":
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error locating agent-deck binary: %v\n", err)
			exitCLI(1)
		}
		changed, err := session.InjectCopilotHooks(exe)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error installing Copilot hooks: %v\n", err)
			exitCLI(1)
		}
		if changed {
			fmt.Println("Copilot hooks installed successfully.")
		} else {
			fmt.Println("Copilot hooks are already installed.")
		}
		fmt.Printf("Config: %s\n", session.CopilotHooksPath())
		fmt.Println("Running Copilot sessions pick the hooks up on restart (/restart).")
	case "uninstall":
		removed, err := session.RemoveCopilotHooks()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error removing Copilot hooks: %v\n", err)
			exitCLI(1)
		}
		if removed {
			fmt.Println("Copilot hooks removed successfully.")
		} else {
			fmt.Println("No agent-deck Copilot hooks found to remove.")
		}
	case "status":
		runCopilotHooksStatus(hooksStatusWantsJSON(args[1:]))
	default:
		fmt.Fprintf(os.Stderr, "Unknown copilot-hooks subcommand: %s\n", args[0])
		printCopilotHooksUsage(os.Stderr)
		exitCLI(1)
	}
}

func printCopilotHooksUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: agent-deck copilot-hooks <command>")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Manage GitHub Copilot CLI hook integration.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  install      Install agent-deck Copilot hooks")
	fmt.Fprintln(w, "  uninstall    Remove agent-deck Copilot hooks")
	fmt.Fprintln(w, "  status       Show Copilot hooks install status (--json for machine output)")
}

func runCopilotHooksStatus(asJSON bool) {
	installed := session.CheckCopilotHooksInstalled()
	path := session.CopilotHooksPath()
	if asJSON {
		printHooksStatusJSON(hooksStatusJSON{Kind: "copilot", State: simpleHooksState(installed), Config: path})
		return
	}
	if installed {
		fmt.Println("Status: INSTALLED")
		fmt.Printf("Config: %s\n", path)
		return
	}
	fmt.Println("Status: NOT INSTALLED")
	fmt.Println("Run 'agent-deck copilot-hooks install' to install.")
}

// copilotHookPayload is the PascalCase (snake_case fields) Copilot hook input.
type copilotHookPayload struct {
	HookEventName    string `json:"hook_event_name"`
	SessionID        string `json:"session_id"`
	Cwd              string `json:"cwd"`
	NotificationType string `json:"notification_type"`
	AgentID          string `json:"agent_id"`
}

// copilotHookStatus maps a Copilot hook event to an agent-deck hook status.
// "" means the event carries no status. Events fired inside a subagent never
// end or start the main turn, so only the tool-activity edges count there.
func copilotHookStatus(p copilotHookPayload) string {
	subagent := strings.TrimSpace(p.AgentID) != ""
	switch normalizeHookEventKey(p.HookEventName) {
	case "userpromptsubmit", "pretooluse", "posttooluse", "posttoolusefailure":
		return "running"
	case "notification":
		// PermissionRequest is deliberately unmapped: it also fires for
		// auto-approved requests, so it does not mean the user is needed.
		switch p.NotificationType {
		case "permission_prompt", "elicitation_dialog":
			return "waiting"
		}
	case "stop", "sessionstart", "sessionend":
		// sessionend is "waiting" too: /clear fires it while Copilot keeps
		// running, and a real exit then reads as a clean stop, not a crash.
		if !subagent {
			return "waiting"
		}
	}
	return ""
}

// handleCopilotHook is `agent-deck copilot-hook`, run by Copilot for each
// hook event. It only records status and never prints a decision, so
// Copilot's normal permission flow is untouched. Always exits quietly.
func handleCopilotHook() {
	receivedAt := time.Now()
	instanceID := os.Getenv("AGENTDECK_INSTANCE_ID")
	if instanceID == "" || !validInstanceID.MatchString(instanceID) || strings.Contains(instanceID, "..") {
		return
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxHookPayloadSize))
	if err != nil || len(data) == 0 {
		return
	}
	var p copilotHookPayload
	if json.Unmarshal(data, &p) != nil {
		return
	}
	status := copilotHookStatus(p)
	if status == "" {
		return
	}
	// Background subagents report tool use under their own session id; they
	// must not mark an idle session busy.
	if sid := strings.TrimSpace(p.SessionID); sid != "" && !session.IsCopilotMainSession(sid) {
		return
	}
	writeHookStatusFull(instanceID, status, strings.TrimSpace(p.SessionID), p.HookEventName, p.Cwd, "", "", doneScanResult{}, receivedAt, piRunInfo{}, "")
}
