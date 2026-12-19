// Package webindex is the web app's script files as the build that made them indexed them: where in each file the code
// of each file of the app's source (or of a package it uses) runs, so the manager can name the source file a long
// frame's longest script ran in from the script file's name and a character position (telemetry.WebSource, docs/web/
// web.md "Telemetry"). The index is data/offsets.json, built into the manager by the release from the web build it
// publishes (data/README.md); without it every position is unknown. Browsers are never sent it.
//
//persona:layer library
package webindex

import (
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"sort"
	"sync"
)

// data holds offsets.json when the build that made this program wrote it there, and a README.
//
//go:embed all:data
var data embed.FS

// index is offsets.json: the source files, and each script file's runs by its name ("App-P3jYeJwi.js"), in order of
// their start, as pairs of the character a run starts at and the index of its source file (-1: none of them, code the
// bundler wrote). A script file's last run is its length and -1.
type index struct {
	Files   []string           `json:"files"`
	Scripts map[string][]int64 `json:"scripts"`
}

// built is this program's index, read once; empty when it has none or cannot read it.
var built = sync.OnceValue(func() index { return read(data, "data/offsets.json") })

func read(fsys fs.FS, name string) index {
	var ix index
	b, err := fs.ReadFile(fsys, name)
	if err != nil || json.Unmarshal(b, &ix) != nil {
		return index{}
	}
	return ix
}

// Source is the file of the app's source the character pos of the script file (its name, with any directory)
// falls in, as the index names it ("web/src/App.tsx", "node_modules/react-dom"); "" when the index has no such file,
// or that character is in none of the sources.
func Source(file string, pos int64) string { return built().source(file, pos) }

func (ix index) source(file string, pos int64) string {
	runs := ix.Scripts[path.Base(file)]
	n := len(runs) / 2
	// the last run that starts at pos or before it
	i := sort.Search(n, func(i int) bool { return runs[2*i] > pos }) - 1
	if pos < 0 || i < 0 {
		return ""
	}
	if f := runs[2*i+1]; f >= 0 && f < int64(len(ix.Files)) {
		return ix.Files[f]
	}
	return ""
}
