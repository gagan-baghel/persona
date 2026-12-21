//go:build !persona_without_health && !persona_core_only

package all

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modules/health/intaketest"
)

type healthIntakeView struct {
	Items []string
	Water struct {
		Today   float64
		Entries []assistantwire.HealthIntakeRow
	}
}

func TestHealthItemsDatabasePersistence(t *testing.T) {
	h := newHealthHost(t, healthDB(t))
	s := serveHealth(t, h)
	intaketest.PutItems(t, s, []string{"water", "activity"}, 0)
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/intake", `{"id":"`+randomUUID()+`","kind":"water","amount":300}`, "full"); w.Code != 200 {
		t.Fatalf("record: %d %s", w.Code, w.Body)
	}
	intaketest.PutItems(t, s, []string{}, 1)
	s = serveHealth(t, h) // No module-local state is needed to recover the list after a restart.
	v := intaketest.ReadItems(t, s)
	if !v.Saved || v.Revision != 2 || v.Items == nil || len(v.Items) != 0 {
		t.Fatalf("persisted state: %+v", v)
	}
	intaketest.PutItems(t, s, []string{"water"}, 2)
	w := intakeHTTP(s, "GET", "/api/v1/assistant/health/intake", "", "full")
	var intake healthIntakeView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &intake) != nil || intake.Water.Today != 300 ||
		len(intake.Water.Entries) != 1 || !slices.Equal(intake.Items, []string{"water"}) {
		t.Fatalf("records after re-adding: %d %s", w.Code, w.Body)
	}
}

func TestHealthItemsStoredFutureIDs(t *testing.T) {
	t.Run("postgres=true", func(t *testing.T) {
		st := healthDB(t)
		intaketest.CheckStoredFutureIDs(t, serveHealth(t, newHealthHost(t, st)), st)
	})
}
