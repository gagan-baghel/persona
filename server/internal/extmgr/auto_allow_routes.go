package extmgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
)

// The routes of the owner's auto-allow rules (#30587, auto_allow.go, docs/protocol/protocol.md "Auto-allow rules"):
//
//	GET    /api/v1/connectors/sent/auto-allow-rules        the rules, newest first (active and expired)
//	POST   /api/v1/connectors/sent/auto-allow-rules        {row, scope, duration}: the rule for what a ledger row did
//	DELETE /api/v1/connectors/sent/auto-allow-rules/{id}   revoke one, by the id the list gives (approval_rule_id)
//	DELETE /api/v1/connectors/sent/auto-allow-rules        revoke them all at once
//
// The usual way a rule is made is the card itself (an Allow with always_allow); POST makes the same rule from a row of
// the ledger, from the row's own words: the request names a row, a scope and a duration and nothing else, so no client
// can say what a rule allows. Who may: as the per-chat rules (chat_rules_routes.go): reading and revoking for whoever
// may read the ledger, making one only by the user's own hand. Every rule made or revoked is in the audit.

// autoAllowRuleView is an auto-allow rule as the app shows it. id is what DELETE takes and what the ledger and the
// audit call approval_rule_id.
type autoAllowRuleView struct {
	ID           string    `json:"id"`
	Connector    string    `json:"connector"`
	Action       string    `json:"action"`
	Scope        string    `json:"scope"`
	Duration     string    `json:"duration"`
	Conversation string    `json:"conversation,omitempty"`
	Target       string    `json:"target,omitempty"`
	At           time.Time `json:"at,omitzero"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	Active       bool      `json:"active"`
	Interaction  string    `json:"interaction_id,omitempty"`
	Summary      string    `json:"summary,omitempty"`
}

// The routes answer with named response structs rather than inline maps (the wire-types ratchet counts no new
// write-json-map weak names).
type autoAllowRulesResponse struct {
	Rules []autoAllowRuleView `json:"rules"`
}

type autoAllowRuleCreatedResponse struct {
	Rule    autoAllowRuleView `json:"rule"`
	Created bool              `json:"created"`
}

type autoAllowOKResponse struct {
	OK bool `json:"ok"`
}

type autoAllowRevokedResponse struct {
	OK      bool `json:"ok"`
	Revoked int  `json:"revoked"`
}

func viewOfAutoAllowRule(u connector.UserRule, now time.Time) autoAllowRuleView {
	v := autoAllowRuleView{
		ID: chatRuleKey(u), Connector: u.Rule.Connector, Action: u.Rule.Action, Scope: u.Scope, Duration: u.Duration,
		Conversation: u.Conversation, At: u.At, ExpiresAt: u.ExpiresAt, Active: u.Active(now), Interaction: u.Interaction,
		Summary: u.Summary,
	}
	if u.Scope == connector.AutoAllowToolTarget {
		v.Target = u.Chat()
	}
	return v
}

func (h *Manager) autoAllowRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/connectors/sent/auto-allow-rules", func(w http.ResponseWriter, r *http.Request) {
		if !chatRuleAuth(w, r) {
			return
		}
		rules, err := h.chatRules(r.Context())
		if !chatRuleStoreOK(w, err) {
			return
		}
		now := connector.UserRuleNow()
		out := []autoAllowRuleView{}
		for _, u := range slices.Backward(rules) {
			if u.AutoAllow() {
				out = append(out, viewOfAutoAllowRule(u, now))
			}
		}
		writeJSON(w, autoAllowRulesResponse{Rules: out})
	})

	api.HandleFunc("POST /api/v1/connectors/sent/auto-allow-rules", func(w http.ResponseWriter, r *http.Request) {
		if !byUsersOwnHand(r.Context()) {
			writeErr(w, http.StatusForbidden, errors.New("only one of the user's own devices with full rights makes a rule"))
			return
		}
		var body struct {
			Row      int64  `json:"row"`
			Scope    string `json:"scope"`
			Duration string `json:"duration"`
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
		if err != nil {
			writeBodyErr(w, err, err)
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields() // no raw gate rule, no action or target named by the client
		var more json.RawMessage
		if err := dec.Decode(&body); err != nil || dec.Decode(&more) != io.EOF || body.Row < 1 {
			writeErr(w, http.StatusBadRequest, errors.New(`the body is {"row": <a ledger row's id>, "scope": "conversation"|"tool_target", "duration": "conversation"|"24h"|"7d"|"forever"}`))
			return
		}
		st, _ := h.store.(sentRowStore)
		if st == nil {
			writeErrCode(w, http.StatusServiceUnavailable, "no_database", errors.New("no database: there is no ledger"))
			return
		}
		row, found, err := st.SentAsUserByID(r.Context(), body.Row)
		switch {
		case err != nil:
			writeErr(w, http.StatusInternalServerError, err)
			return
		case !found:
			writeErrCode(w, http.StatusNotFound, "not_found", fmt.Errorf("no row %d in the ledger (it is pruned after a while)", body.Row))
			return
		}
		rule, err := h.autoAllowRuleOfRow(row, body.Scope, body.Duration)
		if err != nil {
			writeCode(w, http.StatusConflict, "no_auto_allow_rule", err.Error(), nil)
			return
		}
		rule.Row, rule.Summary = row.ID, cutRunes(row.Summary, sentSummaryMost)
		saved, created, err := h.saveChatRule(r.Context(), rule, true)
		switch {
		case errors.Is(err, errChatRulesFull):
			writeErrCode(w, http.StatusConflict, "too_many_rules", err)
		case !chatRuleStoreOK(w, err):
		default:
			h.auditConnector(r.Context(), saved.Rule.Connector, auditConnectorAutoAllowRuleAdded, map[string]any{
				"approval_rule_id": chatRuleKey(saved), "action": saved.Rule.Action, "scope": saved.Scope,
				"duration": saved.Duration, "row": row.ID, "source": "ledger",
			})
			writeJSON(w, autoAllowRuleCreatedResponse{Rule: viewOfAutoAllowRule(saved, connector.UserRuleNow()), Created: created})
		}
	})

	api.HandleFunc("DELETE /api/v1/connectors/sent/auto-allow-rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !chatRuleAuth(w, r) {
			return
		}
		key := r.PathValue("id")
		if !h.isAutoAllowKey(r, key) {
			writeErrCode(w, http.StatusNotFound, "not_found", errors.New("no such rule"))
			return
		}
		rule, had, err := h.removeChatRuleKey(r.Context(), key)
		if had {
			h.auditAutoAllowRevoked(r, rule)
		}
		switch {
		case errors.Is(err, errRuleStillStored) && !errors.Is(err, errNoDatabase):
			writeErrCode(w, http.StatusInternalServerError, "store_failed", err)
		case !chatRuleStoreOK(w, err):
		case !had:
			writeErrCode(w, http.StatusNotFound, "not_found", errors.New("no such rule"))
		default:
			writeJSON(w, autoAllowOKResponse{OK: true})
		}
	})

	api.HandleFunc("DELETE /api/v1/connectors/sent/auto-allow-rules", func(w http.ResponseWriter, r *http.Request) {
		if !chatRuleAuth(w, r) {
			return
		}
		rules, err := h.chatRules(r.Context())
		if !chatRuleStoreOK(w, err) {
			return
		}
		revoked := 0
		var firstErr error
		for _, u := range rules {
			if !u.AutoAllow() {
				continue
			}
			rule, had, err := h.removeChatRuleKey(r.Context(), chatRuleKey(u))
			if had {
				revoked++
				h.auditAutoAllowRevoked(r, rule)
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if firstErr != nil {
			writeErrCode(w, http.StatusInternalServerError, "store_failed", firstErr)
			return
		}
		writeJSON(w, autoAllowRevokedResponse{OK: true, Revoked: revoked})
	})
}

// isAutoAllowKey reports whether key names an auto-allow rule in force or stored: DELETE here never drops a per-chat one.
func (h *Manager) isAutoAllowKey(r *http.Request, key string) bool {
	rules, err := h.chatRules(r.Context())
	if err != nil {
		return true // let removeChatRuleKey answer for the store
	}
	return slices.ContainsFunc(rules, func(u connector.UserRule) bool { return u.AutoAllow() && chatRuleKey(u) == key })
}

func (h *Manager) auditAutoAllowRevoked(r *http.Request, rule connector.UserRule) {
	h.auditConnector(r.Context(), rule.Rule.Connector, auditConnectorChatRuleRemoved, map[string]any{
		"approval_rule_id": chatRuleKey(rule), "action": rule.Rule.Action, "scope": rule.Scope,
	})
}

// autoAllowRuleOfRow is the auto-allow rule a ledger row gives for scope and duration, from the row's own words: its
// connector and action, the conversation that asked (origin.session_id) for a conversation rule, the target its
// target names for a tool_target one. An error says why it gives none.
func (h *Manager) autoAllowRuleOfRow(row db.SentAsUser, scope, duration string) (connector.UserRule, error) {
	if h.connectors == nil {
		return connector.UserRule{}, errors.New("connectors are not running")
	}
	c := h.connectors.Owner(row.Action)
	if c == nil || c.ID() != row.Connector {
		return connector.UserRule{}, fmt.Errorf("%s is not an action of a connector the hub runs now", row.Action)
	}
	if c.Manifest().AlwaysConfirms(row.Action) || h.connectors.ActionTakesArg(row.Action, connector.AutoAllowDelegateArg) {
		return connector.UserRule{}, fmt.Errorf("%s is confirmed each time or keeps its own lease", row.Action)
	}
	var conversation, field, value string
	switch scope {
	case connector.AutoAllowConversation:
		var origin struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(row.Origin, &origin)
		conversation = origin.SessionID
	case connector.AutoAllowToolTarget:
		var ok bool
		field, value, ok = connector.AutoAllowTarget(c.Manifest(), row.Action, row.Target)
		if !ok {
			return connector.UserRule{}, errors.New("the row names no target a rule can pin")
		}
	}
	return connector.AutoAllowRule(row.Connector, row.Action, scope, conversation, field, value, duration, connector.UserRuleNow().UTC())
}
