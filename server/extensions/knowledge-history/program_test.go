package kbhistory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"

	"github.com/nwverse/persona/sdk/go/history"
)

func prepared(t *testing.T, ctx context.Context, data json.RawMessage, result *[]int) error {
	t.Helper()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/prepare", bytes.NewReader(data))
	w := httptest.NewRecorder()
	Program().HTTP.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("prepare: HTTP %d", w.Code)
	}
	return json.Unmarshal(w.Body.Bytes(), result)
}

func TestScheduleOnlyChoosesDueSources(t *testing.T) {
	states := []sourceState{{State: "done"}, {State: "deferred"}, {State: "deferred", ModeChanged: true}, {State: "unavailable"}, {}, {State: "deferred", Requeue: true}}
	raw, err := json.Marshal(states)
	if err != nil {
		t.Fatal(err)
	}
	var order []int
	if err := prepared(t, t.Context(), raw, &order); err != nil || !slices.Equal(order, []int{2, 4, 5}) {
		t.Fatalf("source order %v, %v", order, err)
	}
	for _, bad := range []string{`[{"source":"unknown"}]`, `null`, `[] []`} {
		w := httptest.NewRecorder()
		Program().HTTP.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/prepare", bytes.NewBufferString(bad)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// A replacement can schedule approved sources only. Preserve both the original
// plan and the journal's unmerged tail across an interrupted handoff and replay.
func TestScheduledHistoryResumesExistingAssets(t *testing.T) {
	ht := newHistoryTest(t, directChat(1))
	plan := ht.plan(true, nil).(*testPlan)
	cache := anchorJournalTestCache()
	saveAnchorJournalTestCache(t, ht.data, cache, 0)
	cache.Years[0].Periods[0].Cursor = "prior-page"
	aggregateHistoryAnchorYear(&cache.Years[0])
	cache.addAnchor(history.HistoryAnchor{Chat: "g", Position: "43", At: cache.Anchors[0].At, Mine: true})
	saveAnchorJournalTestCache(t, ht.data, cache, 1)
	if cache.appendBytes == 0 {
		t.Fatal("fixture has no journal")
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	anchors := historyAnchorsPath(ht.data, testSource)
	beforePlan, beforeAnchors := read(plan.path()), read(anchors)
	for _, bad := range []string{"[-1]", "[1]", "[0,0]", "offline"} {
		ht.d.prepare = func(_ context.Context, raw json.RawMessage, v *[]int) error {
			if string(raw) != `[{"state":""}]` {
				t.Fatalf("unexpected disclosure %s", raw)
			}
			if bad == "offline" {
				return errors.New("offline")
			}
			return json.Unmarshal([]byte(bad), v)
		}
		if err := ht.d.runOnce(t.Context()); err == nil || ht.src.pages != 0 || ht.driver.BusyElsewhere(ht.data) {
			t.Fatalf("invalid schedule %s started work: %v", bad, err)
		}
	}
	for _, instance := range []string{"package", "rollback"} {
		driver := NewDriver(ht.driver.host, instance)
		if err := driver.RunScheduled(t.Context(), ht.data, func(ctx context.Context, raw json.RawMessage, v *[]int) error { return prepared(t, ctx, raw, v) }); err != nil {
			t.Fatal(err)
		}
		if ht.src.pages != 1 || ht.state("a").Written != 1 || !bytes.Equal(read(plan.path()), beforePlan) || !bytes.Equal(read(anchors), beforeAnchors) {
			t.Fatalf("%s changed existing assets or repeated import: %v", instance, ht.src.calls)
		}
		got, err := loadHistoryAnchors(ht.data, testSource)
		if err != nil {
			t.Fatal(err)
		}
		assertAnchorStateEqual(t, got, cache)
	}
}
