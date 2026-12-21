package startfailure

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Observation holds the evidence for one failed start or launcher check.
// Its zero value supplies no evidence.
type Observation struct {
	err          error
	session      *proto.Session
	text         string
	resume       bool
	launcherOnly bool
}

// Observe combines a possibly wrapped RPC or transport error, the session
// report of that same attempt and any additional diagnostic text. Pass nil
// for an absent error or session and an empty string for absent text.
func Observe(err error, session *proto.Session, text string) Observation {
	return Observation{err: err, session: session, text: text}
}

// ObserveAppStart preserves the hub's distinction between a new start and
// an attempt to resume one particular session on an older node.
func ObserveAppStart(r assistantwire.StartEnded) Observation {
	return Observation{err: &rpc.Error{Code: r.Code, Message: r.Error, Data: r.Data}, resume: r.SessionID != ""}
}

// ObserveLauncher is a launcher diagnostic without a start request. Turn
// and retry callers read the full text. For example, "invalid model" here
// describes a model route, whereas an old node can refuse a start with it.
func ObserveLauncher(text string) Observation {
	return Observation{text: text, launcherOnly: true}
}

// Fact describes a failure independently of retry, readiness and health
// policy. Its zero value means no recognizable evidence.
type Fact struct {
	kind       Kind
	evidence   EvidenceLevel
	command    Command
	problem    CommandProblem
	signInHint bool
}

// Accept reports the cause, its reach and duration, the strength of the
// evidence and the two safe diagnostic arguments. No free text crosses here.
func (f Fact) Accept(visit func(Kind, Scope, Persistence, EvidenceLevel, Command, CommandProblem)) {
	visit(f.kind, f.kind.scope, f.kind.persistence, f.evidence, f.command, f.problem)
}

// Is reports whether the failure has the given cause.
func (f Fact) Is(k Kind) bool { return f.kind == k }

// SuggestsSignIn includes CLI sign-in prompts and credential hints. Only a
// structured signed-out refusal confirms the result of a sign-in check.
func (f Fact) SuggestsSignIn() bool { return f.kind == KindSignedOut() || f.signInHint }

// RetainsStartSite reports whether the node keeps the tab for inspection or
// an answer. Whether a particular tab is still available depends on its lease.
func (f Fact) RetainsStartSite() bool {
	return f.kind == KindShellWaiting() || f.kind == KindAgentStalled()
}

// Kind fixes the scope and persistence of a cause for every source of
// evidence. The zero value means the cause is unknown.
type Kind struct {
	id          uint8
	scope       Scope
	persistence Persistence
}

