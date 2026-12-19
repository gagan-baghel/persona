package db

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Deliberately use different weights for all five counters.
func replayTokens(n int64) devicewire.UsageTokens {
	return devicewire.UsageTokens{Input: n, CacheWrite: 2 * n, CacheRead: 3 * n, Output: 4 * n, Requests: int(5 * n)}
}

func replayPart(owner devicewire.UsageOwner, n int64) devicewire.UsageAllocation {
	return devicewire.UsageAllocation{UsageOwner: owner, UsageTokens: replayTokens(n)}
}

func TestUsageReplayKeepsCredits(t *testing.T) {
	a := devicewire.UsageOwner{DirectionID: "a", Role: devicewire.UsageLeader}
	b := devicewire.UsageOwner{DirectionID: "b", Role: devicewire.UsageWorker}
	unknown := devicewire.UsageOwner{DirectionID: devicewire.UsageUnassigned, Role: devicewire.UsageUnknown}
	locked := func(n int64) devicewire.UsageAllocation {
		p := replayPart(unknown, n)
		p.Locked = true
		return p
	}
	type parts = []devicewire.UsageAllocation
	mixed := replayPart(b, 12)
	mixed.Mixed = true
	for _, tc := range []struct {
		name              string
		before, after     int64
		old, report, want parts
	}{
		{"filing changed", 10, 10, parts{replayPart(a, 10)}, parts{replayPart(b, 10)}, parts{replayPart(a, 10)}},
		{"late filing", 10, 10, parts{replayPart(unknown, 10)}, parts{replayPart(b, 10)}, parts{replayPart(b, 10)}},
		{"late evidence", 10, 10, nil, parts{replayPart(a, 10)}, parts{replayPart(a, 10)}},
		{"new owner gets only growth", 10, 12, parts{replayPart(a, 10)}, parts{replayPart(b, 12)}, parts{replayPart(a, 10), replayPart(b, 2)}},
		{"same owner gets growth", 10, 12, parts{replayPart(a, 10)}, parts{replayPart(a, 12)}, parts{replayPart(a, 12)}},
		{"legacy growth stays unsplit", 10, 12, parts{replayPart(a, 10)}, nil, parts{replayPart(a, 10)}},
		{"mixed owners", 10, 12, parts{replayPart(a, 10)}, parts{replayPart(a, 6), replayPart(b, 6)}, parts{replayPart(a, 10), locked(2)}},
		{"mixed sessions same owner", 10, 12, parts{replayPart(a, 10)}, parts{mixed}, parts{replayPart(a, 10), locked(2)}},
		{"locked balance", 12, 13, parts{replayPart(a, 10), locked(2)}, parts{replayPart(b, 13)}, parts{replayPart(a, 10), locked(2), replayPart(b, 1)}},
		{"smaller residual", 12, 11, parts{replayPart(a, 10), locked(2)}, parts{replayPart(b, 11)}, parts{replayPart(a, 10), locked(1)}},
		{"claims no longer fit", 12, 9, parts{replayPart(a, 10), replayPart(b, 2)}, parts{replayPart(b, 9)}, parts{locked(9)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total := replayTokens(tc.after)
			old := usageCredit{replayTokens(tc.before), tc.old}
			got := old.reconcile(total, tc.report, false)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			again := usageCredit{total, got}.reconcile(total, tc.report, false)
			if !slices.Equal(again, got) {
				t.Fatalf("second replay changed %+v to %+v", got, again)
			}
		})
	}
	// Losing even one count of any kind invalidates an otherwise larger report.
	for _, reduce := range []func(*devicewire.UsageTokens){
		func(v *devicewire.UsageTokens) { v.Input-- },
		func(v *devicewire.UsageTokens) { v.CacheWrite-- },
		func(v *devicewire.UsageTokens) { v.CacheRead-- },
		func(v *devicewire.UsageTokens) { v.Output-- },
		func(v *devicewire.UsageTokens) { v.Requests-- },
	} {
		total := replayTokens(10)
		reduce(&total)
		old := usageCredit{replayTokens(10), parts{replayPart(a, 10)}}
		got := old.reconcile(total, parts{{UsageOwner: b, UsageTokens: total}}, false)
		if len(got) != 1 || !got[0].Locked || got[0].UsageOwner != unknown || got[0].UsageTokens != total {
			t.Fatalf("unsafe correction of %+v: %+v", total, got)
		}
	}
}

