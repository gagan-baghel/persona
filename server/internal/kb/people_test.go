package kb

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPersonSummaryIgnoresGroupProgress(t *testing.T) {
	e := testEngine(t, &scriptModel{replies: []string{`{"one_line":"New group progress"}`}})
	st := e.Store
	pid := "example-person"
	group := dueChat(t, e)
	group.Kind, group.Name, group.OneLine = "group", "Example group", "Old group progress"
	group.People = []string{pid}
	dm := &Chat{ID: "example-direct", Name: "Example direct chat", Kind: "dm", OneLine: "Direct chat headline"}
	if err := st.PutChat(group); err != nil {
		t.Fatal(err)
	}
	if err := st.PutChat(dm); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSummary(KindChat, dm.ID, "Previous direct context"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutPerson(&Person{ID: pid, Name: "Example person", Chats: []string{group.ID, dm.ID}}); err != nil {
		t.Fatal(err)
	}
	e.WritePersonSummary(pid)
	path := st.path(KindPerson, pid, "summary.md")
	if err := ageFiles(st.Dir, time.Hour); err != nil {
		t.Fatal(err)
	}
	original := st.Summary(KindPerson, pid)
	for _, want := range []string{"Example group", "chats/" + group.ID, dm.OneLine, "Previous direct context"} {
		if !strings.Contains(original, want) {
			t.Fatalf("person summary missing %q: %s", want, original)
		}
	}
	before := statFile(path)
	if stats := updateIndex(t, e); stats.Read == 0 || stats.Read != stats.Files {
		t.Fatalf("initial index did not read all files: %+v", stats)
	}

	e.WritePersonSummary(pid)
	if got := statFile(path); got != before {
		t.Errorf("rendering the same inputs rewrote the summary: before %+v, after %+v", before, got)
	}
	if stats := updateIndex(t, e); stats.Read != 0 || stats.Waiting != 0 {
		t.Errorf("rendering the same inputs left work for the index: %+v", stats)
	}

	if err := e.Compress(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if chat, ok := st.Chat(group.ID); !ok || chat.OneLine != "New group progress" {
		t.Fatalf("group progress was not saved: %+v", chat)
	}
	if got := st.Summary(KindPerson, pid); got != original {
		t.Errorf("group progress changed the person summary: %s", got)
	}
	if got := statFile(path); got != before {
		t.Errorf("group progress rewrote the person summary: before %+v, after %+v", before, got)
	}
	// Settle changed files without waiting for the index's age threshold.
	settle := func(paths ...string) {
		t.Helper()
		at := time.Now().Add(-time.Minute)
		for _, file := range paths {
			if err := os.Chtimes(file, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	settle(st.path(KindChat, group.ID, "meta.json"))
	if stats := updateIndex(t, e); stats.Read != 1 || stats.Waiting != 0 {
		t.Errorf("only group metadata should need indexing after group progress changed: %+v", stats)
	}

	if err := st.PutSummary(KindChat, dm.ID, "Updated direct context"); err != nil {
		t.Fatal(err)
	}
	e.WritePersonSummary(pid)
	if got := st.Summary(KindPerson, pid); !strings.Contains(got, "Updated direct context") || strings.Contains(got, "Previous direct context") {
		t.Fatalf("person summary did not pick up the direct chat's new context: %s", got)
	}
	if got := statFile(path); got.mod <= before.mod {
		t.Error("updated direct context did not advance the person summary's mtime")
	}
	settle(st.path(KindChat, dm.ID, "summary.md"), path)
	if stats := updateIndex(t, e); stats.Read != 2 || stats.Waiting != 0 {
		t.Errorf("the new direct chat and person summaries should both be indexed: %+v", stats)
	}
}

func TestPersonSummaryIgnoresProjectProgress(t *testing.T) {
	e := testEngine(t, &scriptModel{replies: []string{
		`{"projects":[{"name":"Example project","update":"A milestone is complete"}]}`,
		`{"one_line":"New project progress"}`,
		`{"one_line":"New group progress"}`,
	}})
	ctx := context.Background()
	st := e.Store
	pid := "example-person"
	group := dueChat(t, e)
	group.Kind, group.Name = "group", "Example group"
	group.People = []string{pid}
	project := &Project{Slug: "example-project", Name: "Example project", Status: "active", OneLine: "Old project progress",
		Chats: []string{group.ID}, People: []string{pid}}
	group.Projects = []string{project.Slug}
	if err := st.PutProject(project); err != nil {
		t.Fatal(err)
	}
	if err := st.PutChat(group); err != nil {
		t.Fatal(err)
	}
	if err := st.PutPerson(&Person{ID: pid, Name: "Example person", Chats: []string{group.ID}, Projects: []string{project.Slug}}); err != nil {
		t.Fatal(err)
	}
	e.WritePersonSummary(pid)
	path := st.path(KindPerson, pid, "summary.md")
	if err := ageFiles(st.Dir, time.Hour); err != nil {
		t.Fatal(err)
	}
	original, before := st.Summary(KindPerson, pid), statFile(path)

	// Compression logs the project update. The project refresh turns it into a new one-line update.
	if err := e.Compress(ctx, group); err != nil {
		t.Fatal(err)
	}
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("refreshed %d projects, want 1", n)
	}
	updated, ok := st.Project(project.Slug)
	if !ok || updated.OneLine != "New project progress" {
		t.Fatalf("project progress was not saved: %+v", updated)
	}

	// The next group compression renders its members' summaries with the refreshed project.
	group, ok = st.Chat(group.ID)
	if !ok {
		t.Fatal("group is missing after compression")
	}
	group.LastAt = group.CoveredUntil.Add(time.Minute)
	group.Pending = 1
	if err := st.AppendMessages(group, []Line{{At: group.LastAt, Sender: "Example person", Text: "The milestone is complete"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutChat(group); err != nil {
		t.Fatal(err)
	}
	if err := e.Compress(ctx, group); err != nil {
		t.Fatal(err)
	}
	if chat, ok := st.Chat(group.ID); !ok || chat.OneLine != "New group progress" {
		t.Fatalf("group was not compressed again: %+v", chat)
	}
	got := st.Summary(KindPerson, pid)
	if got != original {
		t.Errorf("project progress changed the person summary: %s", got)
	}
	if after := statFile(path); after != before {
		t.Errorf("project progress rewrote the person summary: before %+v, after %+v", before, after)
	}
	if want := "- " + project.Name + "（projects/" + project.Slug + "）\n"; !strings.Contains(got, want) {
		t.Errorf("person summary missing project entry %q: %s", want, got)
	}
	for _, progress := range []string{project.OneLine, updated.OneLine} {
		if strings.Contains(got, progress) {
			t.Errorf("person summary contains project progress %q: %s", progress, got)
		}
	}
}
