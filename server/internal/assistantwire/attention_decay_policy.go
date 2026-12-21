package assistantwire

import "time"

// AttentionDecayPolicyMode selects whether ignore history only produces advice
// or may change ordinary P1 delivery.
type AttentionDecayPolicyMode string

const (
	AttentionDecayPolicyModeSuggest AttentionDecayPolicyMode = "suggest"
	AttentionDecayPolicyModeApply   AttentionDecayPolicyMode = "apply"
)

// Valid reports whether m is a known policy mode.
func (m AttentionDecayPolicyMode) Valid() bool {
	return m == AttentionDecayPolicyModeSuggest || m == AttentionDecayPolicyModeApply
}

// AttentionDecayPolicyAction is the policy's delivery-independent verdict.
type AttentionDecayPolicyAction string

const (
	AttentionDecayPolicyNone          AttentionDecayPolicyAction = "none"
	AttentionDecayPolicyActionSuggest AttentionDecayPolicyAction = "suggest"
	AttentionDecayPolicyHeld          AttentionDecayPolicyAction = "held"
	AttentionDecayPolicySilent        AttentionDecayPolicyAction = "silent"
)

// Valid reports whether a is a known policy action.
func (a AttentionDecayPolicyAction) Valid() bool {
	switch a {
	case AttentionDecayPolicyNone, AttentionDecayPolicyActionSuggest, AttentionDecayPolicyHeld, AttentionDecayPolicySilent:
		return true
	default:
		return false
	}
}

// AttentionDecayNotice is the fixed-category part of one notification decision.
// Level is the effective post-gate level. System and Urgent are independent
// exemptions: neither statistics nor configuration can override them.
type AttentionDecayNotice struct {
	SourceKey AttentionDecaySourceKey `json:"source_key"`
	Kind      NotificationKind        `json:"kind"`
	Level     string                  `json:"level"`
	System    bool                    `json:"system,omitempty"`
	Urgent    bool                    `json:"urgent,omitempty"`
}

// AttentionDecaySuggestion is the typed content of a noise-reduction advice
// card. It changes no delivery state and contains no notification content.
type AttentionDecaySuggestion struct {
	SourceKey         AttentionDecaySourceKey    `json:"source_key"`
	Kind              NotificationKind           `json:"kind"`
	Resolved          int                        `json:"resolved"`
	IgnoreRate        float64                    `json:"ignore_rate"`
	RecommendedAction AttentionDecayPolicyAction `json:"recommended_action"`
}

// AttentionDecayAuditID identifies one recorded downgrade for one-step restore.
type AttentionDecayAuditID string

// AttentionDecayAudit records exactly what an apply-mode downgrade changed.
// It contains fixed categories and levels, never message or personal content.
type AttentionDecayAudit struct {
	ID            AttentionDecayAuditID      `json:"id"`
	At            time.Time                  `json:"at"`
	SourceKey     AttentionDecaySourceKey    `json:"source_key"`
	Kind          NotificationKind           `json:"kind"`
	OriginalLevel string                     `json:"original_level"`
	Action        AttentionDecayPolicyAction `json:"action"`
	Resolved      int                        `json:"resolved"`
	IgnoreRate    float64                    `json:"ignore_rate"`
}

// AttentionDecayRestore is the durable record written by one-step restore.
// Future notices in the same fixed category keep their baseline delivery.
type AttentionDecayRestore struct {
	AuditID       AttentionDecayAuditID   `json:"audit_id"`
	SourceKey     AttentionDecaySourceKey `json:"source_key"`
	Kind          NotificationKind        `json:"kind"`
	OriginalLevel string                  `json:"original_level"`
	RestoredAt    time.Time               `json:"restored_at"`
}

// AttentionDecayPolicyResult carries either advice or one audited downgrade.
// A none result has neither a suggestion nor an audit.
type AttentionDecayPolicyResult struct {
	Action     AttentionDecayPolicyAction `json:"action"`
	Suggestion *AttentionDecaySuggestion  `json:"suggestion,omitempty"`
	Audit      *AttentionDecayAudit       `json:"audit,omitempty"`
}

// AttentionDecayHeldReason identifies an ordinary P1 notice held because its
// fixed category met the ignore-history threshold in apply mode.
const AttentionDecayHeldReason = "attention_decay_ignored"
