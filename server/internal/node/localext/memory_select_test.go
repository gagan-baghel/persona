package localext

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListReadsOnlySelectedFiles(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"shared.md":  "PUBLIC_SELECTED_FACT",
		"private.md": "UNSELECTED_PRIVATE_FACT",
		"MEMORY.md":  "PRIVATE_INDEX",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := List(dir, []string{"shared.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != "shared.md" || files[0].Content() != "PUBLIC_SELECTED_FACT" {
		t.Fatalf("selected files = %+v", files)
	}
	if _, err := List(dir, []string{"MEMORY.md"}); err == nil {
		t.Fatal("MEMORY.md index must not be selectable")
	}
	if _, err := List(dir, []string{"../private.md"}); err == nil {
		t.Fatal("a path-like name must be rejected")
	}
}
