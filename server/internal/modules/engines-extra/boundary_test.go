package enginesextra

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Only the composition root connects a driver to the node. Check every build
// variant, including the platform-specific helpers and live tests.
func TestDriversDoNotImportNode(t *testing.T) {
	paths, err := filepath.Glob("*/*.go")
	if err != nil || len(paths) == 0 {
		t.Fatalf("finding driver sources: %v (%d files)", err, len(paths))
	}
	const node = "github.com/nwverse/persona/server/internal/node"
	for _, path := range paths {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			name, _ := strconv.Unquote(spec.Path.Value)
			if name == node || strings.HasPrefix(name, node+"/") {
				t.Errorf("%s imports %s directly", path, name)
			}
		}
	}
}
