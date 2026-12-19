// Package webpublishadapt owns the trust boundary for drafting,
// owner-confirmed publishing, auto-updating, listing, and withdrawing static sites.
//
//persona:layer application
package webpublishadapt

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/filetransfer"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	configCacheEnabledTTL  = 30 * time.Second
	configCacheDisabledTTL = 5 * time.Second
)

// HubClient is the narrow set of web publishing bus RPCs exposed by BusHub.
// Human-only actions (publish, restore, republish, auto-update toggle, network widening,
// enabling downloads) deliberately have no methods here.
type HubClient interface {
	SnapshotClient
	ArtifactsConfig(ctx context.Context) (assistantwire.ArtifactBusConfig, error)
	ArtifactsBlobsHas(ctx context.Context, p assistantwire.ArtifactBlobsHasParams) (assistantwire.ArtifactBlobsHasResult, error)
	ArtifactsBlobPut(ctx context.Context, p assistantwire.ArtifactBlobPutParams) (assistantwire.ArtifactBlobPutResult, error)
	ArtifactsDraftBindCard(ctx context.Context, p assistantwire.ArtifactDraftBindCardParams) error
	ArtifactsDraftWithdraw(ctx context.Context, p assistantwire.ArtifactDraftWithdrawParams) (assistantwire.ArtifactDraftWithdrawResult, error)
	ArtifactsStateList(ctx context.Context, p assistantwire.ArtifactStateListParams) (assistantwire.ArtifactStateListResult, error)
	ArtifactsStateGet(ctx context.Context, p assistantwire.ArtifactStateGetParams) (assistantwire.ArtifactStateGetResult, error)
	ArtifactsStateSet(ctx context.Context, p assistantwire.ArtifactStateSetParams) (assistantwire.ArtifactStateSetResult, error)
	ArtifactsStateDelete(ctx context.Context, p assistantwire.ArtifactStateDeleteParams) (assistantwire.ArtifactStateDeleteResult, error)
	ArtifactsStateBindCard(ctx context.Context, p assistantwire.ArtifactStateBindCardParams) error
	ArtifactsStateCancel(ctx context.Context, p assistantwire.ArtifactStateCancelParams) error
	ArtifactsGuestAppendSet(ctx context.Context, p assistantwire.ArtifactGuestAppendSetParams) (assistantwire.ArtifactGuestAppendSetResult, error)
}

// Host provides the narrow core dependencies needed by webpublishadapt.
type Host interface {
	AssistantID() string
	CanonicalMachine(machine string) string
	ExecutionMachine(ctx context.Context, machine, session string, assistant bool) string
	Session(ctx context.Context, machine, id string) (proto.Session, bool)
	GuestOf(ctx context.Context, machine, session string) ([]string, bool, error)
	OutwardReader(ctx context.Context, machine, session string) bool
	ConversationOrigin(ctx context.Context, machine, session string) (originMachine, origin, ref, ext string, found bool, err error)
	IsReporter(ctx context.Context, session string) (bool, error)
	ExternalAgentOrigin(ctx context.Context, machine, session string) (role, ext string, external bool, err error)
	InboxSessionLinked(ctx context.Context, machine, session string, assistant bool) (bool, error)
	AgentTodoLinks(ctx context.Context, machine, session, cwd string) ([]TodoOriginInfo, error)
	AgentParentSession(ctx context.Context, machine, session string) (parentMachine, parentSession, origin string, found bool, err error)
	PageRoutineOf(ctx context.Context, machine, session string) (string, string, bool, error)
	RoutineConversation(ctx context.Context, machine, session string) (bool, error)
	IsBackground(ctx context.Context, id string) bool
	SupervisionHoldKey(ctx context.Context, self string) string
	ConfirmOutboundOrErr(ctx context.Context, machine, self, targetMachine, targetSession, tool, text, summary string, args json.RawMessage, nothing string) error
	ReadViewHTML(ctx context.Context, machine, session, viewID string, version int64) (string, string, error)
	DeviceList(ctx context.Context) []assistantwire.Device
	PhysicalDevices() filetransfer.Physical
	MachineTrust(ctx context.Context, id string) error
	Call(ctx context.Context, device, method string, params, out any) error
	HubClient() HubClient
	AskQuestion(ctx context.Context, ix proto.Interaction) (proto.Resolution, error)
	DismissQuestion(ctx context.Context, interactionID string)
	Lang(ctx context.Context) i18n.Lang
	Now() time.Time
}

