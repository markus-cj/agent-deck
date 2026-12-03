package session

import (
	"encoding/json"
	"testing"
)

func TestCopilotSessionIDToolDataRoundTrip(t *testing.T) {
	td := json.RawMessage(`{"other":1}`)
	td = WriteCopilotSessionIDToToolData(td, " abc-123 ")
	if got := ReadCopilotSessionIDFromToolData(td); got != "abc-123" {
		t.Fatalf("got %q", got)
	}
	var m map[string]any
	_ = json.Unmarshal(td, &m)
	if m["other"] != float64(1) {
		t.Fatalf("unrelated key lost: %s", td)
	}
	// An empty id must not wipe an existing value.
	if got := ReadCopilotSessionIDFromToolData(WriteCopilotSessionIDToToolData(td, "")); got != "abc-123" {
		t.Fatalf("empty write changed id: %q", got)
	}
}
