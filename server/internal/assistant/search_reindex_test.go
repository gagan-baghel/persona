package assistant

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

// `assistant search-reindex` on a hub whose built-in manager has not moved: the reset is counted and an online
// staged rebuild is requested while the live index keeps serving searches (a running manager rebuilds and swaps the
// stage in, searchindex); a database without the index (a manager from before chat search) is refused and left as it
// is.
func TestSearchReindexEmptiesTheIndex(t *testing.T) {
	ctx := context.Background()
	url := newMigratedDatabase(t, db.ManagerSet)
	d, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.PutSearchItems(ctx, "server", "trip", "h1", 2, []db.SearchItemRow{
		{Seq: 1, ItemID: "i1#0", Role: "user", Body: "BlueLane", Folded: "bluelane"},
	}, false); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_DATABASE_URL", "")
	hub, _ := json.Marshal(map[string]string{"database_url": url})
	if err := os.WriteFile(filepath.Join(home, "hub.json"), hub, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr strings.Builder
	if err := SearchReindexCommand(ctx, nil, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if cursors, err := d.SearchCursors(ctx); err != nil || len(cursors) != 1 {
		t.Fatalf("live cursors after search-reindex: %+v, %v", cursors, err)
	}
	if hits, err := d.SearchAssistantItems(ctx, []string{"server"}, []string{"trip"}, []string{"bluelane"}, 3); err != nil || len(hits) != 1 {
		t.Fatalf("live hits after search-reindex: %+v, %v", hits, err)
	}
	if n, err := d.SearchReset(ctx); err != nil || n != 1 {
		t.Fatalf("resets %d, %v; want 1", n, err)
	}
	if rb, ok, err := d.SearchRebuildState(ctx); err != nil || !ok || rb.TargetReset != 1 || rb.Generation != "reset-1" {
		t.Fatalf("rebuild state %+v ok=%v err=%v; want reset-1", rb, ok, err)
	}
	if s := out.String(); !strings.Contains(s, "the built-in manager (database "+db.DatabaseName(url)+")") || !strings.Contains(s, "online rebuild") {
		t.Fatalf("said %q", s)
	}
	if strings.Contains(out.String(), "@") || strings.Contains(out.String(), "postgres://") {
		t.Fatalf("said the database's address: %q", out.String())
	}
	if err := SearchReindexCommand(ctx, []string{"--purge"}, &out, &stderr); err == nil {
		t.Fatal("an unknown flag was taken")
	}

	bare := newDatabase(t)
	out.Reset()
	err = SearchReindex(ctx, bare, "manager m1", &out)
	if err == nil || !strings.Contains(err.Error(), "manager m1's database "+db.DatabaseName(bare)+" has no chat search index yet") {
		t.Fatalf("a database without the index: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("said %q on a database without the index", out.String())
	}
	b, err := db.Attach(ctx, bare, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if tables, err := b.Tables(ctx); err != nil || len(tables) != 0 {
		t.Fatalf("tables made in a database without the index: %v, %v", tables, err)
	}
}
