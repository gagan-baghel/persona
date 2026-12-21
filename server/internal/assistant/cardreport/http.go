package cardreport

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Handler serves one task-private report's bytes. It mirrors the todo image endpoint's role
// policy (full credentials or an answer device), and never exposes a source path. store returns
// the root Service's persistence at request time; nil means the feature is unavailable.
func Handler(store func() Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) && r.Header.Get(assistantwire.RoleHeader) != "answer" {
			apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-todos.images_forbidden"))
			return
		}
		var st Store
		if store != nil {
			st = store()
		}
		if st == nil {
			apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-todos.not_found"))
			return
		}
		rep, err := st.TodoReportContent(r.Context(), r.PathValue("id"), r.PathValue("report"))
		if errors.Is(err, db.ErrTodoImageNotFound) {
			apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-todos.not_found"))
			return
		}
		if err != nil {
			apierr.Write(w, http.StatusInternalServerError, err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", rep.Mime)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, no-store")
		_, _ = w.Write(rep.Data)
	}
}
