package rpc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// chunks reads data in the sizes it is told, in turn (0: an empty read, at most two in a row), and ends with end: with
// the last bytes, or in a read of its own.
type chunks struct {
	data    []byte
	sizes   []byte
	scale   int
	turn    int
	empties int
	end     error
	withEnd bool
}

func (c *chunks) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, c.end
	}
	n := len(p)
	if len(c.sizes) > 0 {
		n = int(c.sizes[c.turn%len(c.sizes)]) * c.scale
		c.turn++
	}
	if n == 0 && c.empties < 2 {
		c.empties++
		return 0, nil
	}
	c.empties = 0
	n = min(max(n, 1), len(p), len(c.data))
	copy(p, c.data[:n])
	c.data = c.data[n:]
	if len(c.data) == 0 && c.withEnd {
		return n, c.end
	}
	return n, nil
}

var errTest = errors.New("the connection broke")

// scanned is the lines and the error of one way of reading r: a bufio.Scanner (as Serve had it) or a lineReader, which
// reads a line in pieces from a buffer of piece bytes on (0: linePiece, as Serve).
func scanned(r io.Reader, size, maximum, piece int, scanner bool) (lines []scannedLine, err error) {
	if scanner {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, size), maximum)
		for sc.Scan() {
			lines = append(lines, lineOf(sc.Bytes()))
		}
		return lines, sc.Err()
	}
	shapes := &readShapes{r: r}
	sc := newLineReaderSize(shapes, size, maximum)
	if piece > 0 {
		sc.piece = piece
	}
	middles := 0
	sc.middle = func() { middles++ }
	for sc.Scan() {
		lines = append(lines, lineOf(sc.Bytes()))
	}
	if sc.Bytes() != nil || sc.Owned() {
		return lines, errors.New("a line is left after the last")
	}
	if sc.held != 0 || sc.parts != nil {
		return lines, errors.New("pieces of a line are left after the last")
	}
	if middles != shapes.middle {
		return lines, fmt.Errorf("told of %d reads from the middle of a line, want %d", middles, shapes.middle)
	}
	return lines, sc.Err()
}

// readShapes counts, from the reads alone, what a lineReader's middle hook is told of: the reads that go on with a
// line begun in an earlier read, do not finish it, and have already grown past pingFrameMiddleBytes.
type readShapes struct {
	r       io.Reader
	middle  int
	open    bool // the reads so far end inside a line
	openLen int  // bytes of the line still open
}

func (s *readShapes) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 && n <= len(p) { // a lineReader drops a bad count's bytes (bufio.ErrBadReadCount)
		chunk := p[:n]
		if s.open && bytes.IndexByte(chunk, '\n') < 0 {
			s.openLen += n
			if s.openLen > pingFrameMiddleBytes {
				s.middle++
			}
		}
		if i := bytes.LastIndexByte(chunk, '\n'); i >= 0 {
			s.openLen = n - i - 1
		} else if !s.open {
			s.openLen = n
		}
		s.open = chunk[n-1] != '\n'
	}
	return n, err
}

// scannedLine is one line a reader found, as its length and a hash of its bytes: the readers are compared on lines of
// megabytes, which a copy of each would make a test of gigabytes, and a failure reports counts, not contents.
type scannedLine struct {
	n   int
	sum uint64
}

var lineSeed = maphash.MakeSeed()

func lineOf(b []byte) scannedLine { return scannedLine{n: len(b), sum: maphash.Bytes(lineSeed, b)} }

func sameAsAScanner(t *testing.T, data, sizes []byte, scale, size, maximum, piece int, end error, withEnd bool) {
	t.Helper()
	read := func(scanner bool) ([]scannedLine, error) {
		return scanned(&chunks{data: data, sizes: sizes, scale: scale, end: end, withEnd: withEnd}, size, maximum, piece, scanner)
	}
	want, werr := read(true)
	got, err := read(false)
	if !slices.Equal(got, want) || err != werr {
		t.Fatalf("%d bytes in reads of %v times %d, buffer %d up to %d, pieces of %d, ending %v (with the last bytes: %v):\n"+
			"a lineReader read %d lines, %v\na bufio.Scanner %d lines, %v",
			len(data), sizes, scale, size, maximum, piece, end, withEnd, len(got), err, len(want), werr)
	}
}

