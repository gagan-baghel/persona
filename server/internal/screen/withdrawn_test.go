package screen

import "testing"

// What Claude Code 2.1.337 put back into the box for messages it took back, beside their transcript lines (#24231).
func TestWithdrawnBoxHolds(t *testing.T) {
	paste6 := "\n\n<pasted_content id=\"677f\">\nCan this build TF?\nhttps://example.com/apple-build\n\n<attached_images>\npath:/work/a.jpg\n</attached_images>\n</pasted_content id=\"677f\">\n"
	long1 := "\n\n<pasted_content id=\"677f\">\nword word word end\n</pasted_content id=\"677f\">\n"
	long2 := "\n\n<pasted_content id=\"677f\">\nalpha alpha\nbeta end\n</pasted_content id=\"677f\">\n"
	cases := []struct {
		name, box, raw string
		want           bool
	}{
		{"one line", "One line via agent prompt", "One line via agent prompt", true},
		{"wrapped across rows", "Think hard before replying: list every\n  integer triple", "Think hard before replying: list every integer triple", true},
		{"short multi-line paste shown whole", "Two line message here?\n  https://example.com/x", "Two line message here?\nhttps://example.com/x", true},
		{"wide characters", "能不能用这个打 tf? https://example.com/apple-build", "能不能用这个打 tf?\nhttps://example.com/apple-build", true},
		{"long paste with line breaks", "[Pasted text #2 +5 lines]", paste6, true},
		{"long one-line paste", "[Pasted text #5]", long1, true},
		{"one line break says lines", "[Pasted text #7 +1 lines]", long2, true},
		{"a draft glued after a placeholder", "[Pasted text #3 +5 lines]Two line message here?\n  https://example.com/x", paste6 + "\nTwo line message here?\nhttps://example.com/x", true},

		{"a word added", "One line via agent prompt, please", "One line via agent prompt", false},
		{"a word changed", "One line via agent promp", "One line via agent prompt", false},
		{"only the start", "One line", "One line via agent prompt", false},
		{"another paste's count", "[Pasted text #2 +4 lines]", paste6, false},
		{"a placeholder for words typed whole", "[Pasted text #1 +1 lines]", "Two line message here?\nhttps://example.com/x", false},
		{"words for a placeholder", "word word word end", long1, false},
		{"an image chip", "[Image #1] look at this", "look at this", false},
		{"empty box", "", "One line", false},
		{"no message", "One line", "  ", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := WithdrawnBoxHolds(c.box, c.raw); got != c.want {
				t.Fatalf("WithdrawnBoxHolds(%q, %q) = %v, want %v", c.box, c.raw, got, c.want)
			}
		})
	}
}
