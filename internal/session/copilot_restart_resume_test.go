package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCopilotRestartOfDeadSessionResumesPersistedID guards the restart()
// recreate path (a dead pane, e.g. after a reboot). It used to call the
// non-resuming builder, so every restarted Copilot session came back as a
// brand-new conversation despite the persisted copilot_session_id.
func TestCopilotRestartOfDeadSessionResumesPersistedID(t *testing.T) {
	skipIfNoTmuxBinary(t)

	const sid = "11111111-2222-3333-4444-555555555555"
	copilotHome := t.TempDir()
	t.Setenv("COPILOT_CONFIG_DIR", copilotHome)
	sessDir := filepath.Join(copilotHome, "session-state", sid)
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Over the 8KB "has conversation data" threshold.
	if err := os.WriteFile(filepath.Join(sessDir, "events.jsonl"), []byte(strings.Repeat("x", 16*1024)), 0o600); err != nil {
		t.Fatal(err)
	}

	stubDir := t.TempDir()
	argvLog := filepath.Join(t.TempDir(), "copilot-argv.log")
	stub := "#!/bin/sh\nprintf '%s\\n' \"$*\" > '" + argvLog + "'\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(stubDir, "copilot"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	inst := NewInstanceWithTool("copilot-restart-resume", t.TempDir(), "copilot")
	inst.Command = "copilot"
	inst.CopilotSessionID = sid
	inst.Status = StatusError

	if err := inst.Restart(); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	defer func() { _ = inst.Kill() }()

	var got string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if b, err := os.ReadFile(argvLog); err == nil && len(b) > 0 {
			got = strings.TrimSpace(string(b))
			break
		}
	}
	if !strings.Contains(got, "--resume "+sid) {
		t.Fatalf("restarted copilot argv = %q, want --resume %s", got, sid)
	}
}
