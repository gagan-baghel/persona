package modapi

import (
	"context"
	"errors"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

// InboxScopeID is the manager's id of a scope, "<extension>/<contribution>/<scope>": opaque to the apps.
type InboxScopeID string

// InboxScopeProviderID names one inbox_scopes contribution, "<extension>/<contribution>".
type InboxScopeProviderID string

// InboxScope is one scope an installed extension offers for the Inbox, as the apps list it. ID is the manager's own
// ("<extension>/<contribution>/<scope>"), opaque to the apps; Provider is the contribution's name and ProviderID
// what tells two providers of one name apart ("<extension>/<contribution>").
type InboxScope struct {
	ID         InboxScopeID            `json:"id"`
	Name       string                  `json:"name"`
	Provider   string                  `json:"provider"`
	ProviderID InboxScopeProviderID    `json:"provider_id"`
	Session    *wire.InboxScopeSession `json:"session,omitempty"`
}

// InboxScopeProvider names a provider that could not be asked for its scopes now: the apps keep a scope of its the
// user picked instead of taking it for gone.
type InboxScopeProvider struct {
	ProviderID InboxScopeProviderID `json:"provider_id"`
	Provider   string               `json:"provider"`
}

// InboxScopeChannel is items of one connector a scope covers: one channel of it, or all of it without an ID.
type InboxScopeChannel struct {
	Source string                       `json:"source"`
	ID     connectorwire.ThingChannelID `json:"id,omitempty"`
}

// ErrInboxScopeUnknown: no enabled provider offers the scope. Any other error of InboxScopeChannels means the
// provider could not be asked now.
var ErrInboxScopeUnknown = errors.New("unknown inbox scope")

// InboxScopeSource is where the Inbox reads its scopes from. Providers are only ever given their own contribution
// and scope ids; a provider that fails is named in InboxScopes' second result and is an error of InboxScopeChannels.
type InboxScopeSource interface {
	InboxScopes(ctx context.Context) ([]InboxScope, []InboxScopeProvider)
	InboxScopeChannels(ctx context.Context, id InboxScopeID) (InboxScope, []InboxScopeChannel, error)
}
