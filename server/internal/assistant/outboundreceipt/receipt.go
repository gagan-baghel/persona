// Package outboundreceipt selects terminal receipts for owner-resolved outward-write approvals.
//
//persona:layer library
package outboundreceipt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const ReceiptLookback = 24 * time.Hour

// Stable receipt outcome codes. The root localizes them; the English text remains useful in pure tests and fallbacks.
const (
	CodeSent                  = "sent"
	CodeAlreadyDelivered      = "already_delivered"
	CodeActionCompleted       = "action_completed"
	CodeRefused               = "refused"
	CodeUnavailable           = "unavailable"
	CodeUnknown               = "unknown"
	CodeDeclined              = "declined"
	CodeEndedWithoutExecution = "ended_without_execution"
)

// Receipt is the wire shape for one deterministic owner-facing outcome.
type Receipt = assistantwire.ExternalReceipt

// Store is the interaction/ledger read port receipt reconciliation needs.
type Store interface {
	Interactions(ctx context.Context, machine, session string, limit int) ([]db.InteractionRecord, error)
	SentAsUsersForInteractions(ctx context.Context, ids []string, since time.Time) ([]db.SentAsUser, error)
}

// InteractionIDs returns resolved outward-write ids whose ledger rows a receipt scan needs.
func InteractionIDs(records []db.InteractionRecord) []string {
	ids := make([]string, 0, len(records))
	for _, rec := range records {
		if rec.Interaction.ID != "" && rec.Interaction.OutwardWrite && rec.Resolution != nil && rec.ResolvedAt != nil {
			ids = append(ids, rec.Interaction.ID)
		}
	}
	return ids
}

// SelectAll returns every qualifying terminal receipt, newest first. Since is the process/activation horizon and is
// preferred when set; TurnStart/ContinuedIDs retain the narrow current-turn path for callers without a durable horizon.
// Pending and unverified allowed approvals are omitted so their deterministic ID is not consumed before a final result.
func SelectAll(records []db.InteractionRecord, sends []db.SentAsUser, since, turnStart time.Time,
	continuedIDs map[string]bool, claimed func(notificationID string) bool,
) []Receipt {
	if since.IsZero() && turnStart.IsZero() {
		return nil
	}
	records = slices.Clone(records)
	slices.SortStableFunc(records, func(a, b db.InteractionRecord) int {
		var atA, atB time.Time
		if a.ResolvedAt != nil {
			atA = *a.ResolvedAt
		}
		if b.ResolvedAt != nil {
			atB = *b.ResolvedAt
		}
		return atB.Compare(atA)
	})
	now := time.Now()
	var out []Receipt
	for _, rec := range records {
		ix := rec.Interaction
		if ix.ID == "" || !ix.OutwardWrite || rec.Resolution == nil || rec.ResolvedAt == nil {
			continue
		}
		at := *rec.ResolvedAt
		if now.Sub(at) > ReceiptLookback || !eligible(at, since, turnStart, continuedIDs, ix.ID) {
			continue
		}
		outcome := rec.Resolution.Outcome()
		if !proto.UserDecided(outcome) && !endedWithoutDecision(outcome) {
			continue // assistant/default/timeout answers are not owner decisions or explicit card-end receipts.
		}
		code, title, body, terminal := receiptText(ix, outcome, sends, at)
		if !terminal {
			continue
		}
		sum := sha256.Sum256([]byte("external-receipt:" + ix.ID))
		id := assistantwire.NotificationID("ntf_" + hex.EncodeToString(sum[:12]))
		if claimed != nil && !claimed(string(id)) {
			continue
		}
		out = append(out, Receipt{ID: id, Code: code, Title: title, Body: body})
	}
	return out
}

func eligible(at, since, turnStart time.Time, continuedIDs map[string]bool, interactionID string) bool {
	if !since.IsZero() && !at.Before(since) {
		return true
	}
	if turnStart.IsZero() {
		return false
	}
	return !at.Before(turnStart) || continuedIDs[interactionID]
}

// HasBefore reports whether any in-lookback resolved record predates the process horizon and may need a detached
// continuation marker. Older records cannot become receipts and must not trigger a transcript read.
func HasBefore(records []db.InteractionRecord, horizon time.Time) bool {
	if horizon.IsZero() {
		return false
	}
	cutoff := time.Now().Add(-ReceiptLookback)
	for _, rec := range records {
		if rec.ResolvedAt != nil && !rec.ResolvedAt.Before(cutoff) && rec.ResolvedAt.Before(horizon) {
			return true
		}
	}
	return false
}

// Level maps a terminal receipt code to its phone grading level. Attention-suppressed sessions never interrupt.
func Level(code string, attentionSuppressed bool) string {
	if attentionSuppressed {
		return assistantwire.LevelP2
	}
	switch code {
	case CodeRefused, CodeUnavailable, CodeUnknown:
		return assistantwire.LevelP0
	case CodeDeclined, CodeEndedWithoutExecution:
		return assistantwire.LevelP2
	default:
		return assistantwire.LevelP1
	}
}

