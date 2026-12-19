//go:build !assistant_shard || assistant_inbox

package translatesegment

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// segView is a block as a test reads it.
type segView struct{ kind, source, masked string }

func segViews(r Reply) []segView {
	out := make([]segView, len(r.blocks))
	for i, b := range r.blocks {
		out[i] = segView{b.kind, b.source, b.masked}
	}
	return out
}

func sources(r Reply) []string {
	out := make([]string, len(r.blocks))
	for i, b := range r.blocks {
		out[i] = b.source
	}
	return out
}

// Every prefix and source, then the suffix, give the reply back byte for byte: the clients rebuild both displays
// from them. Ids count up from 1 in reading order.
func TestSegmentsRebuildTheReplyExactly(t *testing.T) {
	for name, md := range segCorpus {
		t.Run(name, func(t *testing.T) {
			for _, target := range []string{"zh-Hans", "en", "ja"} {
				r := SegmentReply(md, target)
				if got := r.whole(); got != md {
					t.Fatalf("%s: rebuilt reply differs\n got: %q\nwant: %q", target, got, md)
				}
				for i, b := range r.blocks {
					if b.id != fmt.Sprint(i+1) {
						t.Fatalf("%s: block %d has id %q", target, i, b.id)
					}
					if strings.TrimSpace(b.source) != b.source || b.source == "" {
						t.Fatalf("%s: block %q starts or ends with white space", target, b.source)
					}
				}
			}
		})
	}
}

var segCorpus = map[string]string{
	"plain": "Hello world, remaining ~14~16 ms and (-15~18 ms) + (-5~7 ms).",
	"rich": "# Install the app\n\nRun `npm install` first, then open [the guide](https://example.com/guide \"Guide\").\n\n" +
		"- First item with **bold**\n- Second item\n  - Nested item with *emphasis*\n1. Numbered step\n\n" +
		"> A quoted line\n> continues here\nand lazily here\n\n| Name | Value |\n|---|:-:|\n| Build | passed \\| green |\n| Tests | `a|b` |\n\n" +
		"```go\nfmt.Println(\"code is never translated\")\n```\n\n$$\nx^2 + y^2\n$$\n\n---\n\nSetext heading\n==============\n\nThe end.\n",
	"crlf":        "First paragraph here.\r\n\r\nSecond paragraph here.\r\n",
	"tabs":        "-\tTabbed item text\n\n\tindented code block\n\nAfter the code.",
	"html":        "<details>\n<summary>More</summary>\n\nInside the fold.\n\n</details>\n",
	"empty cells": "| A | B |\n|---|---|\n|  | only one |\n",
	"trailing":    "Text without a newline at the end",
	"only code":   "```\ncode only\n```\n",
	"image":       "![A diagram of the flow](https://example.com/a.png)\n\nThe diagram above shows it.",
	"hard breaks": "Line one  \nLine two\\\nLine three",
	"lists": "1. One\n2. Two\n\n   Second paragraph of two.\n\n   - Deep **nested** item\n     > quoted in a list\n3) Three\n\n" +
		"* [ ] a task to do\n* [x] a task done\n",
	"cjk":     "## 安装\n\n先运行 `npm install`，然后打开设置页面。\n\n- 第一项\n- Second item in English\n",
	"math":    "The formula $E = mc^2$ holds, and \\(a+b\\) too.\n\n\\[\n\\int_0^1 x\\,dx\n\\]\n\nIt costs $5 and $10.",
	"links":   "See <https://example.com>, https://example.com/a_(b) and www.example.com. Mail <me@example.com>.\n\n[ref link][r1] and [^1].\n\n[r1]: https://example.com/ref\n[^1]: A footnote text.",
	"unicode": "Emoji 🎉 and accents: café, naïve.\n\nКириллица тоже есть.",
}

