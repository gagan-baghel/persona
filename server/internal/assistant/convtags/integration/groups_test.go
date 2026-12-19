package integration_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestConversationGroupsThroughTheBook(t *testing.T) {
	st := new(g.Store)
	s := mac(t, st, assistant.Settings{ConversationTagFilters: []string{"planning"}})
	edit := func(method, path, body string) { t.Helper(); new(g.Trace).Edit(t, s, method, path, body, 200, true) }
	edit(http.MethodPut, g.Root+"/conversations/"+g.Main+"/tags", `{"tags":["planning","misc"]}`)
	edit(http.MethodPut, g.Move, g.Trip)
	want := []w.ConversationGroup{{Tag: "planning", Color: "blue"}, {Tag: "trip", Color: "green"}}
	if !slices.Equal(view(t, s, "").Groups, want) {
		t.Fatal("move failed to materialize projected groups")
	}
	edit(http.MethodPut, g.Tags, `{"tags":["trip","planning","misc"]}`)
	if tags := view(t, s, "").row(t, g.Other).Tags; tags == nil || !slices.Equal(*tags, []string{"planning", "misc"}) {
		t.Fatalf("one group: %v", tags)
	}
	edit(http.MethodPut, g.Tags, `{"tags":["trip"]}`)
	edit(http.MethodPost, g.Rename, `{"from":"planning","to":"plans","expected_conversation_groups":[{"tag":"planning","color":"blue"},{"tag":"trip","color":"green"}]}`)
	v := view(t, s, "")
	a, b := v.row(t, g.Main).Tags, v.row(t, g.Other).Tags
	p := profile(t, st)
	if a == nil || !slices.Equal(*a, []string{"plans", "misc"}) || b == nil || !slices.Equal(*b, []string{"trip"}) || p.ConversationGroups[0].Tag != "plans" || p.ConversationTagFilters[0] != "plans" {
		t.Fatalf("rename: %v, %v; profile=%+v", a, b, p.ConversationGroups)
	}
}
func TestConversationGroupsAtomicRoutesCommitSettingsAndTags(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	const groups = `[{"tag":"planning","color":"blue"},{"tag":"trip","color":"pink"}]`
	new(g.Trace).Edit(t, s, "PUT", g.Groups, `{"conversation_groups":`+groups+`,"expected_conversation_groups":`+g.Planning+`}`, 200, true)
	for _, r := range []struct {
		id, group string
		changed   bool
	}{{g.Other, "planning", false}, {g.Other, "trip", true}, {g.Main, "trip", true}} {
		new(g.Trace).Edit(t, s, "PUT", g.Root+"/conversations/"+r.id+"/group", `{"group":"`+r.group+`","expected_conversation_groups":`+groups+`}`, 200, r.changed)
	}
	new(g.Trace).Do(t, s, "POST", g.Root+"/conversations/"+g.Other+"/archive", "", 200)
	new(g.Trace).Edit(t, s, "POST", g.Rename, `{"from":"trip","to":"travel","expected_conversation_groups":`+groups+`}`, 200, true)
	p, b := profile(t, st), book(t, st)
	if !slices.Equal(p.ConversationGroups, []w.ConversationGroup{{Tag: "planning", Color: "blue"}, {Tag: "travel", Color: "pink"}}) || !slices.Equal(p.ConversationTagFilters, []string{"planning", "travel"}) {
		t.Fatalf("rename: %v %v", p.ConversationGroups, p.ConversationTagFilters)
	}
	for id, ordinary := range map[string]string{g.Main: "misc", g.Other: "keep"} {
		r := b[id]
		if r == nil || !slices.Equal(r.Tags, []string{ordinary, "travel"}) || r.MachineID != "mac" || r.By != "user" {
			t.Fatalf("renamed member %s: %+v", id, r)
		}
	}
}
func TestConversationGroupsAtomicMoveAndCreate(t *testing.T) {
	for _, which := range []string{"success", "profile", "tags", "failure"} {
		t.Run(which, func(t *testing.T) {
			st := new(g.Store)
			s := atomicManager(t, st)
			g.RaceMove(t, st, s, which)
			if which == "success" {
				g.WantTrip(t, st, "mac")
			}
		})
	}
}
func TestConversationGroupsAtomicNoOpAndRefusals(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	v, _ := json.Marshal(map[string]any{"tags": g.FullTags})
	new(g.Trace).Edit(t, s, "PUT", g.Tags, string(v), 200, true)
	before := g.Pair(t, st)
	for _, e := range g.NoOpAndInvalid() {
		e.Refused(t, s)
	}
	if before != g.Pair(t, st) {
		t.Fatal("refusal changed saved rows or revisions")
	}
	new(g.Trace).Edit(t, s, "PUT", g.Groups, g.Clear, 200, true)
	new(g.Trace).Edit(t, s, "PUT", g.Groups, `{"expected_conversation_groups":[],"conversation_groups":[]}`, 200, false)
	if got := profile(t, st).ConversationGroups; got == nil || len(got) != 0 {
		t.Fatalf("saved empty groups = %#v", got)
	}
}
func TestConversationGroupsFirstCreate(t *testing.T) {
	st := new(g.Store) // no saved profile, filters, or group list
	n := g.Inventory("mac")
	s := manager(st, n, n.Fleet())
	read := new(g.Trace).Do(t, s, http.MethodGet, g.Root, "", http.StatusOK)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(read.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	groups, capable := fields["conversation_groups"], fields["conversation_groups_conditional"]
	t.Logf("GET %s: %d conversation_groups=%s conversation_groups_conditional=%s", g.Root, read.Code, groups, capable)
	if string(capable) != "true" || string(groups) != "[]" {
		t.Error("an empty capable manager must return a usable first-write snapshot")
	}
	const list = `"conversation_groups":` + g.Planning
	for _, expected := range []string{"", `,"expected_conversation_groups":null`} {
		body := `{` + list + expected + `}`
		p := new(g.Trace)
		refused := p.Do(t, s, http.MethodPut, g.Groups, body, http.StatusBadRequest)
		p.WantCAS(t, 0, nil)
		t.Logf("PUT %s %s: %d %s; CAS calls=%d", g.Groups, body, refused.Code, refused.Body, p.Calls)
	}
	if rev, found, err := st.SettingWithRevision(t.Context(), settings.ProfileKey, new(json.RawMessage)); err != nil || found || rev != 0 {
		t.Fatalf("read or refused first write materialized a profile: found=%v rev=%d err=%v", found, rev, err)
	}
	body := `{` + list + `,"expected_conversation_groups":[]}`
	p := new(g.Trace)
	out := p.Do(t, s, http.MethodPut, g.Groups, body, http.StatusOK)
	var answer w.ConversationGroupAnswer
	saved := profile(t, st).ConversationGroups
	if err := json.Unmarshal(out.Body.Bytes(), &answer); err != nil || !answer.OK || !answer.Changed || p.Calls != 1 || g.JSON(t, saved) != g.Planning || !slices.Equal(view(t, s, "").Groups, saved) {
		t.Fatalf("first create: response=%s CAS calls=%d saved=%v", out.Body, p.Calls, saved)
	}
	t.Logf("PUT %s %s: %d %s; CAS calls=%d saved=%s", g.Groups, body, out.Code, out.Body, p.Calls, g.JSON(t, saved))
}

func TestConversationGroupsAtomicExpectedSnapshot(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	new(g.Trace).Edit(t, s, "PUT", g.Groups, g.Clear, 200, true)
	before := g.Pair(t, st)
	for _, e := range g.AfterExplicitEmpty() {
		e.Refused(t, s)
	}
	if before != g.Pair(t, st) {
		t.Fatal("refusal rewrote group state")
	}
	new(g.Trace).Edit(t, s, "PUT", g.Move, `{"group":"trip","expected_conversation_groups":[]}`, 200, true)
	if !slices.Equal(profile(t, st).ConversationGroups, []w.ConversationGroup{{Tag: "trip", Color: "blue"}}) || !slices.Equal(book(t, st)[g.Other].Tags, []string{"planning", "keep", "trip"}) {
		t.Fatal("empty saved list must not project the old filters")
	}
}
func TestConversationGroupsAtomicUsesCapturedMachine(t *testing.T) {
	for _, path := range []string{"tags", "group"} {
		t.Run(path, func(t *testing.T) {
			st := new(g.Store)
			s := atomicManager(t, st)
			p := profile(t, st)
			p.MainMachineID = "other-machine"
			g.Put(t, st, settings.ProfileKey, p)
			body := g.Trip
			if path == "tags" {
				body = `{"tags":["new"]}`
			}
			new(g.Trace).Edit(t, s, "PUT", g.Root+"/conversations/"+g.Main+"/"+path, body, 200, true)
			if rec := book(t, st)[g.Main]; rec == nil || rec.MachineID != p.MainMachineID {
				t.Fatalf("stale target: %+v", rec)
			}
			if rev, ok, err := st.SettingWithRevision(t.Context(), db.ConversationDeletionsKey, new(json.RawMessage)); err != nil || ok || rev != 0 {
				t.Fatalf("checking absent deletion ledger created a row: %v %d %v", ok, rev, err)
			}
		})
	}
}
func TestConversationGroupsAtomicRejectProfileEcho(t *testing.T) {
	st := new(g.Store)
	winner := atomicManager(t, st)
	other := manager(st, g.Inventory("mac", g.Main, g.Other), nil)
	old := view(t, other, "").Groups
	raw, _ := json.Marshal(old)
	if len(old) != 1 {
		t.Fatalf("second manager did not read the old groups: %s", raw)
	}
	new(g.Trace).Edit(t, winner, "PUT", g.Move, g.Trip, 200, true)
	before := g.Pair(t, st)
	g.ProfileEchoes(t, other, string(raw))
	if before != g.Pair(t, st) {
		t.Fatal("rejected echo changed durable rows")
	}
	new(g.Trace).Do(t, other, "PATCH", g.Root, `{"notes":"new note"}`, 200)
	p := profile(t, st)
	if p.Notes == nil || *p.Notes != "new note" || len(p.ConversationGroups) != 2 || p.ConversationGroups[1].Tag != "trip" || g.Pair(t, st)[1] != before[1] {
		t.Fatal("unrelated profile edit lost winning groups or changed member tags")
	}
}
func TestConversationGroupsUnrelatedProfileEditDoesNotFreezeFilters(t *testing.T) {
	for _, tc := range []struct {
		name  string
		empty bool
	}{{"missing saved list", false}, {"explicit empty list", true}} {
		t.Run(tc.name, func(t *testing.T) {
			st := new(g.Store)
			row := map[string]any{"machine_id": "mac", "main": g.Main, "conversation_tag_filters": []string{"planning"}}
			want := []w.ConversationGroup{{Tag: "planning", Color: "blue"}}
			if tc.empty {
				row["conversation_groups"] = []w.ConversationGroup{}
				want = []w.ConversationGroup{}
			}
			g.Put(t, st, settings.ProfileKey, row)
			n := g.Inventory("mac", g.Main, g.Other)
			s := manager(st, n, n.Fleet())
			if groups := view(t, s, "").Groups; !slices.Equal(groups, want) {
				t.Fatalf("initial effective groups=%v, want %v", groups, want)
			}
			new(g.Trace).Do(t, s, "PATCH", g.Root, `{"notes":"ordinary edit"}`, 200)
			p := profile(t, st)
			if p.Notes == nil || *p.Notes != "ordinary edit" || len(p.ConversationGroups) != 0 || (p.ConversationGroups != nil) != tc.empty || !slices.Equal(p.ConversationTagFilters, []string{"planning"}) {
				t.Fatalf("ordinary edit changed the saved group state: groups=%#v, filters=%v", p.ConversationGroups, p.ConversationTagFilters)
			}
			if groups := view(t, s, "").Groups; !slices.Equal(groups, want) {
				t.Fatalf("effective groups after PATCH=%v, want %v", groups, want)
			}
		})
	}
}
func TestConversationGroupsAtomicManagerCapability(t *testing.T) {
	for _, capable := range []bool{true, false} {
		st := assistant.Store(new(platformtest.MemStore))
		if capable {
			st = new(g.Store)
		}
		s := atomicManager(t, st)
		v := view(t, s, "")
		if v.Manager != w.AssistantID || v.Conditional == nil || *v.Conditional != capable {
			t.Fatalf("manager=%q capability=%v; want %v", v.Manager, v.Conditional, capable)
		}
		if !capable {
			checkRows := g.UnchangedRows(t, st)
			for _, e := range g.BatchOnly() {
				e.Refused(t, s)
			}
			checkRows()
		}
	}
}
func TestConversationGroupsAtomicRejectPhysicalAliasTombstone(t *testing.T) {
	st := new(g.Store)
	g.Seed(t, st, "mac")
	n := g.Inventory("mac", g.Main, g.Other)
	s := manager(st, n, n.Fleet("mac", "old-mac"))
	g.Tombstone(t, st, "old-mac")
	before := g.Pair(t, st)
	new(g.Trace).Edit(t, s, "PUT", g.Move, g.Trip, 410, false)
	if before != g.Pair(t, st) {
		t.Fatal("alias-tombstone refusal changed durable state")
	}
}
func TestConversationGroupsAtomicRejectDeletionAfterCapturedRead(t *testing.T) {
	for _, tags := range []bool{true, false} {
		st := new(g.Store)
		s := atomicManager(t, st)
		g.DeletionWins(t, st, s, "mac", tags)
	}
}
func TestConversationGroupsAtomicDeleteCleanupRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sibling bool
	}{{"sibling edit", true}, {"save failure", false}} {
		t.Run(tc.name, func(t *testing.T) {
			st := new(g.Store)
			other := atomicManager(t, st)
			n := g.Inventory("mac", g.Main, g.Other)
			deleting := manager(st, n, n.Fleet())
			attempt := g.FailCleanup(t, st, deleting, other, "mac", tc.sibling)
			attempt.Retry(t, st, deleting)
			tags := view(t, deleting, "").row(t, g.Main).Tags
			want := []string{"planning", "misc"}
			if tc.sibling {
				want = []string{"on another device"}
			}
			if tags == nil || !slices.Equal(*tags, want) {
				t.Fatalf("DELETE retry did not keep the sibling's visible tags: %v", tags)
			}
		})
	}
}

