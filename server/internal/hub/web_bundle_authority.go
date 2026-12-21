package hub

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// webBundleOwnerAdmission binds one live HTTP request to the manager's one
// storage call. The relay only carries the opaque proof. A manager cannot
// substitute another owner, operation, page, revision or digest.
type webBundleOwnerAdmission struct {
	caller devicewire.Caller
	ref    extwire.PageSnapshotRef
	op     extwire.WebBundleOperation
	intent extwire.WebBundleIntent
}

type webBundleOwnerProofKey struct{}

func webBundleOwnerProofOf(ctx context.Context) string {
	proof, _ := ctx.Value(webBundleOwnerProofKey{}).(string)
	return proof
}

func (h *Hub) isWebBundleOwnerRoute(r *http.Request) bool {
	if h.apiMux == nil || !strings.Contains(r.URL.Path, "/web-bundles/") {
		return false
	}
	_, pattern := h.apiMux.Handler(r)
	return extwire.WebBundleRoute(pattern) != ""
}

func refuseWebBundleOwner(w http.ResponseWriter) {
	writeErrCode(w, http.StatusForbidden, extwire.CodeWebBundleOwner, i18n.Err("web-bundle.owner_required"))
}

func (h *Hub) admitWebBundleOwner(r *http.Request) (devicewire.Caller, error) {
	p, authenticated := r.Context().Value(principalKey{}).(principal)
	tok, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	issuer := h.hubID()
	if !authenticated || p.Role != roleFull || !bearer || tok == "" || issuer == "" || h.isMember() {
		return devicewire.Caller{}, db.ErrOwnerAdmission
	}
	var hash string
	switch {
	case p.registeredDevice && p.ID != "":
		hash = hashToken(tok)
	case p.ID == "" && h.cfg.Token != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(h.cfg.Token)) == 1:
		// The Hub token has no device ID. Its rights depend on enrollment at the Hub.
	default:
		return devicewire.Caller{}, db.ErrOwnerAdmission
	}
	s, err := h.webBundleLedger()
	if err != nil {
		return devicewire.Caller{}, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	return s.AdmitWebBundleOwner(ctx, issuer, devicewire.CredentialID(p.ID), hash)
}

func (h *Hub) relayWebBundleOwner(w http.ResponseWriter, r *http.Request, op extwire.WebBundleOperation) {
	w.Header().Set("Cache-Control", "no-store")
	caller, err := h.admitWebBundleOwner(r)
	if err != nil {
		refuseWebBundleOwner(w)
		return
	}
	ctx := r.Context()
	manager, ok := h.owner(w, r, h.byRequest)
	if !ok {
		return
	}
	a := webBundleOwnerAdmission{caller: caller, op: op, ref: extwire.PageSnapshotRef{
		Owner: caller.OwnerSubject, Manager: manager, ExtensionID: wireids.ExtensionID(r.PathValue("id")), PageID: extwire.WebBundlePageID(r.PathValue("page")),
	}}
	if !a.ref.Valid() || !admitWebBundleRequest(w, r, &a) {
		writeErr(w, http.StatusBadRequest, i18n.Err("web-bundle.invalid_request"))
		return
	}
	proof := rand.Text()
	h.ext.webBundleOwnerProofs.Store(proof, a)
	defer h.ext.webBundleOwnerProofs.Delete(proof)
	h.relayTo(w, r.WithContext(context.WithValue(ctx, webBundleOwnerProofKey{}, proof)), false, manager)
}

func admitWebBundleRequest(w http.ResponseWriter, r *http.Request, a *webBundleOwnerAdmission) bool {
	switch a.op {
	case extwire.WebBundleQuery, extwire.WebBundleInvoke, extwire.WebBundleDataQuery, extwire.WebBundleConsumeCopyRef:
		return true
	case extwire.WebBundleServe:
		a.intent.Digest = extwire.PageDigest(r.URL.Query().Get("digest"))
		return a.intent.Digest.Valid()
	default:
		return readWebBundleIntent(w, r, &a.intent)
	}
}

func readWebBundleIntent(w http.ResponseWriter, r *http.Request, intent *extwire.WebBundleIntent) bool {
	body := http.MaxBytesReader(w, r.Body, 4096)
	defer body.Close()
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	ok := dec.Decode(intent) == nil && dec.Decode(new(any)) == io.EOF && intent.PageRevision != "" && intent.Digest.Valid()
	// The app's input ends at the Hub. The manager receives its proof instead.
	r.Body = http.NoBody
	r.ContentLength = 0
	r.TransferEncoding = nil
	return ok
}

