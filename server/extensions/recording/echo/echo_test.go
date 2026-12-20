package echo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMarginAndContainmentBoundaries(t *testing.T) {
	// Margin widens both sides by exactly Margin (0.5s).
	sp := Span{Start: 10, End: 20, Text: "we keep the cap for this release"}
	for _, c := range []struct {
		name       string
		start, end float64
		text       string
		want       bool
	}{
		{"answer inside", 12, 18, "We keep the cap for this release.", true},
		{"margin before edge", 9.5, 10.2, "the cap", true},
		{"just inside the widened start", 9.5, 10, "cap", true},
		{"beyond the widened start", 9.0, 9.49, "cap", false},
		{"margin after edge", 20.5, 21, "We keep the cap for this release.", true},
		{"beyond the widened end", 20.51, 25, "We keep the cap for this release.", false},
		{"someone else words", 12, 14, "Stop for a moment please.", false},
		{"mixed under containment", 15, 21, "the cap, but who owns the regression test and the docs?", false},
		{"empty line never echo", 12, 18, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := IsEcho(c.start, c.end, c.text, []Span{sp}); got != c.want {
				t.Errorf("IsEcho(%v,%v,%q) = %v, want %v", c.start, c.end, c.text, got, c.want)
			}
		})
	}
}

func TestTextlessSpanKeepsHalfHoldRule(t *testing.T) {
	sp := Span{Start: 30, End: 31}
	cases := []struct {
		start, end float64
		want       bool
	}{
		{30, 31.8, true},  // more than half inside
		{30.6, 32, false}, // under half, no margin
		{30, 31, true},    // fully inside
		{31, 32, false},   // only the start point
	}
	for _, c := range cases {
		if got := IsEcho(c.start, c.end, "anything at all", []Span{sp}); got != c.want {
			t.Errorf("textless span %v-%v = %v, want %v", c.start, c.end, got, c.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"You kept the CAP — for this release!": "youkeptthecapforthisrelease",
		"这一版先保留４ＭＢ的上限。":                        "这一版先保留4mb的上限",
		"回帰ﾃｽﾄ、OK？":                            "回帰テストok",
		"Cafe\u0301\u0301 \u2460":              "café1",
		"……！":                                  "",
	} {
		if got := string(Normalize(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestSingleCharacterAndBigramThreshold(t *testing.T) {
	if !Matches("x", "exact") { // the one rune is held
		t.Error("one-character line held by spoken text should match")
	}
	if Matches("z", "exact") {
		t.Error("one-character line absent from spoken text must not match")
	}
	if Matches("abc", "") {
		t.Error("no spoken text never matches")
	}
}

func TestOfExtraSpansAndHeld(t *testing.T) {
	tl := Timeline{Speaking: []Span{
		{Start: 10, End: 20, Text: "We keep the cap for this release."},
		{Start: 30, End: 31},
	}}
	if !Of(tl, 12, 18, "We keep the cap for this release.") {
		t.Error("timeline answer should be echo")
	}
	extra := Span{Start: 60, End: 66, Text: "Bo owns the regression test."}
	if !Of(tl, 61, 64, "Bo owns the regression test", extra) {
		t.Error("an assumed extra span should mark")
	}
	if Of(tl, 61, 64, "Bo owns the regression test") {
		t.Error("an assumed span must not apply without being given")
	}
	for _, c := range []struct {
		end  float64
		want bool
	}{{99.4, false}, {99.5, false}, {99.6, true}, {120, true}} {
		if got := Held(c.end, 100); got != c.want {
			t.Errorf("Held(%v,100) = %v, want %v", c.end, got, c.want)
		}
	}
}

func TestSpanClosedSampleSlack(t *testing.T) {
	tl := Timeline{Speaking: []Span{{Start: 1.0, End: 1.65}, {Start: 1.65, End: 1.7, Text: "x"}, {Start: 3, End: 4}}}
	for _, c := range []struct {
		from, to float64
		ok       bool
	}{{1.65, 1.7, true}, {1.2, 1.65, true}, {3, 4, true}, {1.7, 0, false}, {2, 0, false}, {5, 0, false}} {
		if to, ok := SpanClosed(tl, c.from); ok != c.ok || to != c.to {
			t.Errorf("SpanClosed(from %v) = (%v,%v), want (%v,%v)", c.from, to, ok, c.to, c.ok)
		}
	}
}

// The shared hub/phone cases must agree with the extension rule. The fixture is
// the same file the writers test reads; resolve it from this package's depth.
func TestSharedMeetingEchoFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "spec", "fixtures", "meeting-echo", "cases.json"))
	if err != nil {
		t.Skipf("shared fixture not present in this checkout: %v", err)
	}
	var fixtures struct {
		Version int `json:"version"`
		Cases   []struct {
			Name  string `json:"name"`
			Input struct {
				Line struct {
					Start float64 `json:"start"`
					End   float64 `json:"end"`
					Text  string  `json:"text"`
				} `json:"line"`
				Spans []Span `json:"spans"`
			} `json:"input"`
			Expected struct {
				Echo *bool `json:"echo"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if fixtures.Version != 1 || len(fixtures.Cases) < 20 {
		t.Fatalf("version %d, %d cases", fixtures.Version, len(fixtures.Cases))
	}
	for _, c := range fixtures.Cases {
		if c.Expected.Echo == nil || len(c.Input.Spans) == 0 {
			t.Fatalf("%s: no expected echo or no spans", c.Name)
		}
		l := c.Input.Line
		if got := IsEcho(l.Start, l.End, l.Text, c.Input.Spans); got != *c.Expected.Echo {
			t.Errorf("%s: echo %v, want %v", c.Name, got, *c.Expected.Echo)
		}
	}
}
