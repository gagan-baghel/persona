package keptwatch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// DeliverHandler accepts only the owner's explicit request; apps never send relay text back.
func DeliverHandler(deliver func(context.Context, string) (int, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) || r.Header.Get(assistantwire.ExtensionHeader) != "" {
			apierr.WriteCode(w, http.StatusForbidden, "full_access_required", errors.New("full access is required to deliver kept relays"))
			return
		}
		count, err := deliver(r.Context(), r.PathValue("id"))
		if err != nil {
			apierr.Call(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(assistantwire.RelaysDeliverReply{QueuedCount: count})
	}
}

// PromotionStore moves kept rows and the relay queue in the same revision-checked transaction.
type PromotionStore interface {
	PromoteRelayLater(context.Context, string, []int64, int64, json.RawMessage) (int64, bool, error)
}
