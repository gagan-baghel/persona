package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

// withRemoteFolders gives f's knowledge base settings these remote folders.
func withRemoteFolders(f *fakeHub, folders ...assistantwire.KBRemoteFolder) {
	f.mu.Lock()
	defer f.mu.Unlock()
	set := *f.hello.KB
	set.RemoteFolders = folders
	f.hello.KB = &set
}

// The folders' tools are offered while the knowledge base is on and names a folder, and only then.
func TestFolderToolsFollowTheSettings(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	c := newKBService(t, f)
	if got := c.FolderTools(ctx); got != nil {
		t.Fatalf("tools without a folder: %+v", got)
	}
	if _, err := c.FolderTool(ctx, FolderSearchTool, json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "no remote knowledge folders") {
		t.Fatalf("a call without a folder: %v", err)
	}
	withRemoteFolders(f, assistantwire.KBRemoteFolder{Name: "notes", Machine: "notes-node", KnowledgeFolder: devicewire.KnowledgeFolder{Path: "~/notes"}})
	var names []string
	for _, tool := range c.FolderTools(ctx) {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{FolderSearchTool, FolderReadTool}) {
		t.Fatalf("tools with a folder: %v", names)
	}
	f.mu.Lock()
	f.hello.KB.Off = true
	f.mu.Unlock()
	if got := c.FolderTools(ctx); got != nil {
		t.Fatalf("tools with the knowledge base off: %+v", got)
	}
	for name, want := range map[string]bool{FolderSearchTool: true, FolderReadTool: true, "kb_search": false, "": false} {
		if IsFolderTool(name) != want {
			t.Errorf("IsFolderTool(%q) = %v", name, !want)
		}
	}
}

// A folder's search and read go to its computer with the folder's policy, and what fails says why in the tool's
// words: no such folder, one configured twice, one with no computer, a search with no query, a computer that is not
// there, and a node that could not do it.
func TestFolderToolAsksTheFoldersComputer(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub()
	c := newKBService(t, f)
	notes := devicewire.KnowledgeFolder{Path: "~/notes", ExcludeDirs: []string{"private"}}
	withRemoteFolders(f,
		assistantwire.KBRemoteFolder{Name: "notes", Machine: "notes-node", KnowledgeFolder: notes},
		assistantwire.KBRemoteFolder{Name: "twice", Machine: "a", KnowledgeFolder: devicewire.KnowledgeFolder{Path: "~/a"}},
		assistantwire.KBRemoteFolder{Name: "twice", Machine: "b", KnowledgeFolder: devicewire.KnowledgeFolder{Path: "~/b"}},
		assistantwire.KBRemoteFolder{Name: "everywhere", Machine: assistantwire.DeviceAll, KnowledgeFolder: devicewire.KnowledgeFolder{Path: "~/x"}},
	)
	var asked []any
	var fail error
	f.HandleCalls(func(_ context.Context, target, method string, params any) (any, error) {
		if target != "notes-node" {
			t.Errorf("%s asked of %s", method, target)
		}
		asked = append(asked, params)
		if fail != nil {
			return nil, fail
		}
		switch method {
		case devicewire.KnowledgeSearch:
			return devicewire.KnowledgeSearchResult{Paths: []string{"reference.md"}}, nil
		case devicewire.KnowledgeRead:
			return devicewire.KnowledgeReadResult{Text: "synthetic notes"}, nil
		}
		return nil, errors.New("unexpected " + method)
	})
	call := func(name, args string) (string, error) {
		t.Helper()
		return c.FolderTool(ctx, name, json.RawMessage(args))
	}

	if out, err := call(FolderSearchTool, `{}`); err != nil || out != `["notes","twice","twice","everywhere"]` {
		t.Fatalf("the folders' list: %s, %v", out, err)
	}
	for _, tc := range []struct{ name, args, want string }{
		{FolderSearchTool, `{"source":"other","query":"x"}`, `unknown knowledge folder "other"`},
		{FolderReadTool, `{"path":"a.md"}`, `unknown knowledge folder ""`},
		{FolderSearchTool, `{"source":"twice","query":"x"}`, "configured more than once"},
		{FolderReadTool, `{"source":"everywhere","path":"a.md"}`, "needs a computer and folder path"},
		{FolderSearchTool, `{"source":"notes","query":"  "}`, "needs a query"},
	} {
		if _, err := call(tc.name, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s: %v, want %q", tc.name, tc.args, err, tc.want)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("a refused call reached the node: %+v", asked)
	}

	if out, err := call(FolderSearchTool, `{"source":"notes","query":"synthesis"}`); err != nil || !strings.Contains(out, "reference.md") {
		t.Fatalf("search: %s, %v", out, err)
	}
	if out, err := call(FolderReadTool, `{"source":"notes","path":"reference.md"}`); err != nil || !strings.Contains(out, "synthetic notes") {
		t.Fatalf("read: %s, %v", out, err)
	}
	if len(asked) != 2 {
		t.Fatalf("node calls: %+v", asked)
	}
	if got, ok := asked[0].(devicewire.KnowledgeSearchRequest); !ok || got.Query != "synthesis" || got.Limit != 40 || got.Path != notes.Path || !slices.Equal(got.ExcludeDirs, notes.ExcludeDirs) {
		t.Errorf("search request: %+v", asked[0])
	}
	if got, ok := asked[1].(devicewire.KnowledgeReadRequest); !ok || got.Path != "reference.md" || got.KnowledgeFolder.Path != notes.Path {
		t.Errorf("read request: %+v", asked[1])
	}

	for _, tc := range []struct {
		err  error
		want string
	}{
		{apierr.ErrOffline, "is unreachable"},
		{assistantwire.ErrNoDevice, "is unreachable"},
		{errors.New("permission denied"), "could not be searched"},
	} {
		fail = tc.err
		if _, err := call(FolderSearchTool, `{"source":"notes","query":"synthesis"}`); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("node error %v: %v, want %q", tc.err, err, tc.want)
		}
	}
	fail = errors.New("permission denied")
	if _, err := call(FolderReadTool, `{"source":"notes","path":"reference.md"}`); err == nil || !strings.Contains(err.Error(), "could not be read") {
		t.Errorf("read error: %v", err)
	}
}
