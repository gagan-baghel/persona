package rollout

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/nwverse/persona/integrations/codex-sdk-go/internal/jsonline"
)

// ErrTruncated is returned by Read when a line fails to decode. The line is
// still consumed (its bytes are skipped) so a scan can continue; callers that
// want strict handling can use Decode directly on the returned raw line.
var ErrMalformedLine = errors.New("rollout: malformed JSON line")

// Cursor is the resumable position of a Reader. It is safe to persist as
// bytes and restore with NewReaderAt.
type Cursor struct {
	// Offset is the byte offset of the next line to read.
	Offset int64
}

// Reader incrementally reads a rollout file. It tracks byte offsets exactly
// and parks on a partial trailing line without consuming it, which makes it
// safe to tail a rollout the CLI is still appending to.
type Reader struct {
	jl   *jsonline.Reader
	file *os.File
	path string
}

// NewReader opens path for reading and starts at offset zero.
func NewReader(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &Reader{jl: jsonline.New(f), file: f, path: path}, nil
}

// NewReaderAt opens path and resumes at offset, which must be a Cursor offset
// previously returned by Offset (typically the end of the last complete line).
func NewReaderAt(path string, offset int64) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	jl, err := jsonline.NewAt(f, offset)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &Reader{jl: jl, file: f, path: path}, nil
}

// Path returns the opened file path.
func (r *Reader) Path() string { return r.path }

// Offset is the byte offset of the next line. Persist it after processing an
// event; the offset only advances past complete newline-terminated lines.
func (r *Reader) Offset() int64 { return r.jl.Offset() }

// Cursor returns the resumable cursor.
func (r *Reader) Cursor() Cursor { return Cursor{Offset: r.Offset()} }

// PartialLine returns the undecoded unterminated trailing fragment, or nil.
// It lets callers detect a line in progress (for example to wait and retry).
func (r *Reader) PartialLine() []byte { return r.jl.Partial() }

// Close releases the file handle.
func (r *Reader) Close() error { return r.file.Close() }

// Next reads and decodes the next event. At clean end of file it returns
// io.EOF. When the trailing bytes are an unterminated line it returns
// ErrPartialLine (wrapping jsonline.ErrPartialLine) and keeps the fragment
// buffered; callers should call Next again after the writer flushes.
//
// A line that is complete but not valid JSON returns ErrMalformedLine; the
// offset has already advanced past it. Use ReadRaw for the raw bytes when a
// scan must tolerate and record malformed lines itself.
func (r *Reader) Next() (*Event, error) {
	line, err := r.jl.Next()
	if err != nil {
		return nil, err
	}
	offset := r.jl.LastStart()
	ev, err := Decode(line, offset)
	if err != nil {
		return nil, fmt.Errorf("%w at offset %d: %v", ErrMalformedLine, offset, err)
	}
	return ev, nil
}

// ReadRaw returns the next complete raw line and its start offset without
// decoding. It is useful for byte-exact tailing and custom parsers.
func (r *Reader) ReadRaw() (line []byte, offset int64, err error) {
	line, err = r.jl.Next()
	if err != nil {
		return nil, r.jl.Offset(), err
	}
	return line, r.jl.LastStart(), nil
}

// ReadAll decodes every complete line of a closed file from the reader's
// current position. Unterminated trailing fragments are accepted as final
// lines (a closed rollout may omit the final newline). Malformed lines stop
// the scan and are returned as the error.
func ReadAll(path string) ([]*Event, error) {
	r, err := NewReader(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var events []*Event
	for {
		line, err := r.jl.NextFinal()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return events, err
		}
		offset := r.jl.LastStart()
		ev, derr := Decode(line, offset)
		if derr != nil {
			return events, fmt.Errorf("%w at offset %d: %v", ErrMalformedLine, offset, derr)
		}
		events = append(events, ev)
	}
	return events, nil
}
