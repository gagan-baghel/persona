package ext

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/sdk/go/wire"
)

// InboxScopes answers one inbox_scopes contribution: the scopes it offers now, and the connector channels a scope
// covers. The host filters the Inbox itself and never hands over an item. Channels returns NotFound for a scope it
// does not know.
type InboxScopes struct {
	List     func(context.Context, wire.InboxScopeListParams) (wire.InboxScopeListResult, error)
	Channels func(context.Context, wire.InboxScopeChannelsParams) (wire.InboxScopeChannelsResult, error)
}

func (s *server) inboxScope(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case "list":
		var req wire.InboxScopeListParams
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, &Error{Code: "invalid", Message: err.Error()}
		}
		p, ok := s.prog.InboxScopes[req.Contribution.String()]
		if !ok || p.List == nil {
			return nil, NoContribution(req.Contribution.String())
		}
		return p.List(ctx, req)
	case "channels":
		var req wire.InboxScopeChannelsParams
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, &Error{Code: "invalid", Message: err.Error()}
		}
		p, ok := s.prog.InboxScopes[req.Contribution.String()]
		if !ok || p.Channels == nil {
			return nil, NoContribution(req.Contribution.String())
		}
		return p.Channels(ctx, req)
	}
	return nil, UnknownMethod("inbox_scope." + method)
}
