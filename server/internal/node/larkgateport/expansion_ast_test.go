package larkgateport

import "testing"

// TestSegmentArgsHaveShellExpansion pins the quote-aware expansion distinction
// behind the inline-Python guard (#21596 follow-up): '$' and backticks that are
// literal inside single quotes are Python data, while the same marks in double
// quotes or unquoted are shell expansions the interpreter never sees as code.
func TestSegmentArgsHaveShellExpansion(t *testing.T) {
	for _, tc := range []struct {
		name  string
		seg   string
		words []string // decoded shellcmd words; nil means the helper is called without them
		want  bool
	}{
		{name: "plain python code", seg: `python3 -c 'import json; print(1)'`, want: false},
		{name: "dollar inside single-quoted python string", seg: `python3 -c 'print("cost $5")'`, want: false},
		{name: "backtick inside single-quoted python string", seg: "python3 -c 's=\"see `lark-cli` docs\"; print(s)'", want: false},
		{name: "dollar and backtick inside one single-quoted python string", seg: `python3 -c 'print("cost $5 and ` + "`x`" + `")'`, want: false},
		{name: "dollar in double-quoted code word", seg: `python3 -c "print('cost $5')"`, want: true},
		{name: "variable in double-quoted code", seg: `python3 -c "$CODE"`, want: true},
		{name: "braced variable embedded in double-quoted code", seg: `python3 -c "import json; ${CODE}"`, want: true},
		{name: "command substitution in double-quoted code", seg: `python3 -c "$(cat /tmp/payload)"`, want: true},
		{name: "backtick substitution in double-quoted code", seg: "python3 -c \"`cat /tmp/payload`\"", want: true},
		{name: "arithmetic expansion in double-quoted code", seg: `python3 -c "print($((1+2)))"`, want: true},
		{name: "arithmetic expansion with variable read", seg: `python3 -c "print($((x+1)))"`, want: true},
		{name: "arithmetic expansion as the bare code word", seg: `python3 -c $((1+2))`, want: true},
		{name: "arithmetic marks inside single quotes are literal", seg: `python3 -c 'print($((1+2)))'`, want: false},
		{name: "unquoted variable code word", seg: `python3 -c $CODE`, want: true},
		{name: "process substitution argument", seg: `python3 -c 'print(1)' <(cat /tmp/payload)`, want: true},
		{name: "dollar in a later plain argument", seg: `python3 /tmp/script.py $ARG`, want: true},
		{name: "single-quoted later argument is literal", seg: `python3 /tmp/script.py '$5'`, want: false},
		{name: "time wrapper with expanded code", seg: `time python3 -c "$CODE"`, want: true},
		{name: "time wrapper with braced expansion", seg: `time python3 -c "import json; ${CODE}"`, want: true},
		{name: "time wrapper with single-quoted literal data", seg: `time python3 -c 'print("cost $5 and ` + "`x`" + `")'`, want: false},
		{name: "time wrapper with command substitution", seg: `time python3 -c "$(cat /tmp/payload)"`, want: true},
		{name: "non-call segment has no args", seg: `echo hello`, want: false},
		// An unparseable segment falls back to the quote-stripped decoded-word scan (the pre-fix behavior).
		{name: "unparseable segment with marks in decoded words falls back", seg: `python3 -c 'unbalanced`, words: []string{"python3", "-c", `$CODE`}, want: true},
		{name: "unparseable segment without marks stays false", seg: `python3 -c 'unbalanced`, words: []string{"python3", "-c", "print(1)"}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ArgsHaveShellExpansion(tc.seg, tc.words)
			if got != tc.want {
				t.Fatalf("ArgsHaveShellExpansion(%q) = %v, want %v", tc.seg, got, tc.want)
			}
		})
	}
}
