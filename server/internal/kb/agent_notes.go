package kb

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	agentNoteFile    = "agent-notes.md"
	agentNoteBytes   = 16 * 1024
	agentNoteEntries = 1000 // per category
	agentNoteMatches = 40
)

var errAgentNote = errors.New("no shared project or topic note at that path")

type agentNoteSearchResult struct {
	paths     []string
	truncated bool
}

// SearchAgentNotes reads only the two publication namespaces, without opening
// the engine, its search index or any source archive. It returns note paths
// and whether the search stopped at a work limit.
func SearchAgentNotes(ctx context.Context, archive, scope, query string) (paths []string, truncated bool, err error) {
	result, err := searchAgentNotes(ctx, archive, scope, query)
	return result.paths, result.truncated, err
}

func searchAgentNotes(ctx context.Context, archive, scope, query string) (agentNoteSearchResult, error) {
	result := agentNoteSearchResult{paths: []string{}}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" || len(query) > 256 {
		return result, errors.New("knowledge search needs a query of 1 to 256 bytes")
	}
	kinds := []string{KindProject, KindTopic}
	if scope != "" {
		if !slices.Contains(kinds, scope) {
			return result, errors.New("knowledge search scope must be projects or topics")
		}
		kinds = []string{scope}
	}
	root, err := os.OpenRoot(archive)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, errors.New("knowledge search unavailable")
	}
	defer root.Close()
	for _, kind := range kinds {
		category, err := openAgentNoteDir(root, kind)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			continue
		}
		if err != nil {
			return result, errors.New("knowledge search unavailable")
		}
		err = searchAgentNoteCategory(ctx, category, kind, query, &result)
		category.Close()
		if err != nil {
			return result, err
		}
		if len(result.paths) == agentNoteMatches {
			break
		}
	}
	slices.Sort(result.paths)
	return result, nil
}

func searchAgentNoteCategory(ctx context.Context, category *os.Root, kind, query string, result *agentNoteSearchResult) error {
	dir, err := category.Open(".")
	if err != nil {
		return errors.New("knowledge search unavailable")
	}
	defer dir.Close()
	entries, err := dir.ReadDir(agentNoteEntries + 1)
	if err != nil && err != io.EOF {
		return errors.New("knowledge search unavailable")
	}
	if len(entries) > agentNoteEntries {
		result.truncated = true
		entries = entries[:agentNoteEntries]
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := entry.Name()
		if !entry.IsDir() || !agentNoteID(id) {
			continue
		}
		note, err := readAgentNoteIn(category, id)
		if err != nil || !strings.Contains(strings.ToLower(id+"\n"+note), query) {
			continue
		}
		result.paths = append(result.paths, kind+"/"+id+"/"+agentNoteFile)
		if len(result.paths) == agentNoteMatches {
			result.truncated = true
			break
		}
	}
	return nil
}

// ReadAgentNote treats a result path as a reference to one published note.
// It never normalizes a caller-supplied path or falls back to the archive reader.
func ReadAgentNote(archive, path string) (string, error) {
	parts := strings.Split(path, "/")
	if len(parts) != 3 || (parts[0] != KindProject && parts[0] != KindTopic) ||
		!agentNoteID(parts[1]) || parts[2] != agentNoteFile {
		return "", errAgentNote
	}
	root, err := os.OpenRoot(archive)
	if err != nil {
		return "", errAgentNote
	}
	defer root.Close()
	category, err := openAgentNoteDir(root, parts[0])
	if err != nil {
		return "", errAgentNote
	}
	defer category.Close()
	return readAgentNoteIn(category, parts[1])
}

func agentNoteID(id string) bool { return id != "" && SafeID(id) == id }

// Open each component under its parent and verify the handle still refers to
// the directory that was checked. A link cannot substitute another namespace.
func openAgentNoteDir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fs.ErrPermission
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, fs.ErrPermission
	}
	return dir, nil
}

func readAgentNoteIn(category *os.Root, id string) (string, error) {
	note, _, err := readAgentPublication(category, id, agentNoteFile)
	return note, err
}

func readAgentPublication(category *os.Root, id, name string) (string, time.Time, error) {
	var zero time.Time
	dir, err := openAgentNoteDir(category, id)
	if err != nil {
		return "", zero, errAgentNote
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return "", zero, errAgentNote
	}
	file, err := openAgentNoteFile(dir, name)
	if err != nil {
		return "", zero, errAgentNote
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || !singleAgentNoteLink(file, opened) {
		return "", zero, errAgentNote
	}
	b, err := io.ReadAll(io.LimitReader(file, agentNoteBytes+1))
	if err != nil || len(b) > agentNoteBytes || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", zero, errAgentNote
	}
	return string(b), opened.ModTime().UTC(), nil
}
