package session

import "testing"

func TestCopilotDeadPaneUsesLastHookStatus(t *testing.T) {
	tests := []struct {
		hook string
		want Status
	}{
		{"running", StatusInterrupted},
		{"waiting", StatusWaiting},
		{"idle", StatusIdle},
		// No hook record and no events log: a reboot is not a crash.
		{"", StatusStopped},
	}
	for _, tt := range tests {
		got, _ := classifyTerminatedPane(0, false, "copilot", tt.hook, "")
		if got != tt.want {
			t.Errorf("last hook %q: got %v, want %v", tt.hook, got, tt.want)
		}
	}
}
