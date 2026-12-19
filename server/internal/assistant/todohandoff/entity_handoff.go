package todohandoff

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// DelegationScope records the one reference the caller may delegate. The host
// supplies it after checking access, independently of the source snapshot.
// An empty revision selects the current version under the source lock.
type DelegationScope struct {
	kind        assistantwire.TaskLinkKind
	externalRef modapi.PersonalTodoID
	revision    string
}

// NewDelegationScope binds the caller's permission to a source, optionally at a selected revision.
func NewDelegationScope(kind assistantwire.TaskLinkKind, ref modapi.PersonalTodoID, revision string) DelegationScope {
	return DelegationScope{kind: kind, externalRef: ref, revision: revision}
}

var ErrDelegationDenied = errors.New("delegation not authorized for this source")

// PersonalTodoRef binds a snapshot to the permitted source and version.
// Legacy IDs are opaque and case-sensitive. Reject noncanonical input instead
// of trimming it into a different item's authority or link key.
func (scope DelegationScope) PersonalTodoRef(id modapi.PersonalTodoID, revision string) (string, error) {
	ref := string(id)
	if ref == "" || ref != strings.TrimSpace(ref) || strings.ContainsFunc(ref, unicode.IsControl) {
		return "", modapi.ErrPersonalTodoInvalid
	}
	if scope.kind != db.PersonalTodoLinkKind || scope.externalRef != id {
		return "", ErrDelegationDenied
	}
	if scope.revision != "" && scope.revision != revision {
		return "", modapi.ErrPersonalTodoConflict
	}
	return ref, nil
}

var handoffHumanProjectionPolicy = visiblewrite.NewToolPolicy(
	"handoff_human_projection",
	visiblewrite.AudienceHumanExternal,
	visiblewrite.WithFormat(visiblewrite.FormatMarkdown),
)

// BuildStageHandoffPayload constructs a validated two-layer handoff payload from a stage or
// continuation summary and its structured dual-channel entity refs. It strips nested prior
// to-do handoff wrappers, internal reasoning tags (<think>/<thinking>/<reasoning>/<analysis>),
// system reminders, and inline base64 payloads from summary before validating the resulting
// human_summary and refs.
func BuildStageHandoffPayload(summary string, refs []entityref.Ref) (entityref.HandoffPayload, error) {
	cleaned := cleanEvidence(stripPriorTodoHandoff(summary))
	return entityref.NewHandoff(cleaned, refs)
}

// FormatTwoLayerHandoff projects a two-layer handoff payload for its consumer class:
//   - forHuman == true: renders human_summary plus display-first links for briefings, reports,
//     and outbound messages while omitting raw unnamed internal keys when displayable refs exist.
//   - forHuman == false: renders human_summary plus structured JSON refs so downstream worker
//     continuations and verification agents retain exact machine IDs and provenance.
func FormatTwoLayerHandoff(payload entityref.HandoffPayload, forHuman bool) string {
	if forHuman {
		return payload.FormatForHumanAggregator()
	}
	return payload.FormatForMachineConsumer()
}

// ProjectReportForHuman projects a sub-agent or stage report for human-facing briefings and
// outbound summaries. Raw machine evidence lines and unnamed internal keys are omitted from the
// human view while visiblewrite.PrepareVisibleWrite counts any internal-key leaks anonymously.
func ProjectReportForHuman(summary string, evidence []string, refs []entityref.Ref) (human string, leakCount int) {
	_ = evidence // raw machine evidence stays out of human-facing aggregations
	payload, err := BuildStageHandoffPayload(summary, refs)
	if err == nil {
		human = FormatTwoLayerHandoff(payload, true)
		res := visiblewrite.PrepareVisibleWrite(
			handoffHumanProjectionPolicy,
			visiblewrite.WithHandoffPayload(payload),
		)
		return human, res.InternalKeyLeakCount()
	}
	cleaned := cleanEvidence(stripPriorTodoHandoff(summary))
	if cleaned == "" {
		return "", 0
	}
	if len(refs) == 0 {
		return cleaned, 0
	}
	res := visiblewrite.PrepareVisibleWrite(
		handoffHumanProjectionPolicy,
		visiblewrite.WithDeltaText(cleaned),
		visiblewrite.WithEntityRefs(refs),
	)
	return cleaned, res.InternalKeyLeakCount()
}

// ProjectReportForMachine projects a sub-agent or stage report for downstream worker and
// verification agents, preserving structured JSON entity refs and cleaned machine evidence lines.
func ProjectReportForMachine(summary string, evidence []string, refs []entityref.Ref) string {
	var body string
	if payload, err := BuildStageHandoffPayload(summary, refs); err == nil {
		body = FormatTwoLayerHandoff(payload, false)
	} else {
		body = cleanEvidence(stripPriorTodoHandoff(summary))
	}
	var cleanedEv []string
	for _, line := range evidence {
		if c := cleanEvidence(stripPriorTodoHandoff(line)); c != "" {
			cleanedEv = append(cleanedEv, "- "+c)
		}
	}
	if len(cleanedEv) == 0 {
		return body
	}
	evBlock := "Evidence:\n" + strings.Join(cleanedEv, "\n")
	if body == "" {
		return evBlock
	}
	return body + "\n\n" + evBlock
}

