package kbtools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
)

func TestKBSearchAliasHeaderOnlyWhenExpanded(t *testing.T) {
	h := newHost(t)
	if err := h.e.Store.PutItem(&kb.Item{Kind: kb.KindDoc, ID: "alpha-note", Title: "Alpha", Content: "alpha synonym"}); err != nil {
		t.Fatal(err)
	}
	writeToolLexicon(t, h, `{"version":1,"equivalents":[["阿尔法","alpha"]]}`)

	h.e.AliasExpand = false
	off := h.tool(t, context.Background(), "kb_search", `{"query":"阿尔法","kind":"docs","messages":false}`)
	header := searchHeader(t, off)
	if _, exists := header["alias_expanded"]; exists {
		t.Fatalf("disabled expansion added header: %s", off)
	}

	h.e.AliasExpand = true
	on := h.tool(t, context.Background(), "kb_search", `{"query":"阿尔法","kind":"docs","messages":false}`)
	header = searchHeader(t, on)
	if header["alias_expanded"] != true || !strings.Contains(on, "docs/alpha-note") {
		t.Fatalf("expanded search = %s", on)
	}
	if header["total_candidates"].(float64) < 1 {
		t.Fatalf("total_candidates = %v", header["total_candidates"])
	}
}

func TestKBListDomainGroupsTopicsOnly(t *testing.T) {
	h := newHost(t)
	writeTopicMeta(t, h, "platform", "平台", "", 0)
	writeTopicMeta(t, h, "child", "子主题", "platform", 1)
	writeTopicMeta(t, h, "other", "Other", "", 1)
	writeToolLexicon(t, h, `{"version":1,"domains":[{"id":"platform","names":["平台","Platform"],"terms":["网关"]}]}`)

	plain := h.tool(t, context.Background(), "kb_list", `{"kind":"topics"}`)
	if strings.Contains(plain, "## ") {
		t.Fatalf("default topic list gained headers: %s", plain)
	}
	grouped := h.tool(t, context.Background(), "kb_list", `{"kind":"topics","group":"domain"}`)
	if !strings.Contains(grouped, "## 平台 (1)") || !strings.Contains(grouped, "## 未归类 (1)") ||
		strings.Index(grouped, "## 平台") > strings.Index(grouped, "child") ||
		strings.Index(grouped, "## 未归类") > strings.Index(grouped, "other") {
		t.Fatalf("domain grouping = %s", grouped)
	}
}

func TestKBGetSuggestsKindQualifiedAliasCandidate(t *testing.T) {
	h := newHost(t)
	writeToolLexicon(t, h, `{"version":1,"equivalents":[["阿尔法","alpha"]]}`)
	if err := h.e.Store.PutProject(&kb.Project{Slug: "alpha", Name: "Alpha", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	_, err := New(h).Tool(context.Background(), "kb_get", json.RawMessage(`{"kind":"projects","id":"阿尔法"}`))
	if err == nil || !strings.Contains(err.Error(), "projects/alpha") {
		t.Fatalf("kb_get error = %v, want projects/alpha suggestion", err)
	}
}

func writeToolLexicon(t *testing.T, h *fakeHost, body string) {
	t.Helper()
	path := filepath.Join(h.e.Store.Dir, ".lexicon.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h.e.ReloadLexicon()
}

func writeTopicMeta(t *testing.T, h *fakeHost, slug, name, parent string, points int) {
	t.Helper()
	topic := kb.Topic{Slug: slug, Name: name, Parent: parent, Points: points}
	raw, err := json.Marshal(topic)
	if err != nil {
		t.Fatal(err)
	}
	path := h.e.Store.Path(kb.KindTopic, slug, "meta.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestKBGetSuggestionWithoutLexiconAndOutwardFilter(t *testing.T) {
	h := newHost(t)
	writeTopicMeta(t, h, "alpha-topic", "Alpha", "", 1)
	args := json.RawMessage(`{"kind":"projects","id":"alpha"}`)
	_, err := New(h).Tool(context.Background(), "kb_get", args)
	if err == nil || !strings.Contains(err.Error(), "topics/alpha-topic") {
		t.Fatalf("owner without lexicon should get a direct joint-index suggestion: %v", err)
	}

	h.outward = true
	_, err = New(h).Tool(context.Background(), "kb_get", args)
	if err == nil {
		t.Fatal("outward missing entity unexpectedly resolved")
	}
	if strings.Contains(err.Error(), "topics/alpha-topic") {
		t.Fatalf("outward reader received a cross-kind topic suggestion: %v", err)
	}
}

func searchHeader(t *testing.T, out string) map[string]any {
	t.Helper()
	line, _, ok := strings.Cut(out, "\n")
	if !ok {
		t.Fatalf("search output has no header line: %q", out)
	}
	var header map[string]any
	if err := json.Unmarshal([]byte(line), &header); err != nil {
		t.Fatalf("search header %q: %v", line, err)
	}
	return header
}