// Port retains admitted confirmation waiters across program and settings changes.
type Port struct {
	host       Host
	extensions func() any
	appCall    func(context.Context, string, string, any, any) error

	mu          sync.Mutex
	observeLogf func(string, ...any)

	cfgMu       sync.Mutex
	cfgCached   assistantwire.ArtifactBusConfig
	cfgCachedAt time.Time
	cfgValid    bool

	drafts waiters[assistantwire.ArtifactDraftID, assistantwire.ArtifactDraftSettledEvent]
	states waiters[assistantwire.ArtifactStatePendingID, assistantwire.ArtifactStateSettledEvent]
}

// NewPort binds the publishing host.
func NewPort(host Host) *Port {
	return &Port{
		host:   host,
		drafts: newWaiters[assistantwire.ArtifactDraftID, assistantwire.ArtifactDraftSettledEvent](),
		states: newWaiters[assistantwire.ArtifactStatePendingID, assistantwire.ArtifactStateSettledEvent](),
	}
}

func (p *Port) now() time.Time {
	if p != nil && p.host != nil {
		if t := p.host.Now(); !t.IsZero() {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

func (p *Port) isBuiltinManager() bool {
	if p == nil || p.host == nil {
		return false
	}
	id := p.host.AssistantID()
	return id == "" || id == assistantwire.AssistantID
}

// Available reports whether web publishing is configured and enabled on the center Hub.
func (p *Port) Available(ctx context.Context) bool {
	if !p.isBuiltinManager() {
		return false
	}
	hub := p.host.HubClient()
	if hub == nil {
		return false
	}
	now := p.now()
	p.cfgMu.Lock()
	if p.cfgValid {
		ttl := configCacheDisabledTTL
		if p.cfgCached.Enabled {
			ttl = configCacheEnabledTTL
		}
		if now.Sub(p.cfgCachedAt) < ttl {
			enabled := p.cfgCached.Enabled
			p.cfgMu.Unlock()
			return enabled
		}
	}
	p.cfgMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cfg, err := hub.ArtifactsConfig(cctx)
	if err != nil {
		return false
	}
	p.cfgMu.Lock()
	p.cfgCached = cfg
	p.cfgCachedAt = now
	p.cfgValid = true
	p.cfgMu.Unlock()
	return cfg.Enabled
}

// OnDraftSettled receives Hub push notifications whenever a draft is published or declined
// (from either iPhone question card or Web App) and unblocks any waiting tool invocation.
func (p *Port) OnDraftSettled(ev assistantwire.ArtifactDraftSettledEvent) {
	if p != nil {
		p.dismissSettledCard(p.drafts.settle(ev.DraftID, ev.InteractionID, ev))
	}
}

// OnHubEvent dispatches Hub web-publishing settlement notifications onto the port.
func (p *Port) OnHubEvent(event string, params []byte) bool {
	switch event {
	case assistantwire.EventArtifactDraftSettled:
		var ev assistantwire.ArtifactDraftSettledEvent
		if json.Unmarshal(params, &ev) == nil {
			p.OnDraftSettled(ev)
		}
		return true
	case assistantwire.EventArtifactStateSettled:
		var ev assistantwire.ArtifactStateSettledEvent
		if json.Unmarshal(params, &ev) == nil {
			p.OnStateSettled(ev)
		}
		return true
	default:
		return false
	}
}

// OnStateSettled receives Hub push notifications whenever a pending public-read state change
// is confirmed, declined, cancelled, or fails to apply, unblocking any waiting tool call.
func (p *Port) OnStateSettled(ev assistantwire.ArtifactStateSettledEvent) {
	if p != nil {
		p.dismissSettledCard(p.states.settle(ev.PendingID, ev.InteractionID, ev))
	}
}

func (p *Port) dismissSettledCard(id wireids.InteractionID) {
	if id != "" && p.host != nil {
		go p.host.DismissQuestion(context.Background(), string(id))
	}
}

// An answer allows time for a hub receipt. Only the receipt can confirm the operation.
func (p *Port) askConfirmation(ctx context.Context, card proto.Interaction) bool {
	resolution, err := p.host.AskQuestion(ctx, card)
	return err == nil && !resolution.Cancel && !resolution.Dismiss
}

func (p *Port) resolveTargetMachine(ctx context.Context, callerMachine, query string) (string, error) {
	if query == "" {
		return p.host.CanonicalMachine(callerMachine), nil
	}
	phys := p.host.PhysicalDevices()
	if phys == nil {
		return "", fmt.Errorf("cannot resolve machine %q: physical devices unavailable", query)
	}
	raw := p.host.DeviceList(ctx)
	catalog := make([]devices.Summary, len(raw))
	for i, m := range raw {
		catalog[i] = devices.Summary{ID: m.ID, Name: m.Name, SSHHost: m.SSHHost, Home: m.Home, Online: m.Online}
	}
	id, name, ok := filetransfer.Target(phys, catalog, query)
	if !ok {
		return "", fmt.Errorf("no machine found matching %q", query)
	}
	if err := p.host.MachineTrust(ctx, id); err != nil {
		return "", fmt.Errorf("%s is not confirmed yet", name)
	}
	return id, nil
}

// Execute runs one web_publish tool call (publish, list, or withdraw).
func (p *Port) Execute(ctx context.Context, caller assistantwire.WebPublishCaller, req assistantwire.WebPublishRequest) (assistantwire.WebPublishResult, error) {
	resolved, err := p.checkCaller(ctx, caller)
	if err != nil {
		return assistantwire.WebPublishResult{}, err
	}
	return p.execute(ctx, caller, resolved, req)
}

func (p *Port) execute(ctx context.Context, caller assistantwire.WebPublishCaller, resolved resolvedCaller, req assistantwire.WebPublishRequest) (assistantwire.WebPublishResult, error) {
	if !req.Action.Valid() {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: invalid action %q (use publish, list, withdraw, unpublish, state_list, state_get, state_set, state_delete, or guest_append)", req.Action)
	}
	if !req.NetworkLevel.Valid() {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: invalid network_level %q (use offline, standard, or open)", req.NetworkLevel)
	}
	if !req.DownloadsPolicy.Valid() {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: invalid downloads_policy %q (use allow or deny)", req.DownloadsPolicy)
	}

	hub := p.host.HubClient()
	if hub == nil {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: hub connection does not support web publishing")
	}
	cfg, err := hub.ArtifactsConfig(ctx)
	if err != nil {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: read hub configuration: %w", err)
	}
	if !cfg.Enabled {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: web publishing is not configured on this hub")
	}

	action := req.Action
	if action == "" {
		action = assistantwire.WebPublishActionPublish
	}
	switch action {
	case assistantwire.WebPublishActionList:
		res, err := resolved.listSnapshots(ctx, hub)
		if err != nil {
			return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
		}
		return assistantwire.WebPublishResult{
			Status:    assistantwire.WebPublishOutcomeListed,
			Artifacts: res.Artifacts,
			Drafts:    res.Drafts,
		}, nil

	case assistantwire.WebPublishActionWithdraw:
		if strings.TrimSpace(string(req.DraftID)) == "" {
			return assistantwire.WebPublishResult{}, errors.New("web_publish: draft_id is required for action=withdraw")
		}
		res, err := hub.ArtifactsDraftWithdraw(ctx, assistantwire.ArtifactDraftWithdrawParams{
			DraftID:        req.DraftID,
			SourceKind:     resolved.SourceKind,
			MachineID:      wireids.MachineID(resolved.CanonMachine),
			ConversationID: wireids.ConversationID(resolved.SessionID),
		})
		if err != nil {
			return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
		}
		if w := p.drafts.active(req.DraftID); w != nil {
			w.resolve(assistantwire.ArtifactDraftSettledEvent{
				DraftID:       req.DraftID,
				InteractionID: w.interactionID,
				Status:        assistantwire.ArtifactDraftWithdrawn,
			})
			if w.interactionID != "" {
				p.host.DismissQuestion(ctx, string(w.interactionID))
			}
		}
		return assistantwire.WebPublishResult{
			Status:  assistantwire.WebPublishOutcomeWithdrawn,
			DraftID: res.DraftID,
		}, nil

	case assistantwire.WebPublishActionUnpublish:
		res, err := resolved.revokeSnapshot(ctx, hub, req.TargetArtifactID, req.Note)
		if err != nil {
			return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
		}
		msg := "Unpublished the page; its public link is now disabled."
		if !res.Unpublished {
			msg = "This page was already unpublished."
		}
		return assistantwire.WebPublishResult{
			Status:     assistantwire.WebPublishOutcomeUnpublished,
			ArtifactID: res.ArtifactID,
			Message:    msg,
		}, nil

	case assistantwire.WebPublishActionPublish:
		res, err := p.executePublish(ctx, hub, cfg, caller, resolved, req)
		if err == nil && res.Status != assistantwire.WebPublishOutcomeDeclined && res.Status != assistantwire.WebPublishOutcomeCancelled {
			p.observePublishVisibleWrite(req)
		}
		return res, err
	case assistantwire.WebPublishActionStateList:
		return p.executeStateList(ctx, hub, resolved, req)
	case assistantwire.WebPublishActionStateGet:
		return p.executeStateGet(ctx, hub, resolved, req)
	case assistantwire.WebPublishActionStateSet:
		return p.executeStateSet(ctx, hub, caller, resolved, req)
	case assistantwire.WebPublishActionStateDelete:
		return p.executeStateDelete(ctx, hub, resolved, req)
	case assistantwire.WebPublishActionGuestAppend:
		return p.executeGuestAppend(ctx, hub, resolved, req)
	default:
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: unsupported action %q", action)
	}
}

func (p *Port) executePublish(
	ctx context.Context,
	hub HubClient,
	cfg assistantwire.ArtifactBusConfig,
	caller assistantwire.WebPublishCaller,
	resolved resolvedCaller,
	req assistantwire.WebPublishRequest,
) (assistantwire.WebPublishResult, error) {
	sourceCount := 0
	if strings.TrimSpace(req.HTML) != "" {
		sourceCount++
	}
	if strings.TrimSpace(req.SourcePath) != "" {
		sourceCount++
	}
	if req.FromView != nil {
		sourceCount++
	}
	if sourceCount != 1 {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: specify exactly one of html, source_path, or from_view")
	}
	if req.SuggestedExpiryDays != nil {
		switch *req.SuggestedExpiryDays {
		case 0, 1, 7, 30:
		default:
			return assistantwire.WebPublishResult{}, errors.New("web_publish: suggested_expiry_days must be 1, 7, 30, or 0 (long-term)")
		}
	}

	limits := limitsFromConfig(cfg)
	title := strings.TrimSpace(req.Title)
	summary := strings.TrimSpace(req.Summary)

	var rawFiles []bundleFile
	switch {
	case strings.TrimSpace(req.HTML) != "":
		rawFiles = []bundleFile{{
			path:  "index.html",
			bytes: wrapHTMLIfFragment(req.HTML, title),
		}}
	case req.FromView != nil:
		if resolved.SourceKind != assistantwire.ArtifactSourceAssistantTool {
			return assistantwire.WebPublishResult{}, errors.New("web_publish: from_view is only supported in assistant conversations")
		}
		if req.FromView.ID == "" || req.FromView.Version < 1 {
			return assistantwire.WebPublishResult{}, errors.New("web_publish: from_view requires id and positive version")
		}
		htmlBody, viewTitle, err := p.host.ReadViewHTML(ctx, string(caller.MachineID), resolved.SessionID, string(req.FromView.ID), req.FromView.Version)
		if err != nil {
			return assistantwire.WebPublishResult{}, err
		}
		if title == "" {
			title = strings.TrimSpace(viewTitle)
		}
		rawFiles = []bundleFile{{
			path:  "index.html",
			bytes: wrapHTMLIfFragment(htmlBody, title),
		}}
	default:
		isAssistant := resolved.SourceKind == assistantwire.ArtifactSourceAssistantTool
		execMachine := p.host.ExecutionMachine(ctx, string(caller.MachineID), resolved.SessionID, isAssistant)
		reqMachine := strings.TrimSpace(req.Machine)
		targetMachine, err := p.resolveTargetMachine(ctx, execMachine, reqMachine)
		if err != nil {
			return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: %w", err)
		}
		packCwd := ""
		if reqMachine == "" {
			packCwd = resolved.SessionCwd
		}
		files, fallbackName, err := p.readSourcePath(ctx, targetMachine, strings.TrimSpace(req.SourcePath), packCwd, limits)
		if err != nil {
			return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: %w", err)
		}
		if title == "" {
			title = strings.TrimSuffix(strings.TrimSuffix(fallbackName, ".zip"), ".html")
		}
		rawFiles = files
	}

	if title == "" && req.TargetArtifactID == "" {
		title = "Untitled page"
	}

	files, manifestEntries, err := prepareBundle(rawFiles, limits)
	if err != nil {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: %w", err)
	}

	// Enforce outbound privacy confirmation for sensitive spaces before uploading any bytes to Hub.
	rawArgs, _ := json.Marshal(req)
	outboundTitle := cmp.Or(title, "Untitled page")
	if err := p.host.ConfirmOutboundOrErr(ctx, string(caller.MachineID), resolved.SessionID, "", "", assistantwire.ArtifactToolName, bundlePreviewText(outboundTitle, summary, files), "web_publish: "+outboundTitle, rawArgs, "nothing was published"); err != nil {
		return assistantwire.WebPublishResult{}, err
	}

	if err := uploadMissingBlobs(ctx, hub, files); err != nil {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: %w", err)
	}

	submitRes, err := resolved.submitSnapshot(ctx, hub, assistantwire.ArtifactDraftSubmitParams{
		TargetArtifactID:    req.TargetArtifactID,
		Title:               title,
		Summary:             summary,
		NetworkLevel:        string(req.NetworkLevel),
		DownloadsPolicy:     req.DownloadsPolicy,
		SuggestedExpiryDays: req.SuggestedExpiryDays,
		Note:                strings.TrimSpace(req.Note),
		Files:               manifestEntries,
	})
	if err != nil {
		return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
	}

	if submitRes.Status == assistantwire.ArtifactSubmitAutoUpdated {
		return assistantwire.WebPublishResult{
			Status:         assistantwire.WebPublishOutcomeAutoUpdated,
			ArtifactID:     submitRes.ArtifactID,
			Version:        submitRes.Version,
			URL:            submitRes.URL,
			AutoUpdate:     true,
			ExpiresAt:      submitRes.ExpiresAt,
			NetworkLevel:   submitRes.NetworkLevel,
			AllowDownloads: submitRes.AllowDownloads,
			Warnings:       submitRes.Warnings,
			Message:        "Updated the published page automatically.",
		}, nil
	}

	cardTitle := cmp.Or(strings.TrimSpace(submitRes.Title), title, "Untitled page")
	cardSummary := cmp.Or(strings.TrimSpace(submitRes.Summary), summary)
	card := buildConfirmCard(p.host.Lang(ctx), p.now(), resolved, cardTitle, cardSummary, req.TargetArtifactID, submitRes)
	ixID := wireids.InteractionID(card.interaction.ID)
	waiter := p.drafts.register(submitRes.DraftID, ixID)
	defer p.drafts.unregister(waiter)

	if err := hub.ArtifactsDraftBindCard(ctx, assistantwire.ArtifactDraftBindCardParams{
		DraftID:          submitRes.DraftID,
		ExpectedRevision: submitRes.Revision,
		InteractionID:    ixID,
		QuestionText:     card.questionText,
		PublishLabel:     card.publishLabel,
		PublishAutoLabel: card.publishAutoLabel,
		DeclineLabel:     card.declineLabel,
	}); err != nil {
		return assistantwire.WebPublishResult{}, fmt.Errorf("web_publish: bind confirmation card: %w", err)
	}

	settled, hasSettled := waiter.wait(ctx, p.askConfirmation(ctx, card.interaction))

	if hasSettled {
		switch settled.Status {
		case assistantwire.ArtifactDraftPublished:
			return assistantwire.WebPublishResult{
				Status:         assistantwire.WebPublishOutcomePublished,
				DraftID:        submitRes.DraftID,
				ArtifactID:     settled.ArtifactID,
				Version:        settled.Version,
				URL:            settled.URL,
				AutoUpdate:     settled.AutoUpdate,
				ExpiresAt:      settled.ExpiresAt,
				NetworkLevel:   submitRes.NetworkLevel,
				AllowDownloads: submitRes.AllowDownloads,
				FallbackReason: submitRes.FallbackReason,
				Warnings:       submitRes.Warnings,
				Message:        "Published after owner confirmation.",
			}, nil
		case assistantwire.ArtifactDraftWithdrawn:
			return assistantwire.WebPublishResult{
				Status:  assistantwire.WebPublishOutcomeWithdrawn,
				DraftID: submitRes.DraftID,
				Message: "Draft was withdrawn before publishing.",
			}, nil
		default:
			return assistantwire.WebPublishResult{
				Status:         assistantwire.WebPublishOutcomeDeclined,
				DraftID:        submitRes.DraftID,
				FallbackReason: submitRes.FallbackReason,
				Warnings:       submitRes.Warnings,
				Message:        "The owner chose not to publish this page.",
			}, nil
		}
	}

	// Never return a public URL when confirmation was cancelled, timed out, or not settled.
	return assistantwire.WebPublishResult{
		Status:         assistantwire.WebPublishOutcomeCancelled,
		DraftID:        submitRes.DraftID,
		FallbackReason: submitRes.FallbackReason,
		Warnings:       submitRes.Warnings,
		Message:        "Confirmation ended without publishing; no public page was created.",
	}, nil
}

func (p *Port) formatHubError(ctx context.Context, err error) error {
	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) && rpcErr.Code == "manager_owner_unbound" {
		return errors.New(i18n.T(p.host.Lang(ctx).Or(i18n.En), "artifacts.manager_owner_unbound"))
	}
	return fmt.Errorf("web_publish: %w", err)
}

func stateCallerOf(resolved resolvedCaller) assistantwire.ArtifactStateCaller {
	return assistantwire.ArtifactStateCaller{
		SourceKind:     resolved.SourceKind,
		MachineID:      wireids.MachineID(resolved.CanonMachine),
		ConversationID: wireids.ConversationID(resolved.SessionID),
		Interactive:    resolved.Interactive,
	}
}

func (p *Port) executeStateList(ctx context.Context, hub HubClient, resolved resolvedCaller, req assistantwire.WebPublishRequest) (assistantwire.WebPublishResult, error) {
	if strings.TrimSpace(string(req.TargetArtifactID)) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: target_artifact_id is required for action=state_list")
	}
	if !req.Scope.Valid() {
		return assistantwire.WebPublishResult{}, errStateScope
	}
	if req.Limit < 0 {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: limit must be non-negative")
	}
	res, err := hub.ArtifactsStateList(ctx, assistantwire.ArtifactStateListParams{
		ArtifactStateCaller: stateCallerOf(resolved),
		ArtifactID:          req.TargetArtifactID,
		Scope:               req.Scope,
		Prefix:              req.Prefix,
		Limit:               req.Limit,
		Cursor:              req.Cursor,
		IncludeValues:       req.IncludeValues,
	})
	if err != nil {
		return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
	}
	return assistantwire.WebPublishResult{
		Status:     assistantwire.WebPublishOutcomeStateListed,
		DataTrust:  assistantwire.ArtifactStateDataTrust,
		ArtifactID: res.ArtifactID,
		Scope:      res.Scope,
		StateItems: res.Items,
		NextCursor: res.NextCursor,
	}, nil
}

func (p *Port) executeStateGet(ctx context.Context, hub HubClient, resolved resolvedCaller, req assistantwire.WebPublishRequest) (assistantwire.WebPublishResult, error) {
	if strings.TrimSpace(string(req.TargetArtifactID)) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: target_artifact_id is required for action=state_get")
	}
	if !req.Scope.Valid() {
		return assistantwire.WebPublishResult{}, errStateScope
	}
	if strings.TrimSpace(req.Key) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: key is required for action=state_get")
	}
	res, err := hub.ArtifactsStateGet(ctx, assistantwire.ArtifactStateGetParams{
		ArtifactStateCaller: stateCallerOf(resolved),
		ArtifactID:          req.TargetArtifactID,
		Scope:               req.Scope,
		Key:                 req.Key,
	})
	if err != nil {
		return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
	}
	if !res.Found {
		return assistantwire.WebPublishResult{
			Status:     assistantwire.WebPublishOutcomeStateNotFound,
			DataTrust:  assistantwire.ArtifactStateDataTrust,
			ArtifactID: res.ArtifactID,
			Scope:      res.Scope,
		}, nil
	}
	return assistantwire.WebPublishResult{
		Status:     assistantwire.WebPublishOutcomeStateRead,
		DataTrust:  assistantwire.ArtifactStateDataTrust,
		ArtifactID: res.ArtifactID,
		Scope:      res.Scope,
		StateItem:  res.Item,
	}, nil
}

