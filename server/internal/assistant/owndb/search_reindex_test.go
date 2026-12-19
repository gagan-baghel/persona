package owndb

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// search-reindex empties the built-in manager's index in the database it runs on: the hub's until its data moved, then
// its own (a second database on the hub's server, or a container's), as its manager.json says.
func TestSearchReindexFindsTheBuiltinManagersDatabase(t *testing.T) {
	shared := "postgres://hub:pw@127.0.0.1:5432/persona?sslmode=disable"
	second, err := db.WithDatabase(shared, "persona_manager")
	if err != nil {
		t.Fatal(err)
	}
	box := "postgres://mgr:pw2@127.0.0.1:55432/persona?sslmode=disable"
	moved := time.Date(2026, 11, 13, 6, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name         string
		own          *managerconf.OwnDatabase
		shared, want string
		err          string
	}{
		{name: "no manager.json", shared: shared, want: shared},
		{name: "a second database made, not moved yet", own: &managerconf.OwnDatabase{Name: "persona_manager"}, shared: shared, want: shared},
		{name: "a container made, not moved yet", own: &managerconf.OwnDatabase{Container: "persona-mgr-assistant-pg", URL: box}, shared: shared, want: shared},
		{name: "moved to a second database", own: &managerconf.OwnDatabase{Name: "persona_manager", Moved: moved}, shared: shared, want: second},
		{name: "moved to a container", own: &managerconf.OwnDatabase{Container: "persona-mgr-assistant-pg", URL: box, Moved: moved}, shared: shared, want: box},
		{name: "moved to a container, no hub database", own: &managerconf.OwnDatabase{Container: "persona-mgr-assistant-pg", URL: box, Moved: moved}, want: box},
		{name: "no hub database", err: "no database_url"},
		{name: "moved to a second database, no hub database", own: &managerconf.OwnDatabase{Name: "persona_manager", Moved: moved}, err: "no database_url"},
		{name: "moved, not saying where", own: &managerconf.OwnDatabase{Moved: moved}, shared: shared, err: "but not where"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if tc.own != nil {
				if err := os.MkdirAll(managerconf.DefaultDir(home), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := managerconf.WriteOwnDatabase(home, *tc.own); err != nil {
					t.Fatal(err)
				}
			}
			got, err := BuiltinDatabaseNow(home, tc.shared)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %q, %v; want an error with %q", got, err, tc.err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
