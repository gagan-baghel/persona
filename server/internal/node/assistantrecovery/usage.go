// Package assistantrecovery holds the node-free strategy behind assistant recovery: failure classification,
// recovery reason selection, ordered fallback-model choice with context-window fit, fallback timing/identity rules,
// and the impossible-usage transcript repair. Every declaration here is a pure function or a value the caller owns;
// the node root keeps the maps, locks, persistence, process ownership and notification shell around these cores.
//
// This is a refactor-split extraction from the node root package's assistant_recovery.go, assistant_model_recovery.go,
// assistant_fallback_hold.go, assistant_fallback_window.go and assistant_usage.go (Wave 5 W5-2, Tracking Issue
// #33387). It must never import the node root package, nodecmd or the manager assistant package: that would form an
// import cycle and pull process/IO state into the strategy core.
//
//persona:layer library
package assistantrecovery

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/transcript"
)

// A gateway's impossible usage (transcript/usage.go, #3300): Claude Code sizes the context by the last reply's usage,
// so one reply that reports a whole turn's input added up makes it compact for nothing on the next message, or — when
// that compaction fails too — refuse every message with "Prompt is too long" for good. Tested on Claude Code 2.1.318
// with a copy of such a transcript and a fake API:
//
//   - as it was, a resume asked for a compaction first (pre_tokens 1.7M), and with an empty summary ended the turn
//     with "Prompt is too long · automatic compaction failed: no assistant message in summarization response";
//   - with that reply's usage set to zero, the same resume sent the message straight on, no compaction: a usage of 0
//     is no estimate, and it counts the messages itself. The failed messages stay in the transcript, their synthetic
//     error replies are left out of the request, and the next message is sent along with them in one user turn.
//
// So at the end of every claude turn the transcript is checked: an impossible usage is set to zero in place (same
// length, the file is not rewritten: readers keep their offsets), with a copy of the file kept next to it first. The
// node shell lets the process go and resends the refused turn once; the pure repair itself lives here.

// KeyRe is a usage count in a line ("input_tokens": 1706464): a key not inside a string (a quote inside a JSON
// string is escaped), and its digits (group 1).
var KeyRe = lazyre.New(`(?:^|[^\\])"(?:input_tokens|cache_read_input_tokens|cache_creation_input_tokens)"\s*:\s*(\d+)`)

// HintRe matches a line that may carry an impossible usage, a count of six digits or more; only those are decoded.
var HintRe = lazyre.New(`"(?:input_tokens|cache_read_input_tokens|cache_creation_input_tokens)"\s*:\s*\d{6}`)

// Fix is a line of the transcript whose usage is impossible.
type Fix struct {
	off    int64 // where the line starts
	line   []byte
	tokens int
}

// Offset is where the fixed line starts.
func (f Fix) Offset() int64 { return f.off }

// Tokens is the implausible token total that triggered the fix.
func (f Fix) Tokens() int { return f.tokens }

// ReadSize is how much of the transcript ImplausibleUsage reads at a time. A process's first check reads a long
// conversation's transcript, tens of MB, from the start; holding all of it grew the node's heap by its size.
const ReadSize = 256 << 10

// HintSpan is more than the longest hint in a transcript's compact JSON (`"cache_creation_input_tokens":` and
// six digits are 36 bytes): in a line longer than the read buffer, a hint split between two reads is found in this
// much of either.
const HintSpan = 64

// ImplausibleUsage finds the conversation's replies (not a subagent's) whose usage cannot be one request's in the
// transcript f of size bytes, from offset from (a line start) on, and where the last complete line ends: a line still
// being written is left for the next check. It reads a buffer at a time and keeps only the lines to fix; a line longer
// than the buffer is read whole only when it has a hint.
func ImplausibleUsage(f io.ReaderAt, from, size int64) ([]Fix, int64, error) {
	// A turn's check reads only what the turn added: no buffer larger than that, nor smaller than a hint's span.
	br := bufio.NewReaderSize(io.NewSectionReader(f, from, size-from), int(min(ReadSize, max(size-from, 4<<10))))
	var out []Fix
	for off := from; ; {
		line, err := br.ReadSlice('\n')
		n, hinted := int64(len(line)), HintRe.Match(line)
		if err == bufio.ErrBufferFull {
			n, hinted, err = skimLine(br, line)
			if err == nil && hinted {
				line = make([]byte, n)
				if _, err := f.ReadAt(line, off); err != nil {
					return nil, from, err
				}
			}
		}
		switch {
		case err == io.EOF && off+n < size:
			return nil, from, io.ErrUnexpectedEOF // cut short while it was read
		case err == io.EOF:
			return out, off, nil // the end, or a line still being written
		case err != nil:
			return nil, from, err
		}
		if hinted {
			if fx, ok := ImplausibleLine(bytes.TrimSuffix(line, []byte("\n")), off, size); ok {
				out = append(out, fx)
			}
		}
		off += n
	}
}

