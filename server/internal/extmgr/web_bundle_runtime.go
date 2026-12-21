package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	webBundleActionWindow = 10 * time.Second
	webBundleQueryWindow  = 5 * time.Second
)

func (h *Manager) webBundleRuntime(w http.ResponseWriter, r *http.Request, op extwire.WebBundleOperation) {
	w.Header().Set("Cache-Control", "no-store")
	proof := r.Header.Get(extwire.HeaderWebBundleOwnerProof)
	if proof == "" {
		writeWebBundleError(w, r, &rpc.Error{Code: extwire.CodeWebBundleOwner})
		return
	}
	if h.opts.Hub == nil || h.extensions == nil {
		writeWebBundleError(w, r, errBusOffline)
		return
	}
	var action extwire.WebBundleActionRequest
	var query extwire.WebBundleDataQueryRequest
	var instance extwire.WebBundleInstance
	switch op {
	case extwire.WebBundleInvoke:
		if !readWebBundleRequest(w, r, &action, &action.WebBundleInstance, extwire.WebBundleActionBytesMost, "web_bundle_invalid_action") {
			return
		}
		if !action.UserGesture {
			writeExtensionResponseError(w, r, http.StatusForbidden, "web_bundle_gesture_required", i18n.Err("web-bundle.gesture_required"))
			return
		}
		instance = action.WebBundleInstance
	case extwire.WebBundleDataQuery:
		if !readWebBundleRequest(w, r, &query, &query.WebBundleInstance, extwire.WebBundleQueryRequestBytesMost, "web_bundle_invalid_query") {
			return
		}
		instance = query.WebBundleInstance
	case extwire.WebBundleConsumeCopyRef:
		if !readWebBundleRequest(w, r, &instance, &instance, 4096, "web_bundle_invalid_request") {
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), uiTimeout)
	defer cancel()
	reply, err := buswire.Call(ctx, h.opts.Hub, extwire.WebBundleOwnerMethod, extwire.WebBundleOwnerCommand{Proof: proof})
	if err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	use := reply.Use
	if use == nil || string(use.Identity.ExtensionID) != r.PathValue("id") || string(use.Identity.PageID) != r.PathValue("page") ||
		op != extwire.WebBundleServe && instance != use.WebBundleInstance ||
		op == extwire.WebBundleServe && string(use.Digest) != r.URL.Query().Get("digest") {
		writeWebBundleError(w, r, webBundleStale())
		return
	}
	lease, p, err := h.openWebBundleUse(ctx, *use)
	if err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	defer lease.Close()
	bundle := p.ActiveWebBundle(r.PathValue("page"))
	switch op {
	case extwire.WebBundleInvoke:
		h.webBundleAction(w, r, action, p, bundle, lease)
		return
	case extwire.WebBundleDataQuery:
		h.webBundleDataQuery(w, r, query, p, bundle, lease)
		return
	case extwire.WebBundleConsumeCopyRef:
		h.consumeWebBundleCopy(w, r, lease)
		return
	}
	encoded, err := bundle.Payload(use.WebBundleInstance).Encode()
	if err != nil {
		writeExtensionResponseError(w, r, http.StatusInternalServerError, "web_bundle_payload_too_large", i18n.Err("extension-source.package_too_big"))
		return
	}
	if err := lease.Check(); err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(encoded)
}

func webBundleStale() error { return &rpc.Error{Code: extwire.CodeWebBundleStale} }

func readWebBundleRequest(w http.ResponseWriter, r *http.Request, in any, instance *extwire.WebBundleInstance, limit int64, code string) bool {
	body := http.MaxBytesReader(w, r.Body, limit)
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if dec.Decode(in) != nil || dec.Decode(new(json.RawMessage)) != io.EOF || !instance.Digest.Valid() ||
		instance.PageRevision == "" || instance.ActivationID == "" || instance.GrantID == "" {
		writeExtensionResponseError(w, r, http.StatusBadRequest, code, i18n.Err("web-bundle.invalid_request"))
		return false
	}
	return true
}

func (h *Manager) webBundleAction(w http.ResponseWriter, r *http.Request, in extwire.WebBundleActionRequest,
	p *extension.Extension, bundle *extension.WebBundleSnapshot, lease *WebBundleLease) {
	action := r.PathValue("action")
	meta, allowed := bundle.Action(action)
	if bundle.Tier() != wire.WebBundleTierPrivileged || !allowed {
		writeExtensionResponseError(w, r, http.StatusForbidden, "web_bundle_action_forbidden", i18n.Err("web-bundle.action_forbidden"))
		return
	}
	biometric := in.Confirmed && in.VerificationMethod == extwire.WebBundleBiometric
	ownerConfirmed := in.Confirmed && in.VerificationMethod == extwire.WebBundleOwnerConfirm
	if meta.Verify == wire.WebBundleVerificationBiometric && !biometric {
		writeExtensionResponseError(w, r, http.StatusForbidden, "web_bundle_biometric_required", i18n.Err("web-bundle.biometric_required"))
		return
	}
	if (meta.Confirm || meta.Destructive) && !in.Confirmed || meta.Verify == wire.WebBundleVerificationBiometricOrConfirm && !biometric && !ownerConfirmed {
		writeExtensionResponseError(w, r, http.StatusForbidden, "web_bundle_confirmation_required", i18n.Err("web-bundle.confirmation_required"))
		return
	}
	if !in.VerificationMethod.Valid() || meta.Verify != "" && !meta.Verify.Valid() {
		writeExtensionResponseError(w, r, http.StatusBadRequest, "web_bundle_invalid_action", i18n.Err("web-bundle.invalid_request"))
		return
	}
	hp, params := h.webBundleBackend(w, r, p, bundle, lease, extwire.WebBundleInvoke)
	if hp == nil {
		return
	}
	params.Action, params.Values, params.Params = action, in.Payload, in.Params
	var result struct {
		ProtectedCopy json.RawMessage     `json:"protected_copy"`
		Toast         string              `json:"toast"`
		Data          wire.WebBundleValue `json:"data"`
		View          struct {
			State extwire.WebBundlePageState `json:"state"`
		} `json:"view"`
	}
	err := hp.proc.Call(lease.Context(), extwire.MethodUIAction, params, &result)
	if err == nil && result.ProtectedCopy != nil {
		h.protectWebBundleCopy(w, r, lease, result.ProtectedCopy)
		return
	}
	reply := extwire.WebBundleActionResponse{Toast: result.Toast, State: result.View.State, Data: result.Data}
	writeWebBundleReply(w, r, lease, extwire.WebBundleInvoke, reply, err != nil)
}

