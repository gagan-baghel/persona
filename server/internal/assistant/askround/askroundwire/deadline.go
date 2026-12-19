// Package askroundwire contains the data shapes shared between the assistant and its ask-round component.
//
//persona:layer contract
package askroundwire

import (
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// ReversibleState distinguishes an omitted reversibility declaration from explicit true and false.
type ReversibleState string

const (
	ReversibleUnset ReversibleState = ""
	ReversibleYes   ReversibleState = "true"
	ReversibleNo    ReversibleState = "false"
)

// Known reports whether reversibility was declared.
func (r ReversibleState) Known() bool { return r != ReversibleUnset }

// Bool returns the declared value; unknown is false and must be checked with Known first.
func (r ReversibleState) Bool() bool { return r == ReversibleYes }

// UnmarshalJSON accepts the optional boolean used by ask_user and treats null as omitted.
func (r *ReversibleState) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true":
		*r = ReversibleYes
	case "false":
		*r = ReversibleNo
	case "null":
		*r = ReversibleUnset
	default:
		return fmt.Errorf("reversible must be true, false or null")
	}
	return nil
}

// Deadline is a question's deadline and each question's recommended option in question order.
type Deadline struct {
	At         time.Time
	Reversible bool
	Recommends []string
}

// DeadlineArgs are ask_user's deadline arguments.
type DeadlineArgs struct {
	Deadline   string          `json:"deadline"`
	Reversible ReversibleState `json:"reversible"`
	Questions  []struct {
		Question  string                 `json:"question"`
		Recommend string                 `json:"recommend"`
		Options   []proto.QuestionOption `json:"options"`
	} `json:"questions"`
}
