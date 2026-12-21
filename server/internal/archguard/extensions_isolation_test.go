package archguard

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestTopLevelExtensionsIsolation enforces the monorepo firewall for top-level
// marketplace extensions under extensions/<id>/: no extension Go file may import
// Persona Core server packages (server/**) or another sibling extension
// (extensions/<other>). Extensions talk to Persona strictly through sdk/go and
// pluginkit.
func TestTopLevelExtensionsIsolation(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join(serverDir, ".."))
	extRoot := filepath.Join(repoRoot, "extensions")
	entries, err := os.ReadDir(extRoot)
	if err != nil {
		if os.IsNotExist(err) {
			t.Skip("top-level extensions/ directory not present in this checkout")
		}
		t.Fatalf("read extensions/: %v", err)
	}

	const (
		serverModPrefix    = "github.com/nwverse/persona/server"
		legacyExtModPrefix = "github.com/nwverse/persona-extensions/extensions/"
		monoExtModPrefix   = "github.com/nwverse/persona/extensions/"
	)

	fset := token.NewFileSet()
	var violations []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		extID := entry.Name()
		extDir := filepath.Join(extRoot, extID)
		err := filepath.WalkDir(extDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", "node_modules", "dist", "build", "testdata":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				// Let the extension's own go build/test report syntax errors.
				return nil
			}
			rel, _ := filepath.Rel(repoRoot, path)
			rel = filepath.ToSlash(rel)
			for _, imp := range file.Imports {
				impPath, unquoteErr := strconv.Unquote(imp.Path.Value)
				if unquoteErr != nil {
					continue
				}
				if impPath == serverModPrefix || strings.HasPrefix(impPath, serverModPrefix+"/") {
					violations = append(violations, fmt.Sprintf("%s imports forbidden Core server package %q (use sdk/go or pluginkit)", rel, impPath))
					continue
				}
				for _, prefix := range []string{legacyExtModPrefix, monoExtModPrefix} {
					if strings.HasPrefix(impPath, prefix) {
						rest := strings.TrimPrefix(impPath, prefix)
						otherID, _, _ := strings.Cut(rest, "/")
						if otherID != "" && otherID != extID {
							violations = append(violations, fmt.Sprintf("%s imports sibling extension %q (extensions must stay isolated)", rel, impPath))
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", extDir, err)
		}
	}
	for _, v := range violations {
		t.Error(v)
	}
}