// A lineReader reads what a bufio.Scanner with ScanLines does, whatever the reads, the buffer sizes and the size from
// which a line is read in pieces: the same lines, then the same error (too long, the reader's own, none at EOF).
func FuzzLineReaderIsAScanner(f *testing.F) {
	f.Add([]byte("a\nb\r\n\n\r\nlast"), []byte{1, 0, 3}, uint8(1), uint16(0), uint8(0), uint8(0))
	f.Add([]byte("\r\r\n\n\nx\r"), []byte{0, 0, 1}, uint8(2), uint16(3), uint8(1), uint8(1))
	f.Add([]byte(strings.Repeat("long line ", 40)+"\nshort\n"+strings.Repeat("y", 90)+"\n"), []byte{7, 50, 1}, uint8(3),
		uint16(500), uint8(2), uint8(15))
	f.Add([]byte(strings.Repeat("z", 64)+"\n"+strings.Repeat("z", 65)+"\n"), []byte{9}, uint8(4), uint16(61), uint8(3), uint8(4))
	f.Add([]byte("over the limit\nok\n"), []byte{}, uint8(0), uint16(4), uint8(0), uint8(2))
	f.Add([]byte(strings.Repeat("p", 31)+"\r\n"+strings.Repeat("q", 32)+"\n\n"+strings.Repeat("r", 200)), []byte{5, 0, 64}, uint8(7),
		uint16(180), uint8(1), uint8(7))
	f.Fuzz(func(t *testing.T, data, sizes []byte, size uint8, extra uint16, end, piece uint8) {
		n := int(size)%16 + 1
		ends := []error{io.EOF, errTest}
		sameAsAScanner(t, data, sizes, 1, n, n+int(extra)%400, int(piece)%96+1, ends[end%2], end&2 != 0)
	})
}

