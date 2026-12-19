package webindex

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

// A position names the source file of the run it falls in; code the bundler wrote, a position past the file's end, a
// script file the index lacks and a broken index name none.
func TestSource(t *testing.T) {
	fsys := fstest.MapFS{
		"offsets.json": {Data: []byte(`{"files": ["web/src/App.tsx", "node_modules/react-dom"],
			"scripts": {"App-P3jYeJwi.js": [0, -1, 20, 0, 900, 1, 4000, 0, 4100, -1]}}`)},
		"broken.json": {Data: []byte(`{"files": [`)},
	}
	ix := read(fsys, "offsets.json")
	for _, c := range []struct {
		file string
		pos  int64
		want string
	}{
		{"assets/App-P3jYeJwi.js", 0, ""}, {"assets/App-P3jYeJwi.js", 19, ""},
		{"assets/App-P3jYeJwi.js", 20, "web/src/App.tsx"}, {"assets/App-P3jYeJwi.js", 899, "web/src/App.tsx"},
		{"App-P3jYeJwi.js", 900, "node_modules/react-dom"}, {"admin/assets/App-P3jYeJwi.js", 4050, "web/src/App.tsx"},
		{"assets/App-P3jYeJwi.js", 4100, ""}, {"assets/App-P3jYeJwi.js", 99999, ""}, {"assets/App-P3jYeJwi.js", -1, ""},
		{"assets/App-Cf3kGcM7.js", 30, ""},
	} {
		if got := ix.source(c.file, c.pos); got != c.want {
			t.Errorf("%s at %d: %q, want %q", c.file, c.pos, got, c.want)
		}
	}
	if got := read(fsys, "broken.json").source("App-P3jYeJwi.js", 30); got != "" {
		t.Errorf("a broken index named %q", got)
	}
	if got := read(fsys, "missing.json").source("App-P3jYeJwi.js", 30); got != "" {
		t.Errorf("no index named %q", got)
	}
	// this build's own: without an index (any build but a release's) it names nothing
	if _, err := fs.Stat(data, "data/offsets.json"); err != nil {
		if got := Source("assets/App-P3jYeJwi.js", 30); got != "" {
			t.Errorf("a build without an index named %q", got)
		}
	}
}