// Keep the first insert uncommitted until PostgreSQL reports a blocked
// second writer. Locking only existing rows lets both writers read an
// empty snapshot, then the second upsert replaces the first claim.
func overlapUsageReports(t *testing.T, d *DB, first, second UsageWrite) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	prior, err := usageSnapshots(ctx, tx, []UsageWrite{first})
	if err != nil {
		t.Fatal(err)
	}
	batch := &pgx.Batch{}
	queueUsage(batch, first, prior[first.Machine])
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := d.PutUsages(ctx, []UsageWrite{second})
		done <- err
	}()
	waitForSettingsWriter(t, ctx, d.pool, tx.Conn().PgConn().PID(), done)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestUsageReplayPostgres(t *testing.T) {
	d, ctx := open(t), t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	a := devicewire.UsageOwner{DirectionID: "a", Role: devicewire.UsageLeader}
	b := devicewire.UsageOwner{DirectionID: "b", Role: devicewire.UsageWorker}
	report := func(owner devicewire.UsageOwner, n int64) UsageWrite {
		v := replayTokens(n)
		bucket := proto.UsageBucket{Minute: now.Unix(), Agent: "claude", Model: "raw", Dir: "~/app",
			Input: v.Input, CacheWrite: v.CacheWrite, CacheRead: v.CacheRead, Output: v.Output, Requests: v.Requests}
		return UsageWrite{Machine: "box", Buckets: []proto.UsageBucket{bucket}, ReplaceFrom: now,
			Directions: [][]devicewire.UsageAllocation{{replayPart(owner, n)}}}
	}
	write := func(ws ...UsageWrite) {
		t.Helper()
		if rejected, err := d.PutUsages(ctx, ws); err != nil || rejected != nil {
			t.Fatalf("write failed: %v, %v", rejected, err)
		}
	}
	check := func(want int64, parts ...devicewire.UsageAllocation) {
		t.Helper()
		rows, err := d.UsageDirectionSpans(ctx, now, now.Add(time.Minute))
		if err != nil || len(rows) != 1 || rows[0].Total != replayTokens(want) || !slices.Equal(rows[0].Parts, parts) {
			t.Fatalf("got %+v, %v, want %d %+v", rows, err, want, parts)
		}
	}
	overlapUsageReports(t, d, report(a, 10), report(b, 11))
	check(11, replayPart(a, 10), replayPart(b, 1))

	// In-batch writes and retries must see their predecessors. Both
	// endpoints of the time range matter, including the full scan cutoff.
	before, after := report(b, 1), report(b, 2)
	before.ReplaceFrom, after.ReplaceFrom = time.Time{}, time.Time{}
	before.Buckets[0].Minute -= 60
	after.Buckets[0].Minute += 60
	write(before, report(b, 12), report(a, 12), after)
	check(12, replayPart(a, 10), replayPart(b, 2))
	write(report(b, 12))
	check(12, replayPart(a, 10), replayPart(b, 2))
	rows, err := d.UsageDirectionSpans(ctx, now.Add(-time.Minute), now)
	if err != nil || len(rows) != 1 || rows[0].Total != replayTokens(1) {
		t.Fatalf("outside the replaced range: %+v %v", rows, err)
	}

	// Full and partial writes race to correct the same balance. The existing
	// credits must survive and the two competing owners can claim it only once.
	growth := report(b, 15)
	growth.Directions = nil
	write(growth)
	start := make(chan struct{})
	done := make(chan error, 8)
	for i := range cap(done) {
		w := report(a, 15)
		if i%2 == 0 {
			w = report(b, 15)
			w.ReplaceFrom = time.Time{}
		}
		go func() {
			<-start
			_, err := d.PutUsages(ctx, []UsageWrite{w})
			done <- err
		}()
	}
	close(start)
	for range cap(done) {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	rows, err = d.UsageDirectionSpans(ctx, now, now.Add(time.Minute))
	if err != nil || len(rows) != 1 || len(rows[0].Parts) != 2 {
		t.Fatalf("concurrent replay: %+v %v", rows, err)
	}
	winner := rows[0].Parts[0].Input
	if winner != 10 && winner != 13 {
		t.Fatalf("split a single claim: %+v", rows)
	}
	write(report(a, 15), report(b, 15))
	check(15, replayPart(a, winner), replayPart(b, 15-winner))

	// A renamed bucket is counted once but cannot inherit today's owner.
	moved := report(b, 15)
	moved.Buckets[0].Dir = "~/moved"
	write(moved)
	write(moved)
	check(15, replayPart(devicewire.UsageOwner{DirectionID: devicewire.UsageUnassigned, Role: devicewire.UsageUnknown}, 15))
}
