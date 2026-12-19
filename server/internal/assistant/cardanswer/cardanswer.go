// Package cardanswer is who answers a card (#22663): what the hub set on a relayed answer request (it overwrites any copy
// a client sends, hub/bus_forward.go) or a chat channel's button, kept on the card's history (interactions.answered_via)
// once the manager has taken the answer, and what an extension's token is shown of it. The assistant's root package
// calls it from the answer routes (docs/protocol/protocol.md "Who answered a card"). record.go is what the answer says in
// the conversation's record of it (feed kind "answered"), and answered.go the record itself, its items and their
// limits (FeedBody), which the root's answered.go appends to the conversation of the card's task.
//
//persona:layer application
package cardanswer

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The roles the hub names on a relayed request (assistantwire.RoleHeader) that do not answer as the owner.
const (
	roleExtension = "extension"
	roleScoped    = "scoped"
)

// recordTimeout bounds keeping who answered, as the rest of the history's writes are bounded.
const recordTimeout = 5 * time.Second

// Occurrence is the card occurrence an answer request names (assistantwire.InteractionCreatedAtHeader); nil when it
// names none.
func Occurrence(h http.Header) (*time.Time, error) {
	raw := h.Get(assistantwire.InteractionCreatedAtHeader)
	if raw == "" {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return nil, errors.New("invalid interaction occurrence")
	}
	return &at, nil
}

// NotOwner reports whether a request answers for someone other than the owner: an extension's token, or a scoped
// device credential (an Agent integration's, #9063). Both reach the apps' answer routes with agents.control.
func NotOwner(h http.Header) bool {
	switch h.Get(assistantwire.RoleHeader) {
	case roleExtension, roleScoped:
		return true
	}
	return false
}

// Of is who answers through a relayed request: an extension's token, a device, or a credential with no device (the
// hub token, a pairing code). Platform is the one the app declares ("web/1" is web); Owner is one of the owner's own
// devices.
func Of(h http.Header) db.CardAnswerer {
	role := h.Get(assistantwire.RoleHeader)
	platform, _, _ := strings.Cut(h.Get(assistantwire.ClientHeader), "/")
	a := db.CardAnswerer{Role: role, Platform: platform}
	switch device := h.Get(assistantwire.DeviceIDHeader); {
	case role == roleExtension:
		a.Kind, a.Extension = db.AnsweredByExtension, wireids.ExtensionID(h.Get(assistantwire.ExtensionHeader))
	case device != "":
		a.Kind, a.DeviceID, a.Device = db.AnsweredOnDevice, wireids.DeviceID(device), h.Get(assistantwire.DeviceNameHeader)
	default:
		a.Kind = db.AnsweredWithToken
	}
	a.Owner = a.Kind == db.AnsweredOnDevice && !NotOwner(h)
	return a
}

// InChannel is an answer given with a chat channel's button (lark, telegram).
func InChannel(channel string) db.CardAnswerer {
	return db.CardAnswerer{Kind: db.AnsweredInChannel, Channel: channel}
}

// ForExtension is what an extension's token is shown of who answered: how, not which of the owner's devices.
func ForExtension(a *db.CardAnswerer) *db.CardAnswerer {
	if a == nil {
		return nil
	}
	shown := *a
	shown.DeviceID, shown.Device = "", ""
	return &shown
}

// Store keeps who answered a card (db.DB).
type Store interface {
	RecordInteractionAnswerer(ctx context.Context, id string, occurrence *time.Time, a db.CardAnswerer) error
}

// Record keeps who answered card id once its answer was taken, on the occurrence answered (any when nil): best effort,
// as the rest of the history is. A store that does not keep it keeps nothing; logf reports a store that failed.
func Record(store any, id string, occurrence *time.Time, a db.CardAnswerer, logf func(string, ...any)) {
	st, ok := store.(Store)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordTimeout)
	defer cancel()
	if err := st.RecordInteractionAnswerer(ctx, id, occurrence, a); err != nil && logf != nil {
		logf("record interaction answerer: %v", err)
	}
}
