package spendcap_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/spendcap"
)

// fakeClock is a goroutine-safe deterministic clock for long-run simulations.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// TestSimulationAlwaysFailingModelRetryLoop proves issue #22316's core promise:
// on a fake clock where the upstream model always fails and multiple background
// loops (triage, supervision, Inbox, topics, schedules, extension RPC, Agent runs)
// keep trying to fire, total calls stay strictly <= cap, retry classifiers stop
// treating cap errors as transient, and the owner is notified exactly once.
func TestSimulationAlwaysFailingModelRetryLoop(t *testing.T) {
	t.Parallel()

	clk := &fakeClock{now: time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)}
	var noticeMu sync.Mutex
	var notices []assistantwire.SpendingCapNotice

	const dailyCallCap = int64(12)
	lim := spendcap.New(
		spendcap.WithClock(clk.Now),
		spendcap.WithNotify(func(_ context.Context, n assistantwire.SpendingCapNotice) {
			noticeMu.Lock()
			notices = append(notices, n)
			noticeMu.Unlock()
		}),
		spendcap.WithPolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Action:  assistantwire.SpendingCapActionStop,
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(dailyCallCap)},
		}),
	)

	sources := []string{
		"purpose:inbox.triage",
		"purpose:assistant.supervise",
		"purpose:kb.topics",
		"purpose:schedule",
		"extension:briefing",
	}

	var executedCalls int64
	var capRejections int64

	// Simulate 12 hours of aggressive retry loops firing every 2 minutes.
	for step := 0; step < 360; step++ {
		src := sources[step%len(sources)]
		ctx := spendcap.WithCaller(context.Background(), assistantwire.SpendingCapCallerBackground, src)

		if step%4 == 0 {
			// Also mix in Agent run attempts on computers.
			err := lim.AdmitAgentRun(ctx, "machine-a", "agent_turn")
			if err != nil {
				if !spendcap.IsExceeded(err) {
					t.Fatalf("step %d: unexpected agent error: %v", step, err)
				}
				if modelretry.Temporary(err.Error()) || !modelretry.Permanent(err.Error()) {
					t.Fatalf("step %d: spending cap error must classify as permanent: %v", step, err)
				}
				capRejections++
			} else {
				executedCalls++
			}
		} else {
			finish, err := lim.BeginModelCall(ctx, "claude-sonnet-4-6", "model_api")
			if err != nil {
				if !spendcap.IsExceeded(err) {
					t.Fatalf("step %d: unexpected model error: %v", step, err)
				}
				if modelretry.Temporary(err.Error()) || !modelretry.Permanent(err.Error()) {
					t.Fatalf("step %d: spending cap error must classify as permanent: %v", step, err)
				}
				capRejections++
			} else {
				// Model always fails (e.g. upstream 500) after consuming a call attempt.
				executedCalls++
				finish("claude-sonnet-4-6", aiwire.Usage{}, true, true)
			}
		}
		clk.Advance(2 * time.Minute)
	}

	if executedCalls > dailyCallCap {
		t.Fatalf("runaway calls: executed=%d > daily cap=%d", executedCalls, dailyCallCap)
	}
	if executedCalls != dailyCallCap {
		t.Fatalf("executed=%d, want exact daily cap=%d", executedCalls, dailyCallCap)
	}
	if capRejections == 0 {
		t.Fatal("expected subsequent loop attempts to be rejected")
	}

	noticeMu.Lock()
	gotNotices := len(notices)
	noticeMu.Unlock()
	if gotNotices != 1 {
		t.Fatalf("owner notified %d times in one window, want exactly 1", gotNotices)
	}
	if snap := lim.Snapshot(); !snap.Daily.Breached || !snap.Daily.OwnerNotified || snap.Daily.Calls != dailyCallCap {
		t.Fatalf("unexpected final daily snapshot: %+v", snap.Daily)
	}
}

