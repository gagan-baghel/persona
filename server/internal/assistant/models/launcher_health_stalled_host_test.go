package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestStalledStartReportsDoNotChangeExistingHealth(t *testing.T) {
	s, f := launcherHealthHubOnL2(t, newStorelessService)
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		before := s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "existing failure", Source: HealthSourceCheck})
		s.StartEnded(ctx, assistantwire.StartEnded{MachineID: "l4", Launcher: "work", Code: proto.CodeAgentStartStalled, Error: "stalled"})
		s.FollowStarts(ctx, assistantwire.DeviceSessions{MachineID: "l4", Sessions: []proto.Session{{SessionID: "pending", Launcher: "work", StartErrorCode: proto.CodeAgentStartStalled, StartError: "stalled"}}})
		synctest.Wait()
		if got := healthState(s, "l4", "work"); !reflect.DeepEqual(got, before) {
			t.Fatalf("stalled start changed existing health: before %+v, after %+v", before, got)
		}
		if len(f.checked) != 0 {
			t.Fatalf("stalled start checked: %v", f.checked)
		}
	})
}

func TestStartFailureAndDetourShareOneProbe(t *testing.T) {
	for _, pass := range []bool{false, true} {
		for _, completed := range []bool{false, true} {
			t.Run(fmt.Sprintf("pass=%v/completed=%v", pass, completed), func(t *testing.T) {
				s, f := launcherHealthHubOnL2(t, newStorelessService)
				synctest.Test(t, func(t *testing.T) {
					ctx := context.Background()
					f.checks["l4/work"] = proto.LauncherCheck{OK: pass, Error: "probe failed"}
					release := make(chan struct{})
					// The root's onCheck waited under the hub's lock. The models' host takes that lock to read the sessions
					// (serviceHost.DeviceLayer), which the root's did not, so the check waits before it, as checkWait does.
					f.checkWait = func(context.Context) error { <-release; return nil }
					s.RecordStartFailure(ctx, "l4", "work", errors.New("start failed"))
					if completed {
						close(release)
						synctest.Wait()
					}
					done := make(chan bool, 1)
					go func() { _, _, moved := s.HealthDetour(ctx, assistantwire.Device{ID: "l4"}, "work"); done <- moved }()
					if !completed {
						synctest.Wait()
						s.health.Mu.Lock()
						rc := s.health.Recheck[HealthKey("l4", "work")]
						joined := rc != nil && rc.Waiters == 1
						s.health.Mu.Unlock()
						if !joined {
							t.Fatal("detour did not join the start's reserved probe")
						}
						close(release)
					}
					moved := <-done
					synctest.Wait()
					if moved == pass {
						t.Fatalf("probe pass=%v, moved=%v", pass, moved)
					}
					if len(f.checked) != 1 {
						t.Fatalf("one failure ran %d probes: %v", len(f.checked), f.checked)
					}
					r := healthState(s, "l4", "work")
					if r.Source != HealthSourceCheck || (r.State == HealthOK) != pass {
						t.Fatalf("probe result not recorded before detour: %+v", r)
					}
				})
			})
		}
	}
}

// An older node sends only text. The new hub must retain its generic failure handling.
func TestUncodedStalledStartKeepsLegacyHealthHandling(t *testing.T) {
	s, f := launcherHealthHubOnL2(t, newStorelessService)
	synctest.Test(t, func(t *testing.T) {
		err := &rpc.Error{Message: "agent opened but its session was not identified"}
		if StartStalled(err) {
			t.Fatal("uncoded error classified by its text")
		}
		s.RecordStartFailure(context.Background(), "l4", "work", err)
		synctest.Wait()
		if len(f.checked) != 1 || !healthState(s, "l4", "work").Unusable() {
			t.Fatal("legacy failure handling changed")
		}
	})
}

// A start whose own wait ran out (the node's link stuck, taskStartTimeout spent) or was cancelled learned nothing of the
// launcher: no failing record, no follow-up probe, and a record already there stays as it was. A node's own timeout
// text still counts (TestLauncherHealthRoundAndDetour).
func TestStartWaitEndedSaysNothingOfTheLauncher(t *testing.T) {
	for name, err := range map[string]error{
		"deadline":         fmt.Errorf("session.start: %w", context.DeadlineExceeded),
		"canceled":         context.Canceled,
		"relayed deadline": &rpc.Error{Message: context.DeadlineExceeded.Error()},
		"relayed canceled": &rpc.Error{Message: context.Canceled.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := launcherHealthHubOnL2(t, newStorelessService)
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				s.RecordStartFailure(ctx, "l4", "work", err)
				synctest.Wait()
				if r, ok := s.LauncherHealth(ctx, "l4", "work"); ok {
					t.Fatalf("an ended wait counted: %+v", r)
				}
				before := s.RecordHealth(ctx, "box", "work", HealthResult{Ok: true, Source: HealthSourceCheck})
				s.RecordStartFailure(ctx, "box", "work", err)
				synctest.Wait()
				if got := healthState(s, "box", "work"); !reflect.DeepEqual(got, before) {
					t.Fatalf("an ended wait changed the record: before %+v, after %+v", before, got)
				}
				if len(f.checked) != 0 {
					t.Fatalf("an ended wait was probed: %v", f.checked)
				}
			})
		})
	}
	if StartWaitEnded(&rpc.Error{Message: "session.start: context deadline exceeded"}) || StartWaitEnded(errors.New("session.start: context deadline exceeded")) {
		t.Fatal("a node's own timeout text taken for the hub's ended wait")
	}
}

