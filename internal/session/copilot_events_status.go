// Copilot status from the CLI's own session log.
//
// Copilot CLI appends every session event to
// ~/.copilot/session-state/<id>/events.jsonl (the log `copilot --resume`
// replays). Unlike hooks, it is one ordered stream that records every edge
// agent-deck needs: an Esc abort (no hook fires), whether a permission check
// was answered by a human or auto-approved (both fire the same hooks), and
// which agent an event belongs to (subagent tool hooks carry no agent id).
// It is also on disk, so after a reboot the last state of a killed session
// can still be read. State is derived by a small state machine over the
// typed events, kept in memory per file and advanced by reading only the
// bytes appended since the previous poll.
package session

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/asheshgoplani/agent-deck/internal/tmux"
)

const (
	copilotStateUnknown = ""
	copilotStateRunning = "running"
	copilotStateDialog  = "dialog"
	copilotStateIdle    = "idle"
	copilotStateExited  = "exited"
)

// copilotPermissionDialogGrace filters auto-approvals: an assisted approval
// writes permission.requested and permission.completed a few ms apart, a
// human dialog stays open for seconds.
const copilotPermissionDialogGrace = 750 * time.Millisecond

// Bootstrap reads the end of an existing log, growing the window until it
// holds a main-agent turn marker. Usually the first window is enough; the
// cap bounds the cost for a main turn buried under subagent output.
const (
	copilotEventsInitialWindow = 64 << 10
	copilotEventsMaxWindow     = 8 << 20
)

// copilotHumanInputTools block on the user until a human_response arrives.
var copilotHumanInputTools = map[string]bool{"ask_user": true, "exit_plan_mode": true}

type copilotEventsSnapshot struct {
	State string
	// Since is when the current state began (event time).
	Since time.Time
	// LastEventAt is the timestamp of the newest event read.
	LastEventAt time.Time
}

type copilotPendingInput struct {
	agentID    string
	at         time.Time
	permission bool
}

type copilotEventsMachine struct {
	known       bool
	running     bool
	exited      bool
	turnHadTool bool
	phaseAt     time.Time
	lastEventAt time.Time
	pending     map[string]copilotPendingInput
}

type copilotEvent struct {
	Type      string    `json:"type"`
	AgentID   string    `json:"agentId"`
	Timestamp time.Time `json:"timestamp"`
	Data      struct {
		RequestID    string          `json:"requestId"`
		ToolCallID   string          `json:"toolCallId"`
		ToolName     string          `json:"toolName"`
		ToolRequests json.RawMessage `json:"toolRequests"`
	} `json:"data"`
}

var copilotRelevantEvents = map[string]bool{
	"session.start": true, "session.resume": true, "session.shutdown": true,
	"session.error": true, "user.message": true, "abort": true,
	"assistant.turn_start": true, "assistant.turn_end": true, "assistant.message": true,
	"permission.requested": true, "permission.completed": true,
	"tool.execution_start": true, "tool.execution_complete": true,
	"human_response.recorded": true,
}

// copilotEventType reads the type without decoding the line. Copilot writes
// compact JSON with "type" first; anything else falls back to a decode.
func copilotEventType(line []byte) string {
	const prefix = `{"type":"`
	if bytes.HasPrefix(line, []byte(prefix)) {
		rest := line[len(prefix):]
		if end := bytes.IndexByte(rest, '"'); end >= 0 {
			return string(rest[:end])
		}
	}
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &head) != nil {
		return ""
	}
	return head.Type
}

func (m *copilotEventsMachine) clearPending(agentID string, all bool) {
	for k, p := range m.pending {
		if all || p.agentID == agentID {
			delete(m.pending, k)
		}
	}
}

