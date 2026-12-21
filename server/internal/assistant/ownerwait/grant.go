package ownerwait

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// DecisionPrefix is the source-message prefix the strict continuation gate accepts on an execute grant written
// from an ask_user card (the same provenance task_review needs_user writes).
const DecisionPrefix = "todo:decision@"

// GrantOption reports whether the owner's answer selected an option explicitly marked grants_execute. Free text
// or a label that does not exactly match a grant option never grants, even if the text mentions execution.
func GrantOption(ix proto.Interaction, question, answer string) (proto.QuestionOption, bool) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return proto.QuestionOption{}, false
	}
	for _, q := range ix.Questions {
		if q.Question != question {
			continue
		}
		for _, o := range q.Options {
			if o.GrantsExecute && strings.TrimSpace(o.Label) == answer {
				return o, true
			}
		}
	}
	return proto.QuestionOption{}, false
}

// DecisionSourceMessage builds the deterministic decision-round provenance for a selected grant. The round stamp
// derives from card creation so the fleet-resolve and Action answer paths write the same source message and the
// store checks the full question under the same card lock.
func DecisionSourceMessage(createdAt, fallback time.Time) string {
	roundAt := createdAt.UTC()
	if roundAt.IsZero() {
		roundAt = fallback
	}
	return DecisionPrefix + roundAt.Truncate(time.Microsecond).Format(time.RFC3339Nano)
}

// GrantAllowed pins the safety half of grants_execute: it only unlocks a read-only task's writable continuation.
// It must never launder a dedicated owner gate for spending, a personal/unlock action, an outward/irreversible
// decision, or an internal execution question. Those keep their own Start/approval path even when an option is
// labelled as granting execution.
func GrantAllowed(ownerAction, whyOwner, decisionScope string) bool {
	return GrantRejection(ownerAction, whyOwner, decisionScope) == ""
}

// GrantRejection returns the parser error for an unsafe grants_execute combination, or "" when it is allowed.
func GrantRejection(ownerAction, whyOwner, decisionScope string) string {
	if ownerAction != "" || whyOwner == WhyVisibleOthers || whyOwner == WhyIrreversible {
		return "grants_execute cannot be combined with spending, a personal/unlock action, an outward write or an irreversible decision; use the owner Start/approval flow for those"
	}
	if decisionScope == ScopeInternal {
		return "grants_execute on an option requires an owner-facing question, not decision_scope=internal"
	}
	return ""
}

// The owner-reason literals parseAskUserArgs validates against (decision.go).
const (
	WhyVisibleOthers = "visible_to_others"
	WhyIrreversible  = "irreversible"
	ScopeInternal    = "internal"
)
