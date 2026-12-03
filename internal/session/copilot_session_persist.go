// Copilot session persistence.
//
// The Copilot session id used to live only in the tmux session environment
// (COPILOT_SESSION_ID), so a host or WSL restart, which kills tmux, forgot it
// and every Copilot entry restarted as a brand-new conversation. The id now
// also lives in the tool_data extras zone (key copilot_session_id), so
// restart can `copilot --resume` it after tmux is gone.
package session

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/asheshgoplani/agent-deck/internal/statedb"
)

const toolDataCopilotSessionIDKey = "copilot_session_id"

// WriteCopilotSessionIDToToolData merges the id into tool_data. An empty id
// omits the key so a writer that never observed the binding cannot wipe it;
// an intentional clear goes through persistCopilotSessionBinding.
func WriteCopilotSessionIDToToolData(td json.RawMessage, sessionID string) json.RawMessage {
	if strings.TrimSpace(sessionID) == "" {
		return td
	}
	return editToolData(td, func(m toolDataFields) bool { return applyCopilotSessionID(m, sessionID) })
}

func applyCopilotSessionID(m toolDataFields, sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return false
	}
	raw, err := json.Marshal(sessionID)
	if err != nil {
		return false
	}
	m[toolDataCopilotSessionIDKey] = raw
	return true
}

// ReadCopilotSessionIDFromToolData returns the recorded id, or "".
func ReadCopilotSessionIDFromToolData(td json.RawMessage) string {
	if len(td) == 0 {
		return ""
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(td, &m); err != nil {
		return ""
	}
	var id string
	if err := json.Unmarshal(m[toolDataCopilotSessionIDKey], &id); err != nil {
		return ""
	}
	return strings.TrimSpace(id)
}

// ReadCopilotDetectedAtFromToolData returns when the binding was recorded, or zero.
func ReadCopilotDetectedAtFromToolData(td json.RawMessage) time.Time {
	if len(td) == 0 {
		return time.Time{}
	}
	var blob struct {
		At int64 `json:"copilot_detected_at"`
	}
	if json.Unmarshal(td, &blob) != nil || blob.At == 0 {
		return time.Time{}
	}
	return time.Unix(blob.At, 0).UTC()
}

// persistCopilotSessionBinding writes the binding straight to SQLite; the
// detection paths run off the save loop and would otherwise lose it.
func (i *Instance) persistCopilotSessionBinding(sessionID string) {
	now := time.Now()
	err := i.withOwningStateDB(func(db *statedb.StateDB) error {
		return db.WriteCopilotSessionBinding(i.ID, sessionID, now)
	})
	if errors.Is(err, errNoStateDB) {
		return
	}
	if err != nil {
		sessionLog.Warn("copilot_session_bind_persist_failed",
			slog.String("instance_id", i.ID),
			slog.String("new_id", sessionID),
			slog.String("error", err.Error()))
	}
}
