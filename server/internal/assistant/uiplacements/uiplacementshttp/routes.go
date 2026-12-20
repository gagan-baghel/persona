// Package uiplacementshttp serves the Manager's placement resource over HTTP.
//
//persona:layer application
package uiplacementshttp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistant/uiplacements/uiplacementsadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	maxOperations      = 64
	maxConfirmedLeaves = 256
	maxRecordBytes     = 256 << 10
)

// Store provides a read of the committed row and an atomic edit, including first write.
type Store interface {
	Setting(context.Context, string, any) (bool, error)
	UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
}

type handler struct {
	manager       assistantwire.UIPlacementManagerID
	store         func() Store
	publish       func(context.Context, assistantwire.UIPlacementInvalidation)
	initialPublic func() []assistantwire.UIPlacementBucket
	public        assistantwire.UIPlacementRecommendation
	presentation  assistantwire.UIPlacementRecommendation
	// backgroundActivity bridges the core/message.background-activity leaf to the canonical
	// assistant.main_background_folded setting. Nil in unit tests and deployments without the
	// assistant profile seam; the catalog and generic placement behavior still work without it.
	backgroundActivity *BackgroundActivityBridge
}

// RouteOption configures optional handler seams.
type RouteOption func(*handler)

// WithBackgroundActivityBridge installs the single-source bridge for the background-activity leaf.
func WithBackgroundActivityBridge(bridge *BackgroundActivityBridge) RouteOption {
	return func(h *handler) { h.backgroundActivity = bridge }
}

// Routes binds each exact resource to this Manager and its independently stored owner records. The variadic options
// keep the historical five-argument call sites (including tests) unchanged.
func Routes(bind func(string, http.HandlerFunc), manager string, store func() Store, publish func(context.Context, assistantwire.UIPlacementInvalidation), initialPublic func() []assistantwire.UIPlacementBucket, options ...RouteOption) {
	h := handler{manager: assistantwire.UIPlacementManagerID(manager), store: store, publish: publish,
		initialPublic: initialPublic, public: publicRecommendation()}
	h.presentation = presentationRecommendation(h.public)
	for _, option := range options {
		option(&h)
	}
	bind(assistantwire.RouteUIPlacementsGet, h.serve)
	bind(assistantwire.RouteUIPlacementsPatch, h.serve)
	bind(assistantwire.RoutePrivatePlacementsGet, h.serve)
	bind(assistantwire.RoutePrivatePlacementsPatch, h.serve)
}

func (h handler) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
		return
	}
	owner := assistantwire.UIPlacementOwnerRef{
		HubScope: r.Header.Get(assistantwire.UIPlacementHubHeader), ManagerID: h.manager,
		Kind: assistantwire.UIPlacementOwnerKindHubPublic,
	}
	if id := r.PathValue("id"); id != "" {
		if id != h.manager.String() {
			reject(w, assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeOwnerMismatch})
			return
		}
		owner.Kind = assistantwire.UIPlacementOwnerKindAssistantPrivate
	}
	st := h.store()
	if owner.HubScope == "" || st == nil {
		unavailable(w)
		return
	}
	view := placementView{recommendation: h.public}
	if values, requested := r.URL.Query()["view"]; requested {
		if owner.Kind != assistantwire.UIPlacementOwnerKindHubPublic || len(values) != 1 || values[0] != assistantwire.CapabilityUIPlacementsEntryPresentationV1 {
			reject(w, assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeInvalidOperation})
			return
		}
		view = placementView{recommendation: h.presentation, unified: true}
	} else if owner.Kind == assistantwire.UIPlacementOwnerKindAssistantPrivate {
		var err error
		view.recommendation, err = privateRecommendation(r.Context(), st)
		if err != nil {
			unavailable(w)
			return
		}
	}
	if r.Method == http.MethodPatch {
		h.patch(w, r, st, owner, view)
	} else {
		h.get(w, r, st, owner, view)
	}
}

type placementView struct {
	recommendation assistantwire.UIPlacementRecommendation
	unified        bool
}

func (view placementView) record(raw json.RawMessage) uiplacementsadapt.Record {
	return uiplacementsadapt.Record{Stored: raw, EntryPresentation: view.unified}
}

