package shellcmd

import "testing"

func TestIsAssignment(t *testing.T) {
	cases := map[string]bool{
		"FOO=bar":     true,
		"_x1=":        true,
		"a=1":         true,
		"A_B_C=v":     true,
		"=bar":        false, // empty name
		"1FOO=bar":    false, // leading digit
		"FOO-BAR=bar": false, // hyphen is not an identifier byte
		"FOO BAR=baz": false,
		"FOO":         false, // no equals
		"FOO=bar=baz": true,  // only the name before the first '=' is checked
		"":            false,
		"FOO$BAR=1":   false,
	}
	for word, want := range cases {
		if got := IsAssignment(word); got != want {
			t.Errorf("IsAssignment(%q) = %v, want %v", word, got, want)
		}
	}
}
