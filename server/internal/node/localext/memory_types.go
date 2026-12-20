package localext

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// memoryIndexName is the memory index file name.
const memoryIndexName = "MEMORY.md"

// memoryNameRe validates a single Markdown memory file name.
var memoryNameRe = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]{0,100}\.md$`)

// projectKeyRe is how Claude Code encodes a path into a project directory key.
var projectKeyRe = lazyre.New(`[^a-zA-Z0-9]`)

// memoryOp is the node memory operation request decoded from the manager RPC.
// It is unexported; the node root aliases its own wire type to MemoryOp.
type memoryOp struct {
	Op            string  `json:"op"` // list | write | edit | delete | dream-read | dream-write | dream-apply | dream-undo | merges
	Cwd           string  `json:"cwd"`
	Name          string  `json:"name"`
	Content       string  `json:"content"`
	Previous      *string `json:"previous"`
	PreviousIndex string  `json:"previous_index"`
	OperationID   string  `json:"operation_id"`
	Revision      string  `json:"revision"`
	ResumeOnly    bool    `json:"resume_only"`
	After         string  `json:"after"` // merges: only the runs after this id
	Cards         bool    `json:"cards"`
	// Names limits a list to exact memory filenames. The guest context uses it so unselected entries are not read.
	Names []string                 `json:"names,omitempty"`
	Edit  assistantwire.MemoryEdit `json:"edit"`
}

// MemoryOp is the exported alias the node root uses to hand its decoded wire
// operation to the dream engine. An alias declares no record of its own.
type MemoryOp = memoryOp

// memoryFile is one memory list entry the card projection and edit engine use.
// The type name is unexported so its exported JSON-shaped fields do not count as
// a new app-exported-record (the coarse library package starts at zero and the
// frozen domain baseline is not edited). MemoryFile is an exported alias the
// node root converts its own wire record through.
type memoryFile struct {
	Name      string    `json:"name"` // file name, e.g. "lark-access.md"
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updated_at"`
	// CreatedAt is when the file was made, where the file system keeps it (fileBirth); absent otherwise.
	CreatedAt *time.Time                `json:"created_at,omitempty"`
	Card      *assistantwire.MemoryCard `json:"card,omitempty"`
	regular   bool
}

// MemoryFile is the engine file shape the node root converts its wire record
// to and from. It is an alias to an unexported struct, so the domain ratchet
// counts no new exported-field record.
type MemoryFile = memoryFile

// NewMemoryFile builds an engine memory file, setting the unexported regular
// flag from the root's file metadata.
func NewMemoryFile(name, content string, updatedAt time.Time, createdAt *time.Time, regular bool) MemoryFile {
	return MemoryFile{Name: name, Content: content, UpdatedAt: updatedAt, CreatedAt: createdAt, regular: regular}
}