func KindUnknown() Kind             { return Kind{} }
func KindDisconnected() Kind        { return Kind{1, ScopeTransport(), Transient()} }
func KindWaitCanceled() Kind        { return Kind{2, ScopeTransport(), Transient()} }
func KindWaitTimeout() Kind         { return Kind{3, ScopeTransport(), Transient()} }
func KindRequestRejected() Kind     { return Kind{4, ScopeRequest(), AttemptOnly()} }
func KindDirectoryMissing() Kind    { return Kind{5, ScopeRequest(), AttemptOnly()} }
func KindWorkspaceUnknown() Kind    { return Kind{6, ScopeAttempt(), AttemptOnly()} }
func KindTerminalNotReady() Kind    { return Kind{7, ScopeTerminal(), Transient()} }
func KindShellWaiting() Kind        { return Kind{8, ScopeTerminal(), AttemptOnly()} }
func KindStartLineRejected() Kind   { return Kind{9, ScopeTerminal(), AttemptOnly()} }
func KindAgentStalled() Kind        { return Kind{10, ScopeAttempt(), AttemptOnly()} }
func KindRuntimeBusy() Kind         { return Kind{11, ScopeRuntime(), Transient()} }
func KindRuntimeUnavailable() Kind  { return Kind{12, ScopeRuntime(), Transient()} }
func KindEngineUnavailable() Kind   { return Kind{13, ScopeMachine(), Persistent()} }
func KindAgyColdStartTimeout() Kind { return Kind{14, ScopeRuntime(), Transient()} }
func KindAgyStartTimeout() Kind     { return Kind{15, ScopeLauncher(), Persistent()} }
func KindTerminalMissing() Kind     { return Kind{16, ScopeTerminal(), Persistent()} }
func KindLauncherMissing() Kind     { return Kind{17, ScopeLauncher(), Persistent()} }
func KindClaudeMissing() Kind       { return Kind{18, ScopeMachine(), Persistent()} }
func KindSignedOut() Kind           { return Kind{19, ScopeLauncher(), Persistent()} }
func KindAuth() Kind                { return Kind{20, ScopeLauncher(), Persistent()} }
func KindOnboarding() Kind          { return Kind{21, ScopeLauncher(), Persistent()} }
func KindCLIOutdated() Kind         { return Kind{22, ScopeLauncher(), Persistent()} }
func KindModelRoute() Kind          { return Kind{23, ScopeModel(), Persistent()} }
func KindRateLimited() Kind         { return Kind{24, ScopeUpstream(), Transient()} }
func KindUsageLimit() Kind          { return Kind{25, ScopeAccount(), UntilReset()} }
func KindQuotaExhausted() Kind      { return Kind{26, ScopeAccount(), Persistent()} }
func KindUpstreamUnavailable() Kind { return Kind{27, ScopeUpstream(), Transient()} }
func KindTimeout() Kind             { return Kind{28, ScopeLauncher(), Persistent()} }

// Scope identifies what the evidence concerns.
type Scope struct{ id uint8 }

func ScopeUnknown() Scope   { return Scope{} }
func ScopeTransport() Scope { return Scope{1} }
func ScopeRequest() Scope   { return Scope{2} }
func ScopeAttempt() Scope   { return Scope{3} }
func ScopeRuntime() Scope   { return Scope{4} }
func ScopeTerminal() Scope  { return Scope{5} }
func ScopeMachine() Scope   { return Scope{6} }
func ScopeLauncher() Scope  { return Scope{7} }
func ScopeModel() Scope     { return Scope{8} }
func ScopeUpstream() Scope  { return Scope{9} }
func ScopeAccount() Scope   { return Scope{10} }

// Persistence describes how long a failure matters beyond this attempt.
type Persistence struct{ id uint8 }

func PersistenceUnknown() Persistence { return Persistence{} }
func AttemptOnly() Persistence        { return Persistence{1} } // no conclusion about other requests
func Transient() Persistence          { return Persistence{2} } // expected to pass
func UntilReset() Persistence         { return Persistence{3} } // subscription usage window
func Persistent() Persistence         { return Persistence{4} } // holds until corrected or disproved by a later check

// EvidenceLevel orders evidence from weakest to strongest.
type EvidenceLevel struct{ id uint8 }

func EvidenceNone() EvidenceLevel       { return EvidenceLevel{} }
func EvidenceHint() EvidenceLevel       { return EvidenceLevel{1} }
func EvidenceLegacy() EvidenceLevel     { return EvidenceLevel{2} }
func EvidenceTransport() EvidenceLevel  { return EvidenceLevel{3} }
func EvidenceStructured() EvidenceLevel { return EvidenceLevel{4} }

// Command identifies the role of a program without naming a private launcher.
type Command struct{ id uint8 }

func CommandUnknown() Command  { return Command{} }
func CommandLauncher() Command { return Command{1} }
func CommandClaude() Command   { return Command{2} }
func CommandCodex() Command    { return Command{3} }
func CommandAgy() Command      { return Command{4} }

// CommandProblem describes a terminal failure without revealing a path.
type CommandProblem struct{ id uint8 }

func ProblemUnknown() CommandProblem          { return CommandProblem{} }
func ProblemNoSuchFile() CommandProblem       { return CommandProblem{1} }
func ProblemPermissionDenied() CommandProblem { return CommandProblem{2} }
