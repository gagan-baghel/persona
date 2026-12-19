package kb

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

type agentBackground struct {
	Path      string
	Text      string
	UpdatedAt time.Time
}

// SearchAgentBackground only opens summary.md in real project and topic directories.
// The caller has validated scope and query through SearchAgentNotes.
func SearchAgentBackground(ctx context.Context, archive, scope, query string) (matches []agentBackground, truncated bool) {
	root, err := os.OpenRoot(archive)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	query = strings.ToLower(strings.TrimSpace(query))
	for _, kind := range []string{KindProject, KindTopic} {
		if scope != "" && scope != kind {
			continue
		}
		category, err := openAgentNoteDir(root, kind)
		if err != nil {
			continue
		}
		entries, capped := searchAgentBackgroundCategory(ctx, category, kind, query, agentNoteMatches-len(matches))
		category.Close()
		matches = append(matches, entries...)
		truncated = truncated || capped
		if len(matches) == agentNoteMatches {
			break
		}
	}
	slices.SortFunc(matches, func(a, b agentBackground) int { return strings.Compare(a.Path, b.Path) })
	return
}

func searchAgentBackgroundCategory(ctx context.Context, category *os.Root, kind, query string, left int) ([]agentBackground, bool) {
	dir, err := category.Open(".")
	if err != nil {
		return nil, true
	}
	defer dir.Close()
	entries, err := dir.ReadDir(agentNoteEntries + 1)
	if err != nil && err != io.EOF {
		return nil, true
	}
	truncated := len(entries) > agentNoteEntries
	var matches []agentBackground
	for _, entry := range entries[:min(len(entries), agentNoteEntries)] {
		if ctx.Err() != nil {
			return matches, true
		}
		slug := entry.Name()
		if !entry.IsDir() || !agentNoteID(slug) {
			continue
		}
		const file = "summary.md"
		body, updated, err := readAgentPublication(category, slug, file)
		if err != nil || !strings.Contains(strings.ToLower(slug+"\n"+body), query) {
			continue
		}
		matches = append(matches, agentBackground{Path: kind + "/" + slug + "/" + file, Text: body, UpdatedAt: updated})
		if len(matches) == left {
			return matches, true
		}
	}
	return matches, truncated
}
