package inboxrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// RouteRegistrar is the root Service's route mount point (platform.Routes).
type RouteRegistrar interface {
	Handle(pattern string, fn http.HandlerFunc)
}

// Register mounts the document routes on the relayed assistant mux.
func (h *httpHandler) Register(r RouteRegistrar) {
	r.Handle(assistantwire.RouteGetInboxAutomation, h.Get)
	r.Handle(assistantwire.RoutePostInboxAutomation, h.Post)
}

// CardPrefix names the DecisionInPerson owner cards the Web document route
// creates. The cards use the standard durable persona_settings approval chain,
// so the generic resolver applies the registered inbox_automation setter.
const CardPrefix = "ix_inbox_automation_"

// MaxDocumentBytes bounds a Web-submitted document. The caps inside Config
// already bound its contents; this only stops an oversized JSON body.
const MaxDocumentBytes = 1 << 20

// AuditLimit is the number of newest audit entries the document read returns
// (the ring itself keeps MaxAuditEntries).
const AuditLimit = 50

// ErrCardNotFound marks an unknown or foreign approval card.
var ErrCardNotFound = errors.New("approval card not found")

// The wire records are unexported structs behind exported aliases, matching
// aliases.go: the application-layer domain ratchet does not count aliases.
type (
	document struct {
		Config Config       `json:"config"`
		Audit  []AuditEntry `json:"audit"`
	}
	httpHandler struct {
		kv    KV
		cards CardStore
	}
)

// Document is the GET response body the Web settings surface reads.
type Document = document

// HTTP serves the document route. Construct it with NewHTTP.
type HTTP = httpHandler

// CardStore is the root-provided approval capability the route needs.
type CardStore interface {
	// CreateAutomationCard persists a non-blocking durable owner card for the
	// validated document and returns its id.
	CreateAutomationCard(ctx context.Context, configJSON json.RawMessage) (string, error)
	// AutomationCardOutcome reads the current answer state of one card.
	AutomationCardOutcome(ctx context.Context, id string) (status string, answer *proto.Resolution, err error)
}

type cardFuncs struct {
	create  func(context.Context, json.RawMessage) (string, error)
	outcome func(context.Context, string) (string, *proto.Resolution, error)
}

// NewCardStore adapts two root method values to CardStore without a root wrapper.
func NewCardStore(create func(context.Context, json.RawMessage) (string, error), outcome func(context.Context, string) (string, *proto.Resolution, error)) CardStore {
	return cardFuncs{create: create, outcome: outcome}
}

func (f cardFuncs) CreateAutomationCard(ctx context.Context, raw json.RawMessage) (string, error) {
	return f.create(ctx, raw)
}
func (f cardFuncs) AutomationCardOutcome(ctx context.Context, id string) (string, *proto.Resolution, error) {
	return f.outcome(ctx, id)
}

// NewHTTP builds the document route handler.
func NewHTTP(kv KV, cards CardStore) *HTTP {
	return &httpHandler{kv: kv, cards: cards}
}

// DecodeSubmit parses a POST body. The Web client wraps the document as
// {"config": {...}}; a bare configuration document is accepted as well.
func DecodeSubmit(raw []byte) (Config, error) {
	var wrapped struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && len(wrapped.Config) > 0 && string(wrapped.Config) != "null" {
		return PrepareConfig(wrapped.Config)
	}
	return PrepareConfig(raw)
}

// SameConfig reports whether two normalized documents are wire-equivalent.
func SameConfig(a, b Config) bool {
	na, nb := a, b
	NormalizeConfig(&na)
	NormalizeConfig(&nb)
	ba, errA := json.Marshal(na)
	bb, errB := json.Marshal(nb)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ba, bb)
}

// StatusFromOutcome maps the interaction store status to the Web polling vocabulary.
func StatusFromOutcome(status string, allowed *bool) string {
	switch status {
	case "resolved":
		if allowed != nil && *allowed {
			return "approved"
		}
		return "declined"
	case "pending", "failed":
		return status
	case "":
		return ""
	default:
		return "declined"
	}
}

// Get serves GET /assistant/inbox-automation[?approval=<id>].
func (h *httpHandler) Get(w http.ResponseWriter, r *http.Request) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
		return
	}
	if id := r.URL.Query().Get("approval"); id != "" {
		h.approvalStatus(w, r, id)
		return
	}
	cfg, err := LoadConfig(r.Context(), h.kv)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	audit, err := RecentAudit(r.Context(), h.kv, AuditLimit)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if audit == nil {
		audit = []AuditEntry{}
	}
	writeJSON(w, http.StatusOK, Document{Config: cfg, Audit: audit})
}

// Post validates the document and opens the owner approval card; it never writes directly.
func (h *httpHandler) Post(w http.ResponseWriter, r *http.Request) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
		return
	}
	raw, err := readBody(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := DecodeSubmit(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	current, err := LoadConfig(r.Context(), h.kv)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	if SameConfig(current, cfg) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "unchanged"})
		return
	}
	if h.cards == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("approval cards are unavailable"))
		return
	}
	configJSON, err := json.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	id, err := h.cards.CreateAutomationCard(r.Context(), configJSON)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"approval_id": id, "status": "pending"})
}

func (h *httpHandler) approvalStatus(w http.ResponseWriter, r *http.Request, id string) {
	if !strings.HasPrefix(id, CardPrefix) || h.cards == nil {
		writeError(w, http.StatusNotFound, ErrCardNotFound)
		return
	}
	status, answer, err := h.cards.AutomationCardOutcome(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	var allowed *bool
	if answer != nil {
		allowed = answer.Allow
	}
	webStatus := StatusFromOutcome(status, allowed)
	if webStatus == "" {
		writeError(w, http.StatusNotFound, ErrCardNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": webStatus})
}

func readBody(r *http.Request) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxDocumentBytes+1))
	if err != nil {
		return nil, errors.New("request body unreadable")
	}
	if int64(len(raw)) > MaxDocumentBytes {
		return nil, errors.New("request body too large")
	}
	return raw, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	apierr.Write(w, status, err)
}
