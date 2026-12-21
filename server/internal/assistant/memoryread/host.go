// Package memoryread answers what an extension granted assistant.memory.read reads of the assistant's memory
// (docs/extensions/extensions.md "Assistant memory"): the memory files of every space the extension may be shown, the
// main track's first, without the index, with what their frontmatter says and, when asked, their text within the
// bounds assistantwire sets. It moved out of the root package as one component (docs/server/architecture.md "The
// assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it only
// through its exported names. Which spaces an extension may be shown, the memory call on the assistant's computer and
// the codes of its failures stay in the root. It is a library: it holds no domain concept, and its effects, the memory
// call on the assistant's computer and the log, are the Host's.
//
//persona:layer library
package memoryread

import "context"

// Host is what the memory read takes from the rest of the assistant (docs/server/architecture.md "The assistant root
// package"): the spaces an extension may be shown and whether the reading extension is, one memory call and the codes
// of its failures, and the platform.Base method it uses (Logf), named here rather than embedding the whole base. The
// root's memory_rpc.go implements it.
type Host interface {
	// MemorySpaces are the spaces whose memory an extension may be shown: the main track ("") first, then each
	// registered track.
	MemorySpaces(ctx context.Context) []string
	// ExtensionHides says that the extension reading in ctx is not shown what comes from track space.
	ExtensionHides(ctx context.Context, space string) bool
	// Memory runs one memory operation (the node's memory.go) on the assistant's computer, in the space op names under
	// "space", and decodes its answer into out.
	Memory(ctx context.Context, op map[string]any, out any) error
	// CallError is err, a Memory call's failure, coded as the conversations' calls code it.
	CallError(err error) error
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
}

// Component is the memory read on a Host. It holds no state, so the root makes one on each use.
type Component struct {
	host Host
}

// New is the memory read on h.
func New(h Host) *Component { return &Component{host: h} }
