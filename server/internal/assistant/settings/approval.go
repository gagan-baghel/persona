package settings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Preview is the complete non-sensitive before and after text for the approval card.
type Preview struct {
	before, after, note string
	hasText             bool
	diff                *CardDiff
	details             json.RawMessage
}

// NewPreview creates the before and after content shown for a setting change.
func NewPreview(before, after, note string) *Preview {
	return &Preview{before: before, after: after, note: note, hasText: true}
}

// NewDetailsPreview keeps exact values in Original without offering a line diff.
func NewDetailsPreview(details json.RawMessage) *Preview {
	return &Preview{details: details}
}

const maxSettingPreviewBytes = 64 * 1024

// ProposalDigest identifies the complete before and after values shown for an approval.
func ProposalDigest(key, action, before, after string) string {
	h := sha256.New()
	write := func(s string) {
		fmt.Fprintf(h, "%d:%s\n", len(s), s)
	}
	write(key)
	write(action)
	write(before)
	write(after)
	return hex.EncodeToString(h.Sum(nil))
}

// ChangedExcerpt returns the changed span with surrounding context when either side exceeds the 120-rune
// summary clip, so compact clients (iOS, Android, push) see edits past the leading prefix instead of identical
// truncated heads. Inputs are valid UTF-8.
func ChangedExcerpt(before, after string) (string, string) {
	if before == "" || after == "" {
		return before, after
	}
	b, a := []rune(before), []rune(after)
	if len(b) <= 120 && len(a) <= 120 {
		return before, after
	}
	prefix := 0
	for prefix < len(b) && prefix < len(a) && b[prefix] == a[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(b)-prefix && suffix < len(a)-prefix && b[len(b)-1-suffix] == a[len(a)-1-suffix] {
		suffix++
	}
	const contextRunes = 40
	start := max(0, prefix-contextRunes)
	beforeEnd, afterEnd := min(len(b), len(b)-suffix+contextRunes), min(len(a), len(a)-suffix+contextRunes)
	beforeText, afterText := string(b[start:beforeEnd]), string(a[start:afterEnd])
	if start > 0 {
		beforeText, afterText = "…"+beforeText, "…"+afterText
	}
	if beforeEnd < len(b) {
		beforeText += "…"
	}
	if afterEnd < len(a) {
		afterText += "…"
	}
	return beforeText, afterText
}

// RedactJSONForPreview redacts secret-named fields inside a JSON document and pretty-prints it for diff display.
func RedactJSONForPreview(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	redacted := proto.RedactArgs(raw)
	if redacted == "" {
		return ""
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(redacted), "", "  "); err != nil {
		return redacted
	}
	return out.String()
}

func clipPreviewBytes(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

// RedactSensitiveSummary returns a fixed, secret-free approval summary for sensitive settings so raw secrets of
// any length (including short PINs, clipped prefixes or nested JSON values) can never leak into Summary.
func RedactSensitiveSummary(title, action string) string {
	if title == "" {
		return proto.Redacted
	}
	if action != "" && action != "set" {
		return fmt.Sprintf("%s (%s): %s", title, action, proto.Redacted)
	}
	return title + ": " + proto.Redacted
}

func cardToolInputPayload(key, title, action string, value json.RawMessage, preview *Preview, sensitive bool) map[string]any {
	if sensitive {
		return map[string]any{"setting": title, "key": key, "action": action, "redacted": true}
	}
	payload := map[string]any{"setting": title, "key": key, "action": action}
	if preview != nil && preview.hasText {
		before, cutBefore := clipPreviewBytes(preview.before, maxSettingPreviewBytes)
		after, cutAfter := clipPreviewBytes(preview.after, maxSettingPreviewBytes)
		payload["before"] = before
		payload["after"] = after
		if note := strings.TrimSpace(preview.note); note != "" {
			payload["note"] = note
		}
		if cutBefore || cutAfter {
			payload["truncated"] = true
		}
	} else if preview != nil && preview.details != nil {
		if len(preview.details) <= maxSettingPreviewBytes {
			if redacted := proto.RedactArgs(preview.details); redacted != "" {
				payload["details"] = json.RawMessage(redacted)
			}
		}
	} else if len(bytes.TrimSpace(value)) > 0 {
		if redacted := proto.RedactArgs(value); redacted != "" {
			payload["value"] = json.RawMessage(redacted)
		}
	}
	if preview != nil {
		if diff := cardDiffJSON(preview.diff); diff != nil {
			payload["settings_diff"] = diff
		}
	}
	return payload
}

// CardToolInput encodes what clients show on the approval card and redacts secret values.
func CardToolInput(toolName, key, title, action string, value json.RawMessage, preview *Preview, sensitive bool) json.RawMessage {
	if toolName != "persona_settings" {
		shown, _ := json.Marshal(map[string]string{"setting": title, "action": action})
		return shown
	}
	shown, _ := json.Marshal(cardToolInputPayload(key, title, action, value, preview, sensitive))
	return shown
}

// AutoApproveReversibleSettingsKey is the owner switch recorded in the decision history.
const AutoApproveReversibleSettingsKey = "assistant.auto_approve_reversible_settings"

type approvalHost interface {
	AskSetting(context.Context, proto.Interaction) (proto.Resolution, error)
	WaitSetting(context.Context, proto.Interaction, approval.Operation) (approval.Outcome, error)
}

// Confirm presents a prepared setting operation for owner approval. Settings-page approvals have no conversation.
func Confirm(ctx context.Context, h approvalHost, card proto.Interaction, op approval.Operation) (string, error) {
	if card.MachineID == "" && card.SessionID == "" {
		// Settings-page approvals have no conversation to receive questions.
		answer, err := h.AskSetting(ctx, card)
		if err != nil {
			return "", err
		}
		switch {
		case answer.UserAllowed():
			return op.Apply(ctx, answer)
		case answer.UserDenied():
			return op.Denied, nil
		default:
			return op.Unanswered, nil
		}
	}
	outcome, err := h.WaitSetting(ctx, card, op)
	return outcome.Text, err
}

type decisionHistory interface {
	InsertResolvedInteraction(context.Context, proto.Interaction, *proto.Resolution) error
	MarkResolvedInteractionOutcome(context.Context, string, time.Time, string, time.Time) error
}

// ReversibleAudit describes one audited, cardless reversible operation written to interactions/history before mutation.
type ReversibleAudit struct {
	switchKey     string
	toolName      string
	operation     string
	setting       string
	before        json.RawMessage
	after         json.RawMessage
	restoreTool   string
	restoreArgs   json.RawMessage
	decisionClass proto.DecisionClass
}

// NewReversibleAudit constructs a ReversibleAudit descriptor for ApplyReversibleWith.
func NewReversibleAudit(switchKey, toolName, operation, setting string, before, after json.RawMessage, restoreTool string, restoreArgs json.RawMessage, class proto.DecisionClass) ReversibleAudit {
	return ReversibleAudit{
		switchKey: switchKey, toolName: toolName, operation: operation, setting: setting,
		before: before, after: after, restoreTool: restoreTool, restoreArgs: restoreArgs, decisionClass: class,
	}
}

// ApplyReversible records the decision before saving, then updates the same record with its outcome. If recording
// the decision fails the setting is left alone. A failed outcome update leaves "attempted" in history.
func ApplyReversible(ctx context.Context, writer decisionHistory, ix proto.Interaction, key string, before, after json.RawMessage,
	logf func(string, ...any), save func(context.Context) error) error {
	restoreArguments, _ := json.Marshal(struct {
		Action string          `json:"action"`
		Key    string          `json:"key"`
		Value  json.RawMessage `json:"value"`
	}{Action: "set", Key: key, Value: before})
	return ApplyReversibleWith(ctx, writer, ix, NewReversibleAudit(
		AutoApproveReversibleSettingsKey, ToolName, "persona_settings.set", key, before, after, ToolName, restoreArguments, "",
	), logf, save)
}

// ApplyReversibleWith records an audited cardless reversible operation before executing save, then marks the record
// "saved" or "not_saved" only for a known outcome. A lost commit reply leaves
// the original "attempted" record for reconciliation without replaying the edit.
func ApplyReversibleWith(ctx context.Context, writer decisionHistory, ix proto.Interaction, a ReversibleAudit,
	logf func(string, ...any), save func(context.Context) error) error {
	if a.switchKey == "" {
		a.switchKey = AutoApproveReversibleSettingsKey
	}
	if a.toolName == "" {
		a.toolName = ToolName
	}
	if a.operation == "" {
		a.operation = a.toolName + ".set"
	}
	if a.restoreTool == "" {
		a.restoreTool = a.toolName
	}
	if len(bytes.TrimSpace(a.before)) == 0 {
		a.before = json.RawMessage("null")
	}
	if len(bytes.TrimSpace(a.after)) == 0 {
		a.after = json.RawMessage("null")
	}
	if len(bytes.TrimSpace(a.restoreArgs)) == 0 {
		a.restoreArgs = json.RawMessage("{}")
	}
	restore, _ := json.Marshal(struct {
		Arguments json.RawMessage `json:"arguments"`
		Tool      string          `json:"tool"`
		Switch    string          `json:"while_switch_enabled"`
	}{Arguments: a.restoreArgs, Tool: a.restoreTool, Switch: a.switchKey})
	audit, _ := json.Marshal(struct {
		Actor       string          `json:"actor"`
		Operation   string          `json:"operation"`
		Setting     string          `json:"setting"`
		Before      json.RawMessage `json:"before"`
		After       json.RawMessage `json:"after"`
		Proposal    string          `json:"proposal"`
		Outcome     string          `json:"outcome"`
		CardSkipped bool            `json:"card_skipped"`
		Switch      string          `json:"switch"`
		Restore     json.RawMessage `json:"restore"`
	}{Actor: proto.AnsweredByAssistant, Operation: a.operation, Setting: a.setting, Before: a.before, After: a.after,
		Proposal: ix.Summary, Outcome: "attempted", CardSkipped: true, Switch: a.switchKey, Restore: restore})
	allow := true
	now := time.Now().UTC()
	resolution := &proto.Resolution{Allow: &allow, AnsweredBy: proto.AnsweredByAssistant,
		Reason: a.switchKey + "; exactly reversible; restore with " + a.restoreTool + " " + string(a.restoreArgs)}
	ix.Kind, ix.ToolName, ix.SessionTitle = proto.IxPermission, a.toolName, "Persona"
	if a.decisionClass.Valid() {
		ix.DecisionClass = a.decisionClass
	}
	ix.CreatedAt, ix.ToolInput = now, audit
	if err := writer.InsertResolvedInteraction(db.WithEndedBy(ctx, db.EndedByAssistant), ix, resolution); err != nil {
		return fmt.Errorf("%w: write the reversible-setting history record: %v", approval.ErrNotApplied, err)
	}
	err := save(ctx)
	if errors.Is(err, ErrCommitUnknown) {
		return err
	}
	outcome := "not_saved"
	if err == nil {
		outcome = "saved"
	}
	if writeErr := writer.MarkResolvedInteractionOutcome(ctx, ix.ID, ix.CreatedAt, outcome, time.Now().UTC()); writeErr != nil {
		logf("reversible setting %s: record %s outcome for %s: %v", a.setting, outcome, ix.ID, writeErr)
	}
	return err
}
