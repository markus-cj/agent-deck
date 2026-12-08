package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var copilotEvT0 = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// ev builds one events.jsonl line in Copilot's compact shape.
func ev(typ string, sec float64, agentID, data string) string {
	ts := copilotEvT0.Add(time.Duration(sec * float64(time.Second))).Format(time.RFC3339Nano)
	agent := ""
	if agentID != "" {
		agent = fmt.Sprintf(`,"agentId":%q`, agentID)
	}
	if data == "" {
		data = "{}"
	}
	return fmt.Sprintf(`{"type":%q,"data":%s%s,"id":"x","timestamp":%q,"parentId":null}`, typ, data, agent, ts) + "\n"
}

func runMachine(lines ...string) *copilotEventsMachine {
	m := &copilotEventsMachine{}
	m.feed([]byte(strings.Join(lines, "")))
	return m
}

const withTool = `{"content":"","toolRequests":[{"toolCallId":"t1","name":"bash"}]}`
const noTool = `{"content":"done","toolRequests":[]}`

func TestCopilotEventsMachine_TurnLifecycle(t *testing.T) {
	now := copilotEvT0.Add(time.Hour)
	start := []string{
		ev("session.start", 0, "", ""),
		ev("user.message", 1, "", ""),
		ev("assistant.turn_start", 1.1, "", ""),
		ev("assistant.message", 2, "", withTool),
		ev("assistant.turn_end", 3, "", ""),
	}
	if got := runMachine(start...).snapshot(now).State; got != copilotStateRunning {
		t.Fatalf("turn_end after a tool-calling message = %q, want running", got)
	}
	done := append(append([]string{}, start...),
		ev("assistant.turn_start", 3.001, "", ""),
		ev("assistant.message", 4, "", noTool),
		ev("assistant.turn_end", 5, "", ""))
	snap := runMachine(done...).snapshot(now)
	if snap.State != copilotStateIdle || !snap.Since.Equal(copilotEvT0.Add(5*time.Second)) {
		t.Fatalf("final turn_end = %+v, want idle since t+5s", snap)
	}
	shut := append(done, ev("session.shutdown", 6, "", ""))
	if got := runMachine(shut...).snapshot(now).State; got != copilotStateExited {
		t.Fatalf("after shutdown = %q, want exited", got)
	}
}

// Esc fires no hook; the log records it, so the session must leave running.
func TestCopilotEventsMachine_AbortEndsTurn(t *testing.T) {
	m := runMachine(
		ev("user.message", 1, "", ""),
		ev("assistant.turn_start", 1, "", ""),
		ev("assistant.message", 2, "", withTool),
		ev("permission.requested", 2.1, "", `{"requestId":"r1"}`),
		ev("abort", 9, "", `{"reason":"user_initiated"}`),
	)
	if got := m.snapshot(copilotEvT0.Add(time.Minute)).State; got != copilotStateIdle {
		t.Fatalf("after abort = %q, want idle (pending dialog dismissed)", got)
	}
}

// A background subagent working after the main turn ended does not make the
// session busy, but its permission dialog does need the user.
func TestCopilotEventsMachine_BackgroundSubagent(t *testing.T) {
	base := []string{
		ev("user.message", 1, "", ""),
		ev("assistant.turn_start", 1, "", ""),
		ev("assistant.message", 2, "", noTool),
		ev("assistant.turn_end", 3, "", ""),
		ev("assistant.turn_start", 4, "sub1", ""),
		ev("assistant.message", 5, "sub1", withTool),
		ev("tool.execution_start", 5, "sub1", `{"toolCallId":"s1","toolName":"bash"}`),
	}
	now := copilotEvT0.Add(time.Minute)
	if got := runMachine(base...).snapshot(now).State; got != copilotStateIdle {
		t.Fatalf("main idle with a busy subagent = %q, want idle", got)
	}
	ask := append(base, ev("permission.requested", 6, "sub1", `{"requestId":"r2"}`))
	if got := runMachine(ask...).snapshot(now).State; got != copilotStateDialog {
		t.Fatalf("subagent permission prompt = %q, want dialog", got)
	}
	subAbort := append(ask, ev("abort", 7, "sub1", ""))
	if got := runMachine(subAbort...).snapshot(now).State; got != copilotStateIdle {
		t.Fatalf("subagent abort = %q, want its dialog cleared", got)
	}
}