func (p *Port) executeStateSet(ctx context.Context, hub HubClient, caller assistantwire.WebPublishCaller, resolved resolvedCaller, req assistantwire.WebPublishRequest) (assistantwire.WebPublishResult, error) {
	if !resolved.Interactive {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: scheduled routines and background supervision have read-only access to published page data")
	}
	if strings.TrimSpace(string(req.TargetArtifactID)) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: target_artifact_id is required for action=state_set")
	}
	if !req.Scope.Valid() {
		return assistantwire.WebPublishResult{}, errStateScope
	}
	if req.Scope == assistantwire.ArtifactStateScopeGuestAppend {
		return assistantwire.WebPublishResult{}, errGuestAppendSet
	}
	if strings.TrimSpace(req.Key) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: key is required for action=state_set")
	}
	if len(bytes.TrimSpace(req.Value)) == 0 {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: value is required for action=state_set")
	}
	if req.IfMatch != nil && *req.IfMatch < 0 {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: if_match must be non-negative")
	}
	if req.Scope == assistantwire.ArtifactStateScopePublicRead {
		rawArgs, _ := json.Marshal(req)
		if err := p.host.ConfirmOutboundOrErr(ctx, string(caller.MachineID), resolved.SessionID, "", "", assistantwire.ArtifactToolName, req.Key+"\n"+string(req.Value), "web_publish state_set: "+req.Key, rawArgs, "page public data was not changed"); err != nil {
			return assistantwire.WebPublishResult{}, err
		}
	}
	res, err := hub.ArtifactsStateSet(ctx, assistantwire.ArtifactStateSetParams{
		ArtifactStateCaller: stateCallerOf(resolved),
		ArtifactID:          req.TargetArtifactID,
		Scope:               req.Scope,
		Key:                 req.Key,
		Value:               req.Value,
		IfMatch:             req.IfMatch,
	})
	if err != nil {
		return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
	}
	if res.Status == assistantwire.ArtifactStateStatusApplied {
		return assistantwire.WebPublishResult{
			Status:     assistantwire.WebPublishOutcomeStateWritten,
			DataTrust:  assistantwire.ArtifactStateDataTrust,
			ArtifactID: res.ArtifactID,
			Scope:      res.Scope,
			StateItem:  res.Item,
			Message:    "Updated the page's data.",
		}, nil
	}
	return p.confirmPublicStateWrite(ctx, hub, resolved, assistantwire.ArtifactStateOpSet, res.PendingID, res.ArtifactID, res.ArtifactTitle, res.Key, res.ValueBytes, res.ValuePreview)
}