// TestSimulationRunawaySpendWithDailyAndMonthlyRollover simulates a multi-day
// runaway workload where both model calls and Agent usage keep consuming tokens
// and USD cost. It verifies:
//   - daily USD cap stops further model calls and Agent runs and notifies owner once
//   - advancing the fake clock past midnight resets the daily cap cleanly
//   - cumulative spend across days hits the monthly USD cap, stops all callers,
//     and notifies owner once for the monthly window
//   - advancing into the next month resets both windows cleanly
func TestSimulationRunawaySpendWithDailyAndMonthlyRollover(t *testing.T) {
	t.Parallel()

	clk := &fakeClock{now: time.Date(2026, 7, 29, 9, 0, 0, 0, time.UTC)}
	pricer := func(model string) *proto.ModelPrice {
		return &proto.ModelPrice{Input: 10.0, Output: 30.0} // $10/M in, $30/M out
	}
	var noticeMu sync.Mutex
	var notices []assistantwire.SpendingCapNotice

	lim := spendcap.New(
		spendcap.WithClock(clk.Now),
		spendcap.WithPricer(pricer),
		spendcap.WithNotify(func(_ context.Context, n assistantwire.SpendingCapNotice) {
			noticeMu.Lock()
			notices = append(notices, n)
			noticeMu.Unlock()
		}),
		spendcap.WithPolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Action:  assistantwire.SpendingCapActionStop,
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCostUSD: floatPtr(1.00)},
			Monthly: assistantwire.SpendingCapWindowConfig{MaxCostUSD: floatPtr(2.50)},
		}),
	)

	// Each call spends 10k input ($0.10) + 10k output ($0.30) = $0.40.
	spendOneDay := func() (admitted int, blocked int) {
		ctx := spendcap.WithCaller(context.Background(), assistantwire.SpendingCapCallerBackground, "purpose:kb.compress")
		for i := 0; i < 20; i++ {
			if i%2 == 0 {
				finish, err := lim.BeginModelCall(ctx, "test-model", "model_api")
				if err != nil {
					blocked++
					continue
				}
				admitted++
				finish("test-model", aiwire.Usage{InputTokens: 10_000, OutputTokens: 10_000}, true, false)
			} else {
				if err := lim.AdmitAgentRun(ctx, "machine-1", "agent_turn"); err != nil {
					blocked++
					continue
				}
				admitted++
				// Node reports token usage for the Agent turn ($0.40).
				lim.RecordAgentUsage(ctx, "machine-1", "test-model", "claude", 10_000, 10_000, 0, 0, 0)
			}
			clk.Advance(5 * time.Minute)
		}
		return admitted, blocked
	}

	// Day 1 (July 29): 3 calls = $1.20 crosses $1.00 daily cap; remaining 17 blocked.
	admitted1, blocked1 := spendOneDay()
	if admitted1 != 3 || blocked1 != 17 {
		t.Fatalf("day 1: admitted=%d blocked=%d, want 3 / 17", admitted1, blocked1)
	}
	if snap := lim.Snapshot(); !snap.Daily.Breached || snap.Monthly.Breached {
		t.Fatalf("day 1 snapshot: daily.breached=%v monthly.breached=%v, want true/false", snap.Daily.Breached, snap.Monthly.Breached)
	}

	// Day 2 (July 30): daily resets; 3 more calls = $1.20 (monthly total $2.40 < $2.50).
	clk.Advance(24 * time.Hour)
	admitted2, blocked2 := spendOneDay()
	if admitted2 != 3 || blocked2 != 17 {
		t.Fatalf("day 2: admitted=%d blocked=%d, want 3 / 17", admitted2, blocked2)
	}

	// Day 3 (July 31): daily resets; 1st call pushes monthly to $2.80 >= $2.50 -> monthly cap stops all further work!
	clk.Advance(24 * time.Hour)
	admitted3, blocked3 := spendOneDay()
	if admitted3 != 1 || blocked3 != 19 {
		t.Fatalf("day 3 (monthly cap hit): admitted=%d blocked=%d, want 1 / 19", admitted3, blocked3)
	}
	if snap := lim.Snapshot(); !snap.Monthly.Breached || snap.Monthly.BreachMetric != assistantwire.SpendingCapMetricCostUSD {
		t.Fatalf("day 3 monthly snapshot: %+v", snap.Monthly)
	}

	// Next month (Aug 1): both daily and monthly reset cleanly.
	clk.Advance(24 * time.Hour)
	admitted4, _ := spendOneDay()
	if admitted4 != 3 {
		t.Fatalf("new month day 1: admitted=%d, want 3", admitted4)
	}

	// Count notices: 1 for July 29 daily, 1 for July 30 daily, 1 for July monthly, 1 for Aug 1 daily = 4 total.
	noticeMu.Lock()
	gotNotices := append([]assistantwire.SpendingCapNotice(nil), notices...)
	noticeMu.Unlock()
	if len(gotNotices) != 4 {
		t.Fatalf("total notices across 4 windows = %d, want 4: %+v", len(gotNotices), gotNotices)
	}
	var dailyNotices, monthlyNotices int
	for _, n := range gotNotices {
		switch n.Window {
		case assistantwire.SpendingCapWindowDaily:
			dailyNotices++
		case assistantwire.SpendingCapWindowMonthly:
			monthlyNotices++
		}
	}
	if dailyNotices != 3 || monthlyNotices != 1 {
		t.Fatalf("dailyNotices=%d monthlyNotices=%d, want 3 / 1", dailyNotices, monthlyNotices)
	}
}

