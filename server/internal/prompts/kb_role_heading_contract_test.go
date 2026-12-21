package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectRoleHeadingMatchesKnowledgeMaps(t *testing.T) {
	for _, tc := range []struct{ language, heading string }{
		{"English", "## My role"},
		{"日本語", "## " + string([]rune{0x79c1, 0x306e, 0x5f79, 0x5272})},
		{"", "## " + string([]rune{0x6211, 0x7684, 0x89d2, 0x8272})},
	} {
		rendered := RenderKBProject(KBOwner{Language: tc.language, Owner: "Synthetic Owner"})
		if !strings.Contains(rendered, tc.heading) {
			t.Errorf("project prompt %q lacks stable role heading %q", tc.language, tc.heading)
		}
	}
	// Every client folds the role section by the legacy Chinese heading even when its own labels are localized.
	marker := string([]rune{0x6211, 0x7684, 0x89d2, 0x8272})
	for _, path := range []string{
		"web/src/lib/kb-map.ts",
		"apple/Persona/Views/Knowledge/KBTopics.swift",
		"android/module/knowledge-ui/src/main/kotlin/persona/module/knowledge/KnowledgeMap.kt",
		"harmony/entry/src/main/ets/core/KnowledgeMapOutline.ts",
	} {
		repoRoot := filepath.Join("..", "..", "..")
		clientRoot := strings.Split(filepath.ToSlash(path), "/")[0]
		if _, err := os.Stat(filepath.Join(repoRoot, clientRoot)); err != nil {
			if os.IsNotExist(err) {
				t.Skipf("client root %s/ is not checked out, so the cross-client heading contract cannot run", clientRoot)
			}
			t.Fatalf("stat client root %s/: %v", clientRoot, err)
		}
		raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(path)))
		if err != nil {
			t.Fatalf("read knowledge map contract %s: %v", path, err)
		}
		if !strings.Contains(string(raw), marker) {
			t.Errorf("%s no longer recognizes the stable project role heading", path)
		}
	}
}
