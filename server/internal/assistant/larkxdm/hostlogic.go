package larkxdm

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// newGuestSessionID generates a UUID-shaped random session identifier locally so the component does not need
// a Host method for pure ID allocation.
func newGuestSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// SessionMatches reports whether a guest session belongs to the same DM key,
// allowing either the pre-adoption placeholder id or the runtime session id.
func SessionMatches(key, requestSession, session, kind, larkxKey, runtimeSession string) bool {
	if session == requestSession {
		return true
	}
	return kind == GuestKind && larkxKey == key && (runtimeSession == session || session == requestSession)
}

// AuditPayload builds the metadata-only audit params for the manager.
func AuditPayload(action, reason string, turn assistantwire.LarkxDMGuestTurn, session string) assistantwire.LarkxDMGuestAudit {
	return assistantwire.LarkxDMGuestAudit{Action: action, Reason: reason, ChatID: turn.ChatID,
		SenderID: turn.SenderID, Request: turn.RequestID, Session: session}
}

// Send classes separate the reviewed draft from the one-time hold placeholder so the extension's per-ref send
// ledger never collapses the two into one delivery.
const (
	SendClassAnswer     = "answer"
	SendClassHoldNotice = "hold_notice"
)

// SendPayload builds the channel send params for a reviewed DM answer or the one-time hold notice. The class picks a
// distinct ref so the extension's per-ref send ledger never collapses the placeholder into the approved draft; the
// extension resolves the visitor chat from reply_to (the original guest request id).
func SendPayload(chatID, requestID, text, class string) map[string]any {
	ref := "larkxdm:" + requestID
	if class == SendClassHoldNotice {
		ref = "larkxdm-hold:" + requestID
	}
	return map[string]any{"channel": "larkx", "ref": ref, "text": text,
		"kind": "answer", "reply_to": requestID}
}

// DecisionCaller is the owner-decision caller identity for larkx DM drafts.
func DecisionCaller() (string, assistantwire.OutsideDecisionSourceKind) {
	return DecisionCallerKey, assistantwire.OutsideDecisionSourceKindApp
}

// StopOutcome classifies a session.stop RPC result. A missing/retired pane is success;
// any other transport failure is retryable (the durable pending flag is kept).
func StopOutcome(err error, retired bool) bool {
	return err == nil || retired
}

// DecodeMemoryList invokes the assistant memory list RPC and returns a name -> content map.
func DecodeMemoryList(call func(out any) error) (map[string]string, error) {
	var res struct {
		Files []struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if err := call(&res); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(res.Files))
	for _, f := range res.Files {
		out[f.Name] = f.Content
	}
	return out, nil
}

// RunReviewModel encodes question and draft, invokes the review model call, and returns action and reason.
func RunReviewModel(question, answer string, call func(user string, out any) error) (string, string, error) {
	var out struct {
		Action string `json:"action"`
		Reason string `json:"reason"`
	}
	raw, _ := json.Marshal(map[string]string{"question": question, "answer": answer})
	if err := call(string(raw), &out); err != nil {
		return "", "", err
	}
	return out.Action, out.Reason, nil
}

// SessionLiveReusable interprets a live session presence lookup after durable archive/deletion
// checks already passed. Lookup errors or unknown presence keep the binding reusable so transient
// connectivity issues do not fork sessions; confirmed absence or a live archived/deleted flag unbinds.
func SessionLiveReusable(lookupErr, missing, present, archived, deleted bool) bool {
	if lookupErr {
		return true
	}
	if missing {
		return false
	}
	return !present || (!archived && !deleted)
}