func TestLineReaderAtServesSizes(t *testing.T) {
	line := func(n int, b byte) string { return strings.Repeat(string(b), n) }
	for i, data := range []string{
		line(300<<10, 'a') + "\r\n" + line(10, 'b') + "\n\n" + line(70<<10, 'c') + "\n" + line(1<<20, 'd') + "\n" + "end",
		line(lineStart-1, 'e') + "\n" + line(lineStart, 'f') + "\n" + line(lineStart+1, 'g') + "\r\n",
		line(3<<20, 'h') + "\n" + line(5, 'i') + "\n",
		"ok\n" + line(2<<20, 'j'),
	} {
		for _, sizes := range [][]byte{nil, {1, 7, 0, 200}} {
			t.Run(fmt.Sprint(i, sizes), func(t *testing.T) {
				sameAsAScanner(t, []byte(data), sizes, 1000, lineStart, 2<<20, 0, io.EOF, false)
			})
		}
	}
	// A reader that says it read more than it was given.
	bad := readerFunc(func(p []byte) (int, error) { return len(p) + 1, nil })
	for _, scanner := range []bool{true, false} {
		if lines, err := scanned(bad, lineStart, 2<<20, 0, scanner); len(lines) != 0 || err != bufio.ErrBadReadCount {
			t.Errorf("a bad read count (scanner %v): %d lines, %v", scanner, len(lines), err)
		}
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestBadReadCountRetiresLookahead(t *testing.T) {
	bad := readerFunc(func(p []byte) (int, error) { return len(p) + 1, nil })
	const prefix = `{"event":"e","params":`
	const event = prefix + `1}`
	const reply = `{"id":"r","result":1}`
	t.Run("lines", func(t *testing.T) {
		batch := event + "\n" + event + "\n" + reply + "\n" + prefix
		s := newLineReaderSize(io.MultiReader(strings.NewReader(batch), bad), len(batch), 2*len(batch))
		require(t, s.Scan() && s.aheadActivity(), "missing buffered reply")
		require(t, s.Scan() && s.verified(), "missing validated event")
		require(t, s.Scan() && s.verified(), "missing validated reply")
		require(t, s.Scan() && string(s.Bytes()) == prefix, "lost partial line")
		require(t, !s.verified() && !s.aheadActivity(), "partial line inherited lookahead after compaction")
		require(t, !s.Scan() && s.Err() == bufio.ErrBadReadCount, "bad read returned %v", s.Err())
	})
	t.Run("frames", func(t *testing.T) {
		batch := oneFrame(LaneInteractive, 0, false, 1, []byte(`{"id":"r","result":`))
		batch = append(batch, oneFrame(LaneEvents, 0, true, 2, []byte(event))...)
		s := newFrameReader(io.MultiReader(bytes.NewReader(batch), bad), frameReadBuf)
		require(t, s.Scan() && s.aheadActivity(), "missing partial reply")
		require(t, !s.Scan() && s.Err() == bufio.ErrBadReadCount, "bad read returned %v", s.Err())
		require(t, !s.aheadActivity() && !s.holding(), "failed frame refill retained activity")
	})
}

func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestServeKeepsNoLongLine(t *testing.T) {
	for _, c := range []struct{ conns, line, each int }{{1, 21 << 20, lineStart}, {16, 256 << 10, lineStart},
		{256, 100, 18 << 10}} {
		t.Run(fmt.Sprintf("%dx%d", c.conns, c.line), func(t *testing.T) {
			before := liveHeap()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var ws []*io.PipeWriter
			served := make(chan error, c.conns)
			for range c.conns {
				r, w := io.Pipe()
				ws = append(ws, w)
				go func() { served <- New("t", io.Discard).Serve(ctx, r) }()
			}
			long := append(bytes.Repeat([]byte("x"), c.line), '\n') // not JSON: Serve reads it and goes on
			for _, w := range ws {
				if _, err := w.Write(long); err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write([]byte("part of the next")); err != nil { // read once Serve is back for a line
					t.Fatal(err)
				}
			}
			long = nil
			kept := int64(liveHeap()) - int64(before)
			for _, w := range ws {
				_ = w.Close()
			}
			for range c.conns {
				<-served
			}
			if budget := int64(c.conns*c.each) + 1<<20; kept > budget {
				t.Errorf("%d connections serving kept %d bytes after a %d-byte line each, want at most %d", c.conns, kept,
					c.line, budget)
			}
		})
	}
}

func TestLineReaderInPiecesIsAScanner(t *testing.T) {
	const limit = 3<<20 + 4097 // not a multiple of a piece: the last piece is a short one
	line := func(n int, b byte) string { return strings.Repeat(string(b), n) }
	var cases []string
	for _, n := range []int{linePiece - 1, linePiece, linePiece + 1, 2*linePiece - 1, 2 * linePiece, 2*linePiece + 1,
		limit - 2, limit - 1, limit, limit + 1} {
		cases = append(cases,
			"before\n"+line(n, 'a')+"\nafter\n",
			line(n, 'b'),          // the last line, without a newline
			line(n-1, 'c')+"\r\n", // the carriage return is the line's last byte, as it may be a piece's
			line(n, 'd')+"\r\nafter",
		)
	}
	cases = append(cases,
		// A second long line starts in what is left of the first one's last piece.
		line(linePiece+5, 'e')+"\n"+line(40<<10, 'f')+"\n"+line(2*linePiece+9, 'g')+"\r\n"+line(100, 'h')+"\n",
		// Many short lines behind a long one, then a long one again.
		line(2*linePiece, 'i')+"\n"+strings.Repeat("short line\n", 5000)+line(linePiece+linePiece/2, 'j')+"\n\n\nend",
		line(linePiece, '\r')+"\n"+line(linePiece, '\n')+line(linePiece+1, '\r'),
	)
	for i, c := range cases {
		data := []byte(c) // once per case: its eight runs only read it
		for _, end := range []error{io.EOF, errTest} {
			// A bufio.Scanner's lines and error do not depend on how the input comes in reads: it reads each case once,
			// and the lineReader under every split of the reads is held to that.
			want, werr := scanned(&chunks{data: data, end: end, withEnd: i%2 == 0}, lineStart, limit, 0, true)
			for _, sizes := range [][]byte{nil, {32}, {1, 7, 0, 200}, {255, 0, 0, 3}} {
				t.Run(fmt.Sprint(i, sizes, end), func(t *testing.T) {
					got, err := scanned(&chunks{data: data, sizes: sizes, scale: 1024, end: end, withEnd: i%2 == 0}, lineStart, limit, 0, false)
					if !slices.Equal(got, want) || err != werr {
						t.Fatalf("%d bytes in reads of %v KiB, ending %v (with the last bytes: %v): a lineReader read %d lines, %v; "+
							"a bufio.Scanner %d lines, %v", len(data), sizes, end, i%2 == 0, len(got), err, len(want), werr)
					}
				})
			}
		}
	}
}

func TestLineReaderLimitIsServes(t *testing.T) {
	const limit = 64 << 20
	for _, c := range []struct {
		length int
		err    error
	}{{limit - 1, nil}, {limit, bufio.ErrTooLong}} {
		read := 0
		r := readerFunc(func(p []byte) (int, error) {
			if read == c.length+1 {
				return 0, io.EOF
			}
			n := min(len(p), 64<<10, c.length+1-read)
			for i := range p[:n] {
				p[i] = 'x'
			}
			read += n
			if read == c.length+1 {
				p[n-1] = '\n'
			}
			return n, nil
		})
		sc := newLineReader(r, limit)
		lines, longest := 0, 0
		for sc.Scan() {
			lines++
			longest = max(longest, len(sc.Bytes()))
		}
		wantLines, wantRead := 1, c.length+1
		if c.err != nil {
			wantLines, wantRead, longest = 0, limit, c.length
		}
		if sc.Err() != c.err || lines != wantLines || longest != c.length || read != wantRead {
			t.Errorf("a line of %d bytes: %d lines (the longest %d bytes), %d bytes read, %v; want %d lines, %d bytes read, %v",
				c.length, lines, longest, read, sc.Err(), wantLines, wantRead, c.err)
		}
	}
}

func TestLineReaderOwnsALineReadInPieces(t *testing.T) {
	sizes := []int{10, 3 << 20, 300 << 10, linePiece + linePiece/2, 0, 60 << 10, 2*linePiece + 1, 900 << 10, 5}
	var data []byte
	for i, n := range sizes {
		data = append(append(data, bytes.Repeat([]byte{byte('a' + i)}, n)...), "\r\n"...)
	}
	for _, reads := range [][]byte{nil, {32}, {3, 0, 250}} {
		sc := newLineReader(&chunks{data: bytes.Clone(data), sizes: reads, scale: 1024, end: io.EOF}, 8<<20)
		var owned [][]byte
		var ownedOf []int
		for i := 0; sc.Scan(); i++ {
			require(t, i < len(sizes), "reads %v: more than %d lines", reads, len(sizes))
			line := sc.Bytes()
			if want := bytes.Repeat([]byte{byte('a' + i)}, sizes[i]); !bytes.Equal(line, want) {
				t.Fatalf("reads %v: line %d is %d bytes, want %d of %q", reads, i, len(line), sizes[i], want[:min(1, len(want))])
			}
			checkEqual(t, sc.Owned(), sizes[i] > linePiece)
			if sc.Owned() {
				// Its buffer is the line and the carriage return dropped from it: nothing grown past it.
				checkEqual(t, cap(line)-len(line), 1)
				owned, ownedOf = append(owned, line), append(ownedOf, i)
			}
		}
		if err := sc.Err(); err != nil || len(owned) != 3 {
			t.Fatalf("reads %v: %d owned lines, %v; want 3, no error", reads, len(owned), err)
		}
		for k, line := range owned {
			i := ownedOf[k]
			check(t, bytes.Equal(line, bytes.Repeat([]byte{byte('a' + i)}, sizes[i])), "reads %v: line %d changed after the reader went on", reads, i)
		}
	}
}

func TestLineReaderReadsALongLineInItsSize(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's instrumentation allocates on its own")
	}
	const length = 21 << 20
	data := append(bytes.Repeat([]byte("x"), length), '\n')
	read := func() {
		sc := newLineReader(&socketReads{data: data}, 64<<20)
		if !sc.Scan() || len(sc.Bytes()) != length || !sc.Owned() || sc.Scan() || sc.Err() != nil {
			t.Fatalf("a %d-byte line was not read as one owned line: %v", length, sc.Err())
		}
	}
	read()
	least := leastAllocated(read, false)
	// The pieces (a short last one rounded up to a whole piece), the line, and the first buffers it grew through.
	if limit := uint64(2*length + 3*linePiece); least > limit {
		t.Errorf("reading a %d-byte line allocated %d bytes, over %d (its pieces and the line)", length, least, limit)
	}
}

func TestLineReaderLongLineCutShort(t *testing.T) {
	data := bytes.Repeat([]byte("y"), 2*linePiece+17)
	sc := newLineReader(&chunks{data: bytes.Clone(data), sizes: []byte{64}, scale: 1024, end: errTest}, 8<<20)
	if !sc.Scan() || !bytes.Equal(sc.Bytes(), data) || !sc.Owned() {
		t.Fatalf("the cut line: %d bytes (owned: %v), want %d", len(sc.Bytes()), sc.Owned(), len(data))
	}
	if sc.Scan() || !errors.Is(sc.Err(), errTest) || sc.Bytes() != nil || sc.Owned() || sc.parts != nil || sc.held != 0 || sc.grown {
		t.Fatalf("after the cut line: err %v, line %d bytes, %d bytes of pieces held, a grown buffer kept: %v", sc.Err(),
			len(sc.Bytes()), sc.held, sc.grown)
	}
}

func TestLineReaderLeavesNoPiecePooled(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's sync.Pool drops buffers at random")
	}
	const length = 21 << 20
	data := append(append(bytes.Repeat([]byte("x"), length), '\n'), "next"...)
	read := func() {
		sc := newLineReader(&socketReads{data: data}, 64<<20)
		if !sc.Scan() || len(sc.Bytes()) != length || !sc.Scan() || string(sc.Bytes()) != "next" || sc.Scan() || sc.Err() != nil {
			t.Fatalf("a %d-byte line and a short one were not read: %v", length, sc.Err())
		}
	}
	read()
	before := liveHeap()
	read()
	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	// At most the small buffers the line grew through on its way to the first piece, if no collection came since.
	if kept := int64(after.HeapAlloc) - int64(before); kept > linePiece {
		t.Errorf("one collection after a %d-byte line left %d bytes, want under %d", length, kept, linePiece)
	}
	// And not one piece: the pool of that size is as empty after the line as before it.
	defer debug.SetGCPercent(debug.SetGCPercent(-1)) // a GC would empty the pool by itself
	drainGrown()
	read()
	checkEqual(t, drainGrown(), 0)
}

