package integration_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
)

func TestReleaseCorrelationLifecycle(t *testing.T) {
	st := newReleaseMemStore()
	s := newReleaseService(st)
	now := time.Now()
	a := releaseThing("release", "a", now.Add(-time.Minute))
	collectRelease(t, s, "collector", a)
	first := releaseList(t, s)
	if len(first) != 1 {
		t.Fatalf("initial matters: %+v", first)
	}
	survivor := first[0].ID

	bot := releaseThing("chat:one", "message", now)
	collectRelease(t, s, "messenger", bot)
	listed := releaseList(t, s)
	if len(listed) != 1 || listed[0].ID != survivor || len(listed[0].MergedFrom) != 1 {
		t.Fatalf("matching sources did not form one stable matter: %+v", listed)
	}
	sv := releaseItem(t, s, survivor)
	memberID := sv.MergedFrom[0].ID
	member := releaseItem(t, s, memberID)
	if member.Source != "messenger" || member.Connector.Thread != bot.Thread || !member.Connector.CanReply {
		t.Fatal("source reply target lost")
	}
	count := sv.Count
	collectRelease(t, s, "messenger", bot)
	sv = releaseItem(t, s, survivor)
	if sv.Count != count {
		t.Fatal("duplicate delivery advanced matter")
	}
	bot.Last = "message-edit"
	bot.At = now.Add(time.Second)
	collectRelease(t, s, "messenger", bot)
	sv = releaseItem(t, s, survivor)
	if len(releaseList(t, s)) != 1 || sv.Count != count+1 {
		t.Fatal("member progress not applied once")
	}
	// A new Service over the same rows is the restart round-trip: both source members and the entity survive.
	restarted := newReleaseService(st)
	sv = releaseItem(t, restarted, survivor)
	if len(sv.MergedFrom) != 1 || sv.Connector.ReleaseEntity == nil {
		t.Fatal("restart lost merge membership or the entity")
	}
	request[assistant.InboxItem](t, restarted, "POST", "/api/v1/inbox/"+survivor+"/done", `{"done":true}`, "", 200)
	bot.Last = "after-done"
	bot.At = now.Add(3 * time.Second)
	collectRelease(t, restarted, "messenger", bot)
	sv = releaseItem(t, restarted, survivor)
	if sv.DoneAt == nil || sv.DoneBy != "user" || openReleaseMatters(t, restarted) != 0 {
		t.Fatal("completed release reopened")
	}
	a.Last = "collector-after-done"
	a.At = now.Add(4 * time.Second)
	collectRelease(t, restarted, "collector", a)
	sv = releaseItem(t, restarted, survivor)
	if sv.DoneAt == nil {
		t.Fatal("completed collector progress spawned another matter")
	}
	if _, ok := restarted.InboxItemJSON(t.Context(), memberID); !ok {
		t.Fatal("source member disappeared")
	}
	// An older move must never rewind the original source member.
	bot.Last = "old"
	bot.At = now.Add(-time.Hour)
	collectRelease(t, restarted, "messenger", bot)
	if got := releaseItem(t, restarted, memberID); got.Last != "after-done" {
		t.Fatal("older move rewound member")
	}
}

