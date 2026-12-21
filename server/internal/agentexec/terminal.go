// Terminal detector SPI: the read-only port through which driver families claim
// the terminal panes they run in.
//
// A terminal host (herdr, Orca, tmux, ...) only reports thin pane facts: the
// foreground command line, the title, the pane environment and a few screen
// hints. It never knows whether the program in a pane is Claude Code, Codex,
// AGY or TRAE. Each driver family supplies a pure TerminalDetector that reads
// those facts and returns typed PaneClaim values with evidence and confidence.
// The TerminalArbitrator runs every detector in isolation and resolves
// competing claims deterministically, fail-closed.
//
// This package is the contract layer: it defines the DTOs and interfaces only.
// It does not import the host or the node, so the dependency direction stays
// agentexec -> host/proto and never node -> agentexec -> node. PaneRef is a
// local value type mirroring host.PaneRef's identity ("kind + host id"); the
// node adapter converts at the boundary.
package agentexec

import (
	"context"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// PaneKindHerdr is the canonical host kind for a classic herdr pane. An empty
// PaneRef.Kind means the same pane, so Canonical normalizes it to this value.
const PaneKindHerdr = "herdr"

// PaneRef identifies one pane of one terminal host without importing host.
// Kind is the host kind (host.Herdr, host.Orca, ...); an empty Kind means a
// classic herdr pane whose id is bare. ID is the host-local pane id.
type PaneRef struct {
	Kind string
	ID   string
}

// String is the stored form: bare for herdr/empty kind, "<kind>:<id>" otherwise,
// matching host.PaneRef.String.
func (p PaneRef) String() string {
	if p.Kind == "" || p.Kind == PaneKindHerdr {
		return p.ID
	}
	return p.Kind + ":" + p.ID
}

// Canonical returns the identity used for arbitration grouping, cache writes
// and lookups. An empty Kind is the same classic herdr pane as "herdr", so the
// two forms collapse to one key.
func (p PaneRef) Canonical() PaneRef {
	if p.Kind == "" {
		return PaneRef{Kind: PaneKindHerdr, ID: p.ID}
	}
	return p
}

// valid reports whether the reference names a pane.
func (p PaneRef) valid() bool { return strings.TrimSpace(p.ID) != "" }

// TerminalState is the closed lifecycle vocabulary a detector can classify a
// pane into. Its values are exactly the proto status words (proto.StatusWorking
// and friends); proto declares them as untyped string constants rather than a
// named type, so the contract owns the closed enum and maps one-to-one.
type TerminalState string

const (
	// TerminalStateUnknown means no reliable state could be read.
	TerminalStateUnknown TerminalState = TerminalState(proto.StatusUnknown)
	// TerminalStateIdle means the agent is resting at the prompt.
	TerminalStateIdle TerminalState = TerminalState(proto.StatusIdle)
	// TerminalStateWorking means a turn is running.
	TerminalStateWorking TerminalState = TerminalState(proto.StatusWorking)
	// TerminalStateBlocked means the agent is waiting on the user.
	TerminalStateBlocked TerminalState = TerminalState(proto.StatusBlocked)
	// TerminalStateDone means the turn finished.
	TerminalStateDone TerminalState = TerminalState(proto.StatusDone)
)

// ProtoStatus returns the proto status word for the state. Unknown maps to the
// unknown status word; no other value is ever produced by a detector.
func (s TerminalState) ProtoStatus() string {
	switch s {
	case TerminalStateIdle:
		return proto.StatusIdle
	case TerminalStateWorking:
		return proto.StatusWorking
	case TerminalStateBlocked:
		return proto.StatusBlocked
	case TerminalStateDone:
		return proto.StatusDone
	default:
		return proto.StatusUnknown
	}
}

// Valid reports whether s is one of the closed states.
func (s TerminalState) Valid() bool {
	switch s {
	case TerminalStateUnknown, TerminalStateIdle, TerminalStateWorking,
		TerminalStateBlocked, TerminalStateDone:
		return true
	default:
		return false
	}
}

// ScreenHint is the small set of screen-derived facts a detector may use. It
// carries no raw screen text: the node owns screen reads and reduces them to
// these closed booleans before calling Detect.
type ScreenHint struct {
	// Spinner is true when a busy/spinner indicator (e.g. a braille leading
	// rune) is visible, indicating a running turn.
	Spinner bool
	// InterruptHint is true when an "esc to interrupt"-style hint is visible.
	InterruptHint bool
	// NumberedChoice is true when a numbered selection menu is on screen,
	// which means the agent is blocked on a choice.
	NumberedChoice bool
}

// SessionID is a driver-native conversation/session id as reported by a
// detector. It is a named contract type rather than a bare string so ids from
// different namespaces cannot be swapped (the contract-bare-id rule).
type SessionID string

// WriterBinding is one node-collected writer-lock fact for a pane. The node
// reads <home>/thread-writer-locks/*.owner.json and maps a writer pid to its
// pane through the process environment; the pure detector only consumes the
// reduced fact. A shared app-server writer owns conversations across multiple
// terminals and must never bind them to one pane on its own.
type WriterBinding struct {
	// PID is the writer process id.
	PID int
	// SessionIDs are the conversation/thread ids this writer owns, newest
	// first. The detector takes the first as the preferred conversation.
	SessionIDs []SessionID
	// Shared is true for a shared app-server / cross-terminal writer.
	Shared bool
}

// TerminalSnapshot is the immutable-ish, read-only fact set one pane presents to
// detectors. Every field is a value or a caller-owned slice/map the detector
// must treat as read-only. The node builds one snapshot per pane per scan; the
// optional HostStatus and Writers fields carry facts the host/node alone can
// observe and that the pure detector cannot derive from argv and title alone.
type TerminalSnapshot struct {
	// Ref is the pane identity.
	Ref PaneRef
	// Title is the terminal title with escapes stripped.
	Title string
	// RawTitle is the title as set, including any leading spinner glyph.
	RawTitle string
	// ForegroundArgv is the foreground process command line, argv[0] first.
	ForegroundArgv []string
	// ForegroundPID is the foreground process id, 0 when unknown.
	ForegroundPID int
	// Cwd is the pane's working directory when known.
	Cwd string
	// Env is the safe subset of the pane process environment (pane identity
	// and family markers). It never carries secrets.
	Env map[string]string
	// ScreenHint is the reduced screen heuristic set.
	ScreenHint ScreenHint

	// HostStatus is the host's native lifecycle report for the pane (OSC 7501
	// and equivalents), as a closed TerminalState. TerminalStateUnknown/""/
	// invalid means the host reported no usable status.
	HostStatus TerminalState
	// HostApp is the host's native status application identity (the OSC 7501
	// "app" token, e.g. "claude-code", "codex", "antigravity", "traex"). It is
	// a family hint reported by the host, distinct from the lifecycle status.
	HostApp string
	// Writers are the writer-lock bindings mapped to this pane by the node.
	// Nil when the node did not scan locks or found none.
	Writers []WriterBinding
}

// Clone returns a deep copy of the snapshot so callers and detectors never share
// backing slices/maps. It is used at boundary copies and in tests.
func (s TerminalSnapshot) Clone() TerminalSnapshot {
	cp := s
	if s.ForegroundArgv != nil {
		cp.ForegroundArgv = append([]string(nil), s.ForegroundArgv...)
	}
	if s.Env != nil {
		cp.Env = make(map[string]string, len(s.Env))
		for k, v := range s.Env {
			cp.Env[k] = v
		}
	}
	if s.Writers != nil {
		cp.Writers = make([]WriterBinding, len(s.Writers))
		for i, w := range s.Writers {
			cp.Writers[i] = w
			if w.SessionIDs != nil {
				cp.Writers[i].SessionIDs = append(make([]SessionID, 0, len(w.SessionIDs)), w.SessionIDs...)
			}
		}
	}
	return cp
}

// ClaimEvidenceKind is the closed set of evidence a claim may rest on. The order
// here is the declaration order, not the arbitration rank; evidenceRank gives
// the priority order.
type ClaimEvidenceKind string

const (
	// EvidenceArgv is an explicit foreground command line, e.g. "traex resume
	// <id>" or "claude --resume <id>". Strongest.
	EvidenceArgv ClaimEvidenceKind = "argv"
	// EvidenceWriterLock is a per-terminal writer-lock owner file binding a
	// writer pid to a conversation.
	EvidenceWriterLock ClaimEvidenceKind = "writer_lock"
	// EvidenceEnv is a pane/environment binding (pane variable or family marker).
	EvidenceEnv ClaimEvidenceKind = "env"
	// EvidenceHostStatus is a native host lifecycle report (OSC 7501).
	EvidenceHostStatus ClaimEvidenceKind = "host_status"
	// EvidenceTitle is a terminal-title heuristic.
	EvidenceTitle ClaimEvidenceKind = "title"
	// EvidenceScreen is a screen heuristic (spinner, choice menu, hint).
	EvidenceScreen ClaimEvidenceKind = "screen"
	// EvidenceTranscript is a transcript/session-store observation.
	EvidenceTranscript ClaimEvidenceKind = "transcript"
)

// Valid reports whether k is a closed evidence kind.
func (k ClaimEvidenceKind) Valid() bool {
	switch k {
	case EvidenceArgv, EvidenceWriterLock, EvidenceEnv, EvidenceHostStatus,
		EvidenceTitle, EvidenceScreen, EvidenceTranscript:
		return true
	default:
		return false
	}
}

// ClaimEvidence is one typed piece of evidence supporting a claim. Detail is an
// optional human-readable, non-secret explanation (the matched flag, the
// variable name, ...). It is diagnostic only; arbitration uses Kind.
type ClaimEvidence struct {
	Kind   ClaimEvidenceKind
	Detail string
}

// ClaimConfidence is the closed confidence level of a claim.
type ClaimConfidence string

const (
	// ConfidenceHigh is explicit argv/resume or an exclusive binding.
	ConfidenceHigh ClaimConfidence = "high"
	// ConfidenceMedium is a writer/env/host/transcript binding.
	ConfidenceMedium ClaimConfidence = "medium"
	// ConfidenceLow is a title/screen heuristic.
	ConfidenceLow ClaimConfidence = "low"
)

// Valid reports whether c is a closed confidence level.
func (c ClaimConfidence) Valid() bool {
	switch c {
	case ConfidenceHigh, ConfidenceMedium, ConfidenceLow:
		return true
	default:
		return false
	}
}

// confidenceRank orders confidence for arbitration: high > medium > low.
func confidenceRank(c ClaimConfidence) int {
	switch c {
	case ConfidenceHigh:
		return 3
	case ConfidenceMedium:
		return 2
	case ConfidenceLow:
		return 1
	default:
		return 0
	}
}

// evidenceRank is the arbitration strength of one evidence kind. The ordering
// generalizes the traex experience: explicit argv/resume beats writer-lock and
// pane-env bindings, which beat native host status, which beats title/screen
// heuristics. Transcript is a reliable session source but does not itself bind a
// pane, so it sits just under host status.
func evidenceRank(k ClaimEvidenceKind) int {
	switch k {
	case EvidenceArgv:
		return 100
	case EvidenceWriterLock:
		return 90
	case EvidenceEnv:
		return 80
	case EvidenceHostStatus:
		return 70
	case EvidenceTranscript:
		return 60
	case EvidenceTitle:
		return 40
	case EvidenceScreen:
		return 30
	default:
		return 0
	}
}

// claimEvidenceRank returns the strongest evidence rank on a claim (a claim is
// only as strong as its best evidence).
func claimEvidenceRank(c PaneClaim) int {
	best := 0
	for _, e := range c.Evidence {
		if r := evidenceRank(e.Kind); r > best {
			best = r
		}
	}
	return best
}

// PaneClaim is one driver's claim over a single pane. A detector returns zero or
// more claims per pane; the arbitrator picks at most one winner. Claims are
// value data: Evidence is owned by the claim and must not alias detector globals.
type PaneClaim struct {
	// Adapter is the driver adapter key (family + protocol). The arbitrator
	// stamps the registration key when a detector leaves it zero.
	Adapter AdapterKey
	// RuntimeID identifies the external plugin runtime that produced the
	// claim. The zero value ("") marks a built-in detector; a non-empty value
	// names an out-of-process plugin. The arbitrator stamps it from the
	// registration, never trusting the claim payload.
	RuntimeID RuntimeID
	// Pane is the claimed pane.
	Pane PaneRef
	// SessionID is the driver-native conversation id when known, "".
	SessionID SessionID
	// Evidence supports the claim, strongest first when the detector can order it.
	Evidence []ClaimEvidence
	// Confidence is the claim's overall confidence.
	Confidence ClaimConfidence
	// Priority is an explicit, driver-declared arbitration priority. Higher
	// wins, and it is consulted only after evidence, confidence and the
	// built-in/plugin distinction tie.
	Priority int
	// SharedWriter marks a claim derived from a shared app-server writer that
	// owns conversations across terminals. Such a claim never binds a pane by
	// itself; it needs an explicit per-pane argv/resume to be accepted.
	SharedWriter bool
}

// Clone returns a deep copy of the claim and its evidence slice.
func (c PaneClaim) Clone() PaneClaim {
	cp := c
	if c.Evidence != nil {
		cp.Evidence = append([]ClaimEvidence(nil), c.Evidence...)
	}
	return cp
}

// hasExclusivePaneBinding reports whether a shared-writer claim carries a
// signal that is inherently specific to this pane's own foreground process: an
// explicit argv/resume that names a conversation (a non-empty SessionID). A
// shared writer lock, the writer's launching-terminal environment or a bare
// "app-server" argv is not exclusive to every pane it touches.
func (c PaneClaim) hasExclusivePaneBinding() bool {
	if c.SessionID == "" {
		return false
	}
	for _, e := range c.Evidence {
		if e.Kind == EvidenceArgv {
			return true
		}
	}
	return false
}

// TerminalDetector inspects read-only pane snapshots and returns claims.
//
// Implementations must be pure with respect to the host: no typing, no process
// control, no host mutation. Detect must be bounded in work and honor ctx
// cancellation; the arbitrator additionally enforces a per-detector timeout and
// recovers panics. A detector may return an error to degrade just itself.
type TerminalDetector interface {
	Detect(ctx context.Context, panes []TerminalSnapshot) ([]PaneClaim, error)
}

// TerminalClaimer is a TerminalDetector that also interprets a claimed pane's
// state. The node keeps using host.Host for every read and write; the claimer
// only supplies family-specific readiness/state heuristics.
type TerminalClaimer interface {
	TerminalDetector
	ClassifyState(ctx context.Context, snap TerminalSnapshot) (TerminalState, error)
}
