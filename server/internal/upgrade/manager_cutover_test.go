package upgrade

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

func TestManagerHandoffRequiresExplicitChainDestination(t *testing.T) {
	for _, tc := range []struct {
		name               string
		from, to, declared int64
		want               bool
	}{
		{"chain", 1, 3, 2, true},
		{"old writer", 1, 0, 2, false},
		{"shortened chain", 1, 2, 2, false},
		{"old single step", 2, 0, 2, true},
		{"no declaration", 1, 2, 0, false},
		{"missing predecessor", 0, 3, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := CutoverPlan{[]databaseChange{{db.ManagerMigrationTrack().String(), "database", tc.from, tc.to}}}
			if err := p.CheckManagerHandoff(tc.declared); (err == nil) != tc.want || err != nil && !errors.Is(err, ErrInstallTransition) {
				t.Fatalf("handoff: %v", err)
			}
		})
	}
}