// Text localizes a receipt code, falling back to the selector's English text for unknown codes or missing catalogs.
func Text(l i18n.Lang, code, fallbackTitle, fallbackBody string) (string, string) {
	var titleKey, bodyKey string
	switch code {
	case CodeSent:
		titleKey, bodyKey = "assistant-outbound.receipt_sent_title", "assistant-outbound.receipt_sent_body"
	case CodeAlreadyDelivered:
		titleKey, bodyKey = "assistant-outbound.receipt_already_delivered_title", "assistant-outbound.receipt_already_delivered_body"
	case CodeActionCompleted:
		titleKey, bodyKey = "assistant-outbound.receipt_completed_title", "assistant-outbound.receipt_completed_body"
	case CodeRefused:
		titleKey, bodyKey = "assistant-outbound.receipt_refused_title", "assistant-outbound.receipt_refused_body"
	case CodeUnavailable:
		titleKey, bodyKey = "assistant-outbound.receipt_unavailable_title", "assistant-outbound.receipt_unavailable_body"
	case CodeUnknown:
		titleKey, bodyKey = "assistant-outbound.receipt_unknown_title", "assistant-outbound.receipt_unknown_body"
	case CodeDeclined:
		titleKey, bodyKey = "assistant-outbound.receipt_declined_title", "assistant-outbound.receipt_declined_body"
	case CodeEndedWithoutExecution:
		titleKey, bodyKey = "assistant-outbound.receipt_ended_title", "assistant-outbound.receipt_ended_body"
	default:
		return fallbackTitle, fallbackBody
	}
	title, body := i18n.T(l, titleKey), i18n.T(l, bodyKey)
	if title == titleKey {
		title = fallbackTitle
	}
	if body == bodyKey {
		body = fallbackBody
	}
	return title, body
}

// ContinuationIDs extracts approval-result interaction IDs from the current turn's transcript page. Zero-timestamp
// items are not accepted: an old node page must not become proof that a marker belongs to this turn.
func ContinuationIDs(items []proto.Item, turnStart time.Time) map[string]bool {
	out := map[string]bool{}
	if turnStart.IsZero() {
		return out
	}
	cutoff := turnStart.Add(-30 * time.Second)
	for _, item := range items {
		if item.Role != "user" || item.TS.IsZero() || item.TS.Before(cutoff) {
			continue
		}
		if id, _ := prompts.ApprovalResultIdentity(item.Text); id != "" {
			out[id] = true
		}
	}
	return out
}

func endedWithoutDecision(outcome string) bool {
	switch outcome {
	case proto.OutcomeExpired, proto.OutcomeWithdrawn, proto.OutcomeCleared, proto.OutcomeCancelled, proto.OutcomeDismissed:
		return true
	default:
		return false
	}
}

func receiptText(ix proto.Interaction, outcome string, sends []db.SentAsUser, resolvedAt time.Time) (code, title, body string, ok bool) {
	code, title, body, terminal := sendReceiptText(ix.ID, sends, resolvedAt)
	if terminal {
		return code, title, body, true
	}
	switch outcome {
	case proto.OutcomeDeclined:
		return CodeDeclined, "Send not approved", "The owner declined the approval, so that external action did not run.", true
	case proto.OutcomeExpired, proto.OutcomeWithdrawn, proto.OutcomeCleared, proto.OutcomeCancelled, proto.OutcomeDismissed:
		return CodeEndedWithoutExecution, "Approval ended without execution", "The approval ended without a confirmed external send.", true
	case proto.OutcomeAllowed:
		// The approval is trusted, but provider delivery is not yet terminal. Do not consume the receipt ID.
		return "", "", "", false
	default:
		return "", "", "", false
	}
}

func sendReceiptText(interactionID string, sends []db.SentAsUser, resolvedAt time.Time) (code, title, body string, terminal bool) {
	pending := false
	for _, row := range sends {
		var through struct {
			InteractionID string  `json:"interaction_id"`
			Outcome       *string `json:"outcome"`
		}
		if json.Unmarshal(row.LetThrough, &through) != nil || through.InteractionID != interactionID {
			continue
		}
		if !row.At.IsZero() && row.At.Add(time.Minute).Before(resolvedAt) {
			continue
		}
		message := row.Action == "message_send" || strings.Contains(row.Action, "/messages") || row.MessageRef != ""
		// The send ledger only records writes that went out. Older connector/node rows omit outcome;
		// only an explicit pending/queued/in_flight value means the provider result is still open.
		outcome := "sent"
		if through.Outcome != nil {
			outcome = *through.Outcome
		}
		switch outcome {
		case "sent", "":
			if message {
				return CodeSent, "Message sent", "The approved message was delivered to the connector.", true
			}
			return CodeActionCompleted, "External action completed", "The approved external write completed.", true
		case "already_delivered":
			return CodeAlreadyDelivered, "Message already delivered", "The connector confirmed this send was already delivered; this attempt did not send it again.", true
		case "refused":
			return CodeRefused, "Send refused", "The connector refused the approved send. Inspect the conversation before retrying.", true
		case "unavailable":
			return CodeUnavailable, "Send unavailable", "The approved send could not reach its connector. Inspect the conversation before retrying.", true
		case "unknown", "failed_or_unknown", "outcome_unknown":
			return CodeUnknown, "Send outcome unknown", "The approved send failed or its delivery could not be confirmed. Do not retry until the result is checked.", true
		case "pending", "queued", "in_flight":
			pending = true
		}
	}
	if pending {
		return "", "", "", false
	}
	return "", "", "", false
}
