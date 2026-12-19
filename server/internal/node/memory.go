package node

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/node/localext"
)

// The assistant's memory is Claude Code's auto-memory for its directory: one Markdown file per fact under
// ~/.claude/projects/<encoded cwd>/memory, indexed by MEMORY.md. The app lists, edits and deletes the files. On a
// Codex launcher the assistant reads and writes the same directory (codexMemoryPrompt), and a Claude conversation in
// any profile is told to (autoMemoryDirectory, memory_merge.go), so it is one memory either way.

// memoryOp is the root wire-decoded memory operation. The dream/card engine
// moved to node/localext (W8-1b #33387); this alias keeps node.go's decode and
// the root white-box tests on the old type name and JSON shape.
type memoryOp = localext.MemoryOp

// MemoryFile is the node root's JSON wire record for one memory file. The card
// projection engine lives in node/localext and uses an unexported-field alias
// of the same shape; this exported root record stays the manager-facing type
// (and is counted in the frozen node root baseline).
type MemoryFile struct {
	Name      string    `json:"name"` // file name, e.g. "lark-access.md"
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updated_at"`
	// CreatedAt is when the file was made, where the file system keeps it (fileBirth); absent otherwise.
	CreatedAt *time.Time                `json:"created_at,omitempty"`
	Card      *assistantwire.MemoryCard `json:"card,omitempty"`
	regular   bool
}

var (
	projectKeyRe = lazyre.New(`[^a-zA-Z0-9]`)
	memoryNameRe = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]{0,100}\.md$`)
)

// dreamNoteName keeps the root white-box merge tests on the old constant; the
// dream engine's copy lives in node/localext (W8-1b #33387).
const dreamNoteName = localext.DreamNoteName

// memoryDir is the memory for cwd. The assistant's own directory has one, whichever Claude profile a conversation
// runs in: the project's memory in the node's default config directory, a fixed place that does not depend on which
// directories exist (#9440). Any other directory (the Health space) keeps where Claude Code puts it: the first config
// directory that has the project.
func (n *Node) memoryDir(cwd string) string {
	key := memoryKey(cwd)
	if oneMemory(cwd) {
		return filepath.Join(n.defaultClaudeDir(), "projects", key, "memory")
	}
	dirs := n.projectDirs()
	for _, p := range dirs { // the config directory the assistant's claude actually writes to
		if _, err := os.Stat(filepath.Join(p, key)); err == nil {
			return filepath.Join(p, key, "memory")
		}
	}
	if len(dirs) == 0 {
		return filepath.Join(n.defaultClaudeDir(), "projects", key, "memory")
	}
	return filepath.Join(dirs[0], key, "memory")
}

func (n *Node) assistantMemory(a memoryOp) (any, error) {
	if a.Cwd == "" || !identity.IsAssistantDir(filepath.Clean(a.Cwd)) {
		return nil, errors.New("memory is only available for the assistant directory")
	}
	n.memoryMu.Lock()
	defer n.memoryMu.Unlock()
	dir := n.mergedMemoryDir(a.Cwd) // the other profiles' copies are in before anything reads it
	switch a.Op {
	case "merges":
		return map[string]any{"runs": n.memoryMerges(a.Cwd, a.After), "dir": dir}, nil
	case "list":
		selected, err := localext.List(dir, a.Names)
		if err != nil {
			return nil, err
		}
		files := []MemoryFile{}
		for _, selectedFile := range selected {
			name, content, info := selectedFile.Name(), selectedFile.Content(), selectedFile.Info()
			f := MemoryFile{Name: name, Content: content}
			if info != nil {
				f.regular = info.Mode().IsRegular()
				f.UpdatedAt = info.ModTime().UTC()
				if born, ok := fileBirth(filepath.Join(dir, name), info); ok {
					f.CreatedAt = &born
				}
			}
			files = append(files, f)
		}
		if a.Cards {
			files = memoryCards(files)
		}
		return map[string]any{"files": files, "dir": dir}, nil
	case "dream-read", "dream-write", "dream-apply", "dream-undo":
		if err := checkDreamMemoryDir(a.Cwd); err != nil {
			return nil, err
		}
		if a.Op == "dream-apply" || a.Op == "dream-undo" {
			return runMemoryDreamChange(dir, n.memoryDreamReceiptsDir(a.Cwd), a, time.Now())
		}
		return dreamMemory(dir, a)
	case "write":
		if !memoryNameRe.MatchString(a.Name) {
			return nil, errors.New("bad memory file name")
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		return ok(os.WriteFile(filepath.Join(dir, a.Name), []byte(a.Content), 0o600))
	case "edit":
		return editMemoryCard(dir, a.Name, a.Edit)
	case "delete":
		if !memoryNameRe.MatchString(a.Name) || a.Name == "MEMORY.md" {
			return nil, errors.New("bad memory file name")
		}
		if err := os.Remove(filepath.Join(dir, a.Name)); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return ok(dropIndexLine(filepath.Join(dir, "MEMORY.md"), a.Name))
	}
	return nil, errors.New("unknown memory op " + a.Op)
}

// dropIndexLine removes the MEMORY.md pointer to a deleted file.
func dropIndexLine(index, name string) error {
	b, err := os.ReadFile(index)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var keep []string
	for _, l := range strings.Split(string(b), "\n") {
		if memoryIndexLinks(l, name) {
			continue
		}
		keep = append(keep, l)
	}
	return os.WriteFile(index, []byte(strings.Join(keep, "\n")), 0o600)
}

// memoryCards projects root wire records through the localext card engine and
// converts the engine records back to the root MemoryFile type.
func memoryCards(files []MemoryFile) []MemoryFile {
	engine := make([]localext.MemoryFile, len(files))
	for i, f := range files {
		engine[i] = localext.NewMemoryFile(f.Name, f.Content, f.UpdatedAt, f.CreatedAt, f.regular)
	}
	projected := localext.MemoryCards(engine)
	out := make([]MemoryFile, len(projected))
	for i, f := range projected {
		out[i] = MemoryFile{Name: f.Name, Content: f.Content, UpdatedAt: f.UpdatedAt, CreatedAt: f.CreatedAt, Card: f.Card}
	}
	return out
}

// editMemoryCard runs the localext card edit engine and returns the root wire
// record the white-box tests and RPC callers assert on.
func editMemoryCard(dir, name string, edit assistantwire.MemoryEdit) (any, error) {
	out, err := localext.EditMemoryCard(dir, name, edit)
	if err != nil {
		return nil, err
	}
	f := out.(localext.MemoryFile)
	return MemoryFile{Name: f.Name, Card: f.Card, UpdatedAt: f.UpdatedAt}, nil
}

func checkDreamMemoryDir(cwd string) error { return localext.CheckDreamMemoryDir(cwd) }

func dreamMemory(dir string, a memoryOp) (any, error) {
	return localext.DreamMemory(dir, a)
}

func runMemoryDreamChange(dir, receiptDir string, a memoryOp, now time.Time) (any, error) {
	return localext.RunMemoryDreamChange(dir, receiptDir, a, now)
}

func (n *Node) memoryDreamReceiptsDir(cwd string) string {
	return localext.DreamReceiptsDir(n.dir, n.home, cwd)
}
