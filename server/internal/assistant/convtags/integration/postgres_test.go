package integration_test

import (
	"net/http"
	"testing"

	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/dbpools/pooltest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
)

// Exercise the manager's real HTTP and repository wiring on fresh copies of the migrated template.
func TestConversationGroupsPostgresMoveCreate(t *testing.T) {
	for _, test := range []struct {
		name   string
		reject bool
	}{{"both rows commit", false}, {"second row failure rolls back both", true}} {
		t.Run(test.name, func(t *testing.T) {
			database, obs, _ := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
			st := repositorystore.New(database)
			s := atomicManager(t, st)
			before := g.ObservedPair(t, obs)
			if test.reject {
				allow := g.RejectTrip(t, obs)
				new(g.Trace).Edit(t, s, http.MethodPut, g.Move, g.Trip, 500, false)
				if after := g.ObservedPair(t, obs); after != before {
					t.Fatal("second row failure changed a durable value or revision")
				}
				allow()
			}
			new(g.Trace).Edit(t, s, http.MethodPut, g.Move, g.Trip, 200, true)
			after := g.ObservedPair(t, obs)
			if after[0].Rev != before[0].Rev+1 || after[1].Rev != before[1].Rev+1 {
				t.Fatal("move must advance both rows once from its original preconditions")
			}
			g.WantTrip(t, st, "mac")
		})
	}
}

func TestConversationGroupsPostgresCompetingTagWrite(t *testing.T) {
	database, obs, url := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	s := atomicManager(t, repositorystore.New(database))
	before := g.ObservedPair(t, obs)
	view(t, s, "").row(t, g.Main) // the client has read from this manager before the competing update
	winner, answer := g.BlockedMove(t, s, obs, url)
	if answer.Code != http.StatusConflict || winner[0] != before[0] || winner[1].Rev != before[1].Rev+1 || g.ObservedPair(t, obs) != winner {
		t.Fatalf("stale move did not preserve the full winning pair: %d %s", answer.Code, answer.Body)
	}
	// A refresh after the refusal must show the winner, not the manager's last publication.
	visible := view(t, s, "?tag=elsewhere")
	if len(visible.Conversations) != 1 || visible.Conversations[0].SessionID != g.Main || g.JSON(t, visible.Groups) != g.Planning {
		t.Fatalf("GET after 409 returned groups %s and %d conversations tagged elsewhere; want the original group and the winning chat", g.JSON(t, visible.Groups), len(visible.Conversations))
	}
	if g.ObservedPair(t, obs) != winner {
		t.Fatal("reading the winner changed the saved rows")
	}
}

// A second manager can finish a rename before the stale request even starts its comparison.
func TestConversationGroupsPostgresRefreshAfterStaleList(t *testing.T) {
	database, obs, url := pooltest.OpenObserved(t, pooltest.Migrated(t, db.ManagerSet, true))
	loser := atomicManager(t, repositorystore.New(database))
	view(t, loser, "").row(t, g.Other)
	peer, _, _ := pooltest.OpenObserved(t, url)
	n := g.Inventory("mac", g.Main, g.Other)
	winner := manager(repositorystore.New(peer), n, n.Fleet())
	new(g.Trace).Edit(t, winner, http.MethodPost, g.Rename, renamePlanning, http.StatusOK, true)
	committed := g.ObservedPair(t, obs)
	new(g.Trace).Refusal(t, loser, http.MethodPut, g.Groups, g.Clear)
	v := view(t, loser, "?tag=plans")
	if len(v.Groups) != 1 || v.Groups[0].Tag != "plans" || len(v.Conversations) != 2 {
		t.Fatalf("GET after stale list: groups %s, %d conversations tagged plans; want the committed rename and both members", g.JSON(t, v.Groups), len(v.Conversations))
	}
	if g.ObservedPair(t, obs) != committed {
		t.Fatal("refusal or refresh changed the other manager's commit")
	}
}
