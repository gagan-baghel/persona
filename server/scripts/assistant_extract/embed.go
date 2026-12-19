package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// embedMove is a file or directory, relative to the package directory, that a moving file's //go:embed line names. It
// moves to the same place relative to the new package, so the line stays as it is.
type embedMove struct {
	path string
	by   []string // the moving files that embed it
}

// findEmbeds finds what the set's //go:embed lines name. Every Go file of the directory counts, whatever the platform,
// the tags and -tests leave out: one the rest of the package embeds too stays where it is, as a TODO.
func (pl *plan) findEmbeds() error {
	entries, err := os.ReadDir(pl.p.dir)
	if err != nil {
		return err
	}
	moves, stays := map[string][]string{}, map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") {
			continue
		}
		f := pl.p.files[n]
		if f == nil {
			if f, err = parser.ParseFile(token.NewFileSet(), filepath.Join(pl.p.dir, n), nil, parser.ParseComments); err != nil {
				return err
			}
		}
		moving := pl.inSet[n] || (slices.Contains(pl.p.other, n) && pl.inSetFile(n))
		for _, pattern := range embedPatterns(f) {
			for _, m := range embedMatches(pl.p.dir, pattern) {
				if moving {
					moves[m] = append(moves[m], n)
				} else {
					stays[m] = true
				}
			}
		}
	}
	sharedParents := map[string]bool{}
	for _, m := range sortedKeys(moves) {
		shared := false
		for s := range stays {
			shared = shared || s == m || strings.HasPrefix(s, m+"/") || strings.HasPrefix(m, s+"/")
		}
		for p := range sharedParents {
			shared = shared || strings.HasPrefix(m, p+"/")
		}
		if shared {
			sharedParents[m] = true
			pl.todo[filepath.Join(pl.o.dir, m)+": the set and the rest of the package both embed it: it stays; copy it"] = true
			continue
		}
		covered := false
		for i := range pl.embeds {
			if strings.HasPrefix(m, pl.embeds[i].path+"/") {
				pl.embeds[i].by = append(pl.embeds[i].by, moves[m]...)
				slices.Sort(pl.embeds[i].by)
				pl.embeds[i].by = slices.Compact(pl.embeds[i].by)
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		by := append([]string(nil), moves[m]...)
		slices.Sort(by)
		pl.embeds = append(pl.embeds, embedMove{path: m, by: slices.Compact(by)})
	}
	return nil
}

// embedPatterns are the patterns of f's //go:embed lines: separated by spaces, or quoted as Go strings.
func embedPatterns(f *ast.File) []string {
	var out []string
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			s, ok := strings.CutPrefix(c.Text, "//go:embed")
			if !ok || (s != "" && s[0] != ' ' && s[0] != '\t') {
				continue
			}
			for s = strings.TrimSpace(s); s != ""; s = strings.TrimSpace(s) {
				if s[0] == '"' || s[0] == '`' {
					q, err := strconv.QuotedPrefix(s)
					if err != nil {
						break
					}
					p, _ := strconv.Unquote(q)
					out, s = append(out, p), s[len(q):]
					continue
				}
				i := strings.IndexAny(s, " \t")
				if i < 0 {
					i = len(s)
				}
				out, s = append(out, s[:i]), s[i:]
			}
		}
	}
	return out
}

// embedMatches are the files and directories, relative to dir and slash-separated, an embed pattern names.
func embedMatches(dir, pattern string) []string {
	ms, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(pattern, "all:"))))
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		if rel, err := filepath.Rel(dir, m); err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	return out
}