func (p *Port) executeStateDelete(ctx context.Context, hub HubClient, resolved resolvedCaller, req assistantwire.WebPublishRequest) (assistantwire.WebPublishResult, error) {
	if !resolved.Interactive {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: scheduled routines and background supervision have read-only access to published page data")
	}
	if strings.TrimSpace(string(req.TargetArtifactID)) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: target_artifact_id is required for action=state_delete")
	}
	if !req.Scope.Valid() {
		return assistantwire.WebPublishResult{}, errStateScope
	}
	if strings.TrimSpace(req.Key) == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: key is required for action=state_delete")
	}
	if req.IfMatch != nil && *req.IfMatch < 0 {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: if_match must be non-negative")
	}
	res, err := hub.ArtifactsStateDelete(ctx, assistantwire.ArtifactStateDeleteParams{
		ArtifactStateCaller: stateCallerOf(resolved),
		ArtifactID:          req.TargetArtifactID,
		Scope:               req.Scope,
		Key:                 req.Key,
		IfMatch:             req.IfMatch,
	})
	if err != nil {
		return assistantwire.WebPublishResult{}, p.formatHubError(ctx, err)
	}
	if res.Status == assistantwire.ArtifactStateStatusApplied {
		if !res.Deleted {
			return assistantwire.WebPublishResult{
				Status:     assistantwire.WebPublishOutcomeStateNotFound,
				DataTrust:  assistantwire.ArtifactStateDataTrust,
				ArtifactID: res.ArtifactID,
				Scope:      res.Scope,
				Message:    "The key was not present in the page's data.",
			}, nil
		}
		return assistantwire.WebPublishResult{
			Status:     assistantwire.WebPublishOutcomeStateDeleted,
			DataTrust:  assistantwire.ArtifactStateDataTrust,
			ArtifactID: res.ArtifactID,
			Scope:      res.Scope,
			Message:    "Deleted the key from the page's data.",
		}, nil
	}
	return p.confirmPublicStateWrite(ctx, hub, resolved, assistantwire.ArtifactStateOpDelete, res.PendingID, res.ArtifactID, res.ArtifactTitle, res.Key, 0, "")
}

