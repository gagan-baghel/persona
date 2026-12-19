package spaceanchor

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

// TestActiveNear2048JSONBRoundTrip uses a real PostgreSQL JSONB read-back. Its whitespace expansion must not be
// mistaken for an oversized dirty payload; the canonical card remains exactly at the 2048-byte write boundary.
func TestActiveNear2048JSONBRoundTrip(t *testing.T) {
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	url, done, err := dbtest.Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	d, err := db.Open(context.Background(), url, db.AllSets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.TruncateForTest(context.Background()); err != nil {
		t.Fatal(err)
	}

	c := validCard()
	c.ID, c.Title, c.Goal = "a", "t", "g"
	c.Active = true
	c.Projects = nil
	c.Boundaries = nil
	for i := 0; i < MaxRelations; i++ {
		c.Relations = append(c.Relations, Relation{From: fmt.Sprintf("people/p%d", i), Kind: "owns",
			To: fmt.Sprintf("projects/p%d", i)})
	}
	for n := 0; ; n++ {
		c.Relations[0].Basis = strings.Repeat("x", n)
		size := c.ContentBytes()
		if size == MaxCardBytes {
			break
		}
		if size > MaxCardBytes || n > MaxCardBytes {
			t.Fatalf("could not tune card to %d bytes (last %d)", MaxCardBytes, size)
		}
	}
	if _, err := Save(context.Background(), d, "space-a", c, 0, nil); err != nil {
		t.Fatalf("save boundary card: %v", err)
	}
	row, ok, err := d.ActiveSpaceAnchor(context.Background(), "space-a")
	if err != nil || !ok {
		t.Fatalf("raw active row: ok=%v err=%v", ok, err)
	}
	if len(row.Payload) <= MaxCardBytes {
		t.Fatalf("JSONB read-back did not exceed the canonical 2048 bytes: raw=%d", len(row.Payload))
	}
	got, ok, err := Active(context.Background(), d, "space-a", nil)
	if err != nil || !ok {
		t.Fatalf("Active rejected a valid near-boundary JSONB row: ok=%v err=%v raw=%d", ok, err, len(row.Payload))
	}
	if got.ID != c.ID || len(got.Relations) != MaxRelations {
		t.Fatalf("round-trip card = %+v", got)
	}
}
