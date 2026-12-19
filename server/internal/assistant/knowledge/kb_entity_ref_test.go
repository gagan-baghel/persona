package knowledge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/kb"
)

func TestProjectKBEntityRefAndOutwardLine(t *testing.T) {
	t.Run("display-first with name and url never leaks raw internal key in outward line", func(t *testing.T) {
		ref, err := ProjectKBEntityRef(
			kb.KindProject,
			"Platform Roadmap",
			"https://ops.example.com/projects/alpha",
			"proj-902104",
			"workspace-main",
		)
		if err != nil {
			t.Fatalf("ProjectKBEntityRef: %v", err)
		}
		if ref.Kind() != entityref.KindProject() || ref.Role() != entityref.IDRoleInternalKey() ||
			ref.ProvenanceSource() != entityref.SourceKB() || ref.ProvenanceScope() != "workspace-main" ||
			ref.MachineKey() != "proj-902104" {
			t.Fatalf("unexpected projected ref metadata: %+v", ref)
		}
		if strings.Contains(ref.Ref(), "proj-902104") || !strings.HasPrefix(ref.Ref(), "project:") {
			t.Fatalf("expected opaque hash handle ref alias, got %q", ref.Ref())
		}
		if got := ref.ProjectHuman(); got != "[Platform Roadmap](https://ops.example.com/projects/alpha)" {
			t.Fatalf("ProjectHuman() = %q", got)
		}
		line, err := FormatOutwardEntityLine(
			kb.KindProject,
			"Platform Roadmap",
			"https://ops.example.com/projects/alpha",
			"proj-902104",
			"workspace-main",
		)
		if err != nil {
			t.Fatalf("FormatOutwardEntityLine: %v", err)
		}
		if !strings.HasPrefix(line, "- [Platform Roadmap](https://ops.example.com/projects/alpha) [ref=project:") ||
			!strings.HasSuffix(line, ", kind=project]") {
			t.Fatalf("FormatOutwardEntityLine() = %q", line)
		}
		if strings.Contains(line, "proj-902104") {
			t.Fatalf("FormatOutwardEntityLine leaked raw internal key: %q", line)
		}
	})

	t.Run("display name only never leaks raw internal key in human or context line", func(t *testing.T) {
		ref, err := ProjectKBEntityRef(kb.KindPerson, "Alice Lin", "", "person-441820", "directory")
		if err != nil {
			t.Fatalf("ProjectKBEntityRef: %v", err)
		}
		if got := ref.ProjectHuman(); got != "Alice Lin" {
			t.Fatalf("ProjectHuman() = %q, want %q", got, "Alice Lin")
		}
		if ctx := ref.ProjectContextLine(); strings.Contains(ctx, "person-441820") {
			t.Fatalf("ProjectContextLine leaked raw internal key: %q", ctx)
		}
	})

	t.Run("unnamed fallback uses anti-hallucination representation", func(t *testing.T) {
		ref, err := ProjectKBEntityRef(kb.KindChat, "", "", "chat-849201", "messaging")
		if err != nil {
			t.Fatalf("ProjectKBEntityRef: %v", err)
		}
		if got := ref.ProjectHuman(); got != "unnamed chat, id chat-849201" {
			t.Fatalf("ProjectHuman() = %q, want %q", got, "unnamed chat, id chat-849201")
		}
		line, err := FormatOutwardEntityLine(kb.KindChat, "", "", "chat-849201", "messaging")
		if err != nil {
			t.Fatalf("FormatOutwardEntityLine: %v", err)
		}
		if !strings.HasPrefix(line, "- unnamed chat, id chat-849201 ") {
			t.Fatalf("FormatOutwardEntityLine() = %q, want unnamed fallback prefix", line)
		}
	})

	t.Run("maps kb.KindTopic and singular topic to entityref.KindDoc", func(t *testing.T) {
		for _, k := range []string{kb.KindTopic, "topic"} {
			ref, err := ProjectKBEntityRef(k, "Search Indexing", "", "topic-101", "kb")
			if err != nil {
				t.Fatalf("ProjectKBEntityRef(%q): %v", k, err)
			}
			if ref.Kind() != entityref.KindDoc() {
				t.Fatalf("kind %q mapped to %v, want doc", k, ref.Kind())
			}
		}
	})

	t.Run("project from kb.Detail reads meta name, url, and source", func(t *testing.T) {
		d := &kb.Detail{
			Kind: kb.KindChat,
			ID:   "chat-501410",
			Meta: json.RawMessage(`{"name":"Operations Chat","source":"messaging","source_url":"https://ops.example.com/chats/501410"}`),
		}
		ref, err := ProjectKBDetailEntityRef("", d, "")
		if err != nil {
			t.Fatalf("ProjectKBDetailEntityRef: %v", err)
		}
		if got := ref.ProjectHuman(); got != "[Operations Chat](https://ops.example.com/chats/501410)" {
			t.Fatalf("ProjectHuman() = %q", got)
		}
		if ref.ProvenanceScope() != "messaging" {
			t.Fatalf("ProvenanceScope() = %q, want %q", ref.ProvenanceScope(), "messaging")
		}
	})

	t.Run("kb.Detail skips benign non-HTTP URIs and selects first valid HTTP(S) URL", func(t *testing.T) {
		localOnly := &kb.Detail{
			Kind: kb.KindDoc,
			ID:   "doc-local-1",
			Meta: json.RawMessage(`{"title":"Local RFC","url":"file:///workspace/docs/rfc.md","source_urls":["docs/design.md","ssh://git@git.example.com/org/repo.git"]}`),
		}
		ref, err := ProjectKBDetailEntityRef("", localOnly, "kb")
		if err != nil {
			t.Fatalf("ProjectKBDetailEntityRef(localOnly): %v", err)
		}
		if ref.HasDisplayURL() || ref.DisplayName() != "Local RFC" || ref.ProjectHuman() != "Local RFC" {
			t.Fatalf("expected benign local URIs omitted while keeping title: %+v", ref)
		}

		mixed := &kb.Detail{
			Kind: kb.KindDoc,
			ID:   "doc-mixed-1",
			Meta: json.RawMessage(`{"title":"Design Spec","url":"file:///workspace/docs/spec.md","source_urls":["docs/spec.md","https://docs.example.com/spec"]}`),
		}
		refMixed, err := ProjectKBDetailEntityRef("", mixed, "kb")
		if err != nil {
			t.Fatalf("ProjectKBDetailEntityRef(mixed): %v", err)
		}
		if refMixed.DisplayURL() != "https://docs.example.com/spec" {
			t.Fatalf("expected fallback to first HTTP(S) source_url, got %q", refMixed.DisplayURL())
		}
	})

	t.Run("rejects dangerous schemes, control chars, unsupported kind, and nil detail", func(t *testing.T) {
		if _, err := ProjectKBEntityRef(kb.KindDoc, "Spec", "javascript:alert(1)", "doc-1001", "kb"); err == nil {
			t.Fatal("expected error for unsafe URL")
		}
		if _, err := ProjectKBEntityRef("unknown-kind", "X", "", "id-1", "kb"); err == nil {
			t.Fatal("expected error for unsupported kind")
		}
		if _, err := ProjectKBDetailEntityRef(kb.KindDoc, nil, "kb"); err == nil {
			t.Fatal("expected error for nil kb.Detail")
		}
		for _, metaJSON := range []string{
			`{"title":"Bad JS","url":"javascript:alert(1)"}`,
			`{"title":"Bad Data","source_url":"data:text/html,hi"}`,
			`{"title":"Bad VB","source_urls":["https://docs.example.com/ok","vbscript:msgbox(1)"]}`,
			`{"title":"Bad Control","url":"file:///workspace/a\nb"}`,
		} {
			d := &kb.Detail{Kind: kb.KindDoc, ID: "doc-bad", Meta: json.RawMessage(metaJSON)}
			if _, err := ProjectKBDetailEntityRef("", d, "kb"); err == nil {
				t.Fatalf("expected fail-closed error for %s", metaJSON)
			}
		}
	})
}
