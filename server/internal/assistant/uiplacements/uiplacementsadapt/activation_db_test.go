package uiplacementsadapt_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestTwoDevicesInitializeTheSameSetting(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	open := func() *db.DB {
		t.Helper()
		store, err := db.Open(ctx, dsn, db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store
	}
	firstStore, secondStore := open(), open()
	c := fixtures[activationCase](t, "activation")[0]
	if c.Input.SecondInitial == nil {
		t.Fatal("fixture is missing the second initializer")
	}
	const key = "ui-placements-first-enable-test"
	firstOwnsRow := make(chan struct{})
	secondIsReady := make(chan struct{})
	type answer struct {
		raw json.RawMessage
		err error
	}
	first := make(chan answer, 1)
	go func() {
		raw, err := firstStore.UpdateSetting(ctx, key, func(raw json.RawMessage) (json.RawMessage, error) {
			if len(raw) != 0 {
				return nil, errors.New("first initializer did not see an absent row")
			}
			close(firstOwnsRow)
			select {
			case <-secondIsReady:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return initialize(raw, c.Input.FirstInitial)
		})
		first <- answer{raw, err}
	}()
	select {
	case result := <-first:
		t.Fatalf("first initializer did not acquire the row: %v", result.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-firstOwnsRow:
	}
	close(secondIsReady)
	second, err := secondStore.UpdateSetting(ctx, key, func(raw json.RawMessage) (json.RawMessage, error) {
		return initialize(raw, *c.Input.SecondInitial)
	})
	if err != nil {
		t.Fatal(err)
	}
	result := <-first
	if result.err != nil {
		t.Fatal(result.err)
	}
	matchJSON(t, result.raw, c.Expected.FirstRead)
	matchJSON(t, second, c.Expected.SecondRead)
	var committed assistantwire.UIPlacementLayout
	if ok, err := secondStore.Setting(ctx, key, &committed); err != nil || !ok ||
		committed.Revision != c.Input.FirstInitial.Revision {
		t.Fatalf("committed revision = %s, found %v, error %v", committed.Revision, ok, err)
	}
}
