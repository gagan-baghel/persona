package github

import (
	"context"
	"testing"
	"time"
)

func TestArchiveRecheckQueue(t *testing.T) {
	ctx := context.Background()
	c := &Archive{ratesLow: func() bool { return false }}
	// archiveRecheckQueue deduplicates pre-existing Recheck entries, and archiveRecheck skips non-canonical #012 keys.
	cur := ArchiveCursor{
		Recheck: []string{"example-org/example-repo#7", "example-org/example-repo#012"},
		Threads: map[string]time.Time{"example-org/example-repo#7": time.Unix(1700000000, 0).UTC()},
	}
	archiveRecheckQueue(&cur)
	if len(cur.Recheck) != 2 {
		t.Fatalf("archiveRecheckQueue duplicated entries: %v", cur.Recheck)
	}
	curBad := ArchiveCursor{Recheck: []string{"example-org/example-repo#012"}}
	chats, n, _, err := c.archiveRecheck(ctx, &curBad, 5)
	if err != nil || n != 0 || len(chats) != 0 || len(curBad.Recheck) != 0 {
		t.Fatalf("archiveRecheck on #012: chats=%v n=%d rem=%v err=%v", chats, n, curBad.Recheck, err)
	}
}
