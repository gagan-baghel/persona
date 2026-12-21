package assistantwire

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Outside-decision node requests. A local script reaches these through its
// node's same-user socket; the manager authenticates the connected machine.
const (
	MethodDecisionRaise    = "decision.raise"
	MethodDecisionGet      = "decision.get"
	MethodDecisionWithdraw = "decision.withdraw"
)

var (
	DecisionRaiseMethod    = buswire.Method[OutsideDecisionRaiseParams, OutsideDecisionReply]{Name: MethodDecisionRaise}
	DecisionGetMethod      = buswire.Method[OutsideDecisionIDParams, OutsideDecisionReply]{Name: MethodDecisionGet}
	DecisionWithdrawMethod = buswire.Method[OutsideDecisionIDParams, OutsideDecisionReply]{Name: MethodDecisionWithdraw}
)

// OutsideDecisionID identifies a durable outside decision on the node bus.
type OutsideDecisionID string

// OutsideDecisionRaiseParams carries a node's request and its display source.
type OutsideDecisionRaiseParams struct {
	Decision OutsideDecisionRequest `json:"decision"`
	Cwd      string                 `json:"cwd,omitempty"`
	Source   string                 `json:"source"`
}

// OutsideDecisionIDParams identifies the decision to fetch or withdraw.
type OutsideDecisionIDParams struct {
	ID OutsideDecisionID `json:"id"`
}

// OutsideDecisionState is the lifecycle state of an outside decision. A value
// from a newer peer keeps its raw string on JSON round-trip and is not Valid.
type OutsideDecisionState string

// The states of an outside decision.
const (
	OutsideDecisionPending   OutsideDecisionState = "pending"
	OutsideDecisionAnswered  OutsideDecisionState = "answered"
	OutsideDecisionWithdrawn OutsideDecisionState = "withdrawn"
)

// Valid reports whether s is a known outside decision state.
func (s OutsideDecisionState) Valid() bool {
	switch s {
	case OutsideDecisionPending, OutsideDecisionAnswered, OutsideDecisionWithdrawn:
		return true
	default:
		return false
	}
}

// The answer provenance of an outside decision.
const (
	OutsideAnswerOwner   = "owner"
	OutsideAnswerDefault = "default"
)

// OutsideDecisionOptionID is an option's stable protocol identifier, independent of its localized label.
type OutsideDecisionOptionID string

// OutsideDecisionOption is one choice and what choosing it leads to. ID is an
// optional stable protocol value; Label remains the localizable display text.
type OutsideDecisionOption struct {
	ID      OutsideDecisionOptionID `json:"id,omitempty"`
	Label   string                  `json:"label"`
	LeadsTo string                  `json:"leads_to"`
}

// OutsideAction preserves the original JSON for canonicalization and validation by the manager.
type OutsideAction json.RawMessage

func (a OutsideAction) MarshalJSON() ([]byte, error) {
	return json.RawMessage(a).MarshalJSON()
}

func (a *OutsideAction) UnmarshalJSON(raw []byte) error {
	return (*json.RawMessage)(a).UnmarshalJSON(raw)
}

// OutsideDecisionRequest raises a rich owner decision without waiting for its
// answer. AllowDefault is nil for the normal reversible 24-hour default; false
// disables it for this decision. Reversible is required and describes the action
// itself, not whether the caller wants that default.
type OutsideDecisionRequest struct {
	TypedAction   OutsideAction           `json:"typed_action,omitempty"`
	TodoID        wireids.TodoID          `json:"todo_id,omitempty"`
	Ref           string                  `json:"ref,omitempty"`
	Title         string                  `json:"title"`
	Background    string                  `json:"background"`
	WhyOwner      string                  `json:"why_owner"`
	Options       []OutsideDecisionOption `json:"options"`
	Recommend     string                  `json:"recommend"`
	CostOfWaiting string                  `json:"cost_of_waiting"`
	Reversible    *bool                   `json:"reversible"`
	AllowDefault  *bool                   `json:"allow_default,omitempty"`
}

func (request *OutsideDecisionRequest) UnmarshalJSON(raw []byte) error {
	if document := bytes.TrimLeft(raw, " \t\r\n"); len(document) == 0 || document[0] != '{' {
		return errors.New("invalid decision document")
	}
	type plain OutsideDecisionRequest
	var decoded plain
	if err := jsonv2.Unmarshal(raw, &decoded, jsonv2.RejectUnknownMembers(true)); err != nil {
		return errors.New("invalid decision document")
	}
	if len(decoded.TypedAction) > 0 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || decoded.TypedAction[0] != '{' {
			return errors.New("typed_action must be the only field and contain an object")
		}
	}
	*request = OutsideDecisionRequest(decoded)
	return nil
}

