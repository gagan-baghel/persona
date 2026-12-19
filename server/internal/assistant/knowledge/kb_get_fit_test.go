package knowledge

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
)

// kb_get's bounds on what it hands the model (#7316, kb_get_fit.go), moved from the root package (#22701). That the
// root's kb_get tool applies them, over a project read out of a real store, is tested there (kb_tools_test.go).

// FoldPeople cuts a project's people to 20: first the ones the entry's links rank (the order e.Get hands them in),
// then the rest in stored order, with a line saying how many there are and where the whole list is. Every other byte
// of meta.json is handed back as it was, so the keys keep their order and a nested "people" is left alone
// (replaceTopKey).
func TestFoldPeopleRanksTwentyAndLeavesTheRestOfMetaJSON(t *testing.T) {
	ids := make([]string, 21)
	for i := range ids {
		ids[i] = fmt.Sprintf("lark-%019d", 7000000000000000000+i)
	}
	metaOf := func(people string) string {
		return `{
  "slug": "big",
  "source": {
    "people": [
      "lark-nested"
    ]
  },
  "people": ` + people + `,
  "name": "Big project"
}`
	}
	list := func(people []string) string {
		raw, err := json.Marshal(people)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	path := "/data/projects/big/meta.json"

	// Twenty people are not folded, and no note is added.
	if got, note := FoldPeople([]byte(metaOf(list(ids[:20]))), nil, path); string(got) != metaOf(list(ids[:20])) || note != "" {
		t.Errorf("20 people:\n%s\nnote %q", got, note)
	}

	// Twenty-one are. The links rank two of them; a link that is not a person, one to someone the project does not
	// list, and a repeated one add nobody.
	links := []kb.Entry{
		{Kind: kb.KindPerson, ID: ids[20]},
		{Kind: kb.KindPerson, ID: ids[5]},
		{Kind: kb.KindChat, ID: "lark-group"},
		{Kind: kb.KindPerson, ID: "lark-stranger"},
		{Kind: kb.KindPerson, ID: ids[5]},
	}
	want := append([]string{ids[20], ids[5]}, ids[:5]...)
	want = append(want, ids[6:19]...) // 2 ranked and 18 in stored order
	got, note := FoldPeople([]byte(metaOf(list(ids))), links, path)
	if string(got) != metaOf(list(want)) {
		t.Errorf("folded:\n%s\nwant\n%s", got, metaOf(list(want)))
	}
	if wantNote := prompts.RenderKBGetPeople(prompts.KBGetPeople{Shown: 20, Total: 21, Meta: path}) + "\n"; note != wantNote {
		t.Errorf("note %q, want %q", note, wantNote)
	}

	// What is no object with a list of ids under "people" is handed back as it is.
	for _, raw := range []string{`[]`, "not json", `{"name":"no people"}`, `{"people":"everyone"}`, `{"people":[1,2]}`} {
		if got, note := FoldPeople([]byte(raw), links, path); string(got) != raw || note != "" {
			t.Errorf("%s: %s, note %q", raw, got, note)
		}
	}
}

// At the ceiling a result is left as it is; one token past it, it is cut, and what is kept and left out add up to it.
func TestFitKBGetAtTheCeiling(t *testing.T) {
	line := strings.Repeat("中", 78) + "aaaa\n" // 100 tokens
	at := strings.Repeat(line, GetMaxTokens/100)
	if EstTokens(at) != GetMaxTokens || FitKBGet(at, "/data/x") != at {
		t.Fatalf("%d tokens, at the ceiling, changed", EstTokens(at))
	}
	over := at + "a"
	got := FitKBGet(over, "/data/x")
	kept, _, ok := strings.Cut(got, "[kb_get cut here")
	if !ok || !strings.HasPrefix(over, kept) || len(kept)%len(line) != 0 {
		t.Fatalf("one past the ceiling:\n%.300s", got)
	}
	rest := over[len(kept):]
	if !strings.HasSuffix(got, prompts.RenderKBGetCut(prompts.KBGetCut{Chars: utf8.RuneCountInString(rest), Tokens: EstTokens(rest), Path: "/data/x"})+"\n") {
		t.Errorf("cut line:\n%s", got[len(kept):])
	}
	if EstTokens(got) > GetMaxTokens {
		t.Errorf("%d tokens after the cut", EstTokens(got))
	}
	// One line past the ceiling: cut inside it, at a character.
	long := strings.Repeat("中", GetMaxTokens+10)
	if got := FitKBGet(long, "/data/x"); !utf8.ValidString(got) || EstTokens(got) > GetMaxTokens {
		t.Errorf("one long line: %d tokens", EstTokens(got))
	}
	// A long line early (a one-paragraph summary.md) is cut inside, not dropped whole for the line before it: the result
	// keeps nearly the whole budget, and the cut line starts a line of its own.
	early := "Path: /data/x\n\nmeta.json:\n{}\n\nsummary.md:\n" + strings.Repeat("中文字", 10000) + "\n" + strings.Repeat(line, 50)
	got = FitKBGet(early, "/data/x")
	kept, _, ok = strings.Cut(got, "[kb_get cut here")
	if !ok || !utf8.ValidString(got) || !strings.HasSuffix(kept, "\n") || !strings.HasPrefix(early, strings.TrimSuffix(kept, "\n")) {
		t.Fatalf("a long line early:\n%.300s", got)
	}
	rest = early[len(kept)-1:]
	if !strings.HasSuffix(got, prompts.RenderKBGetCut(prompts.KBGetCut{Chars: utf8.RuneCountInString(rest), Tokens: EstTokens(rest), Path: "/data/x"})+"\n") {
		t.Errorf("cut line:\n%s", got[len(kept):])
	}
	if n := EstTokens(got); n > GetMaxTokens || n < GetMaxTokens-GetCutReserve-10 {
		t.Errorf("a long line early: %d tokens after the cut", n)
	}
}

// The estimate counts a CJK character as 1.25 tokens and two ASCII bytes as one, rounding up, so a CJK result is not
// taken for a third of its size.
func TestEstTokensCountsCJK(t *testing.T) {
	for s, want := range map[string]int{
		"": 0, "a": 1, "ab": 1, "abc": 2, "中": 2, "中文": 3, "ab中": 3, "「项目」": 5, "周五灰度 ok": 7,
		strings.Repeat("知", 10000): 12500, strings.Repeat("x", 10000): 5000,
		`    "lark-7000000000000000000",` + "\n": 16,
	} {
		if got := EstTokens(s); got != want {
			t.Errorf("estTokens(%.20q) = %d, want %d", s, got, want)
		}
	}
}

func TestFitKBGetBoundedHeadTailAndPagination(t *testing.T) {
	path := "/data/projects/demo"
	head := "Path: " + path + "\n\nmeta.json:\n{\"slug\":\"demo\"}\n\nsummary.md:\n"
	middle := strings.Repeat("Historical detail line 0123456789 中文内容\n", 400)
	tail := "\nlog.md (latest):\n- 2026-12-09: final decision recorded and shipped\n"
	full := head + middle + tail

	// Small entries remain untouched.
	if got := FitKBGetBounded(head+tail, path, 0, 0); got != head+tail {
		t.Fatalf("small kb_get modified:\n%s", got)
	}

	// Default bounded result stays below 10 KB and preserves BOTH head metadata and newest tail.
	got := FitKBGetBounded(full, path, 0, 0)
	if len(got) > DefaultKBGetMaxBytes || !utf8.ValidString(got) {
		t.Fatalf("bounded kb_get exceeded default cap or invalid UTF-8: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	for _, want := range []string{"Path: " + path, `"slug":"demo"`, "[kb_get omitted ", "pass offset=", "final decision recorded and shipped"} {
		if !strings.Contains(got, want) {
			t.Fatalf("bounded kb_get missing %q:\n%s", want, got)
		}
	}

	// Offset pagination reads middle content cleanly within max_bytes.
	page := FitKBGetBounded(full, path, 2048, 200)
	if len(page) > 2048 || !utf8.ValidString(page) || !strings.Contains(page, "[kb_get page offset=") || !strings.Contains(page, "[kb_get more:") {
		t.Fatalf("paginated kb_get unexpected (len=%d):\n%s", len(page), page)
	}

	// Offset past end returns clear bounds note.
	past := FitKBGetBounded(full, path, 2048, len(full)+100)
	if !strings.Contains(past, "is past end of") {
		t.Fatalf("past-end offset unexpected: %q", past)
	}
}
