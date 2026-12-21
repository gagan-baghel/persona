package extmgr

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// outboundContribution is the manifest contribution key and RPC namespace for
// the domain-neutral outbound hook (schema/extension/outbound.schema.json).
const outboundContribution = "outbound"

// outboundCaller is the subset of a running extension process the adapter
// needs. *host.Proc satisfies it; tests inject a scripted caller.
type outboundCaller interface {
	Call(ctx context.Context, method string, params, out any) error
}

// outboundProvider adapts one running extension that declares an active
// contributes.outbound item to the Core-neutral outboundhookwire.Provider.
//
// It is a thin translation layer only: the extension speaks the generated
// extension wire (snake_case DTOs), while the dispatcher speaks
// outboundhookwire. The adapter validates the program's result against the
// schema and returns an error for a call failure or an out-of-contract result;
// the bounded outboundhook dispatcher turns that into fail-open. It never logs
// request or result text.
type outboundProvider struct {
	id     string
	caller outboundCaller
}

func (p *outboundProvider) ID() string { return p.id }

func (p *outboundProvider) Prepare(ctx context.Context, req outboundhookwire.PrepareRequest) (outboundhookwire.PrepareResult, error) {
	params := toWireOutboundPrepare(req)
	var raw json.RawMessage
	if err := p.caller.Call(ctx, "outbound.prepare", params, &raw); err != nil {
		return outboundhookwire.PrepareResult{}, err
	}
	// The schema owns the bounds (text length, annotation/guard counts and
	// severities); reject anything that violates them so an over-large or
	// malformed candidate never reaches adoption.
	if err := wire.ValidateJSON("OutboundPrepareResult", raw); err != nil {
		return outboundhookwire.PrepareResult{}, err
	}
	var res wire.OutboundPrepareResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return outboundhookwire.PrepareResult{}, err
	}
	return fromWireOutboundPrepare(res), nil
}

func (p *outboundProvider) Observe(ctx context.Context, ev outboundhookwire.ObserveEvent) error {
	params := wire.OutboundObserveParams{
		Surface:     string(ev.Surface),
		Kind:        string(ev.Kind),
		Channel:     string(ev.Channel),
		AccountHash: ev.AccountHash,
		DocRef:      ev.DocRef,
		Timestamp:   ev.Timestamp,
	}
	var raw json.RawMessage
	return p.caller.Call(ctx, "outbound.observe", params, &raw)
}

// OutboundProviders returns the live outbound hook providers for the running
// extensions that declare an active contributes.outbound item. It is the
// production source for the assistant's outboundhook.Dispatcher: the caller
// re-invokes it per prepare/observe snapshot so a provider never pins a process
// handle that a reconcile restarted. It returns nil before the manager starts
// or when no outbound extension process is live.
func (h *Manager) OutboundProviders() []outboundhookwire.Provider {
	if h == nil || !h.startedNow() || h.extensions == nil {
		return nil
	}
	return h.extensions.outboundProviders()
}

// OutboundContributors lists every installed, enabled extension whose effective
// manifest declares an outbound contribution, together with the surfaces it
// handles. Unlike OutboundProviders it does not require a live process, so Core
// can discover the owner of a neutral outbound domain for one-off migration
// work in trimmed/core-only builds where the composition-root target
// registration is compiled out.
func (h *Manager) OutboundContributors() []outboundhookwire.Contributor {
	if h == nil || h.extensions == nil || h.extensions.reg == nil {
		return nil
	}
	out := make([]outboundhookwire.Contributor, 0)
	for _, ext := range h.extensions.reg.List() {
		if ext == nil || ext.Manifest == nil || !ext.Record.Enabled {
			continue
		}
		raw := ext.Manifest.Contributes[outboundContribution]
		if len(raw) == 0 {
			continue
		}
		var items []wire.OutboundItem
		if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
			continue
		}
		surfaces := make([]outboundhookwire.Surface, 0, len(items))
		for _, item := range items {
			for _, surface := range item.Surfaces {
				surfaces = append(surfaces, outboundhookwire.Surface(surface))
			}
		}
		storageKey := ext.Record.StorageKey()
		if strings.TrimSpace(storageKey) == "" {
			storageKey = ext.Record.ID
		}
		out = append(out, outboundhookwire.Contributor{
			ID:         outboundhookwire.ContributorID(ext.Record.ID),
			StorageKey: outboundhookwire.ContributorID(storageKey),
			Surfaces:   surfaces,
		})
	}
	return out
}

// outboundProviders returns one provider for each registered extension whose
// effective manifest declares an active outbound contribution and whose process
// is running. PR-3 registers these with the outboundhook.Dispatcher. The
// extension id is the provider identity; a program routes its own surfaces
// internally, so multiple surfaces on one extension stay one provider.
func (ps *extensions) outboundProviders() []outboundhookwire.Provider {
	if ps == nil || ps.reg == nil {
		return nil
	}
	providers := make([]outboundhookwire.Provider, 0)
	for _, ext := range ps.reg.List() {
		if ext == nil || ext.Manifest == nil {
			continue
		}
		if len(ext.Manifest.Contributes[outboundContribution]) == 0 {
			continue
		}
		hp := ps.get(ext.Record.ID)
		if hp == nil || hp.proc == nil {
			continue
		}
		providers = append(providers, &outboundProvider{id: ext.Record.ID, caller: hp.proc})
	}
	return providers
}

func toWireOutboundPrepare(req outboundhookwire.PrepareRequest) wire.OutboundPrepareParams {
	p := wire.OutboundPrepareParams{
		Surface:        string(req.Surface),
		Purpose:        string(req.Purpose),
		Channel:        string(req.Channel),
		Origin:         string(req.Origin),
		Audience:       string(req.Audience),
		PrivacyScope:   string(req.PrivacyScope),
		Text:           req.Text,
		Ask:            req.Ask,
		Lang:           req.Lang,
		RecipientCount: req.RecipientCount,
		IsGroup:        req.IsGroup,
		Slots:          make([]wire.OutboundSlot, 0, len(req.Slots)),
		AnnotationsIn:  make([]wire.OutboundAnnotation, 0, len(req.AnnotationsIn)),
	}
	for _, slot := range req.Slots {
		p.Slots = append(p.Slots, wire.OutboundSlot{
			ID:    string(slot.ID),
			Kind:  string(slot.Kind),
			Label: slot.Label,
		})
	}
	for _, a := range req.AnnotationsIn {
		p.AnnotationsIn = append(p.AnnotationsIn, wire.OutboundAnnotation{
			Code:     a.Code,
			Severity: string(a.Severity),
			Message:  a.Message,
		})
	}
	return p
}

func fromWireOutboundPrepare(res wire.OutboundPrepareResult) outboundhookwire.PrepareResult {
	out := outboundhookwire.PrepareResult{
		Text:       res.Text,
		GuardCodes: append([]string(nil), res.GuardCodes...),
		Model:      res.Model,
	}
	if len(res.Annotations) > 0 {
		out.Annotations = make([]outboundhookwire.Annotation, 0, len(res.Annotations))
		for _, a := range res.Annotations {
			out.Annotations = append(out.Annotations, outboundhookwire.Annotation{
				Code:     a.Code,
				Severity: outboundhookwire.Severity(a.Severity),
				Message:  a.Message,
			})
		}
	}
	return out
}
