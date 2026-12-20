package localext

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/identity"
)

const DreamNoteName = "dreaming.md"
const DreamNoteHeader = "---\ntitle: User preferences and corrections\ndescription: Background summary of stable user preferences and corrections\nmetadata:\n  type: user\n---\n\n"
const DreamIndexLine = "- [User preferences and corrections](dreaming.md) — Background summary of stable preferences and corrections"

func CheckDreamMemoryDir(cwd string) error {
	cwd = filepath.Clean(cwd)
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	if !identity.IsAssistantDir(cwd) || identity.SpaceOf(cwd) != "" {
		return errors.New("dreaming requires a regular assistant directory")
	}
	return nil
}

func DreamMemory(dir string, a memoryOp) (any, error) {
	root, err := openDreamDirectory(dir, false)
	if err != nil {
		return nil, err
	}
	if root != nil {
		defer root.Close()
	}
	pair, err := readDreamPair(root)
	if err != nil {
		return nil, err
	}
	note, indexText := pair[dreamNote].Content, pair[dreamIndex].text()
	if a.Op == "dream-read" {
		return map[string]any{"note": note, "body": dreamVisibleBody(pair[dreamNote].text()),
			"index": indexText, "index_present": pair[dreamIndex].Content != nil,
			"transactional": true, "revision": pair.revision()}, nil
	}
	body := strings.TrimSpace(a.Content)
	if body == "" || len(body) > 4000 || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return nil, errors.New("invalid memory dreaming result")
	}
	if (a.Previous == nil) != (note == nil) || note != nil && *note != *a.Previous || indexText != a.PreviousIndex {
		return nil, errors.New("memory changed during dreaming")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if !memoryIndexHas(indexText, DreamNoteName) {
		updated, err := dreamIndexWithLink(indexText)
		if err != nil {
			return nil, err
		}
		// Publish the pointer first so a partial write can be retried without creating an invisible note.
		if err := WriteAtomic(filepath.Join(dir, memoryIndexName), []byte(updated)); err != nil {
			return nil, err
		}
	}
	return OK(WriteAtomic(filepath.Join(dir, DreamNoteName), []byte(DreamNoteHeader+body+"\n")))
}

func dreamIndexWithLink(index string) (string, error) {
	updated := strings.TrimRight(index, "\r\n")
	if updated != "" {
		updated += "\n"
	}
	updated += DreamIndexLine + "\n"
	if len(updated) > dreamIndexLimit {
		return "", errors.New("memory index has no room for dreaming")
	}
	return updated, nil
}