func TestLineReaderReusesTwoPieces(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's sync.Pool drops buffers at random")
	}
	const length, lines = linePiece + 400<<10, 8
	data := bytes.Repeat(append(bytes.Repeat([]byte("x"), length), '\n'), lines)
	read := func() {
		sc := newLineReader(&socketReads{data: data}, 64<<20)
		n := 0
		for sc.Scan() {
			if n++; len(sc.Bytes()) != length || !sc.Owned() {
				t.Fatalf("line %d: %d bytes (owned: %v), want %d", n, len(sc.Bytes()), sc.Owned(), length)
			}
		}
		if n != lines || sc.Err() != nil {
			t.Fatalf("%d lines, %v; want %d", n, sc.Err(), lines)
		}
	}
	least := leastAllocated(read, true)
	if limit := uint64(lines*length + linePiece); least > limit {
		t.Errorf("reading %d lines of %d bytes allocated %d bytes, over %d (the lines)", lines, length, least, limit)
	}
}

func TestLineReaderMiddleHook(t *testing.T) {
	big := strings.Repeat("z", pingFrameMiddleBytes+64)
	for _, tc := range []struct {
		name         string
		buffer       int
		reads, lines []string
		middle       bool
	}{
		{"small", 32, []string{"a", "b", "c\nd", "e\n", "fg", "h", "\n"}, []string{"abc", "de", "fgh"}, false},
		{"crosses threshold", 32 << 10, []string{"xy\n", big[:100], big[100 : pingFrameMiddleBytes+10], big[pingFrameMiddleBytes+10:], "\n"}, []string{"xy", big}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := tc.reads
			sc := newLineReaderSize(readerFunc(func(p []byte) (int, error) {
				if len(reads) == 0 {
					return 0, io.EOF
				}
				n := copy(p, reads[0])
				reads = reads[1:]
				return n, nil
			}), tc.buffer, 8<<20)
			fired := false
			sc.middle = func() { fired = true }
			var lines []string
			for sc.Scan() {
				lines = append(lines, string(sc.Bytes()))
			}
			requireOK(t, sc.Err())
			require(t, slices.Equal(lines, tc.lines), "lines %q", lines)
			requireEqual(t, fired, tc.middle)
		})
	}
}

func TestJumboTransfersReuseUncollectedPieces(t *testing.T) {
	if raceEnabled {
		t.Skip("race instrumentation changes allocation accounting")
	}
	const length = 8*linePiece + 1
	data := append(bytes.Repeat([]byte("x"), length), '\n')
	read := func() {
		lr := newLineReader(&socketReads{data: data}, length+linePiece)
		if !lr.Scan() || len(lr.Bytes()) != length || lr.Scan() || lr.Err() != nil {
			t.Fatal(lr.Err())
		}
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	read()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 3 {
		read()
	}
	runtime.ReadMemStats(&after)
	if allocated := (after.TotalAlloc - before.TotalAlloc) / 3; allocated > length+linePiece {
		t.Fatalf("warmed transfer allocated %d bytes for a %d-byte join", allocated, length)
	}
}

// Take the best of three runs with GC disabled so it cannot empty a pool between samples.
func leastAllocated(run func(), warm bool) uint64 {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	if warm {
		run()
	}
	var before, after runtime.MemStats
	least := ^uint64(0)
	for range 3 {
		runtime.ReadMemStats(&before)
		run()
		runtime.ReadMemStats(&after)
		least = min(least, after.TotalAlloc-before.TotalAlloc)
	}
	return least
}
