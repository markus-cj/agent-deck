package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session whose only surviving hook is its SessionEnd (no anchor, nothing
// persisted) must still resume the conversation the hook file names.
func TestBuildCopilotCommand_ResumesFromHookFileAfterSessionEnd(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sid := "ee5d04bb-85d2-478b-b9d4-42cd3a9cf32a"
	dir := filepath.Join(getCopilotSessionStateDir(), sid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(strings.Repeat("x", 9*1024)), 0o600); err != nil {
		t.Fatal(err)
	}
	inst := &Instance{ID: "copilot-end-1", Tool: "copilot", Command: "copilot"}
	if err := os.MkdirAll(GetHooksDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	status := `{"status":"waiting","session_id":"` + sid + `","event":"SessionEnd","ts":1}`
	if err := os.WriteFile(hookStatusFilePath(inst.ID), []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}

	if cmd := buildCopilotCommand(inst); !strings.Contains(cmd, "--resume "+sid) {
		t.Fatalf("expected resume of %s, got %q", sid, cmd)
	}
	if inst.CopilotSessionID != sid {
		t.Fatalf("binding not recovered: %q", inst.CopilotSessionID)
	}
}
