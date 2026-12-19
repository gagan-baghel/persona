package writers

import "testing"

func TestMinutesModelPhoto(t *testing.T) {
	var p modelPhoto
	for in, want := range map[string]modelPhoto{`3`: 3, `"3"`: 3, `"P3"`: 3, `"[P3]"`: 3, `"p3"`: 3, `0`: 0, `"x"`: 0, `1.5`: 0, `null`: 0} {
		p = 0
		if err := p.UnmarshalJSON([]byte(in)); err != nil || p != want {
			t.Errorf("%s: %d %v", in, p, err)
		}
	}
}
