package inboxview

import (
	"bytes"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestCurrentWindowAndConcurrentPublication(t *testing.T) {
	var c Current
	var hints Hints
	shape := Shape{all: true, owner: true, lang: i18n.En}
	start := time.Unix(500, 0)
	done := start.Add(time.Minute)
	lookup := func(r *Read, shape Shape, count int, at time.Time) bool {
		_, _, ok := c.Lookup(r, shape, count, at, &hints)
		return ok
	}
	load := func() *Read {
		r := StartRead(false)
		if lookup(r, shape, 3, start) {
			t.Fatal("expected cache miss")
		}
		r.Observe("old", "mail", &done)
		r.Observe("hidden", "larkcli", nil)
		r.Observe("open", "other", nil)
		return r
	}
	stale := load()
	c.Invalidate("hidden")
	good := load()
	c.Publish(good, []string{"open"}, [][]byte{[]byte("fresh")}, &hints)
	c.Publish(stale, []string{"open"}, [][]byte{[]byte("stale")}, &hints)
	got, _, ok := c.Lookup(StartRead(false), shape, 3, done, &hints)
	if !ok || string(got[0]) != "fresh" {
		t.Fatalf("stale publication or premature expiry: %q", got)
	}
	if s, ok := c.Sources(3); !ok || !s.Lark || !s.Mail {
		t.Fatalf("filtered sources lost: %+v", s)
	}
	for _, alt := range []Shape{{owner: true, lang: i18n.En}, {all: true, lang: i18n.En},
		{all: true, owner: true, lang: i18n.ZhHans}, {all: true, owner: true, lang: i18n.En, lean: true},
		{all: true, owner: true, lang: i18n.En, omitFolded: true}} {
		if lookup(StartRead(false), alt, 3, done) {
			t.Fatal("reused another shape")
		}
	}
	if lookup(StartRead(true), shape, 3, done) || lookup(StartRead(false), shape, 2, done) ||
		lookup(StartRead(false), shape, 3, start.Add(-1)) || lookup(StartRead(false), shape, 3, done.Add(1)) {
		t.Fatal("reused a partial, resized or expired listing")
	}
	c.Invalidate("hidden")
	if lookup(StartRead(false), shape, 3, done) || c.list != nil {
		t.Fatal("a cross-row duplicate could have changed")
	}
}

func TestCurrentSingleEditMatchesFullRead(t *testing.T) {
	var c Current
	var k Snapshots
	at := time.Unix(500, 0)
	shape := Shape{all: true, owner: true}
	rows := map[string]*time.Time{"a": &at, "b": &at, "c": &at}
	ids := []string{"a", "b", "c"}
	raws := [][]byte{[]byte(`{"id":"a"}`), []byte(`{"id":"b"}`), []byte(`{"id":"c"}`)}
	hints := Hints{"b": NewItem(nil, "task", "")}
	projected := map[string]assistantwire.InboxItemProjection{
		"a": {LinkedTasks: []assistantwire.InboxLinkedTask{{Title: "first"}}},
		"c": {LinkedPersonalTodos: []assistantwire.InboxLinkedPersonalTodo{{Title: "second"}}},
	}
	r := StartRead(false)
	c.Lookup(r, shape, len(rows), at, &hints)
	for _, id := range ids {
		r.Observe(id, "mail", nil)
	}
	c.Publish(r, ids, raws, &hints)
	r.Projected(projected, true)
	first, original, _ := k.complete(r, nil, shape, ids, raws, at)
	prev := first
	for _, change := range []struct {
		id      string
		seconds int
		want    string
	}{{"c", 2, "cab"}, {"c", -2, "abc"}, {"b", 1, "bac"}, {"b", 0, "abc"}, {"a", 0, "abc"}} {
		id := change.id
		updated := at.Add(time.Duration(change.seconds) * time.Second)
		rows[id] = &updated
		c.Invalidate(id)
		c.Invalidate(id)
		r = StartRead(false)
		var nextHints Hints
		if _, _, ok := c.Lookup(r, shape, len(rows), at, &nextHints); ok {
			t.Fatal("edit ignored")
		}
		subset := SingleEdit(r, rows, func(*time.Time) (string, bool) { return "mail", true }, func(t *time.Time) time.Time { return *t })
		if len(subset) != 1 || subset[id] == nil {
			t.Fatalf("edit %s was not restricted to the changed row", id)
		}
		raw := []byte(`{"id":"` + id + `","n":"` + updated.Format("05") + `"}`)
		ids, raws = r.Splice([]string{id}, [][]byte{raw}, &nextHints)
		c.Publish(r, ids, raws, &nextHints)
		if ids[0]+ids[1]+ids[2] != change.want || (nextHints["b"].forward == "task") != (id == "c") {
			t.Fatalf("splice %s: %v, %v", id, ids, nextHints)
		}
		r.Projected(projected, true)
		current, changed, removed := k.complete(r, prev, shape, ids, raws, at)
		full := slices.Clone(raws)
		AppendProjections(full, ids, projected)
		if len(changed) != 1 || len(removed) != 0 || !bytes.Equal(changed[0], full[slices.Index(ids, id)]) ||
			current != k.Note(shape, ids, full, at) || !slices.EqualFunc(k.latest.raws, full, bytes.Equal) {
			t.Fatalf("edit %s disagrees with fresh encoding: %q, %v", id, changed, removed)
		}
		prev = current
	}
	if hints["b"].forward != "task" || !bytes.Contains(original[0], []byte("first")) || bytes.Contains(original[0], []byte(`"n"`)) {
		t.Fatal("an in-flight reader observed the edit")
	}
	latest := k.latest
	r = StartRead(false)
	r.Projected(projected, true)
	if sn, changed, gone := k.complete(r, prev, shape, ids, raws, at); sn != prev || k.latest != latest || len(changed)+len(gone) != 0 {
		t.Fatal("unchanged read rebuilt the list")
	}
	newProjection := maps.Clone(projected)
	delete(newProjection, "a")
	newProjection["b"] = assistantwire.InboxItemProjection{LinkedTasks: []assistantwire.InboxLinkedTask{{Title: "new"}}}
	r.Projected(newProjection, true)
	if _, changed, gone := k.complete(r, prev, shape, ids, raws, at); len(changed) != 2 || len(gone) != 0 ||
		!bytes.Equal(changed[0], raws[0]) || !bytes.Contains(changed[1], []byte("new")) {
		t.Fatalf("projection-only changes were lost: %q %v", changed, gone)
	}
	if _, changed, _ := k.complete(r, first, shape, ids, raws, at); len(changed) != 3 {
		t.Fatalf("replayed cursor returned %d changes", len(changed))
	}
}