func TestCopilotEventsMachine_PermissionDialogs(t *testing.T) {
	running := []string{
		ev("user.message", 1, "", ""),
		ev("assistant.turn_start", 1, "", ""),
		ev("assistant.message", 2, "", withTool),
	}
	auto := append(append([]string{}, running...),
		ev("permission.requested", 10, "", `{"requestId":"r1"}`),
		ev("permission.completed", 10.005, "", `{"requestId":"r1","result":{"kind":"approved"},"decisionSource":"assisted_approval"}`))
	if got := runMachine(auto...).snapshot(copilotEvT0.Add(time.Minute)).State; got != copilotStateRunning {
		t.Fatalf("auto-approved permission = %q, want running", got)
	}
	open := append(append([]string{}, running...), ev("permission.requested", 10, "", `{"requestId":"r1"}`))
	m := runMachine(open...)
	if got := m.snapshot(copilotEvT0.Add(10*time.Second + 100*time.Millisecond)).State; got != copilotStateRunning {
		t.Fatalf("permission inside the grace window = %q, want running", got)
	}
	snap := m.snapshot(copilotEvT0.Add(12 * time.Second))
	if snap.State != copilotStateDialog || !snap.Since.Equal(copilotEvT0.Add(10*time.Second)) {
		t.Fatalf("open permission dialog = %+v, want dialog since t+10s", snap)
	}
	answered := append(open, ev("permission.completed", 20, "", `{"requestId":"r1","decisionSource":"human_response"}`))
	if got := runMachine(answered...).snapshot(copilotEvT0.Add(time.Minute)).State; got != copilotStateRunning {
		t.Fatalf("answered permission = %q, want running", got)
	}
}

func TestCopilotEventsMachine_AskUserIsADialogImmediately(t *testing.T) {
	lines := []string{
		ev("user.message", 1, "", ""),
		ev("assistant.turn_start", 1, "", ""),
		ev("assistant.message", 2, "", withTool),
		ev("tool.execution_start", 2, "", `{"toolCallId":"a1","toolName":"ask_user"}`),
	}
	if got := runMachine(lines...).snapshot(copilotEvT0.Add(2 * time.Second)).State; got != copilotStateDialog {
		t.Fatalf("open ask_user = %q, want dialog", got)
	}
	lines = append(lines, ev("human_response.recorded", 30, "", `{"requestId":"q1","toolCallId":"a1"}`))
	if got := runMachine(lines...).snapshot(copilotEvT0.Add(time.Minute)).State; got != copilotStateRunning {
		t.Fatalf("answered ask_user = %q, want running", got)
	}
}

func writeCopilotEvents(t *testing.T, sessionID string, content string, appendMode bool) string {
	t.Helper()
	path := copilotEventsPath(sessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appendMode {
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCopilotEventsTracker_IncrementalTailAndPartialLines(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	sid := "11111111-2222-3333-4444-555555555555"
	now := copilotEvT0.Add(time.Hour)
	writeCopilotEvents(t, sid, ev("session.start", 0, "", "")+ev("user.message", 1, "", ""), false)
	if got := copilotEventsState(sid, now).State; got != copilotStateRunning {
		t.Fatalf("initial = %q, want running", got)
	}
	end := ev("assistant.message", 2, "", noTool) + ev("assistant.turn_end", 3, "", "")
	// A line written in two pieces is applied only once it is complete.
	writeCopilotEvents(t, sid, end[:len(end)-20], true)
	if got := copilotEventsState(sid, now).State; got != copilotStateRunning {
		t.Fatalf("half-written turn_end = %q, want running", got)
	}
	writeCopilotEvents(t, sid, end[len(end)-20:], true)
	if got := copilotEventsState(sid, now).State; got != copilotStateIdle {
		t.Fatalf("completed turn_end = %q, want idle", got)
	}
}

// The bootstrap window grows past subagent output to find the main turn.
func TestCopilotEventsTracker_BootstrapFindsMainMarkerBehindSubagentOutput(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	sid := "22222222-2222-3333-4444-555555555555"
	var b strings.Builder
	b.WriteString(ev("user.message", 1, "", ""))
	b.WriteString(ev("assistant.turn_start", 1, "", ""))
	filler := fmt.Sprintf(`{"toolCallId":"s","content":%q}`, strings.Repeat("x", 4000))
	for i := 0; b.Len() < 3*copilotEventsInitialWindow; i++ {
		b.WriteString(ev("tool.execution_complete", 2, "sub1", filler))
	}
	writeCopilotEvents(t, sid, b.String(), false)
	if got := copilotEventsState(sid, copilotEvT0.Add(time.Hour)).State; got != copilotStateRunning {
		t.Fatalf("main turn behind subagent output = %q, want running", got)
	}
}

func TestCopilotEventsState_MissingLogIsUnknown(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	if got := copilotEventsState("33333333-2222-3333-4444-555555555555", time.Now()).State; got != copilotStateUnknown {
		t.Fatalf("missing log = %q, want unknown", got)
	}
	if got := copilotEventsState("../etc", time.Now()).State; got != copilotStateUnknown {
		t.Fatalf("path-like id = %q, want unknown", got)
	}
}

// A pane that died is classified by what Copilot was doing: an interrupted
// turn or an unanswered dialog is an error, a finished turn a clean stop.
func TestCopilotTerminalHookStatus_ClassifiesDeadPaneFromLog(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	turn := ev("user.message", 1, "", "") + ev("assistant.turn_start", 1, "", "") + ev("assistant.message", 2, "", withTool)
	cases := []struct {
		name, log string
		want      Status
	}{
		{"idle at prompt", turn + ev("assistant.turn_start", 3, "", "") + ev("assistant.message", 4, "", noTool) + ev("assistant.turn_end", 5, "", ""), StatusStopped},
		{"mid turn", turn, StatusInterrupted},
		{"on permission dialog", turn + ev("permission.requested", 3, "", `{"requestId":"r"}`), StatusInterrupted},
		{"clean exit", turn + ev("abort", 3, "", "") + ev("session.shutdown", 4, "", ""), StatusStopped},
	}
	for n, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sid := fmt.Sprintf("44444444-2222-3333-4444-%012d", n)
			writeCopilotEvents(t, sid, c.log, false)
			// The hook record says the opposite, so the log must decide.
			fallback := "waiting"
			if c.want == StatusStopped {
				fallback = "running"
			}
			hs := copilotTerminalHookStatus("copilot", sid, fallback)
			if got, _ := classifyTerminatedPane(0, false, "copilot", hs, ""); got != c.want {
				t.Fatalf("dead pane = %s (hook status %q), want %s", got, hs, c.want)
			}
		})
	}
	if got := copilotTerminalHookStatus("claude", "x", "running"); got != "running" {
		t.Fatalf("non-copilot tool must keep its hook status, got %q", got)
	}
}