func (p *Port) confirmPublicStateWrite(
	ctx context.Context,
	hub HubClient,
	resolved resolvedCaller,
	op assistantwire.ArtifactStateOp,
	pendingID assistantwire.ArtifactStatePendingID,
	artifactID assistantwire.ArtifactID,
	title, key string,
	valueBytes int,
	valuePreview string,
) (assistantwire.WebPublishResult, error) {
	if pendingID == "" {
		return assistantwire.WebPublishResult{}, errors.New("web_publish: missing pending confirmation identifier for public page data change")
	}
	card := buildStateConfirmCard(p.host.Lang(ctx), p.now(), resolved, op, pendingID, artifactID, title, key, valueBytes, valuePreview)
	settled, hasSettled, err := p.awaitStateConfirmation(ctx, hub, pendingID, card)
	if err != nil {
		return assistantwire.WebPublishResult{}, err
	}
	if hasSettled {
		switch settled.Status {
		case assistantwire.ArtifactStateSettledApplied:
			if op == assistantwire.ArtifactStateOpDelete {
				if !settled.Deleted {
					return assistantwire.WebPublishResult{
						Status:     assistantwire.WebPublishOutcomeStateNotFound,
						DataTrust:  assistantwire.ArtifactStateDataTrust,
						ArtifactID: artifactID,
						Scope:      assistantwire.ArtifactStateScopePublicRead,
						Message:    "The key was not present in the page's public data.",
					}, nil
				}
				return assistantwire.WebPublishResult{
					Status:     assistantwire.WebPublishOutcomeStateDeleted,
					DataTrust:  assistantwire.ArtifactStateDataTrust,
					ArtifactID: artifactID,
					Scope:      assistantwire.ArtifactStateScopePublicRead,
					Message:    "Deleted the key from the page's public data after owner confirmation.",
				}, nil
			}
			return assistantwire.WebPublishResult{
				Status:     assistantwire.WebPublishOutcomeStateWritten,
				DataTrust:  assistantwire.ArtifactStateDataTrust,
				ArtifactID: artifactID,
				Scope:      assistantwire.ArtifactStateScopePublicRead,
				StateItem:  settled.Item,
				Message:    "Updated the page's public data after owner confirmation.",
			}, nil
		case assistantwire.ArtifactStateSettledDeclined:
			return assistantwire.WebPublishResult{
				Status:     assistantwire.WebPublishOutcomeDeclined,
				ArtifactID: artifactID,
				Scope:      assistantwire.ArtifactStateScopePublicRead,
				Message:    "The owner chose not to change the page's public data.",
			}, nil
		case assistantwire.ArtifactStateSettledFailed:
			code := cmp.Or(settled.ErrorCode, "unavailable")
			msg := cmp.Or(settled.ErrorMessage, "could not apply public page data change")
			return assistantwire.WebPublishResult{}, p.formatHubError(ctx, &rpc.Error{Code: code, Message: msg})
		default:
			return assistantwire.WebPublishResult{
				Status:     assistantwire.WebPublishOutcomeCancelled,
				ArtifactID: artifactID,
				Scope:      assistantwire.ArtifactStateScopePublicRead,
				Message:    "Confirmation ended without changing the page's public data.",
			}, nil
		}
	}

	return assistantwire.WebPublishResult{
		Status:     assistantwire.WebPublishOutcomeCancelled,
		ArtifactID: artifactID,
		Scope:      assistantwire.ArtifactStateScopePublicRead,
		Message:    "Confirmation ended without changing the page's public data.",
	}, nil
}