// The blocks of a reply: each kind in reading order; code, math, HTML and rules never.
func TestSegmentsAreTheReadableBlocks(t *testing.T) {
	r := SegmentReply(segCorpus["rich"], "zh-Hans")
	got := segViews(r)
	want := []segView{
		{Heading, "Install the app", "Install the app"},
		{Paragraph, "Run `npm install` first, then open [the guide](https://example.com/guide \"Guide\").", "Run ⟦1⟧ first, then open [the guide]⟦2⟧."},
		{Item, "First item with **bold**", "First item with **bold**"},
		{Item, "Second item", "Second item"},
		{Item, "Nested item with *emphasis*", "Nested item with *emphasis*"},
		{Item, "Numbered step", "Numbered step"},
		{Quote, "A quoted line\n> continues here\nand lazily here", "A quoted line\ncontinues here\nand lazily here"},
		{Cell, "Name", "Name"},
		{Cell, "Value", "Value"},
		{Cell, "Build", "Build"},
		{Cell, "passed \\| green", "passed \\| green"},
		{Cell, "Tests", "Tests"},
		{Cell, "`a", "`a"}, // GitHub splits a row at a | inside backticks too: "`a" is a cell as drawn
		{Heading, "Setext heading", "Setext heading"},
		{Paragraph, "The end.", "The end."},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("blocks:\n got: %q\nwant: %q", got, want)
	}
	for _, b := range r.blocks {
		for _, never := range []string{"fmt.Println", "x^2", "---"} {
			if strings.Contains(b.source, never) {
				t.Fatalf("block %q holds %q, which is never translated", b.source, never)
			}
		}
	}
	if !strings.Contains(r.blocks[7].prefix, "| ") || !strings.Contains(r.blocks[13].prefix, "```go") {
		t.Fatalf("the table's pipes and the code block are literal text before the blocks: %q, %q", r.blocks[7].prefix, r.blocks[13].prefix)
	}
}

// What must come back byte for byte is a numbered mark in what the model reads.
func TestSegMaskProtectsCodeMathAndAddresses(t *testing.T) {
	cases := []struct {
		in, masked string
		spans      []string
	}{
		{"Run `npm i` and ``a ` b`` now", "Run ⟦1⟧ and ⟦2⟧ now", []string{"`npm i`", "``a ` b``"}},
		{"An unclosed ` stays", "An unclosed ` stays", nil},
		{"Open [the guide](https://x.example/a(b)c \"T\") now", "Open [the guide]⟦1⟧ now", []string{"(https://x.example/a(b)c \"T\")"}},
		{"![a cat](cat.png) sleeps", "![a cat]⟦1⟧ sleeps", []string{"(cat.png)"}},
		{"[ref link][r1] here", "[ref link]⟦1⟧ here", []string{"[r1]"}},
		{"Visit <https://example.com/x> or <me@example.com>", "Visit ⟦1⟧ or ⟦2⟧", []string{"<https://example.com/x>", "<me@example.com>"}},
		{"See https://example.com/a_(b). And www.example.org!", "See ⟦1⟧. And ⟦2⟧!", []string{"https://example.com/a_(b)", "www.example.org"}},
		{"Energy $E=mc^2$ and $$x$$ and \\(a+b\\) and \\[c\\]", "Energy ⟦1⟧ and ⟦2⟧ and ⟦3⟧ and ⟦4⟧", []string{"$E=mc^2$", "$$x$$", "\\(a+b\\)", "\\[c\\]"}},
		{"It costs $5 and $10, US$5", "It costs $5 and $10, US$5", nil},
		{"Press <kbd>Ctrl</kbd> then <br/> done", "Press ⟦1⟧Ctrl⟦2⟧ then ⟦3⟧ done", []string{"<kbd>", "</kbd>", "<br/>"}},
		{"A note[^1] here", "A note⟦1⟧ here", []string{"[^1]"}},
		{"Escaped \\` and \\$5 and \\*", "Escaped \\` and \\$5 and \\*", nil},
		{"Already ⟦1⟧ marked `x`", "Already ⟦1⟧ marked `x`", nil},
		{"Ratio 2 < 3 and a<b", "Ratio 2 < 3 and a<b", nil},
		{"the homepage word and whatever", "the homepage word and whatever", nil},
	}
	for _, c := range cases {
		masked, spans := segMask(c.in)
		if masked != c.masked || !slices.Equal(spans, c.spans) {
			t.Errorf("segMask(%q)\n got %q %q\nwant %q %q", c.in, masked, spans, c.masked, c.spans)
			continue
		}
		if back := Restore(masked, spans); back != c.in {
			t.Errorf("Restore(segMask(%q)) = %q", c.in, back)
		}
	}
}

