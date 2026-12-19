package models

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherHealthTransientRecoveryWithGeneralScansOff(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.hello.Agents.LauncherHealth.Enabled = nil
	f.launcherList = append(f.launcherList, dshRuntimeLauncher)
	ctx := t.Context()
	s.RecordHealth(ctx, "l4", "dsh", HealthResult{Err: "TLS EOF", Source: HealthSourceStart})
	s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "401 invalid API key", Source: HealthSourceStart})

	s.HealthRound(ctx, true)
	if got := checkedNow(f); len(got) != 0 {
		t.Fatalf("checked a fresh failure: %v", got)
	}
	editHealth(s, "l4", "dsh", func(r *LauncherHealth) { r.CheckedAt = time.Now().Add(-5 * time.Minute) })
	s.HealthRound(ctx, true)
	s.HealthRound(ctx, true)
	if got := checkedNow(f); !slices.Equal(got, []string{"l4/dsh"}) {
		t.Fatalf("expected only one recovery probe of the non-default runtime, got %v", got)
	}
	if r := healthState(s, "l4", "dsh"); r.State != HealthOK || r.Fails != 0 || r.Kind != "" {
		t.Fatalf("passing probe did not clear the transient failure: %+v", r)
	}
}

func TestLauncherHealthTransientBackoffOnReconnect(t *testing.T) {
	for _, tc := range []struct {
		name string
		age  time.Duration
		want int
	}{
		{"recently checked", HealthOnlineRecheck - time.Minute, 0},
		{"due on reconnect", HealthOnlineRecheck + 2*time.Minute, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := launcherHealthHub(t)
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				d := assistantwire.Device{ID: "l4", Reachable: true}
				s.RecordHealth(ctx, d.ID, "work", HealthResult{Err: "TLS EOF", Source: HealthSourceCheck})
				editHealth(s, d.ID, "work", func(r *LauncherHealth) {
					r.Fails = 3
					r.CheckedAt = time.Now().Add(-tc.age)
				})
				s.CheckMachine(ctx, d, s.HealthConfig(ctx), true, "")
				if n := checkedCount(f, "l4/work"); n != tc.want {
					t.Fatalf("checks on reconnect = %d, want %d", n, tc.want)
				}
			})
		})
	}
}

func TestLauncherHealthTransientRetryStopsAfterThreeFailures(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.hello.Agents.LauncherHealth.Enabled = nil
	f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: "TLS EOF"}
	ctx := t.Context()
	s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "TLS EOF", Source: HealthSourceCheck})
	for i, delay := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute} {
		editHealth(s, "l4", "work", func(r *LauncherHealth) { r.CheckedAt = time.Now().Add(-delay) })
		s.HealthRound(ctx, true)
		if n := checkedCount(f, "l4/work"); n != i+1 {
			t.Fatalf("after retry %d: %d checks", i+1, n)
		}
	}
	if r := healthState(s, "l4", "work"); r.State != HealthFailing || r.Kind != ErrKindOther || r.Fails != 4 {
		t.Fatalf("expected four consecutive recorded failures, got %+v", r)
	}
	editHealth(s, "l4", "work", func(r *LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Hour) })
	s.HealthRound(ctx, true)
	if n := checkedCount(f, "l4/work"); n != 3 {
		t.Fatalf("exhausted retry ran with general scans off: %d checks", n)
	}
}

func TestLauncherHealthNormalIntervalAfterTransientBudgetAndForAuth(t *testing.T) {
	for _, failure := range []HealthResult{{Err: "TLS EOF"}, {Err: "401 invalid API key"}} {
		t.Run(failure.Err, func(t *testing.T) {
			s, f := launcherHealthHub(t)
			ctx := t.Context()
			f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: failure.Err}
			s.RecordHealth(ctx, "l4", "work", failure)
			cfg := s.HealthConfig(ctx)
			d := assistantwire.Device{ID: "l4", Reachable: true}
			editHealth(s, d.ID, "work", func(r *LauncherHealth) {
				if r.Kind == ErrKindOther {
					r.Fails = 4
				}
				r.CheckedAt = time.Now().Add(-cfg.Interval + time.Minute)
			})
			s.CheckMachine(ctx, d, cfg, false, "")
			if n := checkedCount(f, "l4/work"); n != 0 {
				t.Fatalf("checked %d times before the regular interval elapsed", n)
			}
			editHealth(s, d.ID, "work", func(r *LauncherHealth) { r.CheckedAt = time.Now().Add(-cfg.Interval) })
			s.CheckMachine(ctx, d, cfg, false, "")
			if n := checkedCount(f, "l4/work"); n != 1 {
				t.Fatalf("expected a check at the regular interval, got %d", n)
			}
		})
	}
}

