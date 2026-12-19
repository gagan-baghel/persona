package node

import (
	"os"

	"github.com/nwverse/persona/server/internal/node/workspace"
)

// The MIME sniffing and file-revision helpers converged into node/workspace in
// W8-1a (#33387); these lowercase shims preserve the root call surface.

// sniffBytes is how much of a file's start decides its type.
const sniffBytes = workspace.SniffBytes

func fileMime(name string, head []byte) string { return workspace.FileMime(name, head) }

func sniff(head []byte) string { return workspace.Sniff(head) }

func sniffMore(head []byte) string { return workspace.SniffMore(head) }

func readHead(f *os.File) []byte { return workspace.ReadHead(f) }

func mimeAt(name, path string) string { return workspace.MimeAt(name, path) }

func streamedMime(m string) bool { return workspace.StreamedMime(m) }

func fileRevision(st os.FileInfo) string { return workspace.FileRevision(st) }
