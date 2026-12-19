package inboxtranslate

import (
	"reflect"
	"testing"
)

func TestSegStreamCloseTagUnicodeCaseFoldLengthChange(t *testing.T) {
	tests := []struct {
		name   string
		chunks []string
		want   map[string]string
	}{
		{
			name:   "expanding Unicode lowercase at buffer end does not panic or leak tag bytes",
			chunks: []string{`<seg id="1">Ⱥ</seg>`},
			want:   map[string]string{"1": "Ⱥ"},
		},
		{
			name:   "expanding Unicode lowercase before next segment preserves both segments",
			chunks: []string{`<seg id="1">Ⱥ</seg><seg id="2">next</SEG>`},
			want:   map[string]string{"1": "Ⱥ", "2": "next"},
		},
		{
			name:   "shrinking dotted I preserves full text and following segment",
			chunks: []string{`<seg id="1">İstanbul</seg><seg id="2">Ankara</SEG>`},
			want:   map[string]string{"1": "İstanbul", "2": "Ankara"},
		},
		{
			name:   "shrinking capital sharp S preserves text and closes cleanly",
			chunks: []string{`<seg id="1">STRAẞE</seg><seg id="2">OK</Seg>`},
			want:   map[string]string{"1": "STRAẞE", "2": "OK"},
		},
		{
			name:   "shrinking Kelvin sign streamed across chunks preserves full text",
			chunks: []string{`<seg id="1">300 K`, `</SEG><seg id="2">done</seg>`},
			want:   map[string]string{"1": "300 K", "2": "done"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string]string{}
			var deltas string
			p := newSegStream(func(_ string, piece string) {
				deltas += piece
			}, func(id, whole string) {
				got[id] = whole
			})
			for _, chunk := range tc.chunks {
				p.feed(chunk)
			}
			p.close()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("segments = %#v (deltas=%q), want %#v", got, deltas, tc.want)
			}
		})
	}
}
