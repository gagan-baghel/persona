package kb

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"gopkg.in/yaml.v3"
)

type agentNoteScope struct {
	Always bool     `yaml:"always"`
	Repos  []string `yaml:"repos"`
	Dirs   []string `yaml:"dirs"`
}

func parseAgentNote(note string) (agentNoteScope, string) {
	first, rest, _ := strings.Cut(strings.TrimPrefix(note, "\ufeff"), "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return agentNoteScope{}, note
	}
	header := rest
	for rest != "" {
		line, next, _ := strings.Cut(rest, "\n")
		if strings.TrimSuffix(line, "\r") == "---" {
			var front struct {
				Scope agentNoteScope `yaml:"agent_notes"`
			}
			if yaml.Unmarshal([]byte(header[:len(header)-len(rest)]), &front) != nil {
				return agentNoteScope{}, next
			}
			return front.Scope, next
		}
		rest = next
	}
	return agentNoteScope{}, note
}

func agentNoteTitle(slug, text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if title, ok := strings.CutPrefix(first, "# "); ok {
		if title = strings.TrimSpace(title); title != "" {
			return title
		}
	}
	return slug
}

// AgentNotesForDispatch selects published notes in priority order, using path order within each priority. project is
// the task's knowledge-base project slug ("" for none): its project note counts as named, so a task filed under a
// project gets that project's rules in full without the planner repeating the slug in agent_notes.
func AgentNotesForDispatch(ctx context.Context, archive, repo, cwd, home, homeReal, project string, named []string, budget int) (full, index []prompts.AgentNote, omitted int) {
	root, err := os.OpenRoot(archive)
	if err != nil {
		return nil, nil, 0
	}
	defer root.Close()
	var groups [3][]prompts.AgentNote
	for _, kind := range []string{KindProject, KindTopic} {
		category, err := openAgentNoteDir(root, kind)
		if err != nil {
			continue
		}
		entries, _ := fs.ReadDir(category.FS(), ".")
		for _, entry := range entries {
			if ctx.Err() != nil {
				category.Close()
				return nil, nil, 0
			}
			slug := entry.Name()
			if !entry.IsDir() || !agentNoteID(slug) {
				continue
			}
			note, err := readAgentNoteIn(category, slug)
			if err != nil {
				continue
			}
			scope, body := parseAgentNote(note)
			row := prompts.AgentNote{Path: kind + "/" + slug + "/" + agentNoteFile, Title: agentNoteTitle(slug, body)}
			row.Text = body
			switch {
			case scope.Always:
				groups[0] = append(groups[0], row)
			case scope.matchesRepo(repo) || proto.DirPatternMatchedOn(cwd, home, homeReal, scope.Dirs) != "":
				groups[1] = append(groups[1], row)
			case slices.Contains(named, slug) || kind == KindProject && project != "" && slug == project:
				groups[2] = append(groups[2], row)
			default:
				row.Text = ""
				index = append(index, row)
			}
		}
		category.Close()
	}
	left := budget
	for _, group := range groups {
		for _, note := range group {
			// Charge the per-note heading and separators as well as the original Markdown body.
			size := len(note.Path) + len(note.Text) + len("### \n\n\n\n")
			if size <= left {
				full = append(full, note)
				left -= size
				continue
			}
			note.Text = ""
			index = append(index, note)
			omitted++
		}
	}
	slices.SortFunc(index, func(a, b prompts.AgentNote) int { return strings.Compare(a.Path, b.Path) })
	return
}

func (s agentNoteScope) matchesRepo(repo string) bool {
	host, path, ok := strings.Cut(repo, "/")
	if !ok || strings.ContainsAny(host, "@") {
		return false
	}
	return slices.Contains(s.Repos, repo) || slices.Contains(s.Repos, path)
}
