package rpc

import (
	"context"
	"encoding/json"
	"io"
	"runtime/debug"
	"testing"
)

const (
	spentFirstLen  = 2*linePiece + linePiece/4
	spentSecondLen = linePiece + 400<<10
)

func spentLine(length int, fill byte) []byte {
	prefix, suffix := []byte(`{"event":"review","params":"`), []byte(`"}`)
	line := make([]byte, length)
	copy(line, prefix)
	for i := len(prefix); i < length-len(suffix); i++ {
		line[i] = fill
	}
	copy(line[length-len(suffix):], suffix)
	if !json.Valid(line) {
		panic("invalid review JSON")
	}
	return append(line, '\n')
}

func drainGrown() int {
	n := 0
	for grownPool(linePiece).Get() != nil {
		n++
	}
	return n
}

// A multi-piece line's tail belongs to the GC. The next two-piece line may pool its own tail, not that spent one.
func TestMultiPieceTailDoesNotEnterPoolOnNextLine(t *testing.T) {
	checkSpentTail(t, spentFirstLen, spentSecondLen)
}

func checkSpentTail(t *testing.T, first, second int) {
	t.Helper()
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	drainGrown()
	stream := append(spentLine(first, 'a'), spentLine(second, 'b')...)
	p := New("h", io.Discard)
	events := 0
	p.OnEvent = func(event string, params json.RawMessage) {
		events++
		check(t, event == "review" && json.Valid(params), "invalid delivered event %q", event)
	}
	requireEqual(t, p.Serve(context.Background(), &socketReads{data: stream}), io.EOF)
	if got := drainGrown(); events != 2 || got > 1 {
		t.Fatalf("got events=%d pooled=%d; want both events and at most the second line's own final piece (sync.Pool may drop it at any GC)", events, got)
	}
}