// A translation's marks come back as the spans, in the order the model put them; an unknown mark goes.
func TestSegRestore(t *testing.T) {
	spans := []string{"`npm i`", "(https://x.example)"}
	if got := Restore("先运行 ⟦1⟧，再看[指南]⟦2⟧⟦9⟧。", spans); got != "先运行 `npm i`，再看[指南](https://x.example)。" {
		t.Fatalf("got %q", got)
	}
}

// Pieces of a streamed translation are shown as they come, a mark cut between two pieces held until it is whole.
func TestSegRestorerHoldsAMarkCutBetweenPieces(t *testing.T) {
	r := NewRestorer([]string{"`a`", "`b`"})
	var shown []string
	for _, piece := range []string{"运行 ⟦", "1", "⟧ 然后⟦2⟧", " 最后 ⟦", "x 与 ⟦12"} {
		shown = append(shown, r.Add(piece))
	}
	shown = append(shown, r.flush())
	want := []string{"运行 ", "", "`a` 然后`b`", " 最后 ", "⟦x 与 ", "⟦12"}
	if !slices.Equal(shown, want) {
		t.Fatalf("shown %q, want %q", shown, want)
	}
}

// A block already in the target language is not sent; one in doubt goes to the model.
func TestSegWorthTranslating(t *testing.T) {
	cases := []struct {
		text, target, docLatin string
		want                   bool
	}{
		{"先运行 npm install，然后打开 Settings 页面。", "zh-Hans", "", false},
		{"Click the 安装 button to continue the setup", "zh-Hans", "", true},
		{"これは日本語の文です。", "zh-Hans", "", true},
		{"これは日本語の文です。", "ja", "", false},
		{"中文的句子没有假名。", "ja", "", true},
		{"이것은 한국어 문장입니다", "ko", "", false},
		{"Это русский текст для проверки", "ru", "", false},
		{"This is the English reply you asked for", "en", "", false},
		{"Ceci est la réponse que vous avez demandée", "en", "", true},
		{"Installation", "en", "en", false},
		{"Installation", "en", "", true},
		{"Installation", "zh-Hans", "", true},
		{"这是中文。", "en", "en", true},
		{"✅ 42 — 3.14", "zh-Hans", "", false},
		{"   ", "en", "", false},
	}
	for _, c := range cases {
		if got := segWorthTranslating(c.text, c.target, c.docLatin); got != c.want {
			t.Errorf("segWorthTranslating(%q, %s, %q) = %v, want %v", c.text, c.target, c.docLatin, got, c.want)
		}
	}
}

// blocks already in the target language stay in the literal text around the others: an all-Chinese reply asks the
// model nothing for Chinese, and a mixed one only for its English block.
func TestSegmentsSkipBlocksAlreadyInTheTarget(t *testing.T) {
	r := SegmentReply(segCorpus["cjk"], "zh-Hans")
	if got := sources(r); !slices.Equal(got, []string{"Second item in English"}) {
		t.Fatalf("blocks %q, want only the English item", got)
	}
	if r.whole() != segCorpus["cjk"] {
		t.Fatal("rebuilt reply differs")
	}
	en := SegmentReply("## Installation\n\nThis is the reply you asked for, and it is in English.\n\n- Done", "en")
	if len(en.blocks) != 0 {
		t.Fatalf("an English reply for an English reader: blocks %q", sources(en))
	}
}

