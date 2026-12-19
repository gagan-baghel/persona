package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Inbox scopes (docs/assistant/inbox.md "Channels and scopes"): the manager's calls to the inbox_scopes providers.
// A provider is given its contribution id and, for channels, the scope's id; nothing of the Inbox.

const (
	inboxScopeListMethod     = "inbox_scope.list"
	inboxScopeChannelsMethod = "inbox_scope.channels"
	inboxScopeWithin         = 2 * time.Second
	inboxScopeMostProviders  = 8
	inboxScopeAnswerBytes    = 64 << 10
)

var _ modapi.InboxScopeSource = (*Manager)(nil)

// inboxScopeTarget binds a provider item to the manifest and supervisor it was read with: a switch or an upgrade
// while it is asked makes the answer void.
type inboxScopeTarget struct {
	owner    string
	manifest *extension.Manifest
	process  *hubExtension
	item     wire.InboxScopeItem
}

func inboxScopeAllowed(p *extension.Extension) bool {
	return p != nil && p.Record.Enabled && p.Problem == "" && p.Manifest != nil
}

// inboxScopeTargets are the enabled providers with a supervisor, in a fixed order, at most inboxScopeMostProviders.
func (ps *extensions) inboxScopeTargets() []inboxScopeTarget {
	var targets []inboxScopeTarget
	for _, p := range ps.reg.Snapshots() { // ordered by extension id
		if !inboxScopeAllowed(p) {
			continue
		}
		items := p.Manifest.InboxScopes()
		if len(items) == 0 {
			continue
		}
		hp := ps.get(p.Record.ID)
		if hp == nil || hp.proc == nil || (!hp.proc.Spec().OnCall && !hp.proc.Ready()) {
			continue
		}
		slices.SortFunc(items, func(a, b wire.InboxScopeItem) int { return cmp.Compare(a.ID, b.ID) })
		for _, item := range items {
			targets = append(targets, inboxScopeTarget{p.Record.ID, p.Manifest, hp, item})
			if len(targets) == inboxScopeMostProviders {
				return targets
			}
		}
	}
	return targets
}

func (target inboxScopeTarget) current(ps *extensions) bool {
	p := ps.reg.Snapshot(target.owner)
	return inboxScopeAllowed(p) && p.Record.ID == target.owner && p.Manifest == target.manifest &&
		ps.get(target.owner) == target.process
}

// call asks the provider one method and returns its answer, held to the schema. Only an on-call provider is woken.
func (target inboxScopeTarget) call(ctx context.Context, ps *extensions, method string, params any) (json.RawMessage, error) {
	if !target.current(ps) {
		return nil, errors.New("inbox scope provider changed")
	}
	proc := target.process.proc
	if proc.Spec().OnCall {
		release := proc.Hold()
		defer release()
		if err := proc.Wait(ctx); err != nil {
			return nil, err
		}
	}
	generation := proc.Generation()
	if generation == 0 || !target.current(ps) {
		return nil, errors.New("inbox scope provider is not running")
	}
	var raw json.RawMessage
	if err := proc.Call(ctx, method, params, &raw); err != nil {
		return nil, err
	}
	if ctx.Err() != nil || !target.current(ps) || proc.Generation() != generation {
		return nil, errors.New("inbox scope provider changed")
	}
	if len(raw) > inboxScopeAnswerBytes || !utf8.Valid(raw) {
		return nil, errors.New("invalid inbox scope answer size or encoding")
	}
	if err := wire.ValidateResult(method, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func inboxScopeProviderID(owner string, item wire.InboxScopeItem) modapi.InboxScopeProviderID {
	return modapi.InboxScopeProviderID(owner + "/" + item.ID.String())
}

func inboxScopeID(owner string, item wire.InboxScopeItem, scope string) modapi.InboxScopeID {
	return modapi.InboxScopeID(string(inboxScopeProviderID(owner, item)) + "/" + scope)
}

func inboxScopeTextOK(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsFunc(s, unicode.IsControl)
}

// list is the provider's scopes as the apps list them; an answer with a scope that does not hold is refused whole.
func (target inboxScopeTarget) list(ctx context.Context, ps *extensions) ([]modapi.InboxScope, error) {
	raw, err := target.call(ctx, ps, inboxScopeListMethod, wire.InboxScopeListParams{Contribution: target.item.ID})
	if err != nil {
		return nil, err
	}
	var result wire.InboxScopeListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]modapi.InboxScope, 0, len(result.Scopes))
	for _, sc := range result.Scopes {
		local := string(sc.ID)
		if !inboxScopeTextOK(local) || strings.Contains(local, "/") || !inboxScopeTextOK(sc.Name) || seen[local] {
			return nil, errors.New("invalid inbox scope")
		}
		if sc.Session != nil && (!inboxScopeTextOK(string(sc.Session.MachineID)) || !inboxScopeTextOK(string(sc.Session.SessionID))) {
			return nil, errors.New("invalid inbox scope session")
		}
		seen[local] = true
		out = append(out, modapi.InboxScope{
			ID: inboxScopeID(target.owner, target.item, local), Name: strings.TrimSpace(sc.Name),
			Provider: target.item.Name, ProviderID: inboxScopeProviderID(target.owner, target.item), Session: sc.Session,
		})
	}
	return out, nil
}