func (m *copilotEventsMachine) apply(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || !copilotRelevantEvents[copilotEventType(line)] {
		return
	}
	var e copilotEvent
	if json.Unmarshal(line, &e) != nil {
		return
	}
	if m.pending == nil {
		m.pending = map[string]copilotPendingInput{}
	}
	if !e.Timestamp.IsZero() {
		m.lastEventAt = e.Timestamp
	}
	main := e.AgentID == ""
	setPhase := func(running bool) {
		m.known, m.exited = true, false
		if m.running != running || m.phaseAt.IsZero() {
			m.phaseAt = e.Timestamp
		}
		m.running = running
	}
	switch e.Type {
	case "session.start", "session.resume":
		m.clearPending("", true)
		setPhase(false)
	case "session.shutdown":
		m.clearPending("", true)
		m.known, m.running, m.exited = true, false, true
		m.phaseAt = e.Timestamp
	case "user.message":
		if main {
			setPhase(true)
		}
	case "assistant.turn_start":
		if main {
			m.turnHadTool = false
			setPhase(true)
		}
	case "assistant.message":
		if main {
			r := bytes.TrimSpace(e.Data.ToolRequests)
			m.turnHadTool = len(r) > 0 && !bytes.Equal(r, []byte("null")) && !bytes.Equal(r, []byte("[]"))
		}
	case "assistant.turn_end":
		// The final turn of an interaction ends on a message without tool
		// requests; a tool-calling turn is followed by the next turn_start.
		if main {
			setPhase(m.turnHadTool)
		}
	case "abort":
		m.clearPending(e.AgentID, main)
		if main {
			setPhase(false)
		}
	case "session.error":
		if main {
			setPhase(false)
		}
	case "permission.requested":
		if e.Data.RequestID != "" {
			m.pending[e.Data.RequestID] = copilotPendingInput{agentID: e.AgentID, at: e.Timestamp, permission: true}
		}
	case "permission.completed":
		delete(m.pending, e.Data.RequestID)
	case "tool.execution_start":
		if copilotHumanInputTools[e.Data.ToolName] && e.Data.ToolCallID != "" {
			m.pending[e.Data.ToolCallID] = copilotPendingInput{agentID: e.AgentID, at: e.Timestamp}
		}
	case "tool.execution_complete":
		delete(m.pending, e.Data.ToolCallID)
	case "human_response.recorded":
		delete(m.pending, e.Data.ToolCallID)
		delete(m.pending, e.Data.RequestID)
	}
}

func (m *copilotEventsMachine) snapshot(now time.Time) copilotEventsSnapshot {
	s := copilotEventsSnapshot{LastEventAt: m.lastEventAt}
	var dialogAt time.Time
	for _, p := range m.pending {
		if p.permission && now.Sub(p.at) < copilotPermissionDialogGrace {
			continue
		}
		if dialogAt.IsZero() || p.at.Before(dialogAt) {
			dialogAt = p.at
		}
	}
	switch {
	case !dialogAt.IsZero() && !m.exited:
		s.State, s.Since = copilotStateDialog, dialogAt
	case !m.known:
		s.State = copilotStateUnknown
	case m.exited:
		s.State, s.Since = copilotStateExited, m.phaseAt
	case m.running:
		s.State, s.Since = copilotStateRunning, m.phaseAt
	default:
		s.State, s.Since = copilotStateIdle, m.phaseAt
	}
	return s
}

// feed applies every complete line in data; it returns the trailing partial line.
func (m *copilotEventsMachine) feed(data []byte) []byte {
	for {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			return data
		}
		m.apply(data[:nl])
		data = data[nl+1:]
	}
}

type copilotEventsTracker struct {
	mu      sync.Mutex
	path    string
	offset  int64
	ino     os.FileInfo
	partial []byte
	m       copilotEventsMachine
}

var copilotEventsTrackers = struct {
	sync.Mutex
	byPath map[string]*copilotEventsTracker
}{byPath: map[string]*copilotEventsTracker{}}

func copilotEventsPath(sessionID string) string {
	return filepath.Join(getCopilotSessionStateDir(), sessionID, "events.jsonl")
}

// copilotEventsState returns the derived state of a Copilot session, or an
// unknown state when the log is missing or holds no recognizable events.
func copilotEventsState(sessionID string, now time.Time) copilotEventsSnapshot {
	if sessionID == "" || !validCopilotSessionID(sessionID) {
		return copilotEventsSnapshot{}
	}
	path := copilotEventsPath(sessionID)
	copilotEventsTrackers.Lock()
	t := copilotEventsTrackers.byPath[path]
	if t == nil {
		t = &copilotEventsTracker{path: path}
		copilotEventsTrackers.byPath[path] = t
	}
	copilotEventsTrackers.Unlock()
	return t.poll(now)
}

// IsCopilotMainSession reports whether id names a top-level Copilot session.
// Subagents report their own session id in hooks but never get a
// session-state directory, so the directory is what tells them apart.
func IsCopilotMainSession(id string) bool {
	if !validCopilotSessionID(id) {
		return false
	}
	st, err := os.Stat(filepath.Join(getCopilotSessionStateDir(), id))
	return err == nil && st.IsDir()
}

func validCopilotSessionID(id string) bool {
	return id != "." && id != ".." && filepath.Base(id) == id
}