// A translation's later lines continue the block's container: a quote keeps its marks, a list item its indentation.
func TestSegContinuesTheContainer(t *testing.T) {
	r := SegmentReply("- > Quoted in an item\n1. Numbered item text\n\n> > Deep quote text", "zh-Hans")
	got := []string{}
	for _, b := range r.blocks {
		got = append(got, b.cont)
	}
	if want := []string{"  > ", "   ", "> > "}; !slices.Equal(got, want) {
		t.Fatalf("cont %q, want %q", got, want)
	}
	// The clients put a translation in place this way (web lib/reply-translation-stream.ts).
	if inPlace := strings.ReplaceAll("第一行\n第二行", "\n", "\n"+r.blocks[0].cont); inPlace != "第一行\n  > 第二行" {
		t.Fatalf("in place %q", inPlace)
	}
}

// What the model gave back is kept as one block: on one line for a heading or a cell, a cell's pipes escaped, spans
// it dropped put back at the end (a link's address alone is not), nothing usable as "".
func TestSegFinish(t *testing.T) {
	para := Block{kind: Paragraph, masked: "Run ⟦1⟧ and [see]⟦2⟧", spans: []string{"`x`", "(https://e.example)"}}
	cell := Block{kind: Cell, masked: "a or b"}
	head := Block{kind: Heading, masked: "Title"}
	cases := []struct {
		b        Block
		in, want string
	}{
		{para, "  运行 ⟦1⟧ 并[查看]⟦2⟧  ", "运行 ⟦1⟧ 并[查看]⟦2⟧"},
		{para, "运行并查看", "运行并查看 ⟦1⟧"},
		{Block{kind: Paragraph, masked: "One\ntwo"}, "第一段\n\n\n第二段", "第一段\n第二段"},
		{cell, "a | b\n或", "a \\| b 或"},
		{cell, "已转义 \\| 不变", "已转义 \\| 不变"},
		{head, "标题\n续", "标题 续"},
		{para, " \n ", ""},
	}
	for _, c := range cases {
		if got := Finish(c.b.kind, c.b.masked, c.b.spans, c.in); got != c.want {
			t.Errorf("Finish(%s, %q) = %q, want %q", c.b.kind, c.in, got, c.want)
		}
	}
	if !Same("Same  text\nhere", "Same text here") || Same("a", "b") {
		t.Fatal("Same")
	}
}

// Nested lists, task lists and paragraphs inside items are each a block; the task box stays in the literal text, and
// a quote inside an item is the nearest container's kind.
func TestSegmentsOfLists(t *testing.T) {
	r := SegmentReply(segCorpus["lists"], "zh-Hans")
	want := []string{"One", "Two", "Second paragraph of two.", "Deep **nested** item", "quoted in a list", "Three", "a task to do", "a task done"}
	if got := sources(r); !slices.Equal(got, want) {
		t.Fatalf("blocks %q, want %q", got, want)
	}
	if r.blocks[4].kind != Quote || r.blocks[4].cont != "     > " {
		t.Fatalf("a quote inside an item is a quote, continued inside both: %s %q", r.blocks[4].kind, r.blocks[4].cont)
	}
}

// Formulas on their own stay out; inline ones are masked; currency is text.
func TestSegmentsOfMath(t *testing.T) {
	r := SegmentReply(segCorpus["math"], "zh-Hans")
	got := segViews(r)
	want := []segView{
		{Paragraph, "The formula $E = mc^2$ holds, and \\(a+b\\) too.", "The formula ⟦1⟧ holds, and ⟦2⟧ too."},
		{Paragraph, "It costs $5 and $10.", "It costs $5 and $10."},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("blocks:\n got %q\nwant %q", got, want)
	}
}

// A long reply (the route's 32000 characters) splits quickly.
func TestSegmentsOfALongReply(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < 31000; i++ {
		fmt.Fprintf(&b, "## Section %d\n\nParagraph %d with `code` and a [link](https://example.com/%d) to read.\n\n- item %d\n- item %d\n\n| a | b |\n|---|---|\n| %d | x |\n\n", i, i, i, i, i+1, i)
	}
	md := b.String()
	start := time.Now()
	r := SegmentReply(md, "zh-Hans")
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("took %s", took)
	}
	if r.whole() != md || len(r.blocks) < 500 {
		t.Fatalf("%d blocks, rebuilt equal %v", len(r.blocks), r.whole() == md)
	}
}
