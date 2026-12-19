package kb

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

//persona:layer testkit

func blockReplayFile(t *testing.T, path string) func() {
	t.Helper()
	backup := path + ".saved"
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(backup, path); err != nil {
			t.Fatal(err)
		}
	}
}

func assertReplayFileBlocked(t *testing.T, store *Store, opID, path string, err error) {
	t.Helper()
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != path {
		t.Fatalf("expected file error for %s, got %v", path, err)
	}
	var receipt opReplayEntry
	if found, err := readRegularJSONStrict(store.replayPath(opID), &receipt); err != nil || !found || receipt.Completed {
		t.Fatalf("interrupted operation was not pending: %t, %+v, %v", found, receipt, err)
	}
}

func assertReplayStep(t *testing.T, path, opID, step string, want bool) {
	t.Helper()
	var fields map[string]json.RawMessage
	if found, err := readRegularJSONStrict(path, &fields); err != nil || !found {
		t.Fatalf("read replay metadata %s: %t, %v", path, found, err)
	}
	applied, err := (replayMetadataEdit{opID: opID, step: step}).applied(fields)
	if err != nil || applied != want {
		t.Fatalf("replay step %s on %s = %t, %v; want %t", step, path, applied, err, want)
	}
}

func reopenReplayStore(t *testing.T, engine *Engine) {
	t.Helper()
	store, err := NewStore(engine.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	engine.Store = store
}

func TestKBUpdateReplayCompletesPartialChatProjectLinks(t *testing.T) {
	engine := testEngine(t, nil)
	store := engine.Store
	for _, slug := range []string{"first", "second"} {
		if err := store.PutProject(&Project{Slug: slug}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutChat(&Chat{ID: "source", Name: "Source"}); err != nil {
		t.Fatal(err)
	}
	const opID = "partial-chat-links"
	update := UserUpdate{OpID: opID, Update: Update{Projects: []string{"first", "second"}}}
	blocked := store.entityPath(KindProject, "second")
	restore := blockReplayFile(t, blocked)
	_, err := engine.ApplyUser(KindChat, "source", update)
	assertReplayFileBlocked(t, store, opID, blocked, err)
	restore()
	firstPath := store.entityPath(KindProject, "first")
	assertReplayStep(t, firstPath, opID, replayLink, true)
	assertReplayStep(t, blocked, opID, replayLink, false)
	assertReplayStep(t, store.entityPath(KindChat, "source"), opID, replayPrimary, false)

	reopenReplayStore(t, engine)
	if _, err := engine.Apply(KindProject, "first", Update{RemoveChats: []string{"source"}, Note: "Later edit"}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyUser(KindChat, "source", update); err != nil {
		t.Fatal(err)
	}
	first, _ := engine.Store.Project("first")
	second, _ := engine.Store.Project("second")
	chat, _ := engine.Store.Chat("source")
	if first.Note != "Later edit" || len(first.Chats) != 0 || !slices.Equal(second.Chats, []string{"source"}) ||
		!slices.Equal(chat.Projects, []string{"second"}) {
		t.Fatalf("recovery changed an applied step or left an incomplete link: %v, %v, %v", first.Chats, second.Chats, chat.Projects)
	}
	assertReplayStep(t, blocked, opID, replayLink, true)
}

func TestKBUpdateReplayCompletesClaimsAfterPrimary(t *testing.T) {
	engine := testEngine(t, nil)
	store := engine.Store
	if err := store.PutProject(&Project{Slug: "source"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		chat := &Chat{ID: id}
		chat.Provenance = map[string]Provenance{"projects": {By: "original"}}
		if err := store.PutChat(chat); err != nil {
			t.Fatal(err)
		}
	}
	blocked := store.entityPath(KindChat, "second")
	var restore func()
	store.changed = func(change Change) {
		if restore == nil && change.Kind == KindProject && change.ID == "source" && change.What == "metadata" {
			restore = blockReplayFile(t, blocked)
		}
	}
	const opID = "partial-project-claims"
	update := UserUpdate{OpID: opID, Update: Update{
		Chats: []string{"first", "second"}, Summary: "Original summary", Log: "Original log",
	}}
	_, err := engine.ApplyUser(KindProject, "source", update)
	assertReplayFileBlocked(t, store, opID, blocked, err)
	restore()
	assertReplayStep(t, store.entityPath(KindProject, "source"), opID, replayPrimary, true)
	assertReplayStep(t, store.entityPath(KindChat, "first"), opID, replayClaim, true)
	assertReplayStep(t, blocked, opID, replayClaim, false)

	reopenReplayStore(t, engine)
	if _, err := engine.Apply(KindProject, "source", Update{RemoveChats: []string{"first"}, Summary: "Later summary", Log: "Later log"}); err != nil {
		t.Fatal(err)
	}
	if err := engine.Store.editTagging(KindChat, "first", func(tagging *Tagging) bool {
		tagging.Provenance = map[string]Provenance{"projects": {By: "later"}}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyUser(KindProject, "source", update); err != nil {
		t.Fatal(err)
	}
	first, _ := engine.Store.Chat("first")
	second, _ := engine.Store.Chat("second")
	if len(first.Projects) != 0 || first.Provenance["projects"].By != "later" || len(second.Provenance) != 0 {
		t.Fatalf("claim recovery failed: first=%+v; second=%+v", first, second)
	}
	if entries := engine.Store.Log("source", 10); len(entries) != 2 || !strings.Contains(entries[0], update.Log) ||
		!strings.Contains(entries[1], "Later log") || strings.TrimSpace(engine.Store.Summary(KindProject, "source")) != "Later summary" {
		t.Fatalf("replay rewrote primary files: %v", entries)
	}
	assertReplayStep(t, blocked, opID, replayClaim, true)
}

func TestKBUpdateReplayPreservesProfileAndDistinctLinkSteps(t *testing.T) {
	engine := testEngine(t, nil)
	store := engine.Store
	if err := store.PutPerson(&Person{ID: "source", Name: "Source"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"both", "blocked"} {
		if err := store.PutChat(&Chat{ID: id, People: []string{"source"}}); err != nil {
			t.Fatal(err)
		}
	}
	const opID = "person-profile-and-links"
	update := UserUpdate{OpID: opID, Update: Update{
		Profile: sampleProfile("Original profile"), Chats: []string{"both"}, RemoveChats: []string{"both", "blocked"},
	}}
	blocked := store.entityPath(KindChat, "blocked")
	restore := blockReplayFile(t, blocked)
	_, err := engine.ApplyUser(KindPerson, "source", update)
	assertReplayFileBlocked(t, store, opID, blocked, err)
	restore()
	profilePath := store.path(KindPerson, "source", profilesFile)
	assertReplayStep(t, profilePath, opID, replayProfile, true)
	chatPath := store.entityPath(KindChat, "both")
	assertReplayStep(t, chatPath, opID, replayLink, true)
	assertReplayStep(t, chatPath, opID, replayUnlink, true)

	reopenReplayStore(t, engine)
	if _, err := engine.Apply(KindPerson, "source", Update{Profile: sampleProfile("Later profile"), Chats: []string{"both"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyUser(KindPerson, "source", update); err != nil {
		t.Fatal(err)
	}
	both, _ := engine.Store.Chat("both")
	other, _ := engine.Store.Chat("blocked")
	person, _ := engine.Store.Person("source")
	detail, err := engine.Get(KindPerson, "source", 0)
	if err != nil || !slices.Equal(both.People, []string{"source"}) || len(other.People) != 0 ||
		!slices.Equal(person.Chats, []string{"both"}) ||
		!strings.Contains(detail.Summary, "Later profile") || strings.Contains(detail.Summary, "Original profile") {
		t.Fatalf("profile or reverse links reverted: both=%+v other=%+v detail=%+v err=%v", both, other, detail, err)
	}
	raw, err := json.Marshal(detail)
	if err != nil || bytes.Contains(raw, []byte(replayMetadataKey)) {
		t.Fatalf("internal metadata leaked into detail: %s, %v", raw, err)
	}
	assertReplayStep(t, profilePath, opID, replayProfile, true)
	assertReplayStep(t, blocked, opID, replayUnlink, true)
}

func TestKBUpdateReplayMetadataSurvivesOrdinaryProjectWrites(t *testing.T) {
	engine := testEngine(t, nil)
	store := engine.Store
	if err := store.PutChat(&Chat{ID: "related", Name: "Related"}); err != nil {
		t.Fatal(err)
	}
	const opID = "project-private-metadata"
	if _, err := engine.ApplyUser(KindProject, "source", UserUpdate{OpID: opID, Update: Update{Chats: []string{"related"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.ApplyUser(KindProject, "source", UserUpdate{Milestone: &MilestoneEdit{Title: new("Ordinary milestone")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(KindProject, "source", Update{Summary: "Ordinary summary"}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(KindChat, "related", Update{Name: "Ordinary name"}); err != nil {
		t.Fatal(err)
	}
	assertReplayStep(t, store.entityPath(KindProject, "source"), opID, replayPrimary, true)
	assertReplayStep(t, store.entityPath(KindChat, "related"), opID, replayLink, true)
	assertReplayStep(t, store.entityPath(KindChat, "related"), opID, replayClaim, true)
	for kind, id := range map[string]string{KindProject: "source", KindChat: "related"} {
		detail, err := engine.Get(kind, id, 0)
		if err != nil || bytes.Contains(detail.Meta, []byte(replayMetadataKey)) {
			t.Fatalf("internal replay metadata exposed for %s/%s: %+v, %v", kind, id, detail, err)
		}
	}
}

func TestKBUpdateReplayRepairsPersonSummaryAfterPrimary(t *testing.T) {
	for _, laterEdit := range []bool{false, true} {
		name := "complete interrupted summary"
		if laterEdit {
			name = "render latest profile on replay"
		}
		t.Run(name, func(t *testing.T) {
			engine := testEngine(t, nil)
			store := engine.Store
			const id, opID = "source", "person-summary-operation"
			if err := store.PutPerson(&Person{ID: id, Name: "Source", Note: "Initial note"}); err != nil {
				t.Fatal(err)
			}
			if err := engine.writePersonSummary(id); err != nil {
				t.Fatal(err)
			}
			path := store.path(KindPerson, id, "summary.md")
			restore := blockReplayFile(t, path)
			if _, err := engine.Apply(KindPerson, id, Update{Note: "Ordinary update with blocked summary"}); !isReplayIOError(err) {
				t.Fatalf("ordinary person update swallowed summary error: %v", err)
			}
			update := UserUpdate{OpID: opID, Update: Update{Note: "Keyed note", Profile: sampleProfile("Keyed profile")}}
			_, err := engine.ApplyUser(KindPerson, id, update)
			assertReplayFileBlocked(t, store, opID, path, err)
			assertReplayStep(t, store.entityPath(KindPerson, id), opID, replayPrimary, true)
			assertReplayStep(t, store.path(KindPerson, id, profilesFile), opID, replayProfile, true)
			restore()

			reopenReplayStore(t, engine)
			wantNote, wantProfile := "Keyed note", "Keyed profile"
			if laterEdit {
				wantNote, wantProfile = "Later note", "Later profile"
				restore := blockReplayFile(t, path)
				if _, err := engine.Apply(KindPerson, id, Update{Note: wantNote, Profile: sampleProfile(wantProfile)}); !isReplayIOError(err) {
					t.Fatalf("ordinary profile update swallowed summary error: %v", err)
				}
				restore()
			}
			if got, err := engine.ApplyUser(KindPerson, id, update); got != id || err != nil {
				t.Fatalf("resume person update = %q, %v", got, err)
			}
			summary := engine.Store.Summary(KindPerson, id)
			if !strings.Contains(summary, wantNote) || !strings.Contains(summary, wantProfile) ||
				(laterEdit && strings.Contains(summary, "Keyed profile")) {
				t.Fatalf("recovery did not render current person and profile: %s", summary)
			}
			var receipt opReplayEntry
			if exists, err := readRegularJSONStrict(store.replayPath(opID), &receipt); err != nil || !exists || !receipt.Completed || receipt.Error != "" {
				t.Fatalf("recovered person receipt: %t %+v %v", exists, receipt, err)
			}
		})
	}
}

func TestKBUpdateUnlinkReturnsPersonSummaryError(t *testing.T) {
	for _, kind := range []string{KindProject, KindChat} {
		t.Run(kind, func(t *testing.T) {
			engine := testEngine(t, nil)
			store := engine.Store
			const id, personID = "source", "member"
			if kind == KindChat {
				if err := store.PutChat(&Chat{ID: id, Name: "Source"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.PutPerson(&Person{ID: personID, Name: "Member"}); err != nil {
				t.Fatal(err)
			}
			if _, err := engine.Apply(kind, id, Update{People: []string{personID}}); err != nil {
				t.Fatal(err)
			}
			if err := engine.writePersonSummary(personID); err != nil {
				t.Fatal(err)
			}
			path := store.path(KindPerson, personID, "summary.md")
			restore := blockReplayFile(t, path)
			remove := Update{RemovePeople: []string{personID}}
			var pathErr *fs.PathError
			if _, err := engine.Apply(kind, id, remove); !errors.As(err, &pathErr) || pathErr.Path != path {
				t.Fatalf("unlink should surface the summary write failure for %s: %v", path, err)
			}
			restore()
			if _, err := engine.Apply(kind, id, remove); err != nil {
				t.Fatal(err)
			}
			if text := store.Summary(KindPerson, personID); strings.Contains(text, kind+"/"+id) {
				t.Fatalf("unlink retry left a stale summary: %q", text)
			}
		})
	}
}

func TestKBUpdateReplayGuardsProjectSummaryBetweenFileWrites(t *testing.T) {
	for _, later := range []string{"", "Newer summary", "Initial summary"} {
		t.Run("later="+later, func(t *testing.T) {
			engine := testEngine(t, nil)
			store := engine.Store
			const id, opID = "source", "project-summary-operation"
			if _, err := engine.Apply(KindProject, id, Update{Summary: "Initial summary"}); err != nil {
				t.Fatal(err)
			}
			summary := store.path(KindProject, id, "summary.md")
			initialInfo, err := os.Stat(summary)
			if err != nil {
				t.Fatal(err)
			}
			initialFile := summary + ".initial"
			if later == "Initial summary" {
				if err := os.Link(summary, initialFile); err != nil {
					t.Fatal(err)
				}
			}
			meta := store.entityPath(KindProject, id)
			update := UserUpdate{OpID: opID, Update: Update{Summary: "Keyed summary", Note: "Keyed note"}}
			payload, err := replayPayload(KindProject, id, update)
			if err != nil {
				t.Fatal(err)
			}
			target, err := engine.bindReplayProject(id, update)
			if err != nil {
				t.Fatal(err)
			}
			receipt := opReplayEntry{Version: opReplayVersion, Payload: payload, ProjectTarget: target}
			if err := store.saveInitialReplay(store.replayPath(opID), KindProject, id, update.Summary, &receipt); err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if _, err := readRegularJSONStrict(meta, &fields); err != nil {
				t.Fatal(err)
			}
			replay := replayMetadataEdit{opID: opID, step: replayPrimary, summary: update.Summary, receipt: &receipt}
			if written, err := store.prepareReplayMetadata(KindProject, id, replay, fields); err != nil || !written {
				t.Fatalf("write summary step before metadata: %t %v", written, err)
			}
			restore := blockReplayFile(t, meta)
			if err := writeJSON(meta, fields); !isReplayIOError(err) {
				t.Fatalf("expected interrupted metadata commit, got %v", err)
			}
			restore()
			assertReplayStep(t, meta, opID, replayPrimary, false)
			if got := store.Summary(KindProject, id); strings.TrimSpace(got) != update.Summary {
				t.Fatalf("summary did not reach disk before interruption: %q", got)
			}

			reopenReplayStore(t, engine)
			wantSummary := update.Summary
			var laterCoverage projectFieldRecord
			if later != "" {
				wantSummary = later
				if _, err := engine.Apply(KindProject, id, Update{Summary: later}); err != nil {
					t.Fatal(err)
				}
				if later == "Initial summary" {
					// Simulate an equal filesystem clock tick using the untouched original inode.
					if err := os.Rename(initialFile, summary); err != nil {
						t.Fatal(err)
					}
					if info, err := os.Stat(summary); err != nil || !info.ModTime().Equal(initialInfo.ModTime()) {
						t.Fatalf("summary should have its original timestamp: %v, %v", info, err)
					}
				}
				project, _ := engine.Store.Project(id)
				laterCoverage = project.FieldCoverage["summary"]
			}
			if got, err := engine.ApplyUser(KindProject, id, update); got != id || err != nil {
				t.Fatalf("resume project update = %q, %v", got, err)
			}
			if got := engine.Store.Summary(KindProject, id); strings.TrimSpace(got) != wantSummary {
				t.Fatalf("replay overwrote summary: got %q, want %q", got, wantSummary)
			}
			project, _ := engine.Store.Project(id)
			coverage := project.FieldCoverage["summary"]
			if project.Note != update.Note || coverage.ValueHash != evidenceHash([]byte(wantSummary+"\n")) ||
				later != "" && !reflect.DeepEqual(coverage, laterCoverage) {
				t.Fatalf("replay lost newer coverage or failed to finish other metadata: %+v", project)
			}
			assertReplayStep(t, meta, opID, replayPrimary, true)
			if _, err := readRegularJSONStrict(store.replayPath(opID), &receipt); err != nil || !receipt.Completed || receipt.Error != "" {
				t.Fatalf("recovered project receipt: %+v %v", receipt, err)
			}
		})
	}
}

func TestKBUpdateReplayPreservesSummaryWithLegacyReceipt(t *testing.T) {
	for _, hadIntent := range []bool{false, true} {
		name := "without intent"
		if hadIntent {
			name = "without generation"
		}
		t.Run(name, func(t *testing.T) {
			engine := testEngine(t, nil)
			store := engine.Store
			const id, opID, newer = "source", "legacy-summary-operation", "Newer summary"
			if _, err := engine.Apply(KindProject, id, Update{Summary: newer}); err != nil {
				t.Fatal(err)
			}
			update := UserUpdate{OpID: opID, Update: Update{Summary: "Older summary", Note: "Finish pending metadata"}}
			payload, err := replayPayload(KindProject, id, update)
			if err != nil {
				t.Fatal(err)
			}
			target, err := engine.bindReplayProject(id, update)
			if err != nil {
				t.Fatal(err)
			}
			receipt := opReplayEntry{Version: opReplayVersionWithBindings, Payload: payload, ProjectTarget: target}
			if hadIntent {
				receipt.Summary = &replaySummaryIntent{BeforeHash: evidenceHash([]byte("Original summary\n")), TargetHash: evidenceHash([]byte(update.Summary + "\n"))}
			}
			if err := saveOpReplay(store.replayPath(opID), receipt); err != nil {
				t.Fatal(err)
			}
			before, _ := store.Project(id)
			reopenReplayStore(t, engine)
			for range 2 {
				if got, err := engine.ApplyUser(KindProject, id, update); got != id || err != nil {
					t.Fatalf("resume legacy project update = %q, %v", got, err)
				}
			}
			after, _ := engine.Store.Project(id)
			if actual := engine.Store.Summary(KindProject, id); strings.TrimSpace(actual) != newer ||
				after.Note != update.Note || !reflect.DeepEqual(before.FieldCoverage["summary"], after.FieldCoverage["summary"]) {
				t.Fatalf("legacy replay changed the newer summary: %q, %+v", actual, after)
			}
			if found, err := readRegularJSONStrict(store.replayPath(opID), &receipt); err != nil || !found || !receipt.Completed || receipt.Error != "" {
				t.Fatalf("legacy receipt did not seal successfully: %+v, %v", receipt, err)
			}
		})
	}
}
