package extmgr

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/rpc"
)

// extensionStyleCall is a tone-card call from extension id (docs/extensions/extensions.md "Tone cards (style.*)"):
// style.resolve needs style.read, which the legacy full-hub grant also covers (it reads the one card a place resolves
// to, less than assistant.read); style.current, which reads every card's text and every binding with its contacts and
// conversations, needs style.read granted by name; style.propose and style.proposal need style.write, granted by name
// only. The manager owns the cards and answers; it is told which extension asks (assistantwire.WithToneCaller), so the
// owner's card names it and a proposal is followed only by the extension that made it.
func (ps *extensions) extensionStyleCall(ctx context.Context, id, method string, params json.RawMessage) (any, error) {
	scope, granted := extension.ScopeStyleRead, false
	switch method {
	case assistantwire.MethodStyleResolve:
		granted = ps.reg != nil && ps.reg.HubScopeAllowed(id, scope)
	case assistantwire.MethodStyleCurrent:
		granted = ps.reg != nil && ps.reg.HubScopeGranted(id, scope)
	case assistantwire.MethodStylePropose, assistantwire.MethodStyleProposal:
		scope = extension.ScopeStyleWrite
		granted = ps.reg != nil && ps.reg.HubScopeGranted(id, scope)
	default:
		return nil, &rpc.Error{Code: extension.CodeUnknownMethod, Message: "unknown method " + method}
	}
	if !granted {
		data, _ := json.Marshal(map[string]string{"scope": scope})
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: method + ": requires " + scope, Data: data}
	}
	if ps.h == nil {
		return nil, &rpc.Error{Code: assistantwire.CodeAssistantOffline, Message: errAssistantOffline.Error()}
	}
	var out json.RawMessage
	if err := ps.h.kbAsk(assistantwire.WithToneCaller(ctx, id), method, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ToneInternalSources are the sources the owner marked internal for the tone cards (docs/assistant/tone-cards.md,
// "Internal sources"): the internal_sources setting of every enabled extension they granted style.write by name, the
// extensions that write their cards. The assistant reads it in this process when it resolves a place; none without
// extensions.
func (h *Manager) ToneInternalSources(context.Context) []string {
	if h == nil || h.extensions == nil || h.extensions.reg == nil {
		return nil
	}
	return h.extensions.reg.GrantedSettingStrings(extension.ScopeStyleWrite, toneInternalSourcesKey)
}

// toneInternalSourcesKey is the setting that lists them.
const toneInternalSourcesKey = "internal_sources"
