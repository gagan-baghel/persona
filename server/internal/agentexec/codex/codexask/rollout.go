package codexask

import (
	"bytes"
	"io"
	"os"
	"time"
)

// TailFS is the filesystem/time port the rollout cursor needs. The node wires
// its platform ctime reader and settled-file rule so this package stays free
// of internal/node and platform-specific stat code.
type TailFS struct {
	nowFn        func() time.Time
	changeTimeFn func(os.FileInfo) time.Time
	settledFn    func(os.FileInfo, time.Time) bool
}

// NewTailFS builds the filesystem/time port. Nil callbacks fall back to the
// standard library behavior.
func NewTailFS(nowFn func() time.Time, changeTimeFn func(os.FileInfo) time.Time, settledFn func(os.FileInfo, time.Time) bool) TailFS {
	return TailFS{nowFn: nowFn, changeTimeFn: changeTimeFn, settledFn: settledFn}
}

func (f TailFS) now() time.Time {
	if f.nowFn != nil {
		return f.nowFn()
	}
	return time.Now()
}

func (f TailFS) changeTime(info os.FileInfo) time.Time {
	if f.changeTimeFn != nil {
		return f.changeTimeFn(info)
	}
	return info.ModTime()
}

func (f TailFS) settled(info os.FileInfo, at time.Time) bool {
	if f.settledFn != nil {
		return f.settledFn(info, at)
	}
	return true
}

// TailCursor is one rollout's byte cursor and partial-line buffer. It is the
// node-free half of codexTail: stat stability, bounded tail-first reads and
// newline framing. The line parser (transcript.CodexAsks) stays in the node
// adapter and receives complete lines through feed.
type TailCursor struct {
	file os.FileInfo
	off  int64
	part []byte // a line not ended yet
	skip bool   // the first read started inside a line: drop it
}

// NewTailCursor builds a cursor. Pass -1 to start from the file tail.
func NewTailCursor(off int64) TailCursor { return TailCursor{off: off} }

// Off is the current byte offset.
func (c TailCursor) Off() int64 { return c.off }

// Read reads the rollout's new lines. It feeds every complete line (without
// its newline) to feed. reset is true when the cursor (re)started from the
// tail and the caller must clear its line parser before feeds begin. ok is
// false when the file could not be stat'ed or opened.
func (c *TailCursor) Read(path string, maxTail int64, fs TailFS, onReset func(), feed func([]byte)) (reset bool, ok bool) {
	if c.file != nil && c.off >= 0 {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() &&
			os.SameFile(st, c.file) && st.Size() == c.off &&
			st.ModTime().Equal(c.file.ModTime()) &&
			fs.changeTime(st).Equal(fs.changeTime(c.file)) &&
			fs.settled(st, fs.now()) {
			return false, true
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false, false
	}
	if c.off < 0 || st.Size() < c.off || c.file != nil && !os.SameFile(st, c.file) { // first read, or the file was replaced
		start := max(0, st.Size()-maxTail)
		c.off, c.part, c.skip = start, nil, start > 0
		reset = true
		if onReset != nil {
			onReset()
		}
	}
	c.file = st
	if st.Size() == c.off {
		return reset, true
	}
	if _, err := f.Seek(c.off, io.SeekStart); err != nil {
		return reset, false
	}
	buf, err := io.ReadAll(io.LimitReader(f, st.Size()-c.off))
	if err != nil {
		return reset, false
	}
	c.off += int64(len(buf))
	data := append(c.part, buf...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		if c.skip {
			c.skip = false
		} else {
			feed(data[:i])
		}
		data = data[i+1:]
	}
	c.part = append([]byte(nil), data...)
	return reset, true
}
