package reworkescalation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
)

// SettingsStore is the read/write persistence the settings route needs; platform.Store satisfies it. It extends the
// read-only SettingStore Load uses.
type SettingsStore interface {
	SettingStore
	PutSetting(ctx context.Context, key string, value any) error
}

// Route is the manager-scoped JSON document the Web editor reads and writes. The root registers the two handlers
// with its route binder; keeping the HTTP logic here keeps the assistant root line budget neutral.
const Route = "/api/v1/assistant/rework-escalation"

// RouteBinder is the subset of Service.handle the root passes; RegisterRoutes binds both methods in one root line.
type RouteBinder func(pattern string, fn http.HandlerFunc)

// RegisterRoutes binds the GET/PUT document handlers. The root calls it once from its route table.
func RegisterRoutes(bind RouteBinder, st SettingsStore) {
	bind("GET "+Route, GetHandler(st))
	bind("PUT "+Route, PutHandler(st))
}

var errFullOnly = errors.New("full credentials required to read or change rework escalation")

// GetHandler returns the stored document (an empty object when none was saved, so the client applies the off default).
func GetHandler(st SettingsStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errFullOnly)
			return
		}
		if st == nil {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("settings store unavailable"))
			return
		}
		var raw json.RawMessage
		found, err := st.Setting(r.Context(), SettingKey, &raw)
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		if !found || len(raw) == 0 || string(raw) == "null" {
			apierr.WriteJSON(w, map[string]any{})
			return
		}
		if _, err := Parse(raw); err != nil { // a corrupt document is reported, never applied
			apierr.Write(w, http.StatusConflict, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}
}

// PutHandler validates and stores the document. A bad ladder/kind/top action is rejected with 400 and never saved,
// so a malformed editor cannot silently change escalation behaviour.
func PutHandler(st SettingsStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errFullOnly)
			return
		}
		if st == nil {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("settings store unavailable"))
			return
		}
		var raw json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&raw); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if _, err := Parse(raw); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if err := st.PutSetting(r.Context(), SettingKey, raw); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}
}
