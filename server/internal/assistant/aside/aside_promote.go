package aside

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
)

func (c *Component) asidePromoteRoute() {
	c.host.Handle("POST /api/v1/assistant/conversations/{id}/aside/promote", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("only a full device can promote a side question"))
			return
		}
		ctx := r.Context()
		id := r.PathValue("id")
		machine := c.host.DirectionMachine(ctx, id)
		// The node checks its durable promotion marker on retries; ordinary sessions cannot acquire one here.
		if _, _, known, _ := c.host.AsideParent(ctx, machine, id); !known {
			apierr.Write(w, http.StatusConflict, errors.New("side question origin is unavailable"))
			return
		}
		var result map[string]string
		if err := c.host.Call(ctx, machine, "assistant.aside_promote", map[string]string{"session_id": id}, &result); err != nil {
			apierr.Call(w, err)
			return
		}
		if result["session_id"] != id {
			apierr.Write(w, http.StatusConflict, errors.New("the node returned a different conversation"))
			return
		}
		if err := c.host.PromoteAsideOrigin(ctx, machine, id); err != nil {
			apierr.Call(w, err)
			return
		}
		apierr.WriteJSON(w, result)
	})
}
