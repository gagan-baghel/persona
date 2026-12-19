// Package historyconsentadapt converts the history-consent domain slice to and from the on-disk records of a
// knowledge base's history/ directory (plan-<source>.json and STOP). It is the only package that reads or writes the
// consent JSON and calls the slice's Parse/Wire conversions; the history driver and the assistant's provider RPC use
// the Record and the plain assistantwire views this adapter hands out. The file shapes are the ones the import wrote
// before the consent slice existed, so existing plans and STOP files stay readable and a rollback to the built-in
// driver reads what this writes.
package historyconsentadapt

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// historyDir is the history directory under a knowledge base data directory.
func historyDir(data string) string { return filepath.Join(data, "history") }

// safeID turns a source id into a file name, exactly as kb.SafeID does for the plan file name.
var unsafeID = lazyre.New(`[^\p{L}\p{N}._@+-]+`)

func safeID(s string) string {
	s = unsafeID.ReplaceAllString(s, "_")
	s = strings.Trim(s, "._")
	if len(s) > 120 {
		s = strings.ToValidUTF8(s[:120], "")
	}
	return s
}

func planPath(data, source string) string {
	return filepath.Join(historyDir(data), "plan-"+safeID(source)+".json")
}

func stopPath(data string) string { return filepath.Join(historyDir(data), "STOP") }

// Record is the stored plan-<source>.json: the chats the source lists and the owner's approval with what the
// selection read then. Its tags and field order are the pre-K2 Plan shape.
type Record struct {
	Source      string                `json:"source"`
	GeneratedAt time.Time             `json:"generated_at"`
	ApprovedAt  *time.Time            `json:"approved_at,omitempty"`
	Chats       []chatRecord          `json:"chats"`
	Approved    map[string]readRecord `json:"approved,omitempty"`
	// ApprovedUnlisted is what a chat the search finds outside the list would be read as; the pointer is always
	// written once approved (the old plan stored even the zero read).
	ApprovedUnlisted *readRecord `json:"approved_unlisted,omitempty"`
}

// chatRecord is one listed chat's stored facts.
type chatRecord struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Muted     bool   `json:"muted,omitempty"`
	Collapsed bool   `json:"collapsed,omitempty"`
	Done      bool   `json:"done,omitempty"`
	Bot       bool   `json:"bot,omitempty"`
	Estimate  int    `json:"estimate"`
	// FiledAs is the source the chat is filed under when it is not the connector's id.
	FiledAs string `json:"filed_as,omitempty"`
}

// readRecord is the stored kb.ReadPlan shape (the selection's read of a chat).
type readRecord struct {
	Read             bool `json:"read,omitempty"`
	Whole            bool `json:"whole,omitempty"`
	Personal         bool `json:"personal,omitempty"`
	Mine             bool `json:"mine,omitempty"`
	Mentions         bool `json:"mentions,omitempty"`
	Context          int  `json:"context,omitempty"`
	MentionContext   int  `json:"mention_context,omitempty"`
	IgnoreBotSenders bool `json:"ignore_bot_senders,omitempty"`
	Days             int  `json:"days,omitempty"`
}

// stopRecord is the stored STOP shape: the at field plus the embedded reason's inline fields.
type stopRecord struct {
	At     time.Time         `json:"at,omitempty"`
	Code   string            `json:"code,omitempty"`
	Args   map[string]string `json:"args,omitempty"`
	Text   string            `json:"text,omitempty"`
	By     string            `json:"by,omitempty"`
	Source string            `json:"source,omitempty"`
}

// readJSON reads path into v; false when the file does not exist.
func readJSON(path string, v any) (bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return false, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return true, nil
}

// writeJSON writes v as indented JSON atomically (temp file renamed over it), 0600, its directory 0700.
func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(raw, '\n'))
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// clipWords clips person/source words to at most 200 runes, as the STOP reader did.
func clipWords(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 200 {
		return string(r[:200])
	}
	return s
}