// InboxScopes lists every enabled provider's scopes, asked together under one deadline. A provider that fails or
// answers something that does not hold is named in the second result; the others still list.
func (h *Manager) InboxScopes(ctx context.Context) ([]modapi.InboxScope, []modapi.InboxScopeProvider) {
	if h == nil || !h.startedNow() || h.extensions == nil || h.extensions.reg == nil || ctx.Err() != nil {
		return nil, nil
	}
	ps := h.extensions
	targets := ps.inboxScopeTargets()
	if len(targets) == 0 {
		return nil, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, inboxScopeWithin)
	defer cancel()
	answers := make([][]modapi.InboxScope, len(targets))
	failed := make([]bool, len(targets))
	var reads sync.WaitGroup
	for i, target := range targets {
		reads.Go(func() {
			scopes, err := target.list(readCtx, ps)
			if err != nil {
				// An answer may name private sessions. Log only its source.
				ps.logf("extension %s: inbox scopes of %s unavailable", target.owner, target.item.ID)
				failed[i] = true
				return
			}
			answers[i] = scopes
		})
	}
	reads.Wait()
	var out []modapi.InboxScope
	var unavailable []modapi.InboxScopeProvider
	for i, scopes := range answers {
		if failed[i] {
			unavailable = append(unavailable, modapi.InboxScopeProvider{
				ProviderID: inboxScopeProviderID(targets[i].owner, targets[i].item), Provider: targets[i].item.Name,
			})
			continue
		}
		out = append(out, scopes...)
	}
	return out, unavailable
}

// InboxScopeChannels asks the scope's provider what it covers now. modapi.ErrInboxScopeUnknown when no enabled
// provider offers the scope (the id names none, or the provider says not_found); any other error when the provider
// could not be asked.
func (h *Manager) InboxScopeChannels(ctx context.Context, id modapi.InboxScopeID) (modapi.InboxScope, []modapi.InboxScopeChannel, error) {
	var none modapi.InboxScope
	if h == nil || !h.startedNow() || h.extensions == nil || h.extensions.reg == nil {
		return none, nil, modapi.ErrInboxScopeUnknown
	}
	parts := strings.SplitN(string(id), "/", 3)
	if len(parts) != 3 || parts[2] == "" {
		return none, nil, modapi.ErrInboxScopeUnknown
	}
	ps := h.extensions
	var target *inboxScopeTarget
	for _, t := range ps.inboxScopeTargets() {
		if t.owner == parts[0] && t.item.ID.String() == parts[1] {
			target = &t
			break
		}
	}
	if target == nil {
		return none, nil, modapi.ErrInboxScopeUnknown
	}
	readCtx, cancel := context.WithTimeout(ctx, inboxScopeWithin)
	defer cancel()
	// The list gives the scope its name, and says whether it still exists.
	scopes, err := target.list(readCtx, ps)
	if err != nil {
		ps.logf("extension %s: inbox scopes of %s unavailable", target.owner, target.item.ID)
		return none, nil, err
	}
	at := slices.IndexFunc(scopes, func(s modapi.InboxScope) bool { return s.ID == id })
	if at < 0 {
		return none, nil, modapi.ErrInboxScopeUnknown
	}
	raw, err := target.call(readCtx, ps, inboxScopeChannelsMethod, wire.InboxScopeChannelsParams{Contribution: target.item.ID, Scope: wire.InboxScopeLocalID(parts[2])})
	if err != nil {
		var re *rpc.Error
		if errors.As(err, &re) && re.Code == "not_found" {
			return none, nil, modapi.ErrInboxScopeUnknown
		}
		ps.logf("extension %s: inbox scope channels of %s unavailable", target.owner, target.item.ID)
		return none, nil, err
	}
	var result wire.InboxScopeChannelsResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return none, nil, err
	}
	channels := make([]modapi.InboxScopeChannel, 0, len(result.Channels))
	for _, c := range result.Channels {
		if !inboxScopeTextOK(c.Source) || strings.ContainsFunc(string(c.ID), unicode.IsControl) {
			return none, nil, errors.New("invalid inbox scope channel")
		}
		channels = append(channels, modapi.InboxScopeChannel{Source: c.Source, ID: connectorwire.ThingChannelID(c.ID)})
	}
	return scopes[at], channels, nil
}