// awaitStateConfirmation binds card to the hub's pending change, asks the owner, and returns the settled outcome.
// When nothing settled (cancelled, dismissed, timed out), it cancels the pending change on the hub, so a late answer
// can never apply it, and dismisses the card.
func (p *Port) awaitStateConfirmation(ctx context.Context, hub HubClient, pendingID assistantwire.ArtifactStatePendingID, card stateConfirmCardSpec) (assistantwire.ArtifactStateSettledEvent, bool, error) {
	ixID := wireids.InteractionID(card.interaction.ID)
	waiter := p.states.register(pendingID, ixID)
	defer p.states.unregister(waiter)
	cancelPending := func() {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = hub.ArtifactsStateCancel(cancelCtx, assistantwire.ArtifactStateCancelParams{PendingID: pendingID})
		cancel()
	}
	if err := hub.ArtifactsStateBindCard(ctx, assistantwire.ArtifactStateBindCardParams{
		PendingID:     pendingID,
		InteractionID: ixID,
		QuestionText:  card.questionText,
		ConfirmLabel:  card.confirmLabel,
		DeclineLabel:  card.declineLabel,
	}); err != nil {
		cancelPending()
		return assistantwire.ArtifactStateSettledEvent{}, false, fmt.Errorf("web_publish: bind confirmation card: %w", err)
	}

	settled, hasSettled := waiter.wait(ctx, p.askConfirmation(ctx, card.interaction))
	if !hasSettled {
		cancelPending()
		p.host.DismissQuestion(context.Background(), string(ixID))
	}
	return settled, hasSettled, nil
}