func (request OutsideDecisionRequest) MarshalJSON() ([]byte, error) {
	if len(request.TypedAction) > 0 {
		if request.TodoID != "" || request.Ref != "" || request.Title != "" || request.Background != "" ||
			request.WhyOwner != "" || request.Options != nil || request.Recommend != "" ||
			request.CostOfWaiting != "" || request.Reversible != nil || request.AllowDefault != nil {
			return nil, errors.New("typed_action cannot accompany decision fields")
		}
		return json.Marshal(struct {
			Action OutsideAction `json:"typed_action"`
		}{request.TypedAction})
	}
	type plain OutsideDecisionRequest
	return json.Marshal(plain(request))
}

// OutsideDecisionSourceKind is the authenticated kind of an outside caller. A
// value from a newer peer keeps its raw string on JSON round-trip and is not Valid.
type OutsideDecisionSourceKind string

// The authenticated kinds of outside decision callers.
const (
	OutsideDecisionSourceKindApp       OutsideDecisionSourceKind = "app"
	OutsideDecisionSourceKindExtension OutsideDecisionSourceKind = "extension"
	OutsideDecisionSourceKindScript    OutsideDecisionSourceKind = "script"
)

// Valid reports whether k is a known outside decision source kind.
func (k OutsideDecisionSourceKind) Valid() bool {
	switch k {
	case OutsideDecisionSourceKindApp, OutsideDecisionSourceKindExtension, OutsideDecisionSourceKindScript:
		return true
	default:
		return false
	}
}

// OutsideDecisionSource is the authenticated kind and display name of the
// caller, never a source asserted by its JSON body.
type OutsideDecisionSource struct {
	Kind OutsideDecisionSourceKind `json:"kind"`
	Name string                    `json:"name"`
}

// OutsideDecisionAnswer is what the owner (or the permitted deadline default)
// supplied. ExplainFirst can be present while the decision remains pending.
type OutsideDecisionAnswer struct {
	Option     string                  `json:"option,omitempty"`
	OptionID   OutsideDecisionOptionID `json:"option_id,omitempty"`
	Response   string                  `json:"response,omitempty"`
	Text       string                  `json:"text,omitempty"`
	AnsweredBy string                  `json:"answered_by"`
	AnsweredAt time.Time               `json:"answered_at"`
}

// OutsideDecision is the caller's durable polling view. TodoID is the caller's
// association; AskTodoID is the backing row the existing clients answer.
type OutsideDecision struct {
	ID            OutsideDecisionID       `json:"id"`
	TodoID        wireids.TodoID          `json:"todo_id,omitempty"`
	AskTodoID     wireids.TodoID          `json:"ask_todo_id"`
	State         OutsideDecisionState    `json:"state"`
	Source        OutsideDecisionSource   `json:"source"`
	Title         string                  `json:"title"`
	Background    string                  `json:"background"`
	WhyOwner      string                  `json:"why_owner"`
	Options       []OutsideDecisionOption `json:"options"`
	Recommend     string                  `json:"recommend"`
	CostOfWaiting string                  `json:"cost_of_waiting"`
	Reversible    bool                    `json:"reversible"`
	Default       string                  `json:"default"`
	Deadline      time.Time               `json:"deadline,omitzero"`
	CreatedAt     time.Time               `json:"created_at"`
	WithdrawnAt   time.Time               `json:"withdrawn_at,omitzero"`
	Answer        *OutsideDecisionAnswer  `json:"answer,omitempty"`
}

// UnmarshalJSON keeps the former pointer fields' null semantics: encoding/json
// clears a *time.Time on null, while time.Time's own decoder leaves it unchanged.
func (d *OutsideDecision) UnmarshalJSON(data []byte) error {
	type plain OutsideDecision
	decoded := plain(*d)
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var times struct {
		Deadline    json.RawMessage `json:"deadline"`
		WithdrawnAt json.RawMessage `json:"withdrawn_at"`
	}
	if err := json.Unmarshal(data, &times); err != nil {
		return err
	}
	if bytes.Equal(bytes.TrimSpace(times.Deadline), []byte("null")) {
		decoded.Deadline = time.Time{}
	}
	if bytes.Equal(bytes.TrimSpace(times.WithdrawnAt), []byte("null")) {
		decoded.WithdrawnAt = time.Time{}
	}
	*d = OutsideDecision(decoded)
	return nil
}

// OutsideDecisionReply is a node's answer to a local decision command. Error
// and Code describe a refused request; transport failures stay Go errors.
type OutsideDecisionReply struct {
	Receipt  *ActionReceipt   `json:"receipt,omitempty"`
	Decision *OutsideDecision `json:"decision,omitempty"`
	Inserted bool             `json:"inserted,omitempty"`
	Code     string           `json:"code,omitempty"`
	Error    string           `json:"error,omitempty"`
}

type ActionStatus string

func (s ActionStatus) Valid() bool {
	switch s {
	case "pending", "revoked", "declined", "target_missing", "version_conflict", "target_closed", "executed":
		return true
	}
	return false
}

type ActionReceipt struct {
	Status          ActionStatus `json:"status"`
	ExpectedVersion int64        `json:"expected_version"`
	CurrentVersion  int64        `json:"current_version,omitempty"`
	CreatedAt       time.Time    `json:"created_at"`
	FinishedAt      time.Time    `json:"finished_at,omitzero"`
}