func TestConversationGroupsAtomicRejectExistingTombstone(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	g.Tombstone(t, st, "mac")
	before := g.Pair(t, st)
	for _, e := range g.Tombstoned() {
		e.Refused(t, s)
	}
	if before != g.Pair(t, st) {
		t.Fatal("tombstone refusal changed a group row")
	}
}

// Organize chats saves a whole plan in one write, and its Undo is the same write back (#32854).
func TestConversationGroupsApplyPlanAndUndo(t *testing.T) {
	st := new(g.Store)
	s := atomicManager(t, st)
	const apply = g.Groups + "/apply"
	const both = `[{"tag":"planning","color":"blue"},{"tag":"trip","color":"pink"}]`
	new(g.Trace).Edit(t, s, "POST", apply, `{"expected_conversation_groups":`+g.Planning+`,"conversation_groups":`+both+`,"moves":[{"conversation_id":"`+g.Main+`","group":"trip"}]}`, 200, true)
	p, b := profile(t, st), book(t, st)
	if !slices.Equal(p.ConversationGroups, []w.ConversationGroup{{Tag: "planning", Color: "blue"}, {Tag: "trip", Color: "pink"}}) ||
		!slices.Equal(b[g.Main].Tags, []string{"misc", "trip"}) || !slices.Equal(b[g.Other].Tags, []string{"planning", "keep"}) {
		t.Fatalf("applied: %v; main %v, other %v", p.ConversationGroups, b[g.Main].Tags, b[g.Other].Tags)
	}
	// The same plan again changes nothing; a group the plan does not list is refused before anything changes.
	new(g.Trace).Edit(t, s, "POST", apply, `{"expected_conversation_groups":`+both+`,"conversation_groups":`+both+`,"moves":[{"conversation_id":"`+g.Main+`","group":"trip"}]}`, 200, false)
	new(g.Trace).Do(t, s, "POST", apply, `{"expected_conversation_groups":`+both+`,"conversation_groups":`+g.Planning+`,"moves":[{"conversation_id":"`+g.Other+`","group":"trip"}]}`, http.StatusNotFound)
	// Undo: the list from before, and the chat back in its group; the dropped group's tag leaves the chat too.
	undo := `{"expected_conversation_groups":` + both + `,"conversation_groups":` + g.Planning + `,"moves":[{"conversation_id":"` + g.Main + `","group":"planning"}]}`
	new(g.Trace).Edit(t, s, "POST", apply, undo, 200, true)
	p, b = profile(t, st), book(t, st)
	if !slices.Equal(p.ConversationGroups, []w.ConversationGroup{{Tag: "planning", Color: "blue"}}) || !slices.Equal(b[g.Main].Tags, []string{"misc", "planning"}) {
		t.Fatalf("undone: %v; main %v", p.ConversationGroups, b[g.Main].Tags)
	}
	// A second Undo meets a list that is no longer the one it expects.
	new(g.Trace).Do(t, s, "POST", apply, undo, http.StatusConflict)
}
