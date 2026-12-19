package startfailure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// A synchronous start and the same failure later reported in the session list
// must agree, even when the diagnostic text suggests a different cause.
func TestClassifyCodedStarts(t *testing.T) {
	for _, tc := range []struct {
		code        string
		kind        Kind
		scope       Scope
		persistence Persistence
		command     Command
		kept        bool
	}{
		{proto.CodeClaudeMissing, KindClaudeMissing(), ScopeMachine(), Persistent(), CommandClaude(), false},
		{proto.CodeLauncherMissing, KindLauncherMissing(), ScopeLauncher(), Persistent(), CommandLauncher(), false},
		{proto.CodeClaudeNotLoggedIn, KindSignedOut(), ScopeLauncher(), Persistent(), CommandClaude(), false},
		{proto.CodeCodexNotLoggedIn, KindSignedOut(), ScopeLauncher(), Persistent(), CommandCodex(), false},
		{proto.CodeAgyNotLoggedIn, KindSignedOut(), ScopeLauncher(), Persistent(), CommandAgy(), false},
		{DirectoryMissing, KindDirectoryMissing(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{proto.CodeDirectoryUntypable, KindRequestRejected(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{proto.CodeLauncherKindMissing, KindRequestRejected(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{proto.CodeLauncherIncompatible, KindRequestRejected(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{"codex_takeover_busy", KindRequestRejected(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{"bad_request", KindRequestRejected(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{proto.CodeCodexInvalidConfigModel, KindRequestRejected(), ScopeRequest(), AttemptOnly(), CommandUnknown(), false},
		{devicewire.CodeDeadline, KindWaitTimeout(), ScopeTransport(), Transient(), CommandUnknown(), false},
		{devicewire.CodeNodeClosed, KindDisconnected(), ScopeTransport(), Transient(), CommandUnknown(), false},
		{"cancelled", KindWaitCanceled(), ScopeTransport(), Transient(), CommandUnknown(), false},
		{"timeout", KindWaitTimeout(), ScopeTransport(), Transient(), CommandUnknown(), false},
		{"engine_missing", KindEngineUnavailable(), ScopeMachine(), Persistent(), CommandUnknown(), false},
		{proto.CodeAgyCompanionOffline, KindRuntimeUnavailable(), ScopeRuntime(), Transient(), CommandAgy(), false},
		{proto.CodeAgyMCPUnavailable, KindRuntimeUnavailable(), ScopeRuntime(), Transient(), CommandAgy(), false},
		{"machine_offline", KindDisconnected(), ScopeTransport(), Transient(), CommandUnknown(), false},
		{proto.CodeTerminalNotReady, KindTerminalNotReady(), ScopeTerminal(), Transient(), CommandUnknown(), false},
		{proto.CodeShellWaiting, KindShellWaiting(), ScopeTerminal(), AttemptOnly(), CommandUnknown(), true},
		{proto.CodeStartLineRejected, KindStartLineRejected(), ScopeTerminal(), AttemptOnly(), CommandUnknown(), false},
		{proto.CodeAgentStartStalled, KindAgentStalled(), ScopeAttempt(), AttemptOnly(), CommandUnknown(), true},
		{proto.CodeAgyPoolFull, KindRuntimeBusy(), ScopeRuntime(), Transient(), CommandAgy(), false},
		{proto.CodeAgyUpgrading, KindRuntimeBusy(), ScopeRuntime(), Transient(), CommandAgy(), false},
		{proto.CodeAgyColdStartTimeout, KindAgyColdStartTimeout(), ScopeRuntime(), Transient(), CommandAgy(), false},
		{proto.CodeAgyStartTimeout, KindAgyStartTimeout(), ScopeLauncher(), Persistent(), CommandAgy(), false},
		{proto.CodeAgyIncompatible, KindCLIOutdated(), ScopeLauncher(), Persistent(), CommandAgy(), false},
		{"future_code", KindUnknown(), ScopeUnknown(), PersistenceUnknown(), CommandUnknown(), false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			for _, text := range []string{"directory /example does not exist", "HTTP 429: invalid API key", rpc.ErrClosed.Error()} {
				err := fmt.Errorf("start: %w", &rpc.Error{Code: tc.code, Message: text})
				s := &proto.Session{StartErrorCode: tc.code, StartError: text}
				for _, o := range []Observation{Observe(err, nil, ""), Observe(nil, s, ""), Observe(context.Canceled, s, "")} {
					got := Classify(o)
					matched := false
					got.Accept(func(k Kind, scope Scope, p Persistence, e EvidenceLevel, cmd Command, problem CommandProblem) {
						matched = k == tc.kind && scope == tc.scope && p == tc.persistence &&
							e == EvidenceStructured() && cmd == tc.command && problem == ProblemUnknown()
					})
					if !matched || got.RetainsStartSite() != tc.kept {
						t.Fatalf("%q: got %+v (kept %v), want %+v", text, got, got.RetainsStartSite(), tc)
					}
				}
			}
		})
	}
}

func TestClassifyTerminalDiagnostics(t *testing.T) {
	for code, cmd := range map[string]Command{proto.CodeClaudeMissing: CommandClaude(), proto.CodeLauncherMissing: CommandLauncher()} {
		data := json.RawMessage(`{"where":"terminal","kind":"permission_denied","launcher":"private","screen":"private","line":"private","pane":"private","rc_file":"/private"}`)
		s := &proto.Session{StartErrorCode: code, StartErrorArgs: map[string]string{"where": "terminal", "kind": "permission_denied", "screen": "private"}}
		want := Fact{kind: KindTerminalMissing(), evidence: EvidenceStructured(),
			command: cmd, problem: ProblemPermissionDenied()}
		for _, o := range []Observation{{err: &rpc.Error{Code: code, Data: data}}, {session: s}} {
			if got := Classify(o); got != want {
				t.Errorf("%s: got %+v, want %+v", code, got, want)
			}
		}
		s.StartErrorArgs["kind"] = "no_such_file"
		want.problem = ProblemNoSuchFile()
		if got := Classify(Observation{session: s}); got != want {
			t.Errorf("missing path: %+v", got)
		}
		s.StartErrorArgs["kind"] = "untrusted"
		want.problem = ProblemUnknown()
		if got := Classify(Observation{session: s}); got != want {
			t.Errorf("unknown detail: %+v", got)
		}
	}
	for _, data := range []string{`{"where":"login"}`, `{"where":"terminal"`, `{"screen":"terminal"}`} {
		got := Classify(Observation{err: &rpc.Error{Code: proto.CodeLauncherMissing, Data: json.RawMessage(data)}})
		if got.kind != KindLauncherMissing() || got.kind.scope != ScopeLauncher() {
			t.Errorf("no terminal evidence: %+v", got)
		}
	}
}

func TestClassifyTransport(t *testing.T) {
	for _, tc := range []struct {
		err  error
		kind Kind
	}{
		{rpc.ErrClosed, KindDisconnected()},
		{apierr.ErrOffline, KindDisconnected()},
		{assistantwire.ErrNoDevice, KindDisconnected()},
		{io.ErrUnexpectedEOF, KindDisconnected()},
		{context.Canceled, KindWaitCanceled()},
		{context.DeadlineExceeded, KindWaitTimeout()},
		{&rpc.Error{Message: rpc.ErrClosed.Error()}, KindDisconnected()},
		{&rpc.Error{Message: context.Canceled.Error()}, KindWaitCanceled()},
		{&rpc.Error{Message: context.DeadlineExceeded.Error()}, KindWaitTimeout()},
	} {
		o := Observation{err: fmt.Errorf("session.start: %w", tc.err), text: signInScreenFailure}
		got := Classify(o)
		if got.kind != tc.kind || got.evidence != EvidenceTransport() || got.kind.scope != ScopeTransport() || got.kind.persistence != Transient() {
			t.Errorf("%v: %+v", tc.err, got)
		}
	}
	// An authoritative response still wins if the caller also lost its connection.
	err := errors.Join(rpc.ErrClosed, &rpc.Error{Code: "future_code", Message: "invalid model"})
	if got := Classify(Observe(err, nil, "")); got != (Fact{evidence: EvidenceStructured()}) {
		t.Fatalf("unknown code replaced: %+v", got)
	}
}

// Text can arrive on an old RPC reply, on a session, or as the diagnostic
// of a launcher check. The same evidence must give each consumer the same fact.
func TestClassifyWords(t *testing.T) {
	for _, tc := range []struct {
		text     string
		kind     Kind
		evidence EvidenceLevel
	}{
		{"directory /example/401 does not exist: an absolute path is required", KindDirectoryMissing(), EvidenceLegacy()},
		{signInScreenFailure + " HTTP 429", KindSignedOut(), EvidenceLegacy()},
		{"invalid model", KindRequestRejected(), EvidenceLegacy()},
		{assistantwire.ConfigDirClaudeOnly, KindRequestRejected(), EvidenceLegacy()},
		{"Agents can only start with a Claude Code or Codex launcher", KindRequestRejected(), EvidenceLegacy()},
		{"invalid launcher work", KindRequestRejected(), EvidenceLegacy()},
		{"invalid session id 401", KindRequestRejected(), EvidenceLegacy()},
		{"unknown permission mode bypass", KindRequestRejected(), EvidenceLegacy()},
		{"unknown effort level medium", KindRequestRejected(), EvidenceLegacy()},
		{"unsupported agent type example", KindRequestRejected(), EvidenceLegacy()},
		{"permission mode and effort are only supported for Claude starts", KindRequestRejected(), EvidenceLegacy()},
		{"普通 Agent 的启动只支持 Claude Code 或 Codex 启动器", KindRequestRejected(), EvidenceLegacy()},     // i18n-ignore: legacy reply
		{"新建 Codex 的思考强度由其启动器管理，请恢复继承", KindRequestRejected(), EvidenceLegacy()},                 // i18n-ignore: legacy reply
		{"エージェントの起動はClaude CodeかCodexのランチャーにのみ対応しています", KindRequestRejected(), EvidenceLegacy()}, // i18n-ignore: launcher validation
		{"API Error: 400 invalid model", KindModelRoute(), EvidenceHint()},
		{"API Error: 400 no account match for model example", KindModelRoute(), EvidenceHint()},
		{"API Error: 503 no eligible upstream account for model unknown", KindUpstreamUnavailable(), EvidenceHint()},
		{"API Error: 401 invalid or missing API key", KindAuth(), EvidenceHint()},
		{"[oh-my-zsh] Would you like to update?\nAPI Error: 401 invalid key", KindAuth(), EvidenceHint()},
		{"HTTP 403 monthly quota exceeded", KindAuth(), EvidenceHint()},
		{"Not logged in · Please run /login", KindAuth(), EvidenceHint()},
		{"⚠ Verification Required", KindAuth(), EvidenceLegacy()},
		{"Method not found: session/set_mode", KindCLIOutdated(), EvidenceHint()},
		{"Claude Code 还没完成首次引导（hasCompletedOnboarding 未置为 true）", KindOnboarding(), EvidenceHint()}, // i18n-ignore: legacy reply
		{"session.start: context deadline exceeded", KindTimeout(), EvidenceHint()},
		{"90 秒内没有回答", KindTimeout(), EvidenceHint()}, // i18n-ignore: legacy reply
		{"agent opened but its session was not identified", KindUnknown(), EvidenceNone()},
		{"the working directory does not exist on box", KindUnknown(), EvidenceNone()},
		{"", KindUnknown(), EvidenceNone()},
	} {
		err := fmt.Errorf("session.start: %w", &rpc.Error{Message: tc.text})
		for _, o := range []Observation{{err: err}, {session: &proto.Session{StartError: tc.text}}, {text: tc.text}} {
			if got := Classify(o); got.kind != tc.kind || got.evidence != tc.evidence || got.RetainsStartSite() {
				t.Errorf("%q: got %+v, want kind %v, evidence %v", tc.text, got, tc.kind, tc.evidence)
			}
		}
	}
}

func TestClassifyMissingCommand(t *testing.T) {
	for text, command := range map[string]Command{
		"zsh: command not found: claude": CommandClaude(),
		"claude: command not found":      CommandClaude(),
		"Claude not found":               CommandClaude(),
		"zsh: command not found: work":   CommandLauncher(),
	} {
		got := Classify(Observation{text: text})
		want := KindLauncherMissing()
		if command == CommandClaude() {
			want = KindClaudeMissing()
		}
		if got.kind != want || got.command != command || got.evidence != EvidenceHint() {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestClassifyRateLimits(t *testing.T) {
	for _, tc := range []struct {
		text        string
		kind        Kind
		persistence Persistence
	}{
		{"API Error: 429 Too Many Requests", KindRateLimited(), Transient()},
		{`API Error: 429 {"type":"error","error":{"type":"rate_limit_error","message":"rate limit"}}`, KindRateLimited(), Transient()},
		{"HTTP 429 rate limit exceeded, try again in 15s", KindRateLimited(), Transient()},
		{"API Error: Request rejected (429) · upstream account capacity is temporarily unavailable", KindRateLimited(), Transient()},
		{"API Error: Request rejected (429) · quota reached", KindQuotaExhausted(), Persistent()},
		{"API Error: 429 quota_exhausted", KindQuotaExhausted(), Persistent()},
		{"HTTP 429 billing credits exhausted", KindQuotaExhausted(), Persistent()},
		{"HTTP 429 invalid request", KindUnknown(), PersistenceUnknown()},
		{"429 invalid API key", KindAuth(), Persistent()},
		{"⚠ RESOURCE_EXHAUSTED (code 429): Individual quota reached. Resets in 2h30m.", KindUsageLimit(), UntilReset()},
		{"You've hit your session limit · resets 4:20pm", KindUsageLimit(), UntilReset()},
		{"usage_limit_exceeded", KindUsageLimit(), UntilReset()},
		{"API Error: Third-party quota reached. Resets in 5h.", KindUsageLimit(), UntilReset()},
	} {
		for _, o := range []Observation{{text: tc.text}, {err: errors.New(tc.text)}, {session: &proto.Session{TurnError: tc.text}}} {
			if got := Classify(o); got.kind != tc.kind || got.kind.persistence != tc.persistence {
				t.Errorf("%q: %+v", tc.text, got)
			}
		}
	}
}

func TestClassifyEvidenceOrder(t *testing.T) {
	reset := time.Unix(2000, 0)
	for _, tc := range []struct {
		o        Observation
		kind     Kind
		evidence EvidenceLevel
	}{
		{Observation{err: &taskworkspace.Problem{Code: "operation_unknown", Reason: "invalid API key"}}, KindWorkspaceUnknown(), EvidenceStructured()},
		{Observation{err: &taskworkspace.Problem{Code: "future_code", Reason: "HTTP 429"}}, KindUnknown(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: proto.TurnErrorAuthFailed, TurnError: "invalid model"}}, KindAuth(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: proto.TurnErrorUpstreamUnavailable, TurnError: "model not available"}}, KindUpstreamUnavailable(), EvidenceStructured()},
		{Observation{err: &rpc.Error{Code: "bad_request"}, session: &proto.Session{StartErrorCode: proto.CodeLauncherMissing}}, KindRequestRejected(), EvidenceStructured()},
		{Observation{err: errors.New("HTTP 401"), text: "invalid model"}, KindRequestRejected(), EvidenceLegacy()},
		{Observation{err: rpc.ErrClosed, session: &proto.Session{StartError: "invalid model"}}, KindDisconnected(), EvidenceTransport()},
		{Observation{session: &proto.Session{StartError: context.DeadlineExceeded.Error()}}, KindWaitTimeout(), EvidenceTransport()},
		{Observation{session: &proto.Session{TurnErrorCode: proto.TurnErrorModelRoute, TurnError: "HTTP 429"}, err: rpc.ErrClosed}, KindModelRoute(), EvidenceStructured()},
		{Observation{session: &proto.Session{StartError: "invalid model", TurnErrorCode: proto.TurnErrorAuthFailed}}, KindRequestRejected(), EvidenceLegacy()},
		{Observation{session: &proto.Session{TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "HTTP 429"}}, KindUsageLimit(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: proto.TurnErrorRateLimited, TurnErrorResetsAt: &reset}}, KindUsageLimit(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: proto.TurnErrorRateLimited, TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "HTTP 429"}}, KindUsageLimit(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: proto.TurnErrorRateLimited, TurnError: "invalid API key"}}, KindRateLimited(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: "future_code", TurnErrorKind: proto.TurnErrorUsageLimit}}, KindUnknown(), EvidenceStructured()},
		{Observation{session: &proto.Session{TurnErrorCode: "future_code", TurnError: signInScreenFailure}}, KindUnknown(), EvidenceStructured()},
		{Observation{session: &proto.Session{StartErrorCode: "future_code", TurnErrorKind: proto.TurnErrorUsageLimit}}, KindUnknown(), EvidenceStructured()},
		{Observation{err: &rpc.Error{Code: "future_code", Message: "context canceled"}, text: "zsh: command not found: claude"}, KindUnknown(), EvidenceStructured()},
	} {
		if got := Classify(tc.o); got.kind != tc.kind || got.evidence != tc.evidence {
			t.Errorf("%+v: got %+v, want kind %v, evidence %v", tc.o, got, tc.kind, tc.evidence)
		}
	}
}

func TestClassifyAppResume(t *testing.T) {
	r := assistantwire.StartEnded{SessionID: "s", Error: "Failed to resume session: invalid API key"}
	if got := Classify(ObserveAppStart(r)); !got.Is(KindRequestRejected()) || got.evidence != EvidenceLegacy() {
		t.Fatalf("resume: %+v", got)
	}
	r.Code = proto.CodeAgyStartTimeout
	if got := Classify(ObserveAppStart(r)); !got.Is(KindAgyStartTimeout()) {
		t.Fatalf("coded failure: %+v", got)
	}
	r.Code, r.SessionID = "", ""
	if got := Classify(ObserveAppStart(r)); !got.Is(KindAuth()) {
		t.Fatalf("new start: %+v", got)
	}
}

func TestClassifySignInEvidence(t *testing.T) {
	for _, tc := range []struct {
		o    Observation
		want bool
	}{
		{ObserveLauncher("⚠ Verification Required"), true},
		{ObserveLauncher("401 unauthorized"), true},
		{ObserveLauncher("403 forbidden"), false},
		{Observe(nil, &proto.Session{StartErrorCode: proto.CodeClaudeNotLoggedIn}, ""), true},
		{Observe(nil, &proto.Session{StartErrorCode: "future_code", StartError: "Authentication required"}, ""), false},
		{ObserveLauncher("agy 1.6.0 is not compatible with this Persona Antigravity runtime: native: GetCascadeTrajectory: unauthenticated: missing CSRF token."), false},
	} {
		if got := Classify(tc.o); got.SuggestsSignIn() != tc.want {
			t.Errorf("%+v: got %+v, want sign-in hint %v", tc.o, got, tc.want)
		}
	}
	compat := Classify(ObserveLauncher("agy 1.6.0 is not compatible with this Persona Antigravity runtime: native: GetCascadeTrajectory: unauthenticated: missing CSRF token."))
	if compat.Is(KindAuth()) || compat.Is(KindSignedOut()) {
		t.Fatalf("runtime compatibility failure misclassified as auth/sign-out: %+v", compat)
	}
}
