package materialalgo

import (
	"reflect"
	"testing"
)

// chunk pairs builds sorted chunks from [from, to) sample ranges.
func chunkPairs(pairs ...int64) []AudioChunk {
	if len(pairs)%2 != 0 {
		panic("chunkPairs needs from,to pairs")
	}
	out := make([]AudioChunk, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		from, to := pairs[i], pairs[i+1]
		out = append(out, AudioChunk{From: from, N: to - from})
	}
	return out
}

func TestAudioSpans(t *testing.T) {
	cases := []struct {
		name   string
		chunks []AudioChunk
		want   [][2]int64
	}{
		{"nil", nil, nil},
		{"empty", []AudioChunk{}, nil},
		{"single", chunkPairs(0, 100), [][2]int64{{0, 100}}},
		{"nonzero start", chunkPairs(500, 600), [][2]int64{{500, 600}}},
		{"adjacent touch merge", chunkPairs(0, 10, 10, 20), [][2]int64{{0, 20}}},
		{"overlapping merge", chunkPairs(0, 10, 5, 20), [][2]int64{{0, 20}}},
		{"one contains another", chunkPairs(0, 100, 10, 20), [][2]int64{{0, 100}}},
		{"gap stays split", chunkPairs(0, 10, 20, 30), [][2]int64{{0, 10}, {20, 30}}},
		{"chain overlap", chunkPairs(0, 10, 9, 20, 19, 40), [][2]int64{{0, 40}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AudioSpans(tc.chunks); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("AudioSpans = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestAudioHeld(t *testing.T) {
	if got := AudioHeld(nil); got != nil {
		t.Fatalf("nil chunks must yield nil seconds, got %#v", got)
	}
	// 16 kHz: 16000 samples is one second.
	got := AudioHeld(chunkPairs(0, 16000, 32000, 48000))
	want := [][2]float64{{0, 1}, {2, 3}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AudioHeld = %#v, want %#v", got, want)
	}
	// A non-zero start converts too.
	if got := AudioHeld(chunkPairs(16000, 32000)); !reflect.DeepEqual(got, [][2]float64{{1, 2}}) {
		t.Fatalf("nonzero-start conversion = %#v", got)
	}
	if AudioRate != 16000 {
		t.Fatalf("AudioRate = %d, must mirror recordingwire.AudioRate", AudioRate)
	}
}

func TestAudioHeldTo(t *testing.T) {
	cases := []struct {
		name   string
		chunks []AudioChunk
		want   int64
	}{
		{"nil", nil, 0},
		{"empty", []AudioChunk{}, 0},
		{"single nonzero start", chunkPairs(500, 600), 600},
		{"last chunk end", chunkPairs(0, 10, 100, 150), 150},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AudioHeldTo(tc.chunks); got != tc.want {
				t.Fatalf("AudioHeldTo = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestAudioMissing(t *testing.T) {
	cases := []struct {
		name   string
		chunks []AudioChunk
		a, b   int64
		want   [][2]int64
	}{
		{"no chunks covers whole interval", nil, 0, 100, [][2]int64{{0, 100}}},
		{"empty interval is nil", nil, 50, 50, nil},
		{"full coverage nil", chunkPairs(0, 100), 0, 100, nil},
		{"chunk covers beyond b nil", chunkPairs(0, 200), 0, 100, nil},
		{"tail missing", chunkPairs(0, 50), 0, 100, [][2]int64{{50, 100}}},
		{"head missing", chunkPairs(50, 100), 0, 100, [][2]int64{{0, 50}}},
		{"middle gap", chunkPairs(0, 20, 40, 60), 0, 100, [][2]int64{{20, 40}, {60, 100}}},
		{"gap and tail", chunkPairs(10, 20, 30, 40), 0, 50, [][2]int64{{0, 10}, {20, 30}, {40, 50}}},
		{"query inside one chunk nil", chunkPairs(0, 100), 10, 20, nil},
		{"query before chunk", chunkPairs(20, 30), 0, 10, [][2]int64{{0, 10}}},
		{"chunk before query skipped", chunkPairs(0, 5), 10, 20, [][2]int64{{10, 20}}},
		{"chunk after query breaks", chunkPairs(30, 40), 0, 10, [][2]int64{{0, 10}}},
		{"nonzero query start", chunkPairs(100, 150), 120, 200, [][2]int64{{150, 200}}},
		{"adjacent chunks no gap", chunkPairs(0, 50, 50, 100), 0, 100, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AudioMissing(tc.chunks, tc.a, tc.b)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("AudioMissing(%d,%d) = %#v, want %#v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

// TestAudioMissingNilVsEmpty pins the nil-versus-empty-slice distinction the
// writers' callers depend on: a fully held interval returns nil.
func TestAudioMissingNilSemantics(t *testing.T) {
	if got := AudioMissing(chunkPairs(0, 10), 0, 10); got != nil {
		t.Fatalf("full coverage must return nil, got %#v", got)
	}
	if got := AudioMissing(nil, 0, 0); got != nil {
		t.Fatalf("empty interval must return nil, got %#v", got)
	}
	if got := AudioMissing(nil, 0, 1); got == nil {
		t.Fatalf("a real missing interval must be a non-nil slice")
	}
}
