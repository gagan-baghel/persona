package kb

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

//persona:layer testkit

func TestKBUpdateOpIDReplayProjectLog(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	op := "op-1"
	u := UserUpdate{OpID: op, Update: Update{Name: "启动", Log: "定了周五灰度", Source: "内部群"}}
	id1, err := e.ApplyUser(KindProject, "launch", u)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := e.ApplyUser(KindProject, "launch", u)
	if err != nil {
		t.Fatal(err)
	}
	if id1 != id2 {
		t.Fatalf("replay should return original id; got %q vs %q", id1, id2)
	}
	log := st.Log(id1, 100)
	count := 0
	for _, line := range log {
		if strings.Contains(line, "定了周五灰度") && strings.Contains(line, "内部群") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("timeline line should appear exactly once after replay; got %d (log=%q)", count, log)
	}
}

func TestKBUpdateOpIDReplayConcurrency(t *testing.T) {
	e := testEngine(t, nil)
	N := 20
	type result struct {
		id  string
		err error
	}
	ch := make(chan result, N)
	u := UserUpdate{OpID: "op-conc", Update: Update{Name: "并发灰度", Log: "并发写一次", Source: "owner"}}
	for i := 0; i < N; i++ {
		go func() {
			id, err := e.ApplyUser(KindProject, "concurrent-launch", u)
			ch <- result{id, err}
		}()
	}
	var ids []string
	for i := 0; i < N; i++ {
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		ids = append(ids, r.id)
	}
	for i := 1; i < N; i++ {
		if ids[i] != ids[0] {
			t.Fatalf("all goroutines must receive the same id; %d-th=%q != %q", i, ids[i], ids[0])
		}
	}
	if log := e.Store.Log(ids[0], 100); len(log) != 1 {
		t.Fatalf("concurrent duplicate timeline entries: %q", log)
	}
}