// committedBackgroundVisibility resolves the managed leaf's effective visibility from a committed placement row with
// the same adapter projection the read path uses. The fold toggle is one global product decision, so the global sheet
// is authoritative; a form-factor sheet is only a fallback for rows that project no global bucket. ok is false when
// the row cannot be read or the leaf is absent from every projection. This reads the stored placement result only: it
// deliberately does not apply canonical reconciliation, so callers can diff two committed placement states.
func committedBackgroundVisibility(raw json.RawMessage, view placementView) (assistantwire.UIPlacementVisibility, bool) {
	state, err := uiplacementsadapt.Read(view.record(raw), view.recommendation)
	if err != nil {
		return "", false
	}
	var fallback assistantwire.UIPlacementVisibility
	var haveFallback bool
	for _, bucket := range state.Effective {
		if bucket.RegionID != messageProcessBlocks {
			continue
		}
		for _, entry := range bucket.Entries {
			if entry.ID != messageBackgroundActivity {
				continue
			}
			if bucket.Scope == "global" {
				return entry.Visibility, true
			}
			if !haveFallback {
				fallback, haveFallback = entry.Visibility, true
			}
		}
	}
	return fallback, haveFallback
}

// A Manager can be rebound to another Hub. A previously accepted layout belongs to its original complete owner.
func settingKey(owner assistantwire.UIPlacementOwnerRef) string {
	return strings.Join([]string{"ui_placements", string(owner.Kind), owner.HubScope, owner.ManagerID.String()}, "/")
}

func (h handler) get(w http.ResponseWriter, r *http.Request, st Store, owner assistantwire.UIPlacementOwnerRef, view placementView) {
	ctx, key := r.Context(), settingKey(owner)
	var stored json.RawMessage
	found, err := st.Setting(ctx, key, &stored)
	if err == nil && !found {
		stored, err = st.UpdateSetting(ctx, key, func(current json.RawMessage) (json.RawMessage, error) {
			if len(current) != 0 {
				return nil, nil
			}
			baseline := view.recommendation.Baseline
			if owner.Kind == assistantwire.UIPlacementOwnerKindHubPublic {
				baseline = h.public.Baseline
				if h.initialPublic != nil {
					baseline = h.initialPublic()
				}
			}
			row, err := uiplacementsadapt.Initialize(uiplacementsadapt.Record{}, owner, newRevision(), baseline)
			if len(row.Stored) > maxRecordBytes {
				return nil, errRecordTooLarge
			}
			return row.Stored, err
		})
	}
	if err != nil {
		unavailable(w)
		return
	}
	state, err := uiplacementsadapt.Read(view.record(stored), view.recommendation)
	if err != nil || state.Layout.Owner != owner {
		unavailable(w)
		return
	}
	// The canonical fold bool wins on every read (legacy and negotiated presentation views), so historical rows and
	// rows edited from another side converge. A canonical read failure leaves the stored projection usable; the
	// settings layer serves its last-good value.
	if h.backgroundActivity != nil && owner.Kind == assistantwire.UIPlacementOwnerKindHubPublic {
		_ = h.backgroundActivity.Reconcile(ctx, &state)
	}
	apierr.WriteJSON(w, state)
}

var errRecordTooLarge = errors.New("placement setting exceeds its size limit")