func (t *copilotEventsTracker) poll(now time.Time) copilotEventsSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	f, err := os.Open(t.path)
	if err != nil {
		t.reset(nil)
		return copilotEventsSnapshot{}
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return t.m.snapshot(now)
	}
	size := fi.Size()
	replaced := t.ino != nil && !os.SameFile(t.ino, fi)
	if t.ino == nil || replaced || size < t.offset || size-t.offset > copilotEventsMaxWindow {
		t.bootstrap(f, fi)
		return t.m.snapshot(now)
	}
	if size > t.offset {
		buf := make([]byte, size-t.offset)
		n, _ := f.ReadAt(buf, t.offset)
		t.offset += int64(n)
		t.partial = t.m.feed(append(t.partial, buf[:n]...))
	}
	return t.m.snapshot(now)
}

func (t *copilotEventsTracker) reset(fi os.FileInfo) {
	t.offset, t.ino, t.partial = 0, fi, nil
	t.m = copilotEventsMachine{}
}

// bootstrap replays the tail of the log, widening the window until it holds
// a main-agent phase marker or covers the whole file.
func (t *copilotEventsTracker) bootstrap(f *os.File, fi os.FileInfo) {
	size := fi.Size()
	for window := int64(copilotEventsInitialWindow); ; window *= 4 {
		if window > copilotEventsMaxWindow {
			window = copilotEventsMaxWindow
		}
		start := size - window
		if start < 0 {
			start = 0
		}
		buf := make([]byte, size-start)
		n, err := f.ReadAt(buf, start)
		if err != nil && err != io.EOF {
			t.reset(fi)
			return
		}
		buf = buf[:n]
		if start > 0 {
			// Drop the line the window starts inside of.
			if nl := bytes.IndexByte(buf, '\n'); nl >= 0 {
				buf = buf[nl+1:]
			} else {
				buf = nil
			}
		}
		t.reset(fi)
		t.partial = t.m.feed(buf)
		t.offset = start + int64(n)
		if t.m.known || start == 0 || window >= copilotEventsMaxWindow {
			return
		}
	}
}

// applyCopilotEventsStatusLocked sets the status from the events log when
// the log has a verdict for the current process; false leaves the decision
// to the hook and pane paths. Caller holds i.mu and has seen the pane alive.
func (i *Instance) applyCopilotEventsStatusLocked() bool {
	sid := strings.TrimSpace(i.CopilotSessionID)
	if sid == "" {
		return false
	}
	snap := copilotEventsState(sid, time.Now())
	// A resumed conversation appends to the same log: until the new process
	// writes its own events, the tail describes the previous one.
	if snap.LastEventAt.IsZero() ||
		(!i.lastStartTime.IsZero() && snap.LastEventAt.Before(i.lastStartTime.Add(-time.Second))) {
		return false
	}
	switch snap.State {
	case copilotStateRunning:
		i.Status = StatusRunning
		if i.tmuxSession != nil {
			i.tmuxSession.ResetAcknowledged()
		}
	case copilotStateDialog:
		// A dialog blocks the agent until answered: having looked at the
		// session does not make it idle.
		i.Status = StatusWaiting
		if i.tmuxSession != nil {
			i.tmuxSession.ResetAcknowledged()
		}
	case copilotStateIdle:
		seen := (i.tmuxSession != nil && i.tmuxSession.IsAcknowledged()) ||
			(!i.acknowledgedAt.IsZero() && snap.Since.Before(i.acknowledgedAt))
		if seen {
			i.Status = StatusIdle
		} else {
			i.Status = StatusWaiting
		}
	default:
		return false
	}
	if i.tmuxSession != nil {
		i.tmuxSession.MarkInteractiveAt(snap.LastEventAt)
	}
	i.hookLagFlipped = false
	i.bgWorkActive = false
	i.bgWork = tmux.BackgroundWork{}
	i.resetHookLagLocked()
	i.terminatedPaneSubstate = SubstateNone
	i.terminatedPaneExitCode = nil
	i.releaseAuthHoldIfHealthyLocked()
	i.statusSampledLive = true
	return true
}

// copilotTerminalHookStatus maps the log's last state onto the hook
// vocabulary classifyTerminatedPane reads, so a dead pane is judged by what
// Copilot was doing when it died: a turn or an open dialog was interrupted
// ("running": error), a finished turn or clean exit was not ("waiting":
// stopped). Any other tool, or no readable log, keeps fallback.
func copilotTerminalHookStatus(tool, sessionID, fallback string) string {
	if !strings.EqualFold(strings.TrimSpace(tool), "copilot") {
		return fallback
	}
	switch copilotEventsState(strings.TrimSpace(sessionID), time.Now()).State {
	case copilotStateRunning, copilotStateDialog:
		return "running"
	case copilotStateIdle, copilotStateExited:
		return "waiting"
	}
	return fallback
}