func TestKBUpdateOpIDSameKeyDifferentPayloadRefuses(t *testing.T) {
	e := testEngine(t, nil)
	op := "op-conflict"
	_, err := e.ApplyUser(KindProject, "a", UserUpdate{OpID: op, Update: Update{Name: "A", Log: "first", Source: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.ApplyUser(KindProject, "a", UserUpdate{OpID: op, Update: Update{Name: "A", Log: "second", Source: "x"}})
	if err != ErrReplayPayloadConflict {
		t.Fatalf("expected ErrReplayPayloadConflict, got %v", err)
	}
}

func TestKBUpdateOpIDReplayErrorReturnsOriginalError(t *testing.T) {
	e := testEngine(t, nil)
	missingPerson := UserUpdate{OpID: "op-err-person", Update: Update{Name: "never-existed"}}
	_, firstPersonErr := e.ApplyUser(KindPerson, "somebody", missingPerson)
	if !errors.Is(firstPersonErr, ErrNotFound) {
		t.Fatalf("first update: expected not found, got %v", firstPersonErr)
	}
	badParent := UserUpdate{OpID: "op-err-parent", Parent: new("absent-parent")}
	_, firstParentErr := e.ApplyUser(KindProject, "project", badParent)
	var firstTreeErr *TreeError
	if !errors.As(firstParentErr, &firstTreeErr) || firstTreeErr.Code != CodeParentNotFound {
		t.Fatalf("first parent update: expected missing parent, got %v", firstParentErr)
	}
	store, err := NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	e.Store = store
	_, replayPersonErr := e.ApplyUser(KindPerson, "somebody", missingPerson)
	if !errors.Is(replayPersonErr, ErrNotFound) || replayPersonErr.Error() != firstPersonErr.Error() {
		t.Fatalf("replayed person error = %v, want %v with ErrNotFound", replayPersonErr, firstPersonErr)
	}
	_, replayParentErr := e.ApplyUser(KindProject, "project", badParent)
	var replayTreeErr *TreeError
	if !errors.As(replayParentErr, &replayTreeErr) || *replayTreeErr != *firstTreeErr {
		t.Fatalf("replayed parent error = %v, want %+v as TreeError", replayParentErr, firstTreeErr)
	}
}

func TestKBUpdateCreatesMissingPersonRequiresCanonicalIDPlusStableIdentity(t *testing.T) {
	e := testEngine(t, nil)
	e.HandleKey = []byte("secret")
	st := e.Store
	create := true
	if _, err := e.ApplyUser(KindPerson, "canonical-user", UserUpdate{Create: &create, Update: Update{Name: "Canonical"}}); err != ErrPersonIdentityMissing {
		t.Fatalf("canonical-only: expected ErrPersonIdentityMissing, got %v", err)
	}
	uFuzzy := UserUpdate{Create: &create, StableIdentity: []Handle{{Kind: HandleEmail, Value: "fuzzy@example.com"}}, Update: Update{Name: "Fuzzy"}}
	if _, err := e.ApplyUser(KindPerson, "fuzzy id with spaces", uFuzzy); err != ErrFuzzyRefused {
		t.Fatalf("fuzzy id: expected ErrFuzzyRefused, got %v", err)
	}
	op := "op-create-person-ok"
	uOk := UserUpdate{OpID: op, Create: &create, StableIdentity: []Handle{{Kind: HandleEmail, Value: "canonical@example.com"}}, Update: Update{Name: "Canonical User"}}
	id, err := e.ApplyUser(KindPerson, "canonical-user", uOk)
	if err != nil {
		t.Fatal(err)
	}
	if id != "canonical-user" {
		t.Fatalf("expected id canonical-user, got %q", id)
	}
	if _, ok := st.Person(id); !ok {
		t.Fatal("person should exist")
	}
	if handles := st.PersonHandles(id); len(handles) == 0 {
		t.Fatal("stable identity hint should be persisted")
	}
	id2, err := e.ApplyUser(KindPerson, "canonical-user", uOk)
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id {
		t.Fatalf("replay id mismatch: %q vs %q", id2, id)
	}
}

func TestKBUpdateStableIdentityConflictRefuses(t *testing.T) {
	e := testEngine(t, nil)
	e.HandleKey = []byte("secret")
	st := e.Store
	create := true
	u1 := UserUpdate{Create: &create, StableIdentity: []Handle{{Kind: HandleEmail, Value: "same@example.com"}}, Update: Update{Name: "A"}}
	if _, err := e.ApplyUser(KindPerson, "person-a", u1); err != nil {
		t.Fatal(err)
	}
	u2 := UserUpdate{Create: &create, StableIdentity: []Handle{{Kind: HandleEmail, Value: "same@example.com"}}, Update: Update{Name: "B"}}
	if _, err := e.ApplyUser(KindPerson, "person-b", u2); err != ErrHandleConflictsExistingPerson {
		t.Fatalf("expected ErrHandleConflictsExistingPerson, got %v", err)
	}
	if _, ok := st.Person("person-a"); !ok {
		t.Fatal("person-a should still exist")
	}
	if _, ok := st.Person("person-b"); ok {
		t.Fatal("person-b should not have been created")
	}
	u2.StableIdentity[0].Value = "different@example.com"
	if _, err := e.ApplyUser(KindPerson, "person-a", u2); !errors.Is(err, ErrHandleConflictsExistingPerson) {
		t.Fatalf("existing slug with a different identity: %v", err)
	}
	u2.StableIdentity[0].Kind = "display_name"
	if _, err := e.ApplyUser(KindPerson, "person-b", u2); !errors.Is(err, ErrPersonIdentityMissing) {
		t.Fatalf("unrecognized identity kind: %v", err)
	}
}

func TestKBUpdateFuzzyPersonRefused(t *testing.T) {
	e := testEngine(t, nil)
	e.HandleKey = []byte("secret")
	create := true
	u := UserUpdate{Create: &create, Update: Update{Name: "backend lead", Note: "backend lead, fuzzy"}}
	if _, err := e.ApplyUser(KindPerson, "backend lead — fuzzy", u); err != ErrFuzzyRefused {
		t.Fatalf("expected ErrFuzzyRefused, got %v", err)
	}
}

func TestKBUpdateCreatesMissingTopicFromCanonicalSlug(t *testing.T) {
	e := testEngine(t, nil)
	create := true
	u := UserUpdate{Create: &create, Update: Update{Name: "Performance", Note: "性能相关的点"}}
	id, err := e.ApplyUser(KindTopic, "performance", u)
	if err != nil {
		t.Fatal(err)
	}
	if id != "performance" {
		t.Fatalf("expected id performance, got %q", id)
	}
}

func TestKBUpdateTopicFuzzyRefused(t *testing.T) {
	e := testEngine(t, nil)
	create := true
	u := UserUpdate{Create: &create, Update: Update{Name: "性能主题"}}
	if _, err := e.ApplyUser(KindTopic, "性能 主题", u); err != ErrFuzzyRefused {
		t.Fatalf("expected ErrFuzzyRefused, got %v", err)
	}
}

func TestKBUpdateExistingPersonWithoutCreateStillUpdates(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	_ = st.PutPerson(&Person{ID: "alice", Name: "Alice"})
	u := UserUpdate{Update: Update{Note: "PM"}}
	_, err := e.ApplyUser(KindPerson, "alice", u)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := st.Person("alice"); !ok || p.Note != "PM" {
		t.Fatalf("person note not updated: %+v", p)
	}
}

func TestKBUpdateControlledCreateUsesCanonicalIdWhenNameEmpty(t *testing.T) {
	e := testEngine(t, nil)
	e.HandleKey = []byte("secret")
	st := e.Store
	create := true
	u := UserUpdate{Create: &create, StableIdentity: []Handle{{Kind: HandleEmail, Value: "nobody@example.com"}}, Update: Update{}}
	id, err := e.ApplyUser(KindPerson, "bob-example", u)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := st.Person(id)
	if !ok {
		t.Fatal("person not created")
	}
	if p.Name != "bob-example" {
		t.Fatalf("create should fall back to id when no name given; got %q", p.Name)
	}
	u2 := UserUpdate{OpID: "op-bob-named", Create: &create, StableIdentity: []Handle{{Kind: HandleEmail, Value: "bob@example.com"}}, Update: Update{Name: "Bob"}}
	id2, err := e.ApplyUser(KindPerson, "bob-named", u2)
	if err != nil {
		t.Fatal(err)
	}
	if p2, ok := st.Person(id2); !ok || p2.Name != "Bob" {
		t.Fatalf("display name should win; got %+v", p2)
	}
}

func TestKBUpdateOpIDPendingReceiptAfterLogAppend(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	if err := st.PutProject(&Project{Slug: "rollout", Name: "灰度项目", Status: "active", Kind: "short"}); err != nil {
		t.Fatal(err)
	}
	op := "op-inline-survive"
	u := UserUpdate{OpID: op, Update: Update{Log: "准备灰度", Source: "owner"}}
	id, err := e.ApplyUser(KindProject, "rollout", u)
	if err != nil {
		t.Fatal(err)
	}
	log := st.projectLog(id, 10)
	joined := strings.Join(log, "\n")
	if !strings.Contains(joined, "准备灰度") || !strings.Contains(joined, "<!-- kb-op:"+opIDReceiptSum(op)+" -->") {
		t.Fatalf("timeline should carry inline op sentinel; got %v", log)
	}
	path := st.replayPath(op)
	var receipt opReplayEntry
	if ok, err := readRegularJSONStrict(path, &receipt); err != nil || !ok {
		t.Fatalf("read receipt: %t, %v", ok, err)
	}
	receipt.Completed, receipt.Result = false, ""
	if err := saveOpReplay(path, receipt); err != nil {
		t.Fatal(err)
	}
	e.Store, err = NewStore(st.Dir)
	if err != nil {
		t.Fatal(err)
	}
	changed := u
	changed.Log = "Unreviewed change"
	if _, err := e.ApplyUser(KindProject, "rollout", changed); err != ErrReplayPayloadConflict {
		t.Fatalf("a pending receipt must still reject a different payload: %v", err)
	}
	id2, err := e.ApplyUser(KindProject, "rollout", u)
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id {
		t.Fatalf("replay id mismatch: %q vs %q", id2, id)
	}
	log2 := st.Log(id, 10)
	count := 0
	for _, l := range log2 {
		if strings.Contains(l, "准备灰度") {
			count++
		}
	}
	if count != 1 || len(log2) != 1 {
		t.Fatalf("log line should appear exactly once after journal-loss replay; got %d (%v)", count, log2)
	}
}

func TestKBUpdateOpIDReplayCorruptReceiptFailsClosed(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	if err := st.PutProject(&Project{Slug: "proj"}); err != nil {
		t.Fatal(err)
	}
	op := "op-corrupt"
	u := UserUpdate{OpID: op, Update: Update{Log: "x", Source: "s"}}
	if _, err := e.ApplyUser(KindProject, "proj", u); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(st.Dir, opReplayDir, opIDReceiptSum(op)+".json")
	if err := os.WriteFile(receipt, []byte("not json{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindProject, "proj", u); !errors.Is(err, ErrReplayCorruptReceipt) {
		t.Fatalf("corrupt receipt must fail closed (ErrReplayCorruptReceipt); got %v", err)
	}
}

func TestKBUpdateStableIdentityKindNormalized(t *testing.T) {
	e := testEngine(t, nil)
	e.HandleKey = []byte("secret")
	st := e.Store
	create := true
	u := UserUpdate{Create: &create, StableIdentity: []Handle{
		{Kind: "  EMAIL  ", Value: "  Canonical@Example.COM  "},
	}, Update: Update{Name: "Canonical"}}
	id, err := e.ApplyUser(KindPerson, "canonical-user", u)
	if err != nil {
		t.Fatalf("canonicalization failed: %v", err)
	}
	gotHandles := st.PersonHandles(id)
	if len(gotHandles) == 0 {
		t.Fatalf("no handles persisted after canonicalizing kind")
	}
	want := HashHandle(e.HandleKey, Handle{Kind: HandleEmail, Value: "canonical@example.com"})
	if gotHandles[0] != want {
		t.Fatalf("expected normalized hash %q, got %v", want, gotHandles)
	}
	u2 := UserUpdate{Create: &create, StableIdentity: []Handle{
		{Kind: "", Value: "a@b.com"},
	}, Update: Update{Name: "blank-kind"}}
	if _, err := e.ApplyUser(KindPerson, "blank-kind-user", u2); !errors.Is(err, ErrPersonIdentityMissing) {
		t.Fatalf("empty kind must be refused: got %v", err)
	}
	u3 := UserUpdate{Create: &create, StableIdentity: []Handle{
		{Kind: "slack", Value: "@someone"},
	}, Update: Update{Name: "unknown-kind"}}
	if _, err := e.ApplyUser(KindPerson, "unknown-kind-user", u3); !errors.Is(err, ErrPersonIdentityMissing) {
		t.Fatalf("unknown kind 'slack' must be refused: got %v", err)
	}
}

func TestKBUpdateStableIdentityValueValidation(t *testing.T) {
	e := testEngine(t, nil)
	e.HandleKey = []byte("secret")
	create := true
	cases := []struct {
		name string
		h    Handle
	}{
		{"email-is-a-display-name", Handle{Kind: HandleEmail, Value: "Alice"}},
		{"email-has-quotes", Handle{Kind: HandleEmail, Value: "Alice <alice@example.com>"}},
		{"phone-no-digits", Handle{Kind: HandlePhone, Value: "no digits here"}},
		{"phone-letters", Handle{Kind: HandlePhone, Value: "123-ABC-4567"}},
		{"phone-reversed-parentheses", Handle{Kind: HandlePhone, Value: "+)(1234567"}},
		{"phone-nested-parentheses", Handle{Kind: HandlePhone, Value: "+1 ((415)) 555-0132"}},
		{"phone-empty-parentheses", Handle{Kind: HandlePhone, Value: "+1 () 415-555-0132"}},
		{"phone-consecutive-separators", Handle{Kind: HandlePhone, Value: "123--4567"}},
		{"phone-leading-separator", Handle{Kind: HandlePhone, Value: "-1234567"}},
		{"phone-trailing-separator", Handle{Kind: HandlePhone, Value: "1234567-"}},
		{"phone-extra-plus", Handle{Kind: HandlePhone, Value: "123+4567"}},
		{"phone-short", Handle{Kind: HandlePhone, Value: "123456"}},
		{"phone-long", Handle{Kind: HandlePhone, Value: "+1234567890123456"}},
		{"github-path-separator", Handle{Kind: HandleGitHub, Value: "org/repo"}},
		{"telegram-display-name", Handle{Kind: HandleTelegram, Value: "First Last"}},
		{"lark-invalid-open-id", Handle{Kind: HandleLark, Value: "ou_"}},
		{"lark-display-name", Handle{Kind: HandleLark, Value: "Alice"}},
		{"unsupported-url", Handle{Kind: "url", Value: "https://example.com/profile"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := "user-" + tc.name
			u := UserUpdate{OpID: "reject-" + tc.name, Create: &create, StableIdentity: []Handle{tc.h}}
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := e.ApplyUser(KindPerson, id, u); !errors.Is(err, ErrPersonIdentityMissing) {
					t.Fatalf("attempt %d accepted malformed identity: %v", attempt, err)
				}
			}
			if _, ok := e.Store.Person(id); ok {
				t.Fatal("invalid identity created a person")
			}
		})
	}
	for _, handle := range []Handle{
		{Kind: HandlePhone, Value: "+1 (415) 555-0132"},
		{Kind: HandleGitHub, Value: "sample-user"},
		{Kind: HandleTelegram, Value: "sample_user"},
		{Kind: HandleLark, Value: "ou_123abc456def"},
	} {
		u := UserUpdate{Create: &create, StableIdentity: []Handle{handle}}
		if _, err := e.ApplyUser(KindPerson, "valid-"+handle.Kind, u); err != nil {
			t.Fatalf("%s rejected valid identity: %v", handle.Kind, err)
		}
	}
}

func TestKBUpdateOpIDDistinguishesOmissionFromClear(t *testing.T) {
	for _, test := range []struct {
		field string
		value string
	}{
		{"source_urls", `[]`},
		{"tags", `[]`},
		{"parent", `""`},
		{"milestones", `[]`},
		{"allow_projects", `[]`},
		{"projects", `[]`},
		{"remove_projects", `[]`},
		{"communication_style", `""`},
		{"pinned", `""`},
		{"profile", `{"facts":[]}`},
	} {
		t.Run(test.field, func(t *testing.T) {
			e := testEngine(t, nil)
			if err := e.Store.PutProject(&Project{Slug: "fixture", SourceURLs: []string{"https://example.com/source"}}); err != nil {
				t.Fatal(err)
			}
			omitted := UserUpdate{OpID: "audit-op"}
			first, err := e.ApplyUser(KindProject, "fixture", omitted)
			if err != nil {
				t.Fatal(err)
			}
			var explicit UserUpdate
			raw := `{"op_id":"audit-op","` + test.field + `":` + test.value + `}`
			if err := json.Unmarshal([]byte(raw), &explicit); err != nil {
				t.Fatal(err)
			}
			if _, err := e.ApplyUser(KindProject, "fixture", explicit); !errors.Is(err, ErrReplayPayloadConflict) {
				t.Fatalf("explicit clear matched omitted payload: %v", err)
			}
			if id, err := e.ApplyUser(KindProject, "fixture", omitted); id != first || err != nil {
				t.Fatalf("identical request should replay: %q, %v", id, err)
			}
			project, _ := e.Store.Project("fixture")
			if len(project.SourceURLs) != 1 {
				t.Fatalf("rejected request changed source URLs: %v", project.SourceURLs)
			}
		})
	}
}

func TestKBUpdatePendingParentBindingSurvivesAliasRetarget(t *testing.T) {
	e := testEngine(t, nil)
	store := e.Store
	const alias = "Parent alias"
	for _, project := range []*Project{
		{Slug: "old-parent", Aliases: []string{alias}}, {Slug: "new-parent"}, {Slug: "child"},
	} {
		if err := store.PutProject(project); err != nil {
			t.Fatal(err)
		}
	}
	update := UserUpdate{OpID: "parent-move", Parent: new(alias), Update: Update{Log: "Move requested"}}
	target, err := e.bindReplayProject("child", update)
	if err != nil || target.Parent == nil || *target.Parent != "old-parent" {
		t.Fatalf("reserved target = %+v, %v", target, err)
	}
	sum, err := replayPayload(KindProject, "child", update)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveOpReplay(store.replayPath(update.OpID), opReplayEntry{
		Version: opReplayVersion, Payload: sum, ProjectTarget: target,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(KindProject, "old-parent", Update{RemoveAliases: []string{alias}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(KindProject, "new-parent", Update{Aliases: []string{alias}}); err != nil {
		t.Fatal(err)
	}
	e.Store, err = NewStore(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if parent := e.FindProject(alias); parent == nil || parent.Slug != "new-parent" {
		t.Fatalf("alias was not retargeted: %+v", parent)
	}
	if _, err := e.ApplyUser(KindProject, "child", update); err != nil {
		t.Fatal(err)
	}
	child, _ := e.Store.Project("child")
	if child.Parent != "old-parent" {
		t.Fatalf("pending replay followed a mutable alias: %+v", child)
	}
	root, err := e.bindReplayProject("child", UserUpdate{Parent: new("")})
	if err != nil || root.Parent == nil || *root.Parent != "" {
		t.Fatalf("explicit root was not reserved: %+v, %v", root, err)
	}
}

func TestKBUpdatePendingMilestoneCreationKeepsAllocatedID(t *testing.T) {
	for _, test := range []struct {
		name   string
		update UserUpdate
	}{
		{"single", UserUpdate{Milestone: &MilestoneEdit{Title: new("Milestone")}}},
		{"replacement", UserUpdate{Milestones: new([]Milestone{{Title: "Milestone"}})}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := testEngine(t, nil)
			store := e.Store
			update := test.update
			update.OpID = "milestone-operation"
			if _, err := e.ApplyUser(KindProject, "fixture", update); err != nil {
				t.Fatal(err)
			}
			project, _ := store.Project("fixture")
			if len(project.Milestones) != 1 {
				t.Fatalf("expected one landed milestone: %+v", project.Milestones)
			}
			landed := project.Milestones[0]
			path := store.replayPath(update.OpID)
			var receipt opReplayEntry
			if found, err := readRegularJSONStrict(path, &receipt); !found || err != nil {
				t.Fatalf("read receipt: %t, %v", found, err)
			}
			target := receipt.ProjectTarget
			if target == nil || test.name == "single" && target.MilestoneID != landed.ID ||
				test.name == "replacement" && (target.Milestones == nil || len(*target.Milestones) != 1 || (*target.Milestones)[0].ID != landed.ID) {
				t.Fatalf("receipt did not reserve landed ID %q: %+v", landed.ID, target)
			}
			receipt.Completed, receipt.Result = false, ""
			if err := saveOpReplay(path, receipt); err != nil {
				t.Fatal(err)
			}
			reopened, err := NewStore(store.Dir)
			if err != nil {
				t.Fatal(err)
			}
			e.Store = reopened
			if _, err := e.ApplyUser(KindProject, "fixture", update); err != nil {
				t.Fatal(err)
			}
			project, _ = reopened.Project("fixture")
			if len(project.Milestones) != 1 || project.Milestones[0] != landed {
				t.Fatalf("replay duplicated or changed the landed milestone: %+v", project.Milestones)
			}
		})
	}
}

func TestKBUpdatePendingMilestoneDeletionReplaysAfterLanding(t *testing.T) {
	e := testEngine(t, nil)
	const slug, milestoneID = "fixture", "target"
	if err := e.Store.PutProject(&Project{Slug: slug, Milestones: []Milestone{
		{ID: milestoneID, Title: "Remove this", State: MilestoneOpen},
	}}); err != nil {
		t.Fatal(err)
	}
	update := UserUpdate{OpID: "milestone-delete", Milestone: &MilestoneEdit{ID: milestoneID, Remove: true}}
	if id, err := e.ApplyUser(KindProject, slug, update); err != nil || id != slug {
		t.Fatalf("initial deletion: %q, %v", id, err)
	}
	project, found := e.Store.Project(slug)
	if !found || len(project.Milestones) != 0 || !slices.Contains(project.LockedFields, "milestones") {
		t.Fatalf("deleting the last milestone did not lock the empty list: %+v", project)
	}
	path := e.Store.replayPath(update.OpID)
	var receipt opReplayEntry
	if found, err := readRegularJSONStrict(path, &receipt); !found || err != nil {
		t.Fatalf("read receipt: %t, %v", found, err)
	}
	if !receipt.Completed || receipt.ProjectTarget == nil || receipt.ProjectTarget.RemovedMilestoneID != milestoneID {
		t.Fatalf("missing deletion reservation: %+v", receipt)
	}
	receipt.Completed, receipt.Result = false, ""
	if err := saveOpReplay(path, receipt); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	e.Store = reopened
	for range 2 {
		if id, err := e.ApplyUser(KindProject, slug, update); err != nil || id != slug {
			t.Fatalf("replay of landed deletion: %q, %v", id, err)
		}
	}
	project, found = e.Store.Project(slug)
	if !found || len(project.Milestones) != 0 || !slices.Contains(project.LockedFields, "milestones") {
		t.Fatalf("replay changed the locked milestone list: %+v", project)
	}

	update.OpID = "different-delete"
	for range 2 {
		_, err := e.ApplyUser(KindProject, slug, update)
		var treeErr *TreeError
		if !errors.As(err, &treeErr) || treeErr.Code != CodeMilestoneNotFound || treeErr.Detail != milestoneID {
			t.Fatalf("deletion of an initially absent milestone: %v", err)
		}
	}
}

func TestKBUpdateOpIDRetriesTransientLogError(t *testing.T) {
	e := testEngine(t, nil)
	const slug = "fixture"
	if err := e.Store.PutProject(&Project{Slug: slug}); err != nil {
		t.Fatal(err)
	}
	update := UserUpdate{OpID: "io-retry", Update: Update{Log: "Write only once"}}
	logPath := e.Store.path(KindProject, slug, "log.md")
	if err := os.Mkdir(logPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindProject, slug, update); !errors.Is(err, syscall.EISDIR) {
		t.Fatalf("expected filesystem error from obstructed log: %v", err)
	}
	receiptPath := e.Store.replayPath(update.OpID)
	var receipt opReplayEntry
	if found, err := readRegularJSONStrict(receiptPath, &receipt); !found || err != nil || receipt.Completed || receipt.Error != "" {
		t.Fatalf("transient failure did not leave a pending receipt: %t, %+v, %v", found, receipt, err)
	}
	changed := update
	changed.Log = "Different payload"
	if _, err := e.ApplyUser(KindProject, slug, changed); !errors.Is(err, ErrReplayPayloadConflict) {
		t.Fatalf("pending receipt did not retain payload binding: %v", err)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	e.Store = reopened
	for range 2 {
		if id, err := e.ApplyUser(KindProject, slug, update); err != nil || id != slug {
			t.Fatalf("retry after restoring log path: %q, %v", id, err)
		}
	}
	if entries := reopened.Log(slug, 10); len(entries) != 1 || !strings.Contains(entries[0], update.Log) {
		t.Fatalf("successful replay must leave exactly one log entry: %v", entries)
	}
	receipt = opReplayEntry{}
	if found, err := readRegularJSONStrict(receiptPath, &receipt); !found || err != nil || !receipt.Completed || receipt.Error != "" || receipt.Result != slug {
		t.Fatalf("successful retry did not finalize receipt: %t, %+v, %v", found, receipt, err)
	}
}

func TestKBUpdateMilestoneRecovery(t *testing.T) {
	t.Run("edit_then_newer_edit", func(t *testing.T) {
		e := testEngine(t, nil)
		const slug = "fixture"
		if err := e.Store.PutProject(&Project{Slug: slug, Milestones: []Milestone{
			{ID: "target", Title: "Initial", State: MilestoneOpen},
		}}); err != nil {
			t.Fatal(err)
		}
		first := UserUpdate{OpID: "first-edit", Milestone: &MilestoneEdit{ID: "target", Title: new("First edit")},
			Update: Update{Note: "First metadata", Log: "First timeline entry"}}
		if _, err := e.ApplyUser(KindProject, slug, first); err != nil {
			t.Fatal(err)
		}
		path := e.Store.replayPath(first.OpID)
		var receipt opReplayEntry
		if found, err := readRegularJSONStrict(path, &receipt); !found || err != nil || !receipt.Completed {
			t.Fatalf("read successful receipt: %t, %+v, %v", found, receipt, err)
		}
		receipt.Completed, receipt.Result = false, ""
		if err := saveOpReplay(path, receipt); err != nil {
			t.Fatal(err)
		}
		reopened, err := NewStore(e.Store.Dir)
		if err != nil {
			t.Fatal(err)
		}
		e.Store = reopened
		later := UserUpdate{OpID: "later-edit", Milestone: &MilestoneEdit{ID: "target", Title: new("Later edit")},
			Update: Update{Note: "Later metadata", Log: "Later timeline entry"}}
		if _, err := e.ApplyUser(KindProject, slug, later); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Apply(KindProject, slug, Update{Summary: "Current summary"}); err != nil {
			t.Fatal(err)
		}
		metaPath := e.Store.entityPath(KindProject, slug)
		before, err := os.ReadFile(metaPath)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if id, err := e.ApplyUser(KindProject, slug, first); id != slug || err != nil {
				t.Fatalf("replay of landed edit: %q, %v", id, err)
			}
		}
		after, err := os.ReadFile(metaPath)
		project, found := e.Store.Project(slug)
		if err != nil || !bytes.Equal(before, after) || !found || project.Note != later.Note ||
			len(project.Milestones) != 1 || project.Milestones[0].Title != "Later edit" {
			t.Fatalf("old replay overwrote current metadata: %+v, %v", project, err)
		}
		if entries := e.Store.Log(slug, 10); len(entries) != 2 ||
			!strings.Contains(entries[0], first.Log) || !strings.Contains(entries[1], later.Log) {
			t.Fatalf("old replay changed the timeline: %v", entries)
		}
	})
}

func TestKBUpdateTransientParentMetaRead(t *testing.T) {
	for _, test := range []struct {
		name     string
		parent   string
		reserved bool
	}{
		{"direct", "parent", false},
		{"alias", "Parent alias", false},
		{"after_reservation", "parent", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := testEngine(t, nil)
			if err := e.Store.PutProject(&Project{Slug: "parent", Aliases: []string{"Parent alias"}}); err != nil {
				t.Fatal(err)
			}
			if err := e.Store.PutProject(&Project{Slug: "child"}); err != nil {
				t.Fatal(err)
			}
			update := UserUpdate{OpID: "parent-binding", Parent: new(test.parent)}
			receiptPath := e.Store.replayPath(update.OpID)
			if test.reserved {
				target, err := e.bindReplayProject("child", update)
				if err != nil {
					t.Fatal(err)
				}
				payload, err := replayPayload(KindProject, "child", update)
				if err != nil {
					t.Fatal(err)
				}
				if err := saveOpReplay(receiptPath, opReplayEntry{Version: opReplayVersion, Payload: payload, ProjectTarget: target}); err != nil {
					t.Fatal(err)
				}
			}
			path := e.Store.entityPath(KindProject, "parent")
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			_, err := e.ApplyUser(KindProject, "child", update)
			var pathErr *fs.PathError
			if !errors.As(err, &pathErr) || pathErr.Path != path {
				t.Fatalf("expected parent metadata I/O error, got %v", err)
			}
			var receipt opReplayEntry
			if exists, err := readRegularJSONStrict(receiptPath, &receipt); err != nil || exists != test.reserved || receipt.Completed {
				t.Fatalf("I/O fault sealed a receipt: %t, %+v, %v", exists, receipt, err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".saved", path); err != nil {
				t.Fatal(err)
			}
			reopened, err := NewStore(e.Store.Dir)
			if err != nil {
				t.Fatal(err)
			}
			e.Store = reopened
			if _, err := e.ApplyUser(KindProject, "child", update); err != nil {
				t.Fatal(err)
			}
			child, ok := e.Store.Project("child")
			if !ok || child.Parent != "parent" {
				t.Fatalf("retry did not bind the parent: %+v", child)
			}
		})
	}
}

func TestKBUpdatePendingTopicAndPersonKeepLaterMetadata(t *testing.T) {
	for _, kind := range []string{KindTopic, KindPerson} {
		t.Run(kind, func(t *testing.T) {
			e := testEngine(t, nil)
			e.HandleKey = []byte("synthetic-fixture-key")
			const id = "fixture"
			first := UserUpdate{OpID: "create-first", Create: new(true), Update: Update{Name: "Fixture", Note: "Old note"}}
			if kind == KindPerson {
				first.StableIdentity = []Handle{{Kind: HandleEmail, Value: "fixture@example.com"}}
			}
			if _, err := e.ApplyUser(kind, id, first); err != nil {
				t.Fatal(err)
			}
			path := e.Store.replayPath(first.OpID)
			var receipt opReplayEntry
			if found, err := readRegularJSONStrict(path, &receipt); !found || err != nil || !receipt.Completed {
				t.Fatalf("read completed receipt: %t, %+v, %v", found, receipt, err)
			}
			receipt.Completed, receipt.Result = false, ""
			if err := saveOpReplay(path, receipt); err != nil {
				t.Fatal(err)
			}
			later := UserUpdate{OpID: "newer-note", Update: Update{Note: "Later note"}}
			if _, err := e.ApplyUser(kind, id, later); err != nil {
				t.Fatal(err)
			}
			if _, err := e.ApplyUser(kind, id, first); err != nil {
				t.Fatal(err)
			}
			var metadata struct {
				Note    string          `json:"note"`
				Applied map[string]bool `json:"_kb_applied_ops"`
			}
			if found, err := readRegularJSONStrict(e.Store.entityPath(kind, id), &metadata); !found || err != nil ||
				metadata.Note != later.Note || !metadata.Applied[(replayMetadataEdit{opID: first.OpID, step: replayPrimary}).stepKey()] ||
				!metadata.Applied[(replayMetadataEdit{opID: later.OpID, step: replayPrimary}).stepKey()] {
				t.Fatalf("old operation overwrote metadata: %t, %+v, %v", found, metadata, err)
			}
		})
	}
}

func TestKBUpdateLegacyReceiptCannotProveFieldPresence(t *testing.T) {
	e := testEngine(t, nil)
	update := UserUpdate{OpID: "legacy-op", Update: Update{Log: "Write once"}}
	canonical, err := json.Marshal(struct {
		Kind, ID string
		Update   UserUpdate
	}{KindProject, "fixture", update})
	if err != nil {
		t.Fatal(err)
	}
	if err := saveOpReplay(e.Store.replayPath(update.OpID), opReplayEntry{
		Payload: evidenceHash(canonical), Completed: true, Result: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindProject, "fixture", update); !errors.Is(err, errReplayLegacyReceipt) {
		t.Fatalf("legacy ambiguous fingerprint was accepted: %v", err)
	}
	if entries := e.Store.Log("fixture", 10); len(entries) != 0 {
		t.Fatalf("legacy retry performed a write: %v", entries)
	}
}

func TestKBUpdateAliasRetargetLockedInPendingReceipt(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	const alias, original, replacement = "Launch alias", "real-launch", "other"
	if err := st.PutProject(&Project{Slug: original, Name: "Launch", Aliases: []string{alias}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutProject(&Project{Slug: replacement, Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	op := "op-alias-lock"
	u := UserUpdate{OpID: op, Update: Update{Log: "The release is on Friday"}}
	if id, err := e.ApplyUser(KindProject, alias, u); id != original || err != nil {
		t.Fatalf("first apply: %q, %v", id, err)
	}
	path := st.replayPath(op)
	var receipt opReplayEntry
	if ok, err := readRegularJSONStrict(path, &receipt); !ok || err != nil {
		t.Fatalf("read completed receipt: %t, %v", ok, err)
	}
	if receipt.ProjectTarget == nil || receipt.ProjectTarget.Slug != original || !receipt.ProjectTarget.MustExist {
		t.Fatalf("incorrect target binding: %+v", receipt.ProjectTarget)
	}
	if oldLog := st.Log(original, 10); len(oldLog) != 1 || !strings.Contains(oldLog[0], u.Log) {
		t.Fatalf("expected log written before the crash: %v", oldLog)
	}
	receipt.Completed, receipt.Result = false, ""
	if err := saveOpReplay(path, receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(KindProject, original, Update{RemoveAliases: []string{alias}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(KindProject, replacement, Update{Aliases: []string{alias}}); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewStore(st.Dir)
	if err != nil {
		t.Fatal(err)
	}
	e.Store = reopened
	if p := e.FindProject(alias); p == nil || p.Slug != replacement {
		t.Fatalf("alias did not retarget: %+v", p)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if id, err := e.ApplyUser(KindProject, alias, u); id != original || err != nil {
			t.Fatalf("attempt %d: bound replay returned %q, %v", attempt, id, err)
		}
	}
	if log := reopened.Log(original, 10); len(log) != 1 || !strings.Contains(log[0], u.Log) {
		t.Fatalf("original project log after replay: %v", log)
	}
	if log := reopened.Log(replacement, 10); len(log) != 0 {
		t.Fatalf("replay wrote to replacement: %v", log)
	}

	receipt.ProjectTarget = nil
	if err := saveOpReplay(path, receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyUser(KindProject, alias, u); !errors.Is(err, ErrReplayCorruptReceipt) {
		t.Fatalf("legacy pending receipt cannot prove the original project: %v", err)
	}
	u.OpID = "op-after-retarget"
	if id, err := e.ApplyUser(KindProject, alias, u); id != replacement || err != nil {
		t.Fatalf("new op returned %q, %v", id, err)
	}
}
