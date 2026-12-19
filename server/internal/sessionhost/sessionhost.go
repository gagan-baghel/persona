// Package sessionhost is the session host contract: every running session belongs to a host process that outlives the
// node, and the node is only a replaceable client of it. It defines the one Host interface both host kinds implement
// (stdio for every headless runtime, pty for terminal Agents), the facts a host reports about what it holds, the
// input sequence that makes a replay idempotent, and the persona.handover/v2 snapshot a node hands the next one. The
// hot-handover state machine that uses them is sessionhost/handover.
//
// It carries types, constants and the snapshot digest, which is part of the snapshot's wire format; no IO.
//
//persona:layer contract
package sessionhost

import "context"

// Kind is a host kind: how a host holds a session's process.
type Kind string

const (
	// KindStdio holds a headless process behind its stdin and stdout (the generalized noderunner).
	KindStdio Kind = "stdio"
	// KindPTY holds a terminal Agent in a pseudo-terminal pane (herdr).
	KindPTY Kind = "pty"
)

// Valid reports whether k is a known host kind.
func (k Kind) Valid() bool { return k == KindStdio || k == KindPTY }

// HostImpl names the implementation behind a host. Each implementation has exactly one kind.
type HostImpl string

const (
	// ImplNodeRunner is the stdio host.
	ImplNodeRunner HostImpl = "noderunner"
	// ImplHerdr is the pty host.
	ImplHerdr HostImpl = "herdr"
)

// Kind is the host kind of the implementation, or "" for one this version does not know (a newer node's).
func (i HostImpl) Kind() Kind {
	switch i {
	case ImplNodeRunner:
		return KindStdio
	case ImplHerdr:
		return KindPTY
	}
	return ""
}

// Phase is where a hosted session is in its life. The values are frozen with persona.handover/v2.
type Phase string

const (
	// PhaseStarting is a session whose process is launched but not yet ready; the next node keeps waiting for it.
	PhaseStarting Phase = "starting"
	// PhaseRunning is a ready session.
	PhaseRunning Phase = "running"
	// PhaseFinished is a session whose process exited and whose host recorded the exit.
	PhaseFinished Phase = "finished"
)

// Valid reports whether p is a known phase.
func (p Phase) Valid() bool { return p == PhaseStarting || p == PhaseRunning || p == PhaseFinished }

// ConvID is the conversation (session) a hosted process serves, as the hub sees it. For a companion entry, which
// serves no single conversation, it is the companion's instance name.
type ConvID string

// Ref names one hosted session on one host.
type Ref struct {
	Conv ConvID   `json:"conv"`
	Impl HostImpl `json:"host_impl"`
}

// Cursor is where a client stands in a hosted session's streams: the last output sequence it has read and the last
// input sequence the host has written to the child. Attach resumes output after OutSeq and drops inputs at or below
// InSeq.
type Cursor struct {
	OutSeq uint64 `json:"out_seq"`
	InSeq  uint64 `json:"in_seq"`
}

// LaunchSpec is what a host starts. Runtime adapters build it; the host does not interpret the command.
type LaunchSpec struct {
	Conv    ConvID   `json:"conv"`
	Runtime string   `json:"runtime"`
	Argv    []string `json:"argv"`
	Env     []string `json:"env,omitempty"`
	Dir     string   `json:"dir,omitempty"`
}

// Hosted is one session as its host knows it: the host's facts, never the node's memory. Its fields are frozen with
// persona.handover/v2; a later version only adds optional fields, which the digest leaves out (snapshot.go).
type Hosted struct {
	Conv     ConvID   `json:"conv"`
	Runtime  string   `json:"runtime"`   // claude | codex | traex | agy | external:<adapter> | terminal:<agent>
	HostImpl HostImpl `json:"host_impl"` // noderunner | herdr
	// HostPID and HostStart identify the host process; ChildPID and ChildStart the session's process. The start
	// marks are procinfo.CanonicalStartMark values.
	HostPID    int    `json:"host_pid"`
	HostStart  string `json:"host_start"`
	ChildPID   int    `json:"child_pid"`
	ChildStart string `json:"child_start"`
	OutSeq     uint64 `json:"out_seq"` // the last output sequence the host has produced or a client has read
	InSeq      uint64 `json:"in_seq"`  // the last input sequence the host has written to the child
	Phase      Phase  `json:"phase"`
	// Companion marks a long-lived entry that serves no single conversation (the agy companion process). A snapshot
	// lists it under companions, never under sessions.
	Companion bool `json:"companion,omitempty"`
	// AdapterBlob is the runtime adapter's opaque protocol state (thread and turn ids, pending request ids, ...).
	AdapterBlob []byte `json:"adapter_blob,omitempty"`
}

// Ref names h on its host.
func (h Hosted) Ref() Ref { return Ref{Conv: h.Conv, Impl: h.HostImpl} }

// Cursor is where h stands in its streams.
func (h Hosted) Cursor() Cursor { return Cursor{OutSeq: h.OutSeq, InSeq: h.InSeq} }

// Health is what a probe of one hosted session found.
type Health struct {
	// Alive: the host answers for the session and its child runs.
	Alive bool `json:"alive"`
	// Exited: the child exited and the host recorded it (its journal's ended mark). That is exit evidence; a
	// session the host cannot account for has neither Alive nor Exited.
	Exited     bool   `json:"exited"`
	ChildPID   int    `json:"child_pid"`
	ChildStart string `json:"child_start"`
	OutSeq     uint64 `json:"out_seq"`
	InSeq      uint64 `json:"in_seq"`
}

// Frame is one piece of a hosted session's output. Ended marks the host's record that the child exited.
type Frame struct {
	Seq   uint64 `json:"seq"`
	Data  []byte `json:"data,omitempty"`
	Ended bool   `json:"ended,omitempty"`
}

// Input is one piece of input for a hosted session's child. Seq numbers a session's inputs from 1 without gaps; the
// host writes each sequence to the child at most once, so a client may replay its queue after a handover or a
// rollback.
type Input struct {
	Seq  uint64 `json:"seq"`
	Data []byte `json:"data"`
}

// Stream is an attached client's view of one hosted session.
type Stream interface {
	// Next is the next output frame after the cursor the stream was attached at.
	Next(ctx context.Context) (Frame, error)
	// Write hands the host one input. The host drops an input at or below the sequence it already wrote.
	Write(ctx context.Context, in Input) error
	// Close ends this client's view; the session keeps running.
	Close() error
}

// Host holds sessions' processes so that they outlive the node. Release is the only way to stop a session: a node
// that exits, crashes or rolls back never stops one.
type Host interface {
	// Kind is the host kind.
	Kind() Kind
	// Launch starts a session in a process detached from the node's service lifetime.
	Launch(ctx context.Context, spec LaunchSpec) (Ref, error)
	// List is every session the host holds, from the host's own records.
	List(ctx context.Context) ([]Hosted, error)
	// Attach becomes the session's client from cursor: output resumes after cursor.OutSeq, inputs at or below
	// cursor.InSeq are dropped.
	Attach(ctx context.Context, ref Ref, cursor Cursor) (Stream, error)
	// Detach lets go of the session without stopping it and returns where the client stood (hot handover only).
	Detach(ref Ref) (Cursor, error)
	// Probe checks that the session is alive, who its child is and how far its streams are.
	Probe(ctx context.Context, ref Ref) (Health, error)
	// Release stops the session for good.
	Release(ctx context.Context, ref Ref, why string) error
}
