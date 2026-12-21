package inboxview

import (
	"testing"
	"time"
)

// A list unused for SnapshotTTL is dropped.
func TestInboxSnapshotsExpire(t *testing.T) {
	var k Snapshots
	now := time.Now()
	all := Shape{all: true}
	sn := k.Note(all, []string{"a"}, [][]byte{[]byte(`{"id":"a"}`)}, now)
	if k.Find(k.Cursor(sn), all, now.Add(SnapshotTTL-time.Second)) == nil {
		t.Fatal("a list used within the TTL was dropped")
	}
	if k.Find(k.Cursor(sn), all, now.Add(SnapshotTTL+time.Second)) != nil {
		t.Fatal("a list unused for the TTL was kept")
	}
}

func TestInboxSnapshotsExpireFromLatestResponse(t *testing.T) {
	var k Snapshots
	base := time.Unix(1000, 0)
	all := Shape{all: true}
	note := func(at time.Time) string {
		return k.Cursor(k.Note(all, []string{"a"}, [][]byte{[]byte(`{"id":"a"}`)}, at))
	}
	cursor := note(base)
	later := base.Add(SnapshotTTL / 2)
	// An older concurrent request finishes hashing after a more recent one.
	if note(later) != cursor || note(base) != cursor {
		t.Fatal("identical responses changed the cursor")
	}
	if k.Find(cursor, all, base.Add(SnapshotTTL)) == nil {
		t.Fatal("a late request shortened the lifetime of a returned cursor")
	}
	if k.Find(cursor, all, later.Add(SnapshotTTL)) != nil {
		t.Fatal("looking up a delta base extended its lifetime")
	}
}