// The same evidence must have the same effect through either entry. Hold the
// recheck until we have inspected the start's own record.
func TestStartHealthAcrossReports(t *testing.T) {
	for _, tc := range []struct {
		code, text string
		wantKind   string
	}{
		{devicewire.CodeDeadline, "invalid API key", ""},
		{devicewire.CodeNodeClosed, "invalid model", ""},
		{proto.CodeCodexInvalidConfigModel, "invalid API key", ""},
		{proto.CodeModelNotOffered, "HTTP 401", ""},
		{proto.CodeTerminalNotReady, "invalid API key", ""},
		{"", rpc.ErrClosed.Error(), ""},
		{"", context.Canceled.Error(), ""},
		{"", "HTTP 429 Too Many Requests", ""},
		{proto.TurnErrorRateLimited, "invalid API key", ""},
		{proto.CodeAgyColdStartTimeout, "timed out", ""},
		{proto.CodeAgyStartTimeout, "", ErrKindTimeout},
		{proto.CodeAgyStartTimeout, "HTTP 429 Too Many Requests", ErrKindTimeout},
		{proto.CodeClaudeNotLoggedIn, "HTTP 429 Too Many Requests", ErrKindAuth},
		{proto.CodeClaudeMissing, "HTTP 401", ErrKindOther},
		{"future_code", "command not found: claude", ErrKindOther},
		{"future_code", "invalid API key", ErrKindOther},
		{"", "HTTP 429 quota exhausted", ErrKindOther},
		{"", "session.start: context deadline exceeded", ErrKindTimeout},
	} {
		for _, async := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/async=%t", tc.code, tc.text, async), func(t *testing.T) {
				s, f := launcherHealthHubOnL2(t, newStorelessService)
				synctest.Test(t, func(t *testing.T) {
					ctx := t.Context()
					release := make(chan struct{})
					defer close(release)
					f.checkWait = func(context.Context) error { <-release; return nil }
					before := s.RecordHealth(ctx, "l4", "work", HealthResult{Ok: true, Source: HealthSourceCheck})
					if async {
						row := proto.Session{SessionID: "start", Launcher: "work", StartErrorCode: tc.code, StartError: tc.text}
						list := assistantwire.DeviceSessions{MachineID: "l4", Sessions: []proto.Session{row}}
						for range 3 {
							go s.FollowStarts(ctx, list)
						}
					} else {
						s.StartEnded(ctx, assistantwire.StartEnded{MachineID: "l4", Launcher: "work", Code: tc.code, Error: tc.text})
					}
					synctest.Wait()
					got := healthState(s, "l4", "work")
					if tc.wantKind == "" {
						if !reflect.DeepEqual(got, before) || len(s.health.RecheckAt) != 0 {
							t.Fatalf("unexpected start record or probe: %+v, %v", got, s.health.RecheckAt)
						}
						return
					}
					if got.Kind != tc.wantKind || got.Fails != 1 || got.Source != HealthSourceStart ||
						(got.MissingFails == 1) != (tc.code == proto.CodeClaudeMissing) || len(s.health.RecheckAt) != 1 {
						t.Fatalf("got %+v, probes %v, want one %s failure and one probe", got, s.health.RecheckAt, tc.wantKind)
					}
				})
			})
		}
	}
}

func TestTerminalStartReportsSkipLoginProbe(t *testing.T) {
	s, f := launcherHealthHubOnL2(t, newStorelessService)
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s.StartEnded(ctx, assistantwire.StartEnded{MachineID: "l4", Launcher: "work", Code: proto.CodeLauncherMissing,
			Error: "HTTP 429", Data: json.RawMessage(`{"where":"terminal"}`)})
		row := proto.Session{SessionID: "failed", Launcher: "work", StartErrorCode: proto.CodeClaudeMissing,
			StartError: "HTTP 429", StartErrorArgs: map[string]string{"where": "terminal"}}
		for range 3 {
			s.FollowStarts(ctx, assistantwire.DeviceSessions{MachineID: "l4", Sessions: []proto.Session{row}})
		}
		synctest.Wait()
		if got := healthState(s, "l4", "work"); got.State != HealthBlocked || got.Kind != ErrKindNotInTerminal || got.Fails != 2 || len(f.checked) != 0 {
			t.Fatalf("want one terminal failure per start and no checks, got %+v and %v", got, f.checked)
		}
	})
}

// The retry path asks about a launcher in isolation. A bare "invalid model"
// there is a route failure, while the same start reply rejects the request.
func TestStartRequestAndLauncherDiagnosticStayDistinct(t *testing.T) {
	if ClassifyLauncherError("invalid model") != ErrKindModelRoute {
		t.Fatal("launcher-only model diagnostic changed")
	}
	if ClassifyLauncherError("no other eligible upstream: invalid model") != ErrKindModelRoute {
		t.Fatal("retry diagnostic acquired a new pool marker")
	}
	if !StartRefused(&rpc.Error{Message: "invalid model"}) {
		t.Fatal("legacy start refusal lost")
	}
	for _, code := range []string{devicewire.CodeDeadline, devicewire.CodeNodeClosed, proto.CodeCodexInvalidConfigModel} {
		err := &rpc.Error{Code: code, Message: "invalid model"}
		if StartRefused(err) || StartWaitEnded(err) || StartStalled(err) || CodedLauncherErrorKind(err) != "" {
			t.Fatalf("%s changed the task retry predicates", code)
		}
	}
}