func TestLauncherHealthUnansweredTransientRetriesSpendPersistedBudget(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.hello.Agents.LauncherHealth.Enabled = nil
	ctx := t.Context()
	var attempts int
	f.checkWait = func(context.Context) error {
		attempts++
		return errors.New("node disconnected")
	}
	before := s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "TLS EOF", At: time.Now().Add(-time.Hour)})
	for i, delay := range []time.Duration{10 * time.Minute, 20 * time.Minute, 0} {
		s.HealthRound(ctx, true)
		if attempts != i+1 {
			t.Fatalf("got %d attempts, want %d", attempts, i+1)
		}
		s = newServiceOn(t, f, s.host.Store())
		h := healthState(s, "l4", "work")
		if h.Fails != before.Fails || !h.CheckedAt.Equal(before.CheckedAt) || h.Kind != before.Kind {
			t.Fatalf("unanswered probe changed evidence: before %+v, after %+v", before, h)
		}
		if delay == 0 {
			break
		}
		miss := h.TransientMisses["work"]
		if at := h.TransientRetryAt(time.Now(), DefaultHealthInterval); !at.Equal(miss.At.Add(delay)) {
			t.Fatalf("next retry from persisted state = %v, want %v", at, miss.At.Add(delay))
		}
		editHealth(s, "l4", "work", func(r *LauncherHealth) {
			miss.At = time.Now().Add(-delay)
			r.TransientMisses["work"] = miss
		})
	}
	s.HealthRound(ctx, true)
	if attempts != 3 {
		t.Fatalf("exhausted retry ran after restart: %d attempts", attempts)
	}
}

func TestLauncherHealthRoundDelayRecoveryBoundaries(t *testing.T) {
	s, _ := launcherHealthHub(t)
	now := time.Now()
	reset := now.Add(20 * time.Second)
	s.RecordHealth(t.Context(), "l4", "work", HealthResult{Err: "usage limit reached", ResetsAt: &reset})
	if wait := s.HealthRoundDelay(now, DefaultHealthInterval); wait != 20*time.Second+LimitContinueAfter {
		t.Fatalf("quota wake delay = %v, want reset plus grace period", wait)
	}
	s.RecordHealth(t.Context(), "box", "work", HealthResult{Err: "TLS EOF", At: now.Add(-5*time.Minute + 10*time.Second)})
	editHealth(s, "box", "work", func(r *LauncherHealth) {
		// The channel's aggregate describes a persistent failure on another protocol.
		r.Endpoints = []assistantwire.EndpointHealth{
			{Launcher: "work-codex", State: assistantwire.LauncherHealthFailing, Kind: assistantwire.LauncherErrorOther, CheckedAt: r.CheckedAt},
			{Launcher: "work", State: assistantwire.LauncherHealthFailing, Kind: assistantwire.LauncherErrorAuth, CheckedAt: now},
		}
		r.Kind, r.CheckedAt = ErrKindAuth, now
	})
	if wait := s.HealthRoundDelay(now, DefaultHealthInterval); wait != 10*time.Second {
		t.Fatalf("transient endpoint wake delay = %v, want 10s", wait)
	}
	if wait := s.HealthRoundDelay(now.Add(10*time.Second-time.Millisecond), DefaultHealthInterval); wait != time.Second {
		t.Fatalf("subsecond wake delay = %v, want a 1s floor", wait)
	}
	if wait := s.HealthRoundDelay(reset.Add(LimitContinueAfter), DefaultHealthInterval); wait != HealthTick {
		t.Fatalf("overdue records shortened the next tick to %v", wait)
	}
}

func TestLauncherHealthLoopWakesForNewRecoveryDeadline(t *testing.T) {
	for _, quota := range []bool{false, true} {
		name := "transient"
		if quota {
			name = "quota reset"
		}
		t.Run(name, func(t *testing.T) {
			s, f := launcherHealthHub(t)
			f.hello.Agents.LauncherHealth.Enabled = nil
			f.hello.Agents.LauncherHealth.IntervalMinutes = 2
			delete(f.checks, "l4/work")
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go s.HealthLoop(ctx)
				synctest.Wait()

				failure := HealthResult{Err: "TLS EOF", Source: HealthSourceCheck}
				wait := 2 * time.Minute
				if quota {
					reset := time.Now().Add(20 * time.Second)
					failure = HealthResult{Err: "usage limit reached", ResetsAt: &reset, Source: HealthSourceSession}
					wait = 20*time.Second + LimitContinueAfter
				}
				s.RecordHealth(ctx, "l4", "work", failure)
				<-time.After(wait - time.Nanosecond)
				synctest.Wait()
				if n := checkedCount(f, "l4/work"); n != 0 {
					t.Fatalf("checked %d times before the recovery deadline", n)
				}
				<-time.After(time.Nanosecond)
				synctest.Wait()
				if n := checkedCount(f, "l4/work"); n != 1 {
					t.Fatalf("checked %d times at the recovery deadline, want 1", n)
				}
				if r := healthState(s, "l4", "work"); r.State != HealthOK || r.ResetsAt != nil {
					t.Fatalf("passing probe left a failure record: %+v", r)
				}
			})
		})
	}
}
