package proto

import "time"

// Node RPC method names for read-only archive preview (docs/protocol/protocol.md "File preview").
const (
	MethodFileArchiveList  = "file.archive_list"
	MethodFileArchiveEntry = "file.archive_entry"
)

// Stable error codes for archive inspection and single-entry extraction.
const (
	CodeArchiveUnsupported  = "archive_unsupported"
	CodeArchiveEncrypted    = "archive_encrypted"
	CodeArchiveCorrupt      = "archive_corrupt"
	CodeArchiveTooLarge     = "archive_too_large"
	CodeArchiveSymlink      = "archive_symlink"
	CodeArchiveInvalidEntry = "archive_invalid_entry"
)

// Safety limits enforced by the node when inspecting or streaming archive entries.
const (
	ArchiveMaxEntries        = 10000
	ArchiveMaxEntryBytes     = 50 << 20  // 50 MiB max decompressed size for a single entry
	ArchiveMaxTotalReadBytes = 256 << 20 // 256 MiB max total decompressed bytes scanned per request
	ArchiveEntryChunkBytes   = FileDownloadChunkBytes
)

// ArchiveStreamID identifies a short-lived in-memory archive entry stream cursor on a node.
type ArchiveStreamID string

// String returns the stream ID as it appears on the wire.
func (id ArchiveStreamID) String() string { return string(id) }

// Valid reports whether id is non-empty.
func (id ArchiveStreamID) Valid() bool { return id != "" }

// ArchiveListRequest asks a node to list the contents of an archive without extracting it to disk.
type ArchiveListRequest struct {
	Path string `json:"path"`
	Cwd  string `json:"cwd,omitempty"`
}

// ArchiveEntry describes one entry inside an archive. Path is display-only and never used to write to disk.
type ArchiveEntry struct {
	Path           string    `json:"path"`
	Name           string    `json:"name"`
	IsDir          bool      `json:"is_dir"`
	Size           int64     `json:"size"`
	SizeKnown      bool      `json:"size_known"`
	CompressedSize *int64    `json:"compressed_size,omitempty"`
	ModTime        time.Time `json:"mtime,omitzero"`
	Encrypted      bool      `json:"encrypted,omitempty"`
	Symlink        bool      `json:"symlink,omitempty"`
	LinkTarget     string    `json:"link_target,omitempty"`
	Mime           string    `json:"mime,omitempty"`
}

// ArchiveListResponse is file.archive_list's answer.
type ArchiveListResponse struct {
	Path          string         `json:"path"`
	Name          string         `json:"name"`
	Format        string         `json:"format"`
	Size          int64          `json:"size"`
	Revision      string         `json:"revision"`
	Entries       []ArchiveEntry `json:"entries"`
	TotalEntries  int            `json:"total_entries"`
	UnsafeEntries int            `json:"unsafe_entries,omitempty"`
	MaxEntryBytes int64          `json:"max_entry_bytes"`
}

// ArchiveEntryRequest asks a node for one chunk of a single archive entry.
type ArchiveEntryRequest struct {
	Path     string          `json:"path"`
	Cwd      string          `json:"cwd,omitempty"`
	Entry    string          `json:"entry"`
	Revision string          `json:"revision,omitempty"`
	StreamID ArchiveStreamID `json:"stream_id,omitempty"`
	Offset   int64           `json:"offset"`
	Length   int             `json:"length"`
}

// ArchiveEntryChunk carries one streamed chunk of an archive entry and its metadata.
type ArchiveEntryChunk struct {
	Path      string          `json:"path"`
	Entry     string          `json:"entry"`
	Name      string          `json:"name"`
	Size      int64           `json:"size"`
	SizeKnown bool            `json:"size_known"`
	Mime      string          `json:"mime"`
	Modified  time.Time       `json:"modified,omitzero"`
	Revision  string          `json:"revision"`
	StreamID  ArchiveStreamID `json:"stream_id,omitempty"`
	Offset    int64           `json:"offset"`
	Data      []byte          `json:"data,omitempty"`
	EOF       bool            `json:"eof"`
}