// TestConcurrentAdmissionRace exercises concurrent BeginModelCall, AdmitAgentRun,
// RecordAgentUsage, Snapshot, and Reset under -race to verify:
//   - total admitted calls never overshoot max_calls under heavy contention
//   - owner notification fires at most once per window
//   - no data races occur
func TestConcurrentAdmissionRace(t *testing.T) {
	t.Parallel()

	clk := &fakeClock{now: time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)}
	var notifyCount atomic.Int64
	const capCalls = int64(25)

	lim := spendcap.New(
		spendcap.WithClock(clk.Now),
		spendcap.WithNotify(func(_ context.Context, _ assistantwire.SpendingCapNotice) {
			notifyCount.Add(1)
		}),
		spendcap.WithPolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Action:  assistantwire.SpendingCapActionStop,
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(capCalls)},
		}),
	)

	var admitted atomic.Int64
	var wg sync.WaitGroup
	const workers = 32
	const attemptsPerWorker = 10

	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ctx := spendcap.WithCaller(context.Background(), assistantwire.SpendingCapCallerBackground, "worker")
			for i := 0; i < attemptsPerWorker; i++ {
				if (id+i)%2 == 0 {
					finish, err := lim.BeginModelCall(ctx, "gpt-5", "model_api")
					if err != nil {
						if !spendcap.IsExceeded(err) {
							t.Errorf("unexpected error: %v", err)
						}
						continue
					}
					admitted.Add(1)
					finish("gpt-5", aiwire.Usage{InputTokens: 10, OutputTokens: 5}, true, false)
				} else {
					err := lim.AdmitAgentRun(ctx, "m1", "agent_turn")
					if err != nil {
						if !spendcap.IsExceeded(err) && !errors.Is(err, context.Canceled) {
							t.Errorf("unexpected agent error: %v", err)
						}
						continue
					}
					admitted.Add(1)
					lim.RecordAgentUsage(ctx, "m1", "gpt-5", "claude", 10, 5, 0, 0, 0)
				}
				if i%3 == 0 {
					_ = lim.Snapshot()
				}
			}
		}(g)
	}
	wg.Wait()

	if got := admitted.Load(); got != capCalls {
		t.Fatalf("concurrent admitted calls = %d, want exact cap %d", got, capCalls)
	}
	if got := notifyCount.Load(); got != 1 {
		t.Fatalf("concurrent owner notify count = %d, want exactly 1", got)
	}
	if snap := lim.Snapshot(); snap.Daily.Calls != capCalls {
		t.Fatalf("snapshot daily calls = %d, want %d", snap.Daily.Calls, capCalls)
	}
}