func TestReleaseIdentityIsolationAndMigration(t *testing.T) {
	s := newReleaseService(nil)
	now := time.Now()
	original := releaseThing("old-event-thread", "original", now.Add(-time.Minute))
	original.ReleaseEntity = nil
	collectRelease(t, s, "collector", original)
	old := releaseList(t, s)[0]
	next := releaseThing("stable-release", "next", now)
	next.ReleaseLegacyThreads = []string{original.Thread}
	collectRelease(t, s, "collector", next)
	listed := releaseList(t, s)
	if len(listed) != 1 || len(listed[0].MergedFrom) != 1 {
		t.Fatal("explicit migration did not retain source member")
	}
	gotOld := releaseItem(t, s, old.ID)
	if gotOld.Connector.Thread != original.Thread || gotOld.MergedInto != "" || len(gotOld.MergedFrom) != 1 {
		t.Fatal("the established old matter did not survive migration unchanged")
	}
	member := releaseItem(t, s, gotOld.MergedFrom[0].ID)
	if member.Connector.Thread != next.Thread || member.MergedInto != old.ID {
		t.Fatal("the new stable thread did not become a member")
	}
	for _, field := range []string{"platform", "site", "scope", "id", "invalid"} {
		t.Run(field, func(t *testing.T) {
			other := releaseThing(field, field, now)
			switch field {
			case "platform":
				other.ReleaseEntity.Platform = "other"
			case "site":
				other.ReleaseEntity.Site = "other"
			case "scope":
				other.ReleaseEntity.Scope = "other"
			case "id":
				other.ReleaseEntity.ID = "other"
			case "invalid":
				other.ReleaseEntity.ID = "bad/id"
			}
			before := len(releaseList(t, s))
			collectRelease(t, s, "other", other)
			if got := len(releaseList(t, s)); got != before+1 {
				t.Fatalf("unrelated entity merged: %d -> %d", before, got)
			}
		})
	}
}

func TestReleaseMigrationDoesNotReplayAndOldPeerKeepsCompletion(t *testing.T) {
	s := newReleaseService(nil)
	now := time.Now()
	original := releaseThing("legacy", "same-move", now)
	original.ReleaseEntity = nil
	collectRelease(t, s, "collector", original)
	old := releaseList(t, s)[0]
	count := old.Count
	next := releaseThing("stable", "same-move", now)
	next.ReleaseLegacyThreads = []string{"legacy"}
	collectRelease(t, s, "collector", next)
	got := releaseItem(t, s, old.ID)
	if got.Count != count || got.Connector.ReleaseEntity == nil {
		t.Fatalf("migration replayed a saved event: count %d -> %d", count, got.Count)
	}
	request[assistant.InboxItem](t, s, "POST", "/api/v1/inbox/"+old.ID+"/done", `{"done":true}`, "", 200)
	// Read elsewhere is the connector's own fact, supplied on its newest move.
	read := original
	read.Last = "read-elsewhere"
	read.At = now.Add(500 * time.Millisecond)
	read.Read = true
	collectRelease(t, s, "collector", read)
	// A rolling-upgrade peer can omit the new field without erasing established identity.
	original.Last = "later"
	original.At = now.Add(time.Second)
	collectRelease(t, s, "collector", original)
	got = releaseItem(t, s, old.ID)
	if got.Connector.ReleaseEntity == nil || got.DoneAt == nil {
		t.Fatal("old peer cleared verified completion metadata")
	}
}

func TestReleaseKeepsExistingMatterWhenOlderSourceArrives(t *testing.T) {
	s := newReleaseService(nil)
	now := time.Now()
	bot := releaseThing("bot-thread", "bot-message", now)
	collectRelease(t, s, "messenger", bot)
	original := releaseList(t, s)[0]
	older := releaseThing("collector-thread", "older-progress", now.Add(-time.Hour))
	collectRelease(t, s, "collector", older)
	got := releaseItem(t, s, original.ID)
	if got.MergedInto != "" || len(got.MergedFrom) != 1 {
		t.Fatal("an older newly discovered source replaced the existing matter")
	}
}

func TestReleaseStableThreadCannotChangeEntity(t *testing.T) {
	s := newReleaseService(nil)
	now := time.Now()
	first := releaseThing("stable", "first", now)
	collectRelease(t, s, "collector", first)
	original := releaseList(t, s)[0]
	key := original.Connector.ReleaseEntity.Key()
	next := releaseThing("stable", "next", now.Add(time.Second))
	next.ReleaseEntity.ID = "different"
	collectRelease(t, s, "collector", next)
	got := releaseItem(t, s, original.ID)
	if got.Connector.ReleaseEntity.Key() != key {
		t.Fatal("connector reassigned an established release thread")
	}
}
