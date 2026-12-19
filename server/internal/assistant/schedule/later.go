package schedule

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// LaterHandledHandler lets the owner mark a stored question handled, including from a briefing sent before it was switched off.
func LaterHandledHandler(mark func(context.Context, string, time.Time) (bool, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if roles := r.Header.Values(assistantwire.RoleHeader); len(roles) > 0 && (len(roles) != 1 || strings.TrimSpace(roles[0]) != "full") {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role cannot change the queue"))
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		if id == "" {
			apierr.Write(w, http.StatusConflict, i18n.Err("assistant-feishu_cards.already_handled"))
			return
		}
		ok, err := mark(r.Context(), id, time.Now())
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			return
		}
		if !ok {
			apierr.Write(w, http.StatusConflict, i18n.Err("assistant-feishu_cards.already_handled"))
			return
		}
		apierr.WriteJSON(w, map[string]any{"ok": true})
	}
}
