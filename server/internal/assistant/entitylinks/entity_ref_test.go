package entitylinks

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestToEntityRef(t *testing.T) {
	t.Run("maps PR resource with human_reference role and clickable URI", func(t *testing.T) {
		res := proto.ResourceEntity{
			ID:    "pr-409",
			Kind:  proto.ResourceEntityPR,
			URI:   "https://git.example.com/org/repo/pull/409",
			Title: "Stabilize worker drain",
		}
		ref, err := ToEntityRef(res, "entity_pr", entityref.IDRoleHumanReference())
		if err != nil {
			t.Fatalf("ToEntityRef: %v", err)
		}
		if ref.Ref() != "entity_pr" || ref.Kind() != entityref.KindPR() || ref.MachineKey() != "pr-409" ||
			ref.Role() != entityref.IDRoleHumanReference() ||
			ref.ProvenanceSource() != entityref.SourceTool() || ref.ProvenanceScope() != "entitylinks" {
			t.Fatalf("unexpected ref fields: %+v", ref)
		}
		if got := ref.ProjectHuman(); got != "[Stabilize worker drain](https://git.example.com/org/repo/pull/409)" {
			t.Fatalf("ProjectHuman() = %q", got)
		}

		defaultHumanRef, err := ToEntityRef(res, "", entityref.IDRoleHumanReference())
		if err != nil {
			t.Fatalf("ToEntityRef default human alias: %v", err)
		}
		if defaultHumanRef.Ref() != "resource:pr-409" {
			t.Fatalf("default human_reference alias = %q, want %q", defaultHumanRef.Ref(), "resource:pr-409")
		}
	})

	t.Run("uses opaque default alias for internal_key so context line never leaks raw key", func(t *testing.T) {
		named := proto.ResourceEntity{
			ID:    "doc-501410",
			Kind:  proto.ResourceEntityDoc,
			Title: "Release Checklist",
		}
		ref, err := ToEntityRef(named, "", entityref.IDRoleInternalKey())
		if err != nil {
			t.Fatalf("ToEntityRef: %v", err)
		}
		if !strings.HasPrefix(ref.Ref(), "doc:") || strings.Contains(ref.Ref(), "doc-501410") {
			t.Fatalf("expected opaque internal_key default alias, got %q", ref.Ref())
		}
		if ctx := ref.ProjectContextLine(); strings.Contains(ctx, "doc-501410") {
			t.Fatalf("ProjectContextLine leaked raw internal_key: %q", ctx)
		}

		unnamed := proto.ResourceEntity{
			ID:   "doc-501410",
			Kind: proto.ResourceEntityDoc,
		}
		refUnnamed, err := ToEntityRef(unnamed, "", entityref.IDRoleInternalKey())
		if err != nil {
			t.Fatalf("ToEntityRef(unnamed): %v", err)
		}
		if got := refUnnamed.ProjectHuman(); got != "unnamed doc, id doc-501410" {
			t.Fatalf("ProjectHuman() = %q, want %q", got, "unnamed doc, id doc-501410")
		}
	})

	t.Run("gracefully omits benign non-HTTP URIs while preserving metadata", func(t *testing.T) {
		benignURIs := []string{
			"file:///workspace/docs/rfc.md",
			"docs/design.md",
			"git://git.example.com/org/repo.git",
			"ssh://git@git.example.com/org/repo.git",
			"mailto:alice@example.com",
		}
		for _, uri := range benignURIs {
			ref, err := ToEntityRef(proto.ResourceEntity{
				ID:    "doc-local",
				Kind:  proto.ResourceEntityDoc,
				URI:   uri,
				Title: "Local Architecture RFC",
			}, "", entityref.IDRoleInternalKey())
			if err != nil {
				t.Fatalf("ToEntityRef(uri=%q): unexpected error: %v", uri, err)
			}
			if ref.HasDisplayURL() || ref.DisplayName() != "Local Architecture RFC" || ref.MachineKey() != "doc-local" {
				t.Fatalf("ToEntityRef(uri=%q): unexpected ref %+v", uri, ref)
			}
		}
	})

	t.Run("maps branch, commit, issue, link, note, and empty kind cleanly", func(t *testing.T) {
		cases := []struct {
			in   proto.ResourceEntityKind
			want entityref.EntityKind
		}{
			{proto.ResourceEntityIssue, entityref.KindIssue()},
			{proto.ResourceEntityBranch, entityref.KindRepo()},
			{proto.ResourceEntityCommit, entityref.KindRepo()},
			{proto.ResourceEntityNote, entityref.KindDoc()},
			{proto.ResourceEntityLink, entityref.KindDoc()},
			{"", entityref.KindDoc()},
		}
		for _, tc := range cases {
			ref, err := ToEntityRef(proto.ResourceEntity{
				ID:    "res-1",
				Kind:  tc.in,
				Title: "Example Item",
			}, "", entityref.IDRoleInternalKey())
			if err != nil {
				t.Fatalf("ToEntityRef(kind=%q): %v", tc.in, err)
			}
			if ref.Kind() != tc.want {
				t.Fatalf("kind %q mapped to %v, want %v", tc.in, ref.Kind(), tc.want)
			}
		}
	})

	t.Run("fails closed on invalid role, empty id, unsupported kind, unsafe URI, or control chars", func(t *testing.T) {
		cases := []struct {
			name  string
			res   proto.ResourceEntity
			alias string
			role  entityref.IDRole
		}{
			{"zero role", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc}, "", entityref.IDRole{}},
			{"empty id", proto.ResourceEntity{ID: "", Kind: proto.ResourceEntityDoc}, "a1", entityref.IDRoleInternalKey()},
			{"unsupported kind", proto.ResourceEntity{ID: "res-1", Kind: "bogus"}, "", entityref.IDRoleInternalKey()},
			{"javascript uri", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc, URI: "javascript:alert(1)"}, "", entityref.IDRoleInternalKey()},
			{"data uri", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc, URI: "data:text/html,hi"}, "", entityref.IDRoleInternalKey()},
			{"vbscript uri", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc, URI: "vbscript:msgbox(1)"}, "", entityref.IDRoleInternalKey()},
			{"malformed https backslash uri", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc, URI: `https://evil.example\@good.example/path`}, "", entityref.IDRoleInternalKey()},
			{"trailing newline in id", proto.ResourceEntity{ID: "res-1\n", Kind: proto.ResourceEntityDoc}, "", entityref.IDRoleInternalKey()},
			{"leading tab in id", proto.ResourceEntity{ID: "\tres-1", Kind: proto.ResourceEntityDoc}, "", entityref.IDRoleInternalKey()},
			{"trailing newline in refAlias", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc}, "a1\n", entityref.IDRoleInternalKey()},
			{"leading cr in refAlias", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc}, "\ra1", entityref.IDRoleInternalKey()},
			{"control char in local uri", proto.ResourceEntity{ID: "res-1", Kind: proto.ResourceEntityDoc, URI: "file:///workspace/a\n"}, "", entityref.IDRoleInternalKey()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := ToEntityRef(tc.res, tc.alias, tc.role); err == nil {
					t.Fatalf("expected error for %s", tc.name)
				}
			})
		}
	})
}
