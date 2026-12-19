package workspace

import (
	"fmt"
	"io"
	"os"

	"github.com/nwverse/persona/server/internal/filemime"
	"github.com/nwverse/persona/server/internal/machineops/local/machinefile"
)

// SniffBytes is how much of a file's start decides its type (what http.DetectContentType looks at).
const SniffBytes = filemime.SniffBytes

// fileMime is a file's type from its name, else from its first bytes (head; may be empty). The
// fixed preview table and sniffing live in the standalone filemime package.
func FileMime(name string, head []byte) string { return filemime.Mime(name, head) }

// sniff is a type from a file's first bytes; "" for none.
func Sniff(head []byte) string { return filemime.Sniff(head) }

// sniffMore knows ISO media (HEIC, MP4 / MOV, M4A), which http.DetectContentType mostly calls octet-stream.
func SniffMore(head []byte) string { return filemime.SniffMore(head) }

// readHead is the start of an open file, for fileMime.
func ReadHead(f *os.File) []byte {
	buf := make([]byte, SniffBytes)
	n, err := f.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return nil
	}
	return buf[:n]
}

// mimeAt is the type of the regular file at path, named name (a link's own name), from the name and its first
// bytes; "" when it cannot be read.
func MimeAt(name, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := ReadHead(f)
	if head == nil {
		return ""
	}
	return FileMime(name, head)
}

// streamedMime: a type whose bytes are never shown as text, so file.read with stream skips reading a page of it.
func StreamedMime(m string) bool {
	return machinefile.StreamedMIME(m)
}

// fileRevision names one version of a file (size and modification time): a download's chunks, a thumbnail and
// file.read with stream all carry it, so a client knows the bytes it fetches belong together.
func FileRevision(st os.FileInfo) string {
	return fmt.Sprintf("%x-%x", st.Size(), st.ModTime().UnixNano())
}
