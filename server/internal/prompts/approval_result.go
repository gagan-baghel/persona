package prompts

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	approvalResultOpen  = "<persona-approval-result>"
	approvalResultClose = "</persona-approval-result>"
)

const approvalResultID = `[A-Za-z0-9_.:-]+`

// ApprovalRestartCancelledText is the original restart cancellation instruction.
const ApprovalRestartCancelledText = "The assistant restarted, so nothing was applied and the retained operation was cancelled without executing. Ask for a fresh approval card if the change is still wanted."

var (
	approvalResultIDRe     = lazyre.New(`^` + approvalResultID + `$`)
	legacyApprovalResultRe = lazyre.New(`^Approval (` + approvalResultID + `) is ([^.\n]+) and is no longer pending\.(?:\s|$)`)
	legacyQuestionResultRe = lazyre.New(`^Question (` + approvalResultID + `) was cancelled by a restart or upgrade and is no longer pending\.(?:\s|$)`)
	legacyConsumedResultRe = lazyre.New(`^Approval (` + approvalResultID + `) is no longer pending\. Its one-time continuation was already consumed or is no longer available\.(?:\s|$)`)
)

var legacyApprovalStatuses = map[string]string{
	"approved": "approved", "applied": "applied", "covered by a newer Always allow": "covered", "denied": "denied",
	"expired": "expired", "cancelled": "cancelled", "stale and cancelled": "stale", "replaced": "replaced",
	"dismissed": "dismissed", "left with an uncertain execution outcome": "failed", "finished": "finished",
}

type approvalResultMetadata struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
}

func (m approvalResultMetadata) state() string {
	if !approvalResultIDRe.MatchString(m.ID) {
		return ""
	}
	if m.Kind == "question" && m.Status == "invalidated" {
		return "approval_question_invalidated"
	}
	if m.Kind == "approval" {
		switch m.Status {
		case "approved", "applied", "covered", "denied", "expired", "cancelled", "stale", "replaced", "dismissed", "failed", "finished", "consumed", "invalidated":
			return "approval_" + m.Status
		}
	}
	return ""
}

// ApprovalResultMarker carries display metadata only. The caller supplies a safe
// summary and keeps the model-facing result and any tool input in a separate body.
func ApprovalResultMarker(id, status, kind, summary string) string {
	meta := approvalResultMetadata{ID: id, Status: status, Kind: kind, Summary: summary}
	if meta.state() == "" {
		return ""
	}
	raw, _ := json.Marshal(meta)
	return approvalResultOpen + string(raw) + approvalResultClose
}

func parseApprovalResultMarker(head, body string) (approvalResultMetadata, bool) {
	var meta approvalResultMetadata
	if !strings.HasPrefix(head, approvalResultOpen) || !strings.HasSuffix(head, approvalResultClose) || strings.TrimSpace(body) == "" {
		return meta, false
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(head, approvalResultOpen), approvalResultClose)
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&meta) != nil || d.Decode(new(any)) != io.EOF {
		return meta, false
	}
	// Re-encoding rejects null, missing or duplicate keys and literal XML tags.
	canonical, _ := json.Marshal(meta)
	return meta, raw == string(canonical) && meta.state() != ""
}

// ApprovalResultIdentity returns the interaction ID and approval_* state from a terminal result relay.
// Unlike the display-only Injected metadata, the canonical marker retains the ID needed to attribute a retry.
func ApprovalResultIdentity(text string) (id, state string) {
	text = strings.TrimSpace(text)
	if _, end := compat.FindLeadingContextBlocks(text); end > 0 {
		text = strings.TrimSpace(text[end:])
	}
	head, body, _ := strings.Cut(text, "\n")
	if meta, ok := parseApprovalResultMarker(head, body); ok {
		return meta.ID, meta.state()
	}
	if in := parseLegacyApprovalResult(text); in != nil {
		fields := strings.Fields(text)
		if len(fields) > 1 && approvalResultIDRe.MatchString(fields[1]) {
			return fields[1], in.State
		}
	}
	return "", ""
}

// ApprovalResultBody lets an in-flight result match its transcript across versions.
func ApprovalResultBody(text string) string {
	head, body, _ := strings.Cut(text, "\n")
	if _, ok := parseApprovalResultMarker(head, body); ok {
		return body
	}
	return text
}

func parseLegacyApprovalResult(text string) *proto.Injected {
	switch {
	case strings.HasPrefix(text, "Question "):
		if m := legacyQuestionResultRe.FindStringSubmatch(text); m != nil {
			return approvalResultInjected("approval_question_invalidated", "", text)
		}
	case strings.HasPrefix(text, "Approval "):
		if legacyConsumedResultRe.MatchString(text) {
			return approvalResultInjected("approval_consumed", "", text)
		}
		if m := legacyApprovalResultRe.FindStringSubmatch(text); m != nil {
			status := legacyApprovalStatuses[m[2]]
			if status == "cancelled" && strings.HasSuffix(text, ApprovalRestartCancelledText) {
				status = "invalidated"
			}
			if status != "" {
				return approvalResultInjected("approval_"+status, "", text)
			}
		}
	}
	return nil
}

func approvalResultInjected(state, summary, body string) *proto.Injected {
	in := &proto.Injected{Kind: proto.InjectedSystem, State: state, Title: summary, Detail: body}
	in.Line = ApprovalResultLine(i18n.ZhHans, in)
	return in
}

// IsApprovalResult identifies system hints for terminal approval relays.
func IsApprovalResult(in *proto.Injected) bool {
	return in != nil && in.Kind == proto.InjectedSystem && strings.HasPrefix(in.State, "approval_")
}

// ApprovalResultLine localizes the status and appends any safe display summary.
func ApprovalResultLine(lang i18n.Lang, in *proto.Injected) string {
	line := i18n.T(lang, "injected."+in.State)
	if in.Title != "" {
		return line + " · " + in.Title
	}
	return line
}