func (h *Manager) webBundleDataQuery(w http.ResponseWriter, r *http.Request, in extwire.WebBundleDataQueryRequest,
	p *extension.Extension, bundle *extension.WebBundleSnapshot, lease *WebBundleLease) {
	query := r.PathValue("query")
	if bundle.Tier() != wire.WebBundleTierPrivileged || !bundle.AllowsQuery(query) {
		writeExtensionResponseError(w, r, http.StatusForbidden, "web_bundle_query_forbidden", i18n.Err("web-bundle.query_forbidden"))
		return
	}
	hp, page := h.webBundleBackend(w, r, p, bundle, lease, extwire.WebBundleDataQuery)
	if hp == nil {
		return
	}
	result, err := buswire.Call(lease.Context(), hp.proc, extwire.UIQueryMethod, wire.UIQueryParams{
		Contribution: page.Contribution, Query: query, Params: in.Params, Placement: page.Placement, Size: page.Size,
		UIVersion: page.UIVersion, Platform: page.Platform, ViewerDeviceID: page.ViewerDeviceID, Locale: page.Locale,
	})
	writeWebBundleReply(w, r, lease, extwire.WebBundleDataQuery, result, err != nil || len(result.Data) == 0)
}

func (h *Manager) webBundleBackend(w http.ResponseWriter, r *http.Request, p *extension.Extension, bundle *extension.WebBundleSnapshot,
	lease *WebBundleLease, op extwire.WebBundleOperation) (*hubExtension, extension.UIParams) {
	page := r.PathValue("page")
	hp := h.extensions.runtimeAt(p.Record.ID)
	if hp == nil || hp.proc == nil || !hp.recordUpdatedAt.Equal(p.Record.UpdatedAt) {
		writeWebBundleError(w, r, errNoExtension)
		return nil, extension.UIParams{}
	}
	if op == extwire.WebBundleDataQuery {
		if !hp.webBundleQueries.allow(page) {
			w.Header().Set("Retry-After", strconv.Itoa(int(webBundleQueryWindow/time.Second)))
			writeExtensionResponseError(w, r, http.StatusTooManyRequests, "web_bundle_query_rate_limited", i18n.Err("web-bundle.query_rate_limited"))
			return nil, extension.UIParams{}
		}
	} else if !hp.webBundleActions.allow(page) {
		w.Header().Set("Retry-After", strconv.Itoa(int(webBundleActionWindow/time.Second)))
		writeExtensionResponseError(w, r, http.StatusTooManyRequests, "web_bundle_action_rate_limited", i18n.Err("web-bundle.action_rate_limited"))
		return nil, extension.UIParams{}
	}
	if !p.WebBundleBackendMatches(bundle, runtime.GOOS+"-"+runtime.GOARCH) {
		writeWebBundleError(w, r, webBundleStale())
		return nil, extension.UIParams{}
	}
	if err := lease.Check(); err != nil {
		writeWebBundleError(w, r, err)
		return nil, extension.UIParams{}
	}
	items := p.Manifest.WebBundleItems()
	item := items[slices.IndexFunc(items, func(u extension.UIItem) bool { return u.ID == page })]
	slot, _ := extension.Slot(item.Placement)
	return hp, extension.UIParams{Contribution: page, Placement: item.Placement, Size: slot.Size,
		UIVersion: extension.UIVersion, Platform: cmp.Or(requestUIPlatform(r, ""), wire.PlatformWeb),
		ViewerDeviceID: viewerDeviceID(r.Context()), Locale: string(h.requestLang(r))}
}

func writeWebBundleReply(w http.ResponseWriter, r *http.Request, lease *WebBundleLease, op extwire.WebBundleOperation, reply any, failed bool) {
	if lease.Context().Err() != nil {
		writeWebBundleError(w, r, webBundleStale())
		return
	}
	limit := extwire.WebBundleActionBytesMost
	if op == extwire.WebBundleDataQuery {
		limit = extwire.WebBundleQueryResponseBytesMost
	}
	encoded, err := json.Marshal(reply)
	if failed || err != nil || len(encoded) > limit {
		if op == extwire.WebBundleDataQuery {
			writeExtensionResponseError(w, r, http.StatusBadGateway, "web_bundle_query_failed", i18n.Err("web-bundle.query_failed"))
		} else {
			writeExtensionResponseError(w, r, http.StatusBadGateway, "web_bundle_action_failed", i18n.Err("web-bundle.action_failed"))
		}
		return
	}
	if err := lease.Check(); err != nil {
		writeWebBundleError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(encoded)
}
