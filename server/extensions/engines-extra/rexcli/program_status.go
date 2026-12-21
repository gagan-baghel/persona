package rexcli

import (
	"context"
	"encoding/json"
	"fmt"
)

// ProgramState is the state of a Rex program status record. The zero value means unknown. Clear reports remove records.
type ProgramState struct{ value uint8 }

const (
	stateUnknown = iota
	stateIdle
	stateWorking
	stateBlocked
	stateDone
	stateError
)

func (s ProgramState) Idle() bool    { return s.value == stateIdle }
func (s ProgramState) Working() bool { return s.value == stateWorking }
func (s ProgramState) Blocked() bool { return s.value == stateBlocked }
func (s ProgramState) Done() bool    { return s.value == stateDone }

// Failed reports whether the program emitted the OSC 7501 error state.
func (s ProgramState) Failed() bool { return s.value == stateError }

func (s *ProgramState) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch value {
	case "idle":
		s.value = stateIdle
	case "working":
		s.value = stateWorking
	case "blocked":
		s.value = stateBlocked
	case "done":
		s.value = stateDone
	case "error":
		s.value = stateError
	default:
		s.value = stateUnknown
	}
	return nil
}

// BlockedKind is the reason the program reports for a blocked record. The zero value means unknown.
type BlockedKind struct{ value string }

func (k BlockedKind) String() string { return k.value }

func (k *BlockedKind) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch value {
	case "permission", "question", "auth":
		k.value = value
	default:
		k.value = ""
	}
	return nil
}

// StatusRecordID identifies an OSC 7501 record within a block. The zero value names the root record.
type StatusRecordID struct{ value string }

func (id *StatusRecordID) UnmarshalJSON(data []byte) error { return json.Unmarshal(data, &id.value) }

type wireStatusRecord struct {
	State        ProgramState `json:"state"`
	Kind         BlockedKind  `json:"kind"`
	App          string       `json:"app"`
	EffectiveApp string       `json:"effective_app"`
	Message      string       `json:"msg"`
	Owner        *statusOwner `json:"owner"`
}

type statusOwner struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// ProgramStatus is the part of a Rex OSC 7501 record Persona uses to identify and describe the foreground agent.
type ProgramStatus struct{ record wireStatusRecord }

// App returns the app reported by the program or inherited from its nearest parent record.
func (s ProgramStatus) App() string {
	if s.record.App != "" {
		return s.record.App
	}
	return s.record.EffectiveApp
}

func (s ProgramStatus) State() ProgramState { return s.record.State }
func (s ProgramStatus) Kind() BlockedKind   { return s.record.Kind }
func (s ProgramStatus) Message() string     { return s.record.Message }

// OwnedBy reports whether Rex attributed the record to this foreground process. Compare both fields because a PID
// can be reused. A record with no owner cannot identify the current program.
func (s ProgramStatus) OwnedBy(p *Proc) bool {
	owner := s.record.Owner
	return owner != nil && p != nil && p.Pid() > 0 && owner.PID == p.Pid() && owner.Name != "" && owner.Name == p.Name()
}

// ProgramStatuses reads `rex block call program_status`. Rex returns the root first, then records in ID order.
func (c *Client) ProgramStatuses(ctx context.Context, sessionID, blockID string) ([]ProgramStatus, error) {
	args := append([]string{"block", "call"}, blockScopeArgs(sessionID, blockID)...)
	out, err := c.call(ctx, nil, append(args, "program_status")...)
	if err != nil {
		return nil, err
	}
	var result struct {
		Records []wireStatusRecord `json:"records"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, fmt.Errorf("rex program_status: %w", err)
	}
	statuses := make([]ProgramStatus, 0, len(result.Records))
	for _, record := range result.Records {
		statuses = append(statuses, ProgramStatus{record: record})
	}
	return statuses, nil
}
