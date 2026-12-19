package devices

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestAgyQuotaManagerRestartAndConcurrentProbe(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip("test database is required")
	}
	ctx := t.Context()
	open := func() *db.DB {
		t.Helper()
		store, err := db.Open(ctx, dsn, db.AllSets)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	t.Cleanup(func() { store.Close() })
	newMachine := func(id string) *Machine {
		return &Machine{d: New(Options{Store: store}), cfg: MachineConfig{ID: id}}
	}
	load := func(m *Machine) devicewire.AgyIdleQuotas {
		t.Helper()
		out, err := m.onRequest(ctx, "state.load", json.RawMessage(`{"agy_idle_quotas":true}`))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(out)
		var reply struct {
			Quotas *devicewire.AgyIdleQuotas `json:"agy_idle_quotas"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil || reply.Quotas == nil {
			t.Fatalf("state.load: %s, %v", raw, err)
		}
		return *reply.Quotas
	}
	const scope = "example-launcher"
	m := newMachine("example-node")
	legacy, err := m.onRequest(ctx, "state.load", json.RawMessage(`{}`))
	if err != nil || legacy.(map[string]any)["agy_idle_quotas"] != nil {
		t.Fatalf("legacy state.load changed: %v, %v", legacy, err)
	}
	state := load(m)
	q := devicewire.AgyIdleQuota{Failures: 1, FailedAt: time.Now().UTC(), RetrySession: "example-session"}
	state.Scopes = map[string]devicewire.AgyIdleQuota{scope: q}
	raw, _ := json.Marshal(state)
	out, err := m.onRequest(ctx, devicewire.MethodSaveAgyIdleQuotas, raw)
	if err != nil || !out.(devicewire.SaveAgyIdleQuotasReply).Saved {
		t.Fatalf("save cooldown: %v, %v", out, err)
	}
	// No state.put or surviving session is needed to remember an outage.
	store.Close()
	store = open()
	m = newMachine(m.cfg.ID)
	state = load(m)
	if state.Scopes[scope] != q || state.Revision <= 0 {
		t.Fatalf("lost cooldown on restart: %+v", state)
	}
	if other := load(newMachine("different-node")); len(other.Scopes) != 0 {
		t.Fatalf("cooldown leaked to another machine: %+v", other)
	}

	q.LastStart = q.FailedAt.Add(15 * time.Minute)
	state.Scopes[scope] = q
	raw, _ = json.Marshal(state)
	const workers = 16
	results := make(chan devicewire.SaveAgyIdleQuotasReply, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			out, err := m.onRequest(ctx, devicewire.MethodSaveAgyIdleQuotas, raw)
			if err != nil {
				t.Error(err)
				return
			}
			results <- out.(devicewire.SaveAgyIdleQuotasReply)
		})
	}
	wg.Wait()
	close(results)
	saved := 0
	for result := range results {
		if result.Saved {
			saved++
		} else if result.State.Scopes[scope] != q || result.State.Revision <= state.Revision {
			t.Errorf("conflict did not return the winning lease: %+v", result)
		}
	}
	if saved != 1 {
		t.Fatalf("admitted %d concurrent probes", saved)
	}
	store.Close()
	store = open()
	if recovered := load(newMachine(m.cfg.ID)); recovered.Scopes[scope] != q {
		t.Fatalf("lost probe on second restart: %+v", recovered)
	}
}