type webBundleLedger interface {
	AdmitWebBundleOwner(context.Context, string, devicewire.CredentialID, string) (devicewire.Caller, error)
	PruneWebBundleInstallation(context.Context, string, extwire.WebBundleInstallation) ([]extwire.WebBundleGrantID, error)
	WebBundleOwnerCommand(context.Context, devicewire.Caller, extwire.PageSnapshotRef, *extwire.PageSnapshot, extwire.WebBundleOperation, extwire.WebBundleIntent) (extwire.WebBundleOwnerReply, extwire.WebBundleGrantID, error)
	CheckWebBundleUse(context.Context, extwire.WebBundleUse) error
}

func (h *Hub) webBundleLedger() (webBundleLedger, error) {
	if s, ok := h.store.(webBundleLedger); ok {
		return s, nil
	}
	return nil, i18n.Err("web-bundle.unavailable")
}

func init() {
	handleTypedBus(extwire.WebBundlePruneMethod, "custom Web page: ", (*Hub).busWebBundlePrune)
	handleTypedBus(extwire.WebBundleOwnerMethod, "custom Web page: ", (*Hub).busWebBundleOwner)
	handleTypedBus(extwire.WebBundleUseMethod, "custom Web page: ", (*Hub).busWebBundleUse)
}

func (h *Hub) busWebBundlePrune(ctx context.Context, c *busConn, p extwire.WebBundleInstallation) (buswire.None, error) {
	s, err := h.webBundleLedger()
	if err != nil {
		return buswire.None{}, err
	}
	manager := c.managerID()
	revoked, err := s.PruneWebBundleInstallation(ctx, manager, p)
	if err == nil {
		for _, grant := range revoked {
			h.webBundleGrantRevoked(manager, grant)
		}
	}
	return buswire.None{}, webBundleBusError(err)
}

func webBundleBusError(err error) error {
	switch {
	case errors.Is(err, db.ErrOwnerAdmission):
		return &rpc.Error{Code: extwire.CodeWebBundleOwner, Message: "an enrolled owner device is required"}
	case errors.Is(err, db.ErrWebBundleNotFound):
		return &rpc.Error{Code: extwire.CodeWebBundleNotFound, Message: err.Error()}
	case errors.Is(err, db.ErrWebBundleStale):
		return &rpc.Error{Code: extwire.CodeWebBundleStale, Message: err.Error()}
	case errors.Is(err, db.ErrWebBundleNoPass):
		return &rpc.Error{Code: extwire.CodeWebBundleNeedsPass, Message: err.Error()}
	default:
		return err
	}
}

func (h *Hub) busWebBundleOwner(ctx context.Context, c *busConn, p extwire.WebBundleOwnerCommand) (extwire.WebBundleOwnerReply, error) {
	manager := c.managerID()
	v, ok := h.ext.webBundleOwnerProofs.Load(p.Proof)
	if h.isMember() || !ok || v.(webBundleOwnerAdmission).ref.Manager != manager || !h.ext.webBundleOwnerProofs.CompareAndDelete(p.Proof, v) {
		return extwire.WebBundleOwnerReply{}, webBundleBusError(db.ErrOwnerAdmission)
	}
	a := v.(webBundleOwnerAdmission)
	s, err := h.webBundleLedger()
	if err != nil {
		return extwire.WebBundleOwnerReply{}, err
	}
	var current *extwire.PageSnapshot
	if p.Current != nil {
		bound, ok := p.Current.ForOwner(a.ref)
		if !ok {
			return extwire.WebBundleOwnerReply{}, webBundleBusError(db.ErrOwnerAdmission)
		}
		current = &bound
	}
	out, revoked, err := s.WebBundleOwnerCommand(ctx, a.caller, a.ref, current, a.op, a.intent)
	if err == nil || errors.Is(err, db.ErrWebBundleStale) {
		out.RevokedGrant = revoked
		h.webBundleGrantRevoked(manager, revoked)
	}
	return out, webBundleBusError(err)
}

func (h *Hub) busWebBundleUse(ctx context.Context, c *busConn, p extwire.WebBundleUse) (buswire.None, error) {
	if h.isMember() || c.managerID() != p.Identity.Manager {
		return buswire.None{}, webBundleBusError(db.ErrOwnerAdmission)
	}
	s, err := h.webBundleLedger()
	if err != nil {
		return buswire.None{}, err
	}
	return buswire.None{}, webBundleBusError(s.CheckWebBundleUse(ctx, p))
}

func (h *Hub) webBundleGrantRevoked(manager string, grant extwire.WebBundleGrantID) {
	if grant != "" {
		event := extwire.WebBundleRevokedEvent{Type: extwire.EventWebBundleGrantRevoked, Manager: manager, GrantID: grant}
		topic := string(event.Type)
		_ = h.notifyBus(manager, topic, grant)
		raw, _ := json.Marshal(event)
		h.broadcastRaw(topic, raw)
	}
}