// skimLine reads on to the end of a line longer than the read buffer, first being what was read of it, holding no more
// than a buffer of it: the line's length, whether a usage hint is in it, and the last read's error (nil: the line is
// complete).
func skimLine(br *bufio.Reader, first []byte) (int64, bool, error) {
	var edge [2 * HintSpan]byte // the end of one read and the start of the next: a hint split between them
	chunk, err := first, bufio.ErrBufferFull
	n, hinted := int64(len(first)), HintRe.Match(first)
	for err == bufio.ErrBufferFull {
		k := copy(edge[:], chunk[len(chunk)-min(len(chunk), HintSpan):])
		chunk, err = br.ReadSlice('\n')
		k += copy(edge[k:], chunk)
		n += int64(len(chunk))
		hinted = hinted || HintRe.Match(edge[:k]) || HintRe.Match(chunk)
	}
	return n, hinted, err
}

// ImplausibleLine is the fix for line, at off in a transcript of size bytes, when it is a reply of the conversation's
// whose usage cannot be one request's. line is only borrowed: the fix keeps a copy.
func ImplausibleLine(line []byte, off, size int64) (Fix, bool) {
	var e struct {
		Type        string `json:"type"`
		IsSidechain bool   `json:"isSidechain"`
		Message     struct {
			Usage *struct {
				Input       int `json:"input_tokens"`
				CacheRead   int `json:"cache_read_input_tokens"`
				CacheCreate int `json:"cache_creation_input_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &e) != nil || e.Type != "assistant" || e.IsSidechain || e.Message.Usage == nil {
		return Fix{}, false
	}
	u := e.Message.Usage
	tokens := u.Input + u.CacheRead + u.CacheCreate
	if transcript.PlausibleContext(tokens, size) {
		return Fix{}, false
	}
	return Fix{off: off, line: bytes.Clone(line), tokens: tokens}, true
}

// ZeroUsage returns line with every usage count set to 0, padded with spaces to the same length; ok false when the
// result is not valid JSON (then nothing is written).
func ZeroUsage(line []byte) ([]byte, bool) {
	out := bytes.Clone(line)
	for _, m := range KeyRe.FindAllSubmatchIndex(line, -1) {
		out[m[2]] = '0'
		for i := m[2] + 1; i < m[3]; i++ {
			out[i] = ' '
		}
	}
	return out, json.Valid(out)
}

// Repair is what RepairUsage did.
type Repair struct {
	lines   int    // replies whose usage was set to 0
	largest int    // the largest number replaced
	backup  string // the copy of the file from before
	end     int64  // the file's size it read up to: where the next check starts
}

// Lines is the number of replies whose usage was set to zero.
func (r Repair) Lines() int { return r.lines }

// Largest is the largest implausible token count replaced.
func (r Repair) Largest() int { return r.largest }

// Backup is the path of the pre-repair copy ("" when no line was fixed).
func (r Repair) Backup() string { return r.backup }

// End is the file offset the repair read up to, the start of the next check.
func (r Repair) End() int64 { return r.end }

// RepairUsage sets the impossible usage in the transcript at path to zero, looking at the lines from offset from on
// (a line start: the end of an earlier check, 0 for the whole file). It keeps a copy of the file first
// (<path>.usage-backup-<time>) and writes the lines in place: same length, Claude Code only appends.
func RepairUsage(path string, from int64) (Repair, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return Repair{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Repair{}, err
	}
	size := st.Size()
	if from < 0 || from > size {
		from = 0 // replaced or cut short since: all of it
	}
	if from > 0 {
		var b [1]byte
		if _, err := f.ReadAt(b[:], from-1); err != nil || b[0] != '\n' {
			from = 0
		}
	}
	fixes, end, err := ImplausibleUsage(f, from, size)
	if err != nil {
		return Repair{}, err
	}
	r := Repair{end: end}
	if len(fixes) == 0 {
		return r, nil
	}
	r.backup = path + ".usage-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if err := backupCopy(f, r.backup, size); err != nil {
		return Repair{end: from}, fmt.Errorf("back up the transcript: %w", err)
	}
	for _, fx := range fixes {
		fixed, ok := ZeroUsage(fx.line)
		if !ok {
			continue
		}
		if _, err := f.WriteAt(fixed, fx.off); err != nil {
			return r, err
		}
		r.lines++
		r.largest = max(r.largest, fx.tokens)
	}
	return r, nil
}

// backupCopy writes the first size bytes of src to a new file at path (0600: a transcript is private). A copy that
// failed, on a full disk for one, is removed: it is no backup, and it holds space.
func backupCopy(src *os.File, path string, size int64) error {
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, io.NewSectionReader(src, 0, size))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if rerr := os.Remove(path); rerr != nil {
			err = errors.Join(err, rerr)
		}
	}
	return err
}

// PromptTooLong reports whether a turn's result is Claude Code (or its gateway) refusing the message as over the
// context window. The shared classifier recognizes the classic "Prompt is too long" line and the gateway numeric
// "prompt length <N> exceeds max length <M>" forms (#24951), so the impossible-usage repair retry applies to all
// of them while output-token and command/line-length errors stay excluded.
func PromptTooLong(result string) bool {
	return assistantwire.ContextTooLongErrorText(result)
}
