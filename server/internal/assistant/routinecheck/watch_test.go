package routinecheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestParkWatchPreflightDefersUnavailableExecution(t *testing.T) {
	w := db.ParkWatchCondition{Machine: "computer", Trigger: "match_regex", MatchRegex: "success"}
	for _, tc := range []struct {
		name   string
		result proto.RoutineCheckResult
		runErr error
		want   string
	}{
		{name: "transport", runErr: rpc.ErrClosed},
		{name: "timeout", runErr: context.DeadlineExceeded},
		{name: "node timeout", runErr: &rpc.Error{Message: context.DeadlineExceeded.Error()}},
		{name: "cancelled", runErr: context.Canceled},
		{name: "unavailable capability data", runErr: RequireWatchCapabilities(&w, onlyBaseWatch(false))},
		{name: "known old node", runErr: RequireWatchCapabilities(&w, onlyBaseWatch(true)), want: "upgrade the node for match_regex"},
		{name: "command exit", result: proto.RoutineCheckResult{OutputHash: strings.Repeat("a", 64), ExitCode: 1}, want: "exited nonzero"},
		{name: "node execution error", runErr: &rpc.Error{Message: "watch shell exited before command started"}, want: "shell exited"},
		{name: "invalid response", want: "invalid observation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := PreflightWatch(w, tc.result, tc.runErr)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("preflight must defer this error to polling: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("preflight = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

type onlyBaseWatch bool

func (d onlyBaseWatch) NodeAnnounced(_, capability string) bool {
	return bool(d) && capability == nodeproto.ParkWatch
}

func TestParkWatchObservation(t *testing.T) {
	now := time.Now()
	result := proto.RoutineCheckResult{OutputHash: strings.Repeat("a", 64)}
	w := db.ParkWatchCondition{Trigger: "changed"}
	first := ObserveWatch(w, db.ParkWatchObservation{}, result, nil, now)
	if first.Hit || first.Baseline != result.OutputHash {
		t.Fatal("first result did not establish baseline")
	}
	same := ObserveWatch(w, first, result, nil, now)
	if same.Hit {
		t.Fatal("same output woke supervisor")
	}
	result.OutputHash = strings.Repeat("b", 64)
	changed := ObserveWatch(w, same, result, nil, now)
	if !changed.Hit {
		t.Fatal("changed output did not wake supervisor")
	}
	for _, err := range []error{context.DeadlineExceeded, context.Canceled} {
		failed := ObserveWatch(w, first, result, err, now)
		if failed.Hit || failed.Baseline != first.Baseline || failed.Failures != 1 {
			t.Fatal("failed command changed evidence")
		}
	}
	for _, code := range []int{-1, 2, 126, 127} {
		result.ExitCode = code
		failed := ObserveWatch(db.ParkWatchCondition{Trigger: "exit_code", ExitCode: code}, first, result, nil, now)
		if failed.Hit || failed.Failures != 1 {
			t.Fatal("script failure counted as hit")
		}
	}
	result.ExitCode = 0
	result.Matched = true
	if !ObserveWatch(db.ParkWatchCondition{Trigger: "match"}, first, result, nil, now).Hit {
		t.Fatal("match ignored")
	}
	result.ExitCode = 1
	if ObserveWatch(db.ParkWatchCondition{Trigger: "match"}, first, result, nil, now).Hit {
		t.Fatal("failed match command woke supervisor")
	}
	if !ObserveWatch(db.ParkWatchCondition{Trigger: "exit_code", ExitCode: 1}, first, result, nil, now).Hit {
		t.Fatal("absence predicate ignored")
	}
}

func TestParkWatchTypedFailureAndLegacyStorage(t *testing.T) {
	for _, raw := range []string{`{"error":"old failure","baseline":"keep","failures":2}`, `{"failure":{"code":"timeout","message":"new failure"},"error":"ignored","baseline":"keep","failures":2}`} {
		var o db.ParkWatchObservation
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			t.Fatal(err)
		}
		if o.Failure == nil || !o.Failure.Code.Valid() || o.Baseline != "keep" || o.Failures != 2 {
			t.Fatalf("migration lost state: %+v", o)
		}
		encoded, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), `"error"`) {
			t.Fatal("legacy string escaped into new storage")
		}
		var again db.ParkWatchObservation
		if err := json.Unmarshal(encoded, &again); err != nil || again.Failure.Message != o.Failure.Message {
			t.Fatal("typed restart failed", err)
		}
	}
	for _, tc := range []struct {
		err  error
		code assistantwire.TodoWaitWatchFailureCode
	}{
		{context.DeadlineExceeded, assistantwire.TodoWaitWatchFailureCodeTimeout},
		{context.Canceled, assistantwire.TodoWaitWatchFailureCodeCancelled},
		{ErrWatchUnavailable, assistantwire.TodoWaitWatchFailureCodeUnavailable},
		{errInvalidWatchResult, assistantwire.TodoWaitWatchFailureCodeInvalidResult},
		{errors.New("runner failed"), assistantwire.TodoWaitWatchFailureCodeExecutionFailed},
	} {
		prev := db.ParkWatchObservation{Baseline: strings.Repeat("a", 64)}
		o := ObserveWatch(db.ParkWatchCondition{Trigger: "changed"}, prev, proto.RoutineCheckResult{}, tc.err, time.Now())
		if o.Failure == nil || o.Failure.Code != tc.code || o.Hit || o.Baseline != prev.Baseline {
			t.Fatalf("typed failure: %+v", o)
		}
		ok := ObserveWatch(db.ParkWatchCondition{Trigger: "changed"}, o, proto.RoutineCheckResult{OutputHash: prev.Baseline}, nil, time.Now())
		if ok.Failure != nil {
			t.Fatal("successful result retained stale failure")
		}
	}
}

func TestObserveWatchBrokenCommandAndEpisodeReset(t *testing.T) {
	now := time.Now()
	broken := proto.RoutineCheckResult{ExitCode: 1, OutputHash: strings.Repeat("c", 64),
		Reason: `Unknown JSON field: "closedByPullRequestsReferences"`, Summary: `Unknown JSON field: "closedByPullRequestsReferences"`}
	w := db.ParkWatchCondition{Trigger: "changed"}
	var prev db.ParkWatchObservation
	for i := 1; i <= 3; i++ {
		next := ObserveWatch(w, prev, broken, nil, now.Add(time.Duration(i)*time.Minute))
		if next.Hit || next.Failures != i || next.Failure == nil || !next.FailureTerminal {
			t.Fatalf("poll %d: %+v", i, next)
		}
		if i == 3 {
			next.FailureTold = true
		}
		prev = next
	}
	repaired := ObserveWatch(w, prev, proto.RoutineCheckResult{ExitCode: 0, OutputHash: strings.Repeat("d", 64)}, nil, now.Add(4*time.Minute))
	if repaired.Failures != 0 || repaired.FailureTold || repaired.Failure != nil || repaired.FailureTerminal {
		t.Fatalf("success must reset the episode: %+v", repaired)
	}
	// A plain exit 1 with no parser marker is still a failure for changed/match (nonzero exit).
	plain := ObserveWatch(db.ParkWatchCondition{Trigger: "match"}, db.ParkWatchObservation{},
		proto.RoutineCheckResult{ExitCode: 1, OutputHash: strings.Repeat("e", 64)}, nil, now)
	if plain.Failure == nil || plain.FailureTerminal || plain.Hit {
		t.Fatalf("plain match exit 1: %+v", plain)
	}
	// exit_code keeps 0/1 legal even without a parse diagnostic.
	predicate := ObserveWatch(db.ParkWatchCondition{Trigger: "exit_code", ExitCode: 1}, db.ParkWatchObservation{},
		proto.RoutineCheckResult{ExitCode: 1, OutputHash: strings.Repeat("f", 64)}, nil, now)
	if predicate.Failure != nil || !predicate.Hit {
		t.Fatalf("exit_code=1 predicate: %+v", predicate)
	}
	// Preflight rejects a parser-broken command but admits a plain exit_code=1 predicate.
	if err := PreflightWatch(w, broken, nil); err == nil {
		t.Fatal("broken command passed preflight")
	}
	if err := PreflightWatch(db.ParkWatchCondition{Trigger: "exit_code", ExitCode: 1},
		proto.RoutineCheckResult{ExitCode: 1, OutputHash: strings.Repeat("f", 64)}, nil); err != nil {
		t.Fatalf("plain exit_code preflight: %v", err)
	}
}

func TestDecideEpisodeTerminalAndAlertOnce(t *testing.T) {
	broken := db.ParkWatchObservation{Failures: 3, FailureTerminal: true, Result: proto.RoutineCheckResult{OutputHash: strings.Repeat("c", 64)}}
	d := DecideEpisode(broken, db.ParkWatchObservation{Failures: 2}, false)
	if !d.Alert() || !d.TerminalStop() || d.WakeKey() != "failures" {
		t.Fatalf("terminal episode decision: %+v", d)
	}
	// The alert is one-shot: once FailureTold is set, a later poll keeps the row stopped but does not re-alert.
	told := broken
	told.FailureTold = true
	d2 := DecideEpisode(told, told, false)
	if d2.Alert() || !d2.TerminalStop() {
		t.Fatalf("second episode decision: %+v", d2)
	}
	// Transient failures keep polling and alert at three but do not stop the row.
	transient := db.ParkWatchObservation{Failures: 3}
	d3 := DecideEpisode(transient, db.ParkWatchObservation{Failures: 2}, false)
	if !d3.Alert() || d3.TerminalStop() || d3.FailedWait() {
		t.Fatalf("transient decision: %+v", d3)
	}
	// AgentWait failure ends the wait and suppresses the generic wake key.
	d4 := DecideEpisode(broken, db.ParkWatchObservation{Failures: 2}, true)
	if !d4.FailedWait() || d4.WakeKey() != "" || d4.TerminalStop() {
		t.Fatalf("agent wait decision: %+v", d4)
	}
	// A hit takes the hit key and is not an alert.
	hit := db.ParkWatchObservation{Hit: true, Result: proto.RoutineCheckResult{OutputHash: "abc"}}
	d5 := DecideEpisode(hit, db.ParkWatchObservation{}, false)
	if d5.Alert() || d5.WakeKey() != "hit@abc" {
		t.Fatalf("hit decision: %+v", d5)
	}
	detail := FailureAlertDetail(broken, 3, 600)
	if !strings.Contains(detail, "failed 3 consecutive") {
		t.Fatalf("alert detail: %q", detail)
	}
	if FailureAlertDetail(db.ParkWatchObservation{Failures: 2}, 3, 600) != "" {
		t.Fatal("premature detail rendered")
	}
}

func TestParkWatchAdmission(t *testing.T) {
	input := db.ParkWatchCondition{Machine: "computer", Command: "gh run list", Trigger: "changed"}
	if err := ValidateWatch(&input); err != nil || input.Interval != 300 || input.Timeout != 30 {
		t.Fatalf("admission: %+v %v", input, err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*db.ParkWatchCondition)
	}{
		{"short interval", func(w *db.ParkWatchCondition) { w.Interval = 59 }},
		{"long timeout", func(w *db.ParkWatchCondition) { w.Timeout = 121 }},
		{"missing match", func(w *db.ParkWatchCondition) { w.Trigger = "match" }},
		{"regex match", func(w *db.ParkWatchCondition) { w.Trigger, w.Match = "match", "succeed|failed|abort" }},
		{"forbidden", func(w *db.ParkWatchCondition) { w.Command = "rm file" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := input
			tc.mutate(&w)
			if ValidateWatch(&w) == nil {
				t.Fatal("invalid watch accepted")
			}
		})
	}
}

type fakeWatchControlHost struct {
	parkAt     time.Time
	until      time.Time
	watch      *db.ParkWatchCondition
	allowed    bool
	risk       string
	reason     string
	authErr    error
	putCalls   int
	sweepCalls int
	stopCalls  int
	logs       []string
}

func (h *fakeWatchControlHost) Lang(context.Context) i18n.Lang        { return i18n.En }
func (h *fakeWatchControlHost) IsFull(*http.Request) bool             { return true }
func (h *fakeWatchControlHost) LoadTodos(context.Context) error       { return nil }
func (h *fakeWatchControlHost) LockWrite() func()                     { return func() {} }
func (h *fakeWatchControlHost) HasStore() bool                        { return true }
func (h *fakeWatchControlHost) Logf(f string, args ...any)            { h.logs = append(h.logs, f) }
func (h *fakeWatchControlHost) StartSweep(context.Context, time.Time) { h.sweepCalls++ }
func (h *fakeWatchControlHost) PutWatch(context.Context, db.ParkWatchRow) error {
	h.putCalls++
	return nil
}
func (h *fakeWatchControlHost) StopLedger(context.Context, string, time.Time) error {
	h.stopCalls++
	return nil
}
func (h *fakeWatchControlHost) ControlWatch(context.Context, string, time.Time, bool, time.Time) (bool, error) {
	return true, nil
}
func (h *fakeWatchControlHost) LookupWatch(id string, parkAt time.Time) (string, *db.ParkWatchCondition, time.Time, bool) {
	if !parkAt.Equal(h.parkAt) {
		return "", nil, time.Time{}, false
	}
	return id, h.watch, h.until, true
}
func (h *fakeWatchControlHost) AuthorizeCheck(context.Context, string, time.Time, *db.ParkWatchCondition) (bool, string, string, error) {
	return h.allowed, h.risk, h.reason, h.authErr
}

func TestServeWatchControlAuthorization(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	w := &db.ParkWatchCondition{Machine: "box", Command: "custom-cli jobs get 1", Trigger: "changed", Interval: 60, Timeout: 10}
	for _, tc := range []struct {
		name       string
		action     string
		until      time.Time
		allowed    bool
		risk       string
		reason     string
		authErr    error
		wantCode   int
		wantSub    string
		wantSweeps int
	}{
		{name: "authorized check returns 202", action: "check", until: now.Add(time.Hour), allowed: true, risk: "high", wantCode: http.StatusAccepted, wantSweeps: 1},
		{name: "unauthorized check returns 403 approval required", action: "check", until: now.Add(time.Hour), allowed: false, risk: "high", reason: "policy_not_autonomous", wantCode: http.StatusForbidden, wantSub: "requires approval"},
		{name: "forbidden check returns 403 forbidden", action: "check", until: now.Add(time.Hour), allowed: false, risk: "forbidden", reason: "forbidden_park_watch_command", wantCode: http.StatusForbidden, wantSub: "not allowed"},
		{name: "store error returns 500", action: "check", until: now.Add(time.Hour), authErr: errors.New("db error"), reason: "approval_store_error", wantCode: http.StatusInternalServerError, wantSub: "db error"},
		{name: "expired check returns 409", action: "check", until: now.Add(-time.Minute), allowed: true, risk: "low", wantCode: http.StatusConflict, wantSub: "expired or stopped"},
		{name: "stop bypasses execution auth and returns 204", action: "stop", until: now.Add(time.Hour), allowed: false, risk: "forbidden", wantCode: http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeWatchControlHost{parkAt: now, until: tc.until, watch: w, allowed: tc.allowed, risk: tc.risk, reason: tc.reason, authErr: tc.authErr}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/todo_1/watch/"+tc.action, strings.NewReader(`{"park_at":"`+now.Format(time.RFC3339Nano)+`"}`))
			req.SetPathValue("id", "todo_1")
			rec := httptest.NewRecorder()
			ServeWatchControl(rec, req, tc.action, h)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d body=%q, want %d", rec.Code, rec.Body.String(), tc.wantCode)
			}
			if tc.wantSub != "" && !strings.Contains(rec.Body.String(), tc.wantSub) {
				t.Fatalf("body = %q, want substring %q", rec.Body.String(), tc.wantSub)
			}
			if h.sweepCalls != tc.wantSweeps {
				t.Fatalf("sweepCalls = %d, want %d", h.sweepCalls, tc.wantSweeps)
			}
		})
	}
}
