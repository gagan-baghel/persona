package writers

import (
	"errors"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestAudioGapLimit(t *testing.T) {
	const pastMax = 1e20
	if got := recordingwire.AudioGapsTo([][2]float64{{0, 1}}, pastMax); got != float64(MaxAudioSeconds) {
		t.Fatalf("recordingwire.AudioGapsTo(pastMax) = %v, want %v", got, float64(MaxAudioSeconds))
	}
}

// The socket records the attempt even on ErrAudioFull. Check its sample index
// directly as well as the sync acknowledgement covered with the real store.
func TestAudioOverflowNeverWrapsTheLastSample(t *testing.T) {
	var lock sync.RWMutex
	st := &store{recFilesMu: filesLock{Locker: &lock, read: lock.RLocker()}}
	w := AudioWriter{e: &engine{Store: st}, rec: &audioRec{loaded: true}}
	for _, tc := range []struct {
		at      float64
		samples int
	}{{576460752303423.4, 2048}, {1e20, 10}} {
		if err := w.Write(tc.at, make([]byte, 2*tc.samples)); !errors.Is(err, ErrAudioFull) {
			t.Fatalf("Write(%v): %v", tc.at, err)
		}
		if last := w.last.Load(); last < 0 {
			t.Fatalf("Write(%v) wrapped last negative: %d", tc.at, last)
		}
	}
}
