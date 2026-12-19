// Package runnerproto defines the node-local runner_v1 frames and runtime metadata.
// It carries no conversation business state or IO implementation.
//
//persona:layer contract
package runnerproto

const Protocol = "runner_v1"

type Metadata struct {
	Conv           string `json:"conv"`
	PID            int    `json:"pid"`
	ChildPID       int    `json:"child_pid,omitempty"`
	ChildStartTime string `json:"child_start_time,omitempty"`
	StartTime      string `json:"start_time"`
	RunnerProtocol string `json:"runner_protocol"`
	BinaryVersion  string `json:"binary_version"`
	Socket         string `json:"socket"`
	// Runtime names what the child is (claude, codex, ...) for the session host's list; empty for a runner launched
	// before it was recorded. It is not conversation state.
	Runtime string `json:"runtime,omitempty"`
	// LaunchFailure is set, and nothing else, when the runner could not start the child it was given (a working
	// directory that is gone, a program that cannot run). Only the launch handshake carries it; recorded metadata never
	// does.
	LaunchFailure *LaunchFailure `json:"launch_failure,omitempty"`
}

// LaunchFailureCode says why a runner could not start the child it was given.
type LaunchFailureCode string

const (
	// LaunchFailureChildStart: the child itself could not be started (its program, its working directory).
	LaunchFailureChildStart LaunchFailureCode = "child_start"
	// LaunchFailureRunnerSetup: the runner's own set-up for the child failed (its names, its journal, the child's pipes).
	LaunchFailureRunnerSetup LaunchFailureCode = "runner_setup"
)

// LaunchFailureCodes are the values of LaunchFailureCode, in order.
var LaunchFailureCodes = []LaunchFailureCode{LaunchFailureChildStart, LaunchFailureRunnerSetup}

// Valid reports whether v is one of LaunchFailureCodes.
func (v LaunchFailureCode) Valid() bool {
	switch v {
	case LaunchFailureChildStart, LaunchFailureRunnerSetup:
		return true
	}
	return false
}

// LaunchFailure is why a runner could not start its child: a closed code callers branch on, and the system's words.
type LaunchFailure struct {
	Code    LaunchFailureCode `json:"code"`
	Message string            `json:"message,omitempty"`
}

type Handshake struct {
	Conv      string `json:"conv"`
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
	Protocol  string `json:"protocol"`
	LastSeq   uint64 `json:"last_seq"`
	// NoReplay attaches as a control-only client without validating LastSeq or streaming output events.
	NoReplay bool `json:"no_replay,omitempty"`
}

type RequestType string

const (
	RequestCache     RequestType = "cache"
	RequestInput     RequestType = "input"
	RequestSignal    RequestType = "signal"
	RequestHeartbeat RequestType = "heartbeat"
	RequestIdle      RequestType = "idle"
	RequestExitIdle  RequestType = "exit_idle"
)

type Request struct {
	Type   RequestType `json:"type"`
	Token  string      `json:"token,omitempty"`
	Data   []byte      `json:"data,omitempty"`
	Signal string      `json:"signal,omitempty"`
	Idle   bool        `json:"idle,omitempty"`
	// Seq numbers an input of the session from 1 (sessionhost.Input). The host writes each sequence to the child at
	// most once and drops an input at or below the last one it wrote, so a controller may replay its queue after a
	// handover. 0 is an unnumbered input, always written (a controller from before input sequences).
	Seq uint64 `json:"seq,omitempty"`
}

type EventType string

const (
	EventCache     EventType = "cache"
	EventReady     EventType = "ready"
	EventOutput    EventType = "output"
	EventHeartbeat EventType = "heartbeat"
	EventError     EventType = "error"
	EventExit      EventType = "exit"
)

type Event struct {
	Type      EventType `json:"type"`
	Token     string    `json:"token,omitempty"`
	Seq       uint64    `json:"seq,omitempty"`
	ExitCode  int       `json:"exit_code,omitempty"`
	Discarded bool      `json:"discarded,omitempty"`
	Tripped   bool      `json:"tripped,omitempty"`
	Stream    string    `json:"stream,omitempty"`
	Data      []byte    `json:"data,omitempty"`
	// Message carries the diagnostic for EventError or EventExit in the runner_v1 error field.
	Message string `json:"error,omitempty"`
	// InSeq, on EventReady, is the last numbered input the host wrote to the child (Request.Seq); with it Seq is the
	// last output sequence the host produced. An older host leaves both out.
	InSeq uint64 `json:"in_seq,omitempty"`
}

// Ended is a runner's record that its child exited, written as <conv>.ended beside the metadata when the child exits
// and left there when the runner itself ends: it is the exit evidence a node process that did not watch the session
// end counts it finished by (sessionhost.Health.Exited). Whoever removes the runner's other names removes it too.
type Ended struct {
	Conv           string `json:"conv"`
	PID            int    `json:"pid"`
	StartTime      string `json:"start_time"`
	ChildPID       int    `json:"child_pid,omitempty"`
	ChildStartTime string `json:"child_start_time,omitempty"`
	Runtime        string `json:"runtime,omitempty"`
	ExitCode       int    `json:"exit_code"`
	OutSeq         uint64 `json:"out_seq"`
	InSeq          uint64 `json:"in_seq"`
}

func (m Metadata) Handshake(last uint64) Handshake {
	return Handshake{
		Conv:      m.Conv,
		PID:       m.PID,
		StartTime: m.StartTime,
		Protocol:  m.RunnerProtocol,
		LastSeq:   last,
	}
}