// ProjectBriefTextForHuman projects an existing plain-text or JSON-encoded two-layer handoff
// string for multiline human briefing views. Ordinary plain summaries without handoff payloads or
// internal wrapper tags are returned byte-identical.
func ProjectBriefTextForHuman(raw string) (human string, leakCount int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw, 0
	}
	if payload, ok := decodeHandoffPayloadJSON(trimmed); ok {
		return ProjectReportForHuman(payload.HumanSummary(), nil, payload.Refs())
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(trimmed, handoffStartMarker) ||
		strings.Contains(low, "<think") ||
		strings.Contains(low, "<reasoning") ||
		strings.Contains(low, "<analysis") ||
		strings.Contains(low, "<system-reminder") {
		return ProjectReportForHuman(raw, nil, nil)
	}
	return raw, 0
}

// ProjectBriefWordsForHuman projects an owner-words briefing slot (BriefTask.Words). Because this
// slot holds the owner's own words, it ONLY projects when raw is a valid JSON HandoffPayload or
// carries a todo-handoff wrapper marker, leaving ordinary owner prose (including literal `<analysis>`
// or `<think>` mentions) byte-identical. Any projected result stays single-line for template bullets.
func ProjectBriefWordsForHuman(raw string) (human string, leakCount int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw, 0
	}
	if payload, ok := decodeHandoffPayloadJSON(trimmed); ok {
		return projectPayloadBriefLine(payload)
	}
	if strings.Contains(trimmed, handoffStartMarker) {
		cleaned := strings.Join(strings.Fields(cleanEvidence(stripPriorTodoHandoff(raw))), " ")
		return cleaned, 0
	}
	return raw, 0
}

// ProjectBriefLineForHuman projects a single-line briefing status slot (such as BriefTask.Now inside
// routine_facts.md) for human consumption. It formats JSON HandoffPayload values on one line with
// inline display-first references (never emitting multiline `Links / References:\n- ...` blocks),
// strips handoff wrappers and internal reasoning tags when present, and returns ordinary plain lines
// byte-identical.
func ProjectBriefLineForHuman(raw string) (human string, leakCount int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw, 0
	}
	if payload, ok := decodeHandoffPayloadJSON(trimmed); ok {
		return projectPayloadBriefLine(payload)
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(trimmed, handoffStartMarker) ||
		strings.Contains(low, "<think") ||
		strings.Contains(low, "<reasoning") ||
		strings.Contains(low, "<analysis") ||
		strings.Contains(low, "<system-reminder") {
		cleaned := strings.Join(strings.Fields(cleanEvidence(stripPriorTodoHandoff(raw))), " ")
		return cleaned, 0
	}
	return raw, 0
}

func decodeHandoffPayloadJSON(trimmed string) (entityref.HandoffPayload, bool) {
	if !strings.HasPrefix(trimmed, "{") || !strings.Contains(trimmed, `"human_summary"`) {
		return entityref.HandoffPayload{}, false
	}
	var payload entityref.HandoffPayload
	if err := json.Unmarshal([]byte(trimmed), &payload); err == nil && payload.Valid() {
		return payload, true
	}
	return entityref.HandoffPayload{}, false
}

func projectPayloadBriefLine(payload entityref.HandoffPayload) (string, int) {
	cleaned, err := BuildStageHandoffPayload(payload.HumanSummary(), payload.Refs())
	if err != nil {
		cleaned = payload
	}
	res := visiblewrite.PrepareVisibleWrite(
		handoffHumanProjectionPolicy,
		visiblewrite.WithHandoffPayload(cleaned),
	)
	return formatHumanBriefLine(cleaned), res.InternalKeyLeakCount()
}

func formatHumanBriefLine(payload entityref.HandoffPayload) string {
	summary := strings.Join(strings.Fields(payload.HumanSummary()), " ")
	refs := payload.Refs()
	if len(refs) == 0 {
		return summary
	}
	hasDisplayable := false
	for _, r := range refs {
		if r.HasDisplayName() || r.HasDisplayURL() {
			hasDisplayable = true
			break
		}
	}
	var inline []string
	for _, r := range refs {
		if hasDisplayable && !r.HasDisplayName() && !r.HasDisplayURL() {
			continue
		}
		if rendered := strings.Join(strings.Fields(r.ProjectHuman()), " "); rendered != "" {
			inline = append(inline, rendered)
		}
	}
	if len(inline) == 0 {
		return summary
	}
	if summary == "" {
		return strings.Join(inline, ", ")
	}
	return summary + " (" + strings.Join(inline, ", ") + ")"
}
