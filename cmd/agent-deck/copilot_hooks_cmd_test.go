package main

import "testing"

func TestCopilotHookStatus(t *testing.T) {
	tests := []struct {
		name string
		p    copilotHookPayload
		want string
	}{
		{"prompt", copilotHookPayload{HookEventName: "UserPromptSubmit"}, "running"},
		{"tool", copilotHookPayload{HookEventName: "PostToolUse"}, "running"},
		{"stop", copilotHookPayload{HookEventName: "Stop"}, "waiting"},
		{"permission request may be auto-approved", copilotHookPayload{HookEventName: "PermissionRequest"}, ""},
		{"permission notification", copilotHookPayload{HookEventName: "Notification", NotificationType: "permission_prompt"}, "waiting"},
		{"shell notification", copilotHookPayload{HookEventName: "Notification", NotificationType: "shell_completed"}, ""},
		{"subagent stop ignored", copilotHookPayload{HookEventName: "Stop", AgentID: "a1"}, ""},
		{"subagent tool", copilotHookPayload{HookEventName: "PreToolUse", AgentID: "a1"}, "running"},
		{"session end is a clean exit", copilotHookPayload{HookEventName: "SessionEnd"}, "waiting"},
	}
	for _, tt := range tests {
		if got := copilotHookStatus(tt.p); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