func (h handler) patch(w http.ResponseWriter, r *http.Request, st Store, owner assistantwire.UIPlacementOwnerRef, view placementView) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, assistantwire.UIPlacementBodyMax))
	if err != nil {
		reqbody.WriteErr(w, err, err)
		return
	}
	var req assistantwire.UIPlacementPatch
	if err := jsonv2.Unmarshal(body, &req); err != nil {
		reject(w, assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeInvalidOperation})
		return
	}
	if !validateBackgroundActivityOps(req.Operations) {
		reject(w, assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeInvalidOperation})
		return
	}
	var result uiplacementsadapt.Record
	var beforeVis assistantwire.UIPlacementVisibility
	var beforeOK bool
	_, err = st.UpdateSetting(r.Context(), settingKey(owner), func(current json.RawMessage) (json.RawMessage, error) {
		switch {
		case req.Owner != owner:
			result.Rejection = &assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeOwnerMismatch}
		case !validBatchSize(req.Operations):
			result.Rejection = &assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeInvalidOperation}
		case len(current) == 0:
			result.Rejection = &assistantwire.UIPlacementRejection{Code: assistantwire.UIPlacementRejectCodeRevisionConflict, Reread: true}
		default:
			// Capture the pre-commit placement visibility from the same row the adapter patches, so the post-commit
			// sync can tell a leaf move (clear/adopt/undo) from an unrelated edit.
			beforeVis, beforeOK = committedBackgroundVisibility(current, view)
			update, err := uiplacementsadapt.Patch(view.record(current), view.recommendation, req, newRevision())
			if err != nil {
				return nil, err
			}
			if len(update.Stored) > maxRecordBytes {
				return nil, errRecordTooLarge
			}
			result = update
		}
		return result.Stored, nil
	})
	switch {
	case errors.Is(err, errRecordTooLarge):
		apierr.WriteCode(w, http.StatusRequestEntityTooLarge, proto.CodeTooLarge, errors.New(http.StatusText(http.StatusRequestEntityTooLarge)))
	case err != nil:
		unavailable(w)
	case result.Rejection != nil:
		reject(w, *result.Rejection)
	default:
		scopes := result.Scopes
		if len(scopes) == 0 {
			scopes = changedScopes(req.Operations)
		}
		// Converge the canonical profile bool with the committed placement leaf on both wire views. The placement
		// row remains the generic layout/revision record; read-side reconciliation makes the bool authoritative.
		//
		// Sync from the committed result rather than the request op: clear_override, adopt_recommendation and
		// undo_grouped_adoption do not carry the final visibility, and the adapter resolves it. An explicit leaf
		// set always expresses intent (including a same-value rewrite that must win over an out-of-band canonical
		// change); every other batch syncs only when the committed leaf actually moved, so an unrelated layout edit
		// never clobbers a fold value changed from another surface.
		if h.backgroundActivity != nil && owner.Kind == assistantwire.UIPlacementOwnerKindHubPublic {
			afterVis, afterOK := committedBackgroundVisibility(result.Stored, view)
			requestedVis, explicitSet := backgroundActivityVisibility(req.Operations)
			touched := backgroundActivityVisibilityTouched(req.Operations)
			moved := afterOK && beforeOK && beforeVis != afterVis
			// Explicit leaf edits always express intent; target-less grouped undo is caught by the move diff.
			if (touched || moved) && afterOK {
				if err := h.backgroundActivity.SetVisibility(r.Context(), afterVis); err != nil {
					unavailable(w)
					return
				}
			} else if explicitSet {
				// Projection unreadable but the validated request carries the value; preserve the direct-write seam.
				if err := h.backgroundActivity.SetVisibility(r.Context(), requestedVis); err != nil {
					unavailable(w)
					return
				}
			}
		}
		notify(r.Context(), h.publish, assistantwire.UIPlacementInvalidation{
			Owner: owner, Revision: result.Receipt.Layout.Revision, Scopes: scopes,
		})
		apierr.WriteJSON(w, result.Receipt)
	}
}

func notify(ctx context.Context, publish func(context.Context, assistantwire.UIPlacementInvalidation), event assistantwire.UIPlacementInvalidation) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	publish(ctx, event)
}

func validBatchSize(operations []assistantwire.UIPlacementOp) bool {
	if len(operations) == 0 || len(operations) > maxOperations {
		return false
	}
	var confirmed int
	for _, op := range operations {
		confirmed += len(op.Confirmed)
	}
	return confirmed <= maxConfirmedLeaves
}

func changedScopes(operations []assistantwire.UIPlacementOp) []assistantwire.UIPlacementScope {
	// The adapter owns the same scope derivation for persisted markers; delegate so the HTTP broadcast and the
	// stored undo scopes never diverge. Target-less ops (protected undo) contribute no scope here.
	return uiplacementsadapt.OperationScopes(operations)
}

func newRevision() assistantwire.UIPlacementRevision {
	return assistantwire.UIPlacementRevision(rand.Text())
}

func reject(w http.ResponseWriter, rejection assistantwire.UIPlacementRejection) {
	status := http.StatusBadRequest
	switch {
	case rejection.Reread:
		status = http.StatusConflict
	case rejection.Code == assistantwire.UIPlacementRejectCodeOwnerMismatch:
		status = http.StatusForbidden
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	apierr.WriteJSON(w, rejection)
}

func unavailable(w http.ResponseWriter) {
	apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeUIPlacementsUnavailable, errors.New(http.StatusText(http.StatusServiceUnavailable)))
}
