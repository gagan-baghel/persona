package db

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestAssistantPagePatchAtomicCAS(t *testing.T) {
	database, ctx := pagesDB(t)
	input := draft(1, "conversation", "Readings", pagesBase)
	input.Watch = watchJSON("Count", "number", "", nil)
	page := mustKeep(t, database, mustCreate(t, database, input), pagesBase)
	page, err := database.AssistantPage(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	update := AssistantPageUpdate{ID: page.ID, Expected: page.Version, By: AssistantPageWriter{Kind: AssistantPageByAgent}, At: pagesBase.Add(time.Minute)}
	apply := func() (*AssistantPageRow, bool, error) {
		return database.PatchAssistantPage(ctx, update, func(view, watch json.RawMessage) (json.RawMessage, json.RawMessage, error) {
			return pageView("changed"), numReading(5), nil
		}, "", nil, nil)
	}
	if _, err := database.pool.Exec(ctx, `ALTER TABLE assistant_page_readings ADD CONSTRAINT fail_reading CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	_, _, failure := apply()
	if _, err := database.pool.Exec(ctx, `ALTER TABLE assistant_page_readings DROP CONSTRAINT fail_reading`); err != nil {
		t.Fatal(err)
	}
	current, err := database.AssistantPage(ctx, page.ID)
	if failure == nil || err != nil || current.Version != page.Version || string(current.View) != string(page.View) || current.WritesWindowN != page.WritesWindowN {
		t.Fatalf("rollback: %v %v %+v", failure, err, current)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, _, err := apply(); results <- err }()
	}
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	if !errors.Is(first, ErrAssistantPageVersion) || second != nil {
		t.Fatalf("concurrent patches: %v %v", first, second)
	}
	readings, err := database.AssistantPageReadings(ctx, page.ID, 10)
	if err != nil || len(readings) != 1 {
		t.Fatalf("readings: %v %v", readings, err)
	}
	update.Expected++
	key, request := make([]byte, 32), make([]byte, 32)
	retry := func() (*AssistantPageRow, bool, error) {
		return database.PatchAssistantPage(ctx, update, func(view, watch json.RawMessage) (json.RawMessage, json.RawMessage, error) {
			return nil, numReading(6), nil
		}, "", key, request)
	}
	row, duplicate, err := retry()
	if err != nil || duplicate || row.Version != update.Expected+1 {
		t.Fatalf("reading patch %v %v %v", row, duplicate, err)
	}
	again, duplicate, err := retry()
	if err != nil || !duplicate || again.Version != row.Version || !again.ContentAt.Equal(row.ContentAt) {
		t.Fatalf("retry %v %v %v", again, duplicate, err)
	}
	request[0] = 1
	if _, _, err := retry(); err == nil {
		t.Fatal("key reused with different input")
	}
}
