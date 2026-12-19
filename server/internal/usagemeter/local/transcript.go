package local

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/nwverse/persona/server/internal/localpath"
)

const MaxLine = 16 << 20

// Scope checks need only the transcript's initial cwd, not its reply text or
// activity tail. Match the metadata scanner's header bound without its tail scan.
const TranscriptHeaderLimit = 256 * 1024

func TranscriptCwd(reader io.Reader) string {
	r := bufio.NewReader(io.LimitReader(reader, TranscriptHeaderLimit))
	for {
		line, err := r.ReadBytes('\n')
		var header struct {
			Type    string `json:"type"`
			Cwd     string `json:"cwd"`
			Payload struct {
				Cwd string `json:"cwd"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &header) == nil {
			if header.Cwd != "" {
				return localpath.StripWinExtendedPath(header.Cwd)
			}
			if (header.Type == "session_meta" || header.Type == "turn_context") && header.Payload.Cwd != "" {
				return localpath.StripWinExtendedPath(header.Payload.Cwd)
			}
		}
		if err != nil {
			return "" // missing, unreadable or incomplete metadata fails closed.
		}
	}
}

// lineReaders are eachLine's 1 MiB buffers.
var lineReaders = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 1<<20) }}

// ScanLines reads complete lines, skipping oversized lines while counting their bytes.
func ScanLines(r io.Reader, fn func(line []byte, at, size int64) bool) int64 {
	br := lineReaders.Get().(*bufio.Reader)
	br.Reset(r)
	defer func() {
		br.Reset(nil)
		lineReaders.Put(br)
	}()
	var done, pending int64 // pending: the start of a line longer than the buffer
	var long []byte
	skipping := false
	for {
		chunk, err := br.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			if !skipping && len(long)+len(chunk) <= MaxLine {
				long = append(long, chunk...)
			} else {
				skipping, long = true, long[:0]
			}
			pending += int64(len(chunk))
			continue
		}
		if err != nil { // EOF: whatever is left is an unfinished line
			return done
		}
		at := done
		done += pending + int64(len(chunk))
		if len(long)+len(chunk) > MaxLine {
			skipping = true
		}
		line := chunk
		if len(long) > 0 && !skipping {
			line = append(long, chunk...)
		}
		if !skipping && !fn(bytes.TrimSpace(line), at, done-at) {
			return done
		}
		long, skipping, pending = long[:0], false, 0
	}
}
