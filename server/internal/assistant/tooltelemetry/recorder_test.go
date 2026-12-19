package tooltelemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/mcpdedup"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func testDatabase(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("set " + dbtest.Env + " for Postgres verification")
	}
	url, closeDatabase, err := dbtest.Own(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDatabase)
	store, err := db.Open(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}

func TestDiscoveredToolDemandSurvivesFlushAndPreservesPathCounts(t *testing.T) {
	store := testDatabase(t)
	recorder := New("owner", func() Database { return store }, t.Errorf)
	dedup := mcpdedup.New()
	for i, via := range []assistantwire.MCPCallVia{"discovered", "discovered", "discovered", "discovered", "discovered", "fold", ""} {
		req, err := mcpdedup.DecodeRequest(fmt.Appendf(nil, `{"session_id":"main","op_id":"test-%d","name":"task_plan","via":%q,"args":{}}`, i, via))
		if err != nil {
			t.Fatal(err)
		}
		run := recorder.ObserveMCP(toolfold.SceneMain, req, func(context.Context) proto.ToolResult {
			return proto.TextResult("done", false)
		})
		for range 2 {
			if _, err := dedup.Do(t.Context(), nil, "machine", req, run); err != nil {
				t.Fatal(err)
			}
		}
	}
	recorder.flush(false)
	window, _, err := usageWindow("7d", "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := recorder.usageRows(t.Context(), window)
	if err != nil {
		t.Fatal(err)
	}
	counts := usageCounts(rows[capabilityKey{assistantwire.CapabilityTool, "task_plan"}])
	if counts.CallsTotal != 7 || counts.CallsDirect != 6 || counts.CallsFolded != 1 || counts.CallsDiscovered != 5 {
		t.Fatalf("incorrect rediscovery/path counts: %+v", counts)
	}
	item := assistantwire.CapabilityUsageEntry{CapabilityUsageCounts: counts, EffectiveState: assistantwire.CapabilityStateFolded,
		PinOverride: assistantwire.CapabilityPinDefault, SchemaBytes: 1500}
	if recommend(item, 2000, 7) != assistantwire.CapabilityRecommendNone ||
		recommendSOTA(item, 2000, 7) != assistantwire.CapabilityRecommendPin ||
		recommendSOTA(item, 1000, 7) != assistantwire.CapabilityRecommendNone {
		t.Fatal("a recommendation ignored SOTA discovery demand, legacy policy, or the weighted free budget")
	}
}

func TestDiscoveryCountsByScene(t *testing.T) {
	recorder := New("owner", func() Database { return nil }, t.Logf)
	at := time.Now().UTC()
	for _, tc := range []struct {
		scene      toolfold.Scene
		discovered int64
	}{
		{toolfold.SceneMain, 1},
		{toolfold.SceneLeader, 1},
		{toolfold.SceneOrdinary, 0},
	} {
		recorder.record(assistantwire.CapabilityTool, "task_plan", tc.scene, assistantwire.MCPCallViaDiscovered, false, time.Millisecond, at)
		counts := usageCounts(recorder.pending[bucketKey{at.Truncate(24 * time.Hour), assistantwire.CapabilityTool, "task_plan", tc.scene.Name()}])
		if counts.CallsTotal != 1 || counts.CallsDirect != 1 || counts.CallsDiscovered != tc.discovered {
			t.Errorf("%s: incorrect discovery attribution: %+v", tc.scene, counts)
		}
	}
}

func TestDailyUsageUpsertAndFinalFlush(t *testing.T) {
	store := testDatabase(t)
	newRecorder := func(manager string) *Component {
		return New(manager, func() Database { return store }, t.Errorf)
	}
	recorder := newRecorder("owner")
	stop := recorder.Start()
	at := time.Date(2030, 1, 3, 0, 0, 0, 0, time.FixedZone("ahead", 3600)) // January 2 in UTC
	var work sync.WaitGroup
	for i := range 24 {
		work.Go(func() {
			recorder.Record(assistantwire.CapabilityTool, "ask_user", toolfold.SceneMain, i%2 == 0, i%3 == 0, 10*time.Millisecond, at)
		})
	}
	work.Wait()
	recorder.flush(false)
	recorder.Record(assistantwire.CapabilityTool, "ask_user", toolfold.SceneMain, true, true, 40*time.Millisecond, at.Add(-time.Minute))
	recorder.Record(assistantwire.CapabilityTool, "ask_user", toolfold.SceneMain, false, false, time.Millisecond, at.Add(time.Hour))
	recorder.Record(assistantwire.CapabilityTool, "ask_user", toolfold.SceneOrdinary, false, false, time.Millisecond, at)
	recorder.Record(assistantwire.CapabilityMCPServer, "example", toolfold.SceneMain, false, false, 0, at)
	recorder.Record(assistantwire.CapabilitySkill, "example", toolfold.SceneMain, false, false, 0, at)
	stop()
	other := newRecorder("other")
	other.Record(assistantwire.CapabilityTool, "ask_user", toolfold.SceneMain, true, true, 200*time.Millisecond, at)
	other.flush(true)

	var row dailyRow
	err := store.QueryRow(t.Context(), `SELECT calls_total, calls_direct, calls_folded, calls_error, total_duration_ms, last_used_at
		FROM capability_usage_daily WHERE manager_id='owner' AND day='2030-01-02' AND kind='tool' AND name='ask_user' AND scene='main'`,
	).Scan(&row.CallsTotal, &row.CallsDirect, &row.CallsFolded, &row.CallsError, &row.TotalDurationMS, &row.LastUsedAt)
	if err != nil {
		t.Fatal(err)
	}
	if row.CallsTotal != 25 || row.CallsDirect != 12 || row.CallsFolded != 13 || row.CallsError != 9 || row.TotalDurationMS != 280 || !row.LastUsedAt.Equal(at) {
		t.Fatalf("aggregated row = %+v", row)
	}
	var rows int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM capability_usage_daily`).Scan(&rows); err != nil || rows != 6 {
		t.Fatalf("manager/day/kind/scene buckets = %d, err = %v", rows, err)
	}
}

type stalledDatabase struct {
	Database
	entered chan struct{}
	release chan struct{}
}

func (s stalledDatabase) Transaction(ctx context.Context, _ func(pgx.Tx) error) error {
	close(s.entered)
	select {
	case <-s.release:
		return errors.New("flush failed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRecordContinuesDuringFailedFlush(t *testing.T) {
	store := stalledDatabase{entered: make(chan struct{}), release: make(chan struct{})}
	logged := make(chan struct{}, 1)
	recorder := New("owner", func() Database { return store }, func(string, ...any) { logged <- struct{}{} })
	record := func() {
		recorder.Record(assistantwire.CapabilitySkill, "example", toolfold.SceneMain, false, false, 0, time.Now())
	}
	record()
	go recorder.flush(false)
	<-store.entered
	recorded := make(chan struct{})
	go func() { defer close(recorded); record() }()
	select {
	case <-recorded:
	case <-time.After(time.Second):
		close(store.release)
		t.Fatal("the bucket lock was held during the database write")
	}
	close(store.release)
	<-logged
	for _, row := range recorder.pending {
		if row.CallsTotal != 1 {
			t.Fatalf("a failed upsert changed newer buckets: %+v", row)
		}
	}
	if len(recorder.pending) != 1 {
		t.Fatalf("pending buckets = %d", len(recorder.pending))
	}
}

func TestObserveMCPCountsFoldedExecutionOnce(t *testing.T) {
	recorder := New("owner", nil, t.Errorf)
	dedup := mcpdedup.New()
	req, err := mcpdedup.DecodeRequest([]byte(`{"session_id":"chat","op_id":"op-1","name":"example_extension","via":"fold","args":{"private":"discarded"}}`))
	if err != nil {
		t.Fatal(err)
	}
	executions := 0
	run := recorder.ObserveMCP(toolfold.SceneOrdinary, req, func(ctx context.Context) proto.ToolResult {
		executions++
		RecognizeTool(ctx, req.Name())
		_, done := recorder.BeginTool(ctx, toolfold.SceneOrdinary, req.Name())
		result := proto.TextResult("Rejected arguments", true)
		done(result)
		return result
	})
	for range 2 {
		result, err := dedup.Do(t.Context(), nil, "machine", req, run)
		if err != nil || !result.IsError {
			t.Fatalf("tool result = %+v, err = %v", result, err)
		}
	}
	if executions != 1 || len(recorder.pending) != 1 {
		t.Fatalf("executions = %d, buckets = %v", executions, recorder.pending)
	}
	for _, row := range recorder.pending {
		if row.CallsTotal != 1 || row.CallsError != 1 || row.CallsFolded != 1 || row.CallsDirect != 0 || row.LastUsedAt.IsZero() {
			t.Fatalf("folded error = %+v", row)
		}
	}
}