func TestIsCopilotMainSession(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	main := "55555555-2222-3333-4444-555555555555"
	if err := os.MkdirAll(filepath.Join(getCopilotSessionStateDir(), main), 0o700); err != nil {
		t.Fatal(err)
	}
	if !IsCopilotMainSession(main) {
		t.Fatal("session with a state dir must count as main")
	}
	if IsCopilotMainSession("66666666-2222-3333-4444-555555555555") {
		t.Fatal("subagent id (no state dir) must not count as main")
	}
	if IsCopilotMainSession("..") {
		t.Fatal("path-like id must be rejected")
	}
}

// Sessions started before the binding was persisted adopt the first
// verified main-session id; a subagent id is never adopted.
func TestCopilotHookAdoptsMainSessionWhenUnbound(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	main := "77777777-2222-3333-4444-555555555555"
	if err := os.MkdirAll(filepath.Join(getCopilotSessionStateDir(), main), 0o700); err != nil {
		t.Fatal(err)
	}
	inst := NewInstanceWithTool("copilot-adopt", t.TempDir(), "copilot")
	inst.UpdateHookStatus(&HookStatus{Status: "running", SessionID: "88888888-2222-3333-4444-555555555555", Event: "PostToolUse", UpdatedAt: time.Now()})
	if inst.CopilotSessionID != "" {
		t.Fatalf("adopted subagent id %q", inst.CopilotSessionID)
	}
	inst.UpdateHookStatus(&HookStatus{Status: "running", SessionID: main, Event: "PostToolUse", UpdatedAt: time.Now()})
	if inst.CopilotSessionID != main {
		t.Fatalf("CopilotSessionID = %q, want adopted %q", inst.CopilotSessionID, main)
	}
}

// An instance whose Copilot session id was never persisted resumes the
// session its hook anchor recorded instead of starting a new conversation.
func TestBuildCopilotCommandRecoversSessionFromHookAnchor(t *testing.T) {
	t.Setenv("COPILOT_CONFIG_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	sid := "99999999-2222-3333-4444-555555555555"
	writeCopilotEvents(t, sid, strings.Repeat(ev("assistant.message", 1, "", noTool), 100), false)
	inst := NewInstanceWithTool("copilot-anchor", t.TempDir(), "copilot")
	WriteHookSessionAnchor(inst.ID, sid)
	if cmd := buildCopilotCommand(inst); !strings.Contains(cmd, "--resume "+sid) {
		t.Fatalf("command = %q, want --resume %s", cmd, sid)
	}
	if inst.CopilotSessionID != sid {
		t.Fatalf("CopilotSessionID = %q, want %s", inst.CopilotSessionID, sid)
	}
}
