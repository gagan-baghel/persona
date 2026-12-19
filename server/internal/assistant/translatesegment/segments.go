package translatesegment

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	gmtext "github.com/yuin/goldmark/text"
)

// A reply's translation, block by block (#20453). The manager splits the reply's Markdown into the blocks a reader
// reads one at a time: paragraphs, headings, the text of list items, quoted paragraphs and table cells. Code blocks,
// math blocks, HTML blocks and thematic breaks are never sent to the model, nor are blocks without words or blocks
// already in the target language. Inside a block, what must come back byte for byte (inline code, inline math, link
// and image addresses, autolinks and bare web addresses, inline HTML, footnote marks) is replaced by a numbered mark
// ⟦n⟧ before the model reads it and put back afterwards (segMask, Restore).
//
// The clients rebuild both displays from the blocks: every block's prefix (the reply's literal text before it: list
// markers, code blocks, skipped blocks) and source, then the suffix, give the reply back exactly; a block's
// translation in place of its source gives the translated reply. A translation's later lines start with the block's
// cont, so they stay in its quote or list item. The segmentation lives here so every client shows the same blocks.

// The kinds of block (Block.kind): what the clients may style differently.
const (
	Heading   = "heading"
	Paragraph = "paragraph"
	Item      = "item"  // the text of a list item
	Quote     = "quote" // a paragraph in a block quote
	Cell      = "cell"  // a table cell: one line, a | in it escaped
)

// Block is one block of a reply, translated on its own.
type Block struct {
	id     string
	kind   string
	prefix string   // the reply's text between the block before it (or the start) and this one
	source string   // the block's text in the reply, later lines' container prefixes included
	cont   string   // what a later line of its translation starts with to stay in the block's container
	masked string   // what the model reads: the lines without container prefixes, protected spans as ⟦n⟧
	spans  []string // the protected spans, ⟦1⟧'s first
}

// Reply is a reply split for translation: its blocks in order, and the text after the last one.
type Reply struct {
	blocks []Block
	suffix string
}

func (b Block) ID() string      { return b.id }
func (b Block) Kind() string    { return b.kind }
func (b Block) Prefix() string  { return b.prefix }
func (b Block) Source() string  { return b.source }
func (b Block) Cont() string    { return b.cont }
func (b Block) Masked() string  { return b.masked }
func (b Block) Spans() []string { return b.spans }
func (r Reply) Blocks() []Block { return r.blocks }
func (r Reply) Suffix() string  { return r.suffix }

// whole is the reply the blocks were cut from (the invariant the clients rely on).
func (r Reply) whole() string {
	var b strings.Builder
	for _, k := range r.blocks {
		b.WriteString(k.prefix)
		b.WriteString(k.source)
	}
	b.WriteString(r.suffix)
	return b.String()
}

// segParser reads Markdown as the web client draws it: CommonMark with GitHub's tables, double-tilde strikethrough,
// task lists and autolinks.
var segParser = goldmark.New(goldmark.WithExtensions(textfmt.GFM())).Parser()

// segCandidate is a leaf block found in the tree, before the language check.
type segCandidate struct {
	kind       string
	start, end int
	clean      string
}

// SegmentReply splits text for translation into target.
func SegmentReply(text, target string) Reply {
	src := []byte(text)
	var found []segCandidate
	_ = ast.Walk(segParser.Parse(textReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindFencedCodeBlock, ast.KindCodeBlock, ast.KindHTMLBlock, ast.KindThematicBreak:
			return ast.WalkSkipChildren, nil
		case ast.KindParagraph, ast.KindTextBlock, ast.KindHeading, extast.KindTableCell:
			if c, ok := segLeaf(src, n); ok {
				found = append(found, c)
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	docLatin := ""
	if latinTarget(target) {
		var all strings.Builder
		for _, c := range found {
			all.WriteString(c.clean)
			all.WriteByte('\n')
		}
		docLatin = latinLanguage(all.String())
	}
	var out Reply
	at := 0
	for _, c := range found {
		if c.start < at || c.end <= c.start { // never overlapping or out of order: such a block stays as it is
			continue
		}
		if c.kind == Paragraph || c.kind == Quote || c.kind == Item {
			if segDisplayMath(c.clean) {
				continue
			}
		}
		masked, spans := segMask(c.clean)
		if !segWorthTranslating(segUnmasked(masked), target, docLatin) {
			continue
		}
		out.blocks = append(out.blocks, Block{
			id:     strconv.Itoa(len(out.blocks) + 1),
			kind:   c.kind,
			prefix: text[at:c.start],
			source: text[c.start:c.end],
			cont:   segCont(text, c.start),
			masked: masked,
			spans:  spans,
		})
		at = c.end
	}
	out.suffix = text[at:]
	return out
}

func textReader(src []byte) gmtext.Reader { return gmtext.NewReader(src) }

// segLeaf is a leaf block's place and text: its lines without container prefixes or trailing white space, joined.
func segLeaf(src []byte, n ast.Node) (segCandidate, bool) {
	lines := n.Lines()
	if lines == nil || lines.Len() == 0 {
		return segCandidate{}, false
	}
	parts := make([]string, 0, lines.Len())
	start, end := -1, -1
	for i := 0; i < lines.Len(); i++ {
		s := lines.At(i)
		if s.Start < 0 || s.Stop > len(src) || s.Stop < s.Start {
			return segCandidate{}, false
		}
		line := strings.TrimRight(string(src[s.Start:s.Stop]), " \t\r\n")
		if start < 0 {
			start = s.Start
		}
		if line != "" || i == 0 {
			end = s.Start + len(line)
		}
		parts = append(parts, line)
	}
	clean := strings.TrimSpace(strings.Join(parts, "\n"))
	// A block starts at its first character, not at white space a tab's expansion left in the segment, nor at a task
	// list item's box, which stays as it is.
	for start < end && (src[start] == ' ' || src[start] == '\t') {
		start++
	}
	if n.Kind() == ast.KindTextBlock || n.Kind() == ast.KindParagraph {
		if box := segTaskBox.Find(src[start:end]); box != nil && n.Parent() != nil && n.Parent().Kind() == ast.KindListItem && n.PreviousSibling() == nil {
			start += len(box)
			clean = strings.TrimSpace(clean[len(strings.TrimRight(string(box), " \t")):])
		}
	}
	if clean == "" || end <= start {
		return segCandidate{}, false
	}
	return segCandidate{kind: segKindOf(n), start: start, end: end, clean: clean}, true
}

// segKindOf is a leaf block's kind: a heading or a cell by itself, else by its nearest list item or quote.
func segKindOf(n ast.Node) string {
	switch n.Kind() {
	case ast.KindHeading:
		return Heading
	case extast.KindTableCell:
		return Cell
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case ast.KindListItem:
			return Item
		case ast.KindBlockquote:
			return Quote
		}
	}
	return Paragraph
}

// segDisplayMath: the paragraph is a formula on its own ($$ … $$ or \[ … \]), drawn by the math renderer.
func segDisplayMath(clean string) bool {
	s := strings.TrimSpace(clean)
	return len(s) >= 4 && (strings.HasPrefix(s, "$$") && strings.HasSuffix(s, "$$") ||
		strings.HasPrefix(s, `\[`) && strings.HasSuffix(s, `\]`))
}

// segCont is what a translation's later lines start with: the line's text before the block, with list markers
// turned into spaces and quote marks kept, so a line stays in the same list item or quote.
func segCont(text string, start int) string {
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	var b strings.Builder
	for _, r := range text[lineStart:start] {
		switch r {
		case '>', '\t':
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// The marks that stand for a protected span in what the model reads.
const (
	segMarkOpen  = "⟦"
	segMarkClose = "⟧"
)

func segMark(n int) string { return segMarkOpen + strconv.Itoa(n) + segMarkClose }

var (
	segURLStart  = lazyre.New(`^(?:https?://|www\.)[^\s<]`)
	segAutolink  = lazyre.New(`^<(?:[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\s<>]*|[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*)>`)
	segHTMLTag   = lazyre.New(`^(?:<[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?/?>|</[A-Za-z][A-Za-z0-9-]*\s*>|<!--[\s\S]*?-->)`)
	segFootnote  = lazyre.New(`^\[\^[^\]\s]+\]`)
	segMarkInOut = lazyre.New(`⟦(\d{1,4})⟧`)
	segTaskBox   = lazyre.New(`^\[[ xX]\][ \t]+`)
)

// segMask replaces the spans of s the model must not change with ⟦1⟧, ⟦2⟧… and returns them in order. A text that
// already holds a mark character is left as it is.
func segMask(s string) (string, []string) {
	if strings.Contains(s, segMarkOpen) || strings.Contains(s, segMarkClose) {
		return s, nil
	}
	var out strings.Builder
	var spans []string
	protect := func(span string) {
		spans = append(spans, span)
		out.WriteString(segMark(len(spans)))
	}
	for i := 0; i < len(s); {
		c := s[i]
		rest := s[i:]
		switch {
		case c == '\\' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '['):
			closer := `\)`
			if s[i+1] == '[' {
				closer = `\]`
			}
			if j := strings.Index(s[i+2:], closer); j >= 0 {
				end := i + 2 + j + 2
				protect(s[i:end])
				i = end
				continue
			}
			out.WriteString(s[i : i+2])
			i += 2
			continue
		case c == '\\' && i+1 < len(s) && strings.IndexByte(asciiPunct, s[i+1]) >= 0:
			out.WriteString(s[i : i+2]) // an escaped character is itself
			i += 2
			continue
		case c == '`':
			n := runOf(s, i, '`')
			if j := closingRun(s, i+n, '`', n); j >= 0 {
				protect(s[i : j+n])
				i = j + n
				continue
			}
			out.WriteString(s[i : i+n])
			i += n
			continue
		case c == '$':
			n := min(runOf(s, i, '$'), 2)
			j := -1
			if n == 2 {
				j = closingRun(s, i+n, '$', n)
			} else {
				j = closingDollar(s, i)
			}
			if j > i+n {
				protect(s[i : j+n])
				i = j + n
				continue
			}
			out.WriteString(s[i : i+n])
			i += n
			continue
		case c == '<':
			if m := segAutolink.FindString(rest); m != "" {
				protect(m)
				i += len(m)
				continue
			}
			if m := segHTMLTag.FindString(rest); m != "" {
				protect(m)
				i += len(m)
				continue
			}
		case c == ']' && i+1 < len(s) && s[i+1] == '(':
			if j := linkDestinationEnd(s, i+1); j > 0 {
				out.WriteByte(']')
				protect(s[i+1 : j])
				i = j
				continue
			}
		case c == ']' && i+1 < len(s) && s[i+1] == '[':
			if j := strings.IndexByte(s[i+2:], ']'); j >= 0 && !strings.ContainsAny(s[i+2:i+2+j], "\n[") {
				out.WriteByte(']')
				protect(s[i+1 : i+2+j+1])
				i = i + 2 + j + 1
				continue
			}
		case c == '[' && strings.HasPrefix(rest, "[^"):
			if m := segFootnote.FindString(rest); m != "" {
				protect(m)
				i += len(m)
				continue
			}
		case (c == 'h' || c == 'w') && (i == 0 || !isWordByte(s[i-1])) && segURLStart.MatchString(rest):
			end := i + bareURLEnd(rest)
			protect(s[i:end])
			i = end
			continue
		}
		_, size := utf8.DecodeRuneInString(rest)
		out.WriteString(s[i : i+size])
		i += size
	}
	return out.String(), spans
}

// asciiPunct are the characters a backslash escapes (CommonMark).
const asciiPunct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// closingDollar is where the $ closing the single-$ formula opened at s[open] is, -1 when it is not a formula. The
// web client's rule (ui/Markdown.tsx escapeLoneDollars, Pandoc's): it opens after no letter or digit and before a
// non-space, and closes after a non-space and before no letter or digit, within its paragraph; "$5 and $10" is text.
func closingDollar(s string, open int) int {
	if open > 0 && isAlnumByte(s[open-1]) || open+1 >= len(s) || s[open+1] == ' ' || s[open+1] == '\t' || s[open+1] == '\n' {
		return -1
	}
	for j := open + 1; j < len(s); j++ {
		switch {
		case s[j] == '\\':
			j++
		case s[j] == '\n' && j+1 < len(s) && s[j+1] == '\n':
			return -1
		case s[j] == '$':
			if j+1 < len(s) && s[j+1] == '$' {
				return -1
			}
			if s[j-1] != ' ' && s[j-1] != '\t' && s[j-1] != '\n' && (j+1 == len(s) || !isAlnumByte(s[j+1])) {
				return j
			}
		}
	}
	return -1
}

func isAlnumByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// runOf is the length of the run of c at s[i:].
func runOf(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// closingRun is where the next run of exactly n cs at or after from starts, -1 for none. A $ run never closes after
// a backslash.
func closingRun(s string, from int, c byte, n int) int {
	for i := from; i < len(s); {
		if s[i] != c {
			i++
			continue
		}
		m := runOf(s, i, c)
		if m == n && !(c == '$' && s[i-1] == '\\') {
			return i
		}
		i += m
	}
	return -1
}

// linkDestinationEnd is the index after the ")" that closes the link destination opened by s[open] == '(', 0 when it
// does not close on its line.
func linkDestinationEnd(s string, open int) int {
	depth := 0
	inAngle, quote := false, byte(0)
	for i := open; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\n':
			return 0
		case c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case inAngle:
			if c == '>' {
				inAngle = false
			}
		case c == '<' && i == open+1:
			inAngle = true
		case (c == '"' || c == '\'') && i > open && s[i-1] == ' ':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

// bareURLEnd is the length of the web address at the start of s, as GitHub's autolinks end one: at white space or <,
// without trailing punctuation or a ) it does not open.
func bareURLEnd(s string) int {
	end := len(s)
	if i := strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '<' }); i >= 0 {
		end = i
	}
	for end > 0 {
		last := s[end-1]
		switch {
		case strings.IndexByte("?!.,:*_~'\"", last) >= 0:
			end--
			continue
		case last == ')' && strings.Count(s[:end], "(") < strings.Count(s[:end], ")"):
			end--
			continue
		}
		break
	}
	return end
}

// segUnmasked is masked without its marks: the words the language check reads.
func segUnmasked(masked string) string { return segMarkInOut.ReplaceAllString(masked, " ") }

// Restore puts the protected spans back in place of their marks; a mark for no span is dropped.
// A block without spans has nothing to put back: a mark in it is its own text (segMask leaves a text holding mark
// characters as it is).
func Restore(masked string, spans []string) string {
	if len(spans) == 0 || !strings.Contains(masked, segMarkOpen) {
		return masked
	}
	return segMarkInOut.ReplaceAllStringFunc(masked, func(m string) string {
		n, _ := strconv.Atoi(m[len(segMarkOpen) : len(m)-len(segMarkClose)])
		if n >= 1 && n <= len(spans) {
			return spans[n-1]
		}
		return ""
	})
}

// Restorer puts spans back in a translation that comes in pieces: a mark cut between two pieces waits for the rest.
type Restorer struct {
	spans []string
	held  string
}

// NewRestorer holds a streamed translation's split protected-span marks.
func NewRestorer(spans []string) *Restorer { return &Restorer{spans: spans} }

// Add takes the next piece and returns what can be shown of it now.
func (r *Restorer) Add(piece string) string {
	if len(r.spans) == 0 {
		return piece
	}
	s := r.held + piece
	r.held = ""
	if i := strings.LastIndex(s, segMarkOpen); i >= 0 && !strings.Contains(s[i:], segMarkClose) && len(s)-i <= len(segMarkOpen)+4 {
		tail := s[i+len(segMarkOpen):]
		if strings.Trim(tail, "0123456789") == "" { // ⟦, ⟦1, ⟦12…: a mark still coming
			r.held, s = s[i:], s[:i]
		}
	}
	return Restore(s, r.spans)
}

// flush returns what is held at the end.
func (r *Restorer) flush() string {
	s := r.held
	r.held = ""
	return s
}

// Finish is a block's whole translation (with marks) as it is kept and shown: on its lines (a heading or a cell on
// one), a | in a cell escaped, a span the model left out put back at its end, "" when nothing usable came back.
func Finish(kind, masked string, spans []string, translated string) string {
	t := strings.TrimSpace(strings.ReplaceAll(translated, "\r\n", "\n"))
	for strings.Contains(t, "\n\n") { // one block stays one block
		t = strings.ReplaceAll(t, "\n\n", "\n")
	}
	if kind == Heading || kind == Cell {
		t = strings.Join(strings.Fields(strings.ReplaceAll(t, "\n", " ")), " ")
	}
	if t == "" {
		return ""
	}
	have := map[int]bool{}
	for _, m := range segMarkInOut.FindAllStringSubmatch(t, -1) {
		n, _ := strconv.Atoi(m[1])
		have[n] = true
	}
	for i, span := range spans {
		if have[i+1] || strings.HasPrefix(span, "(") || strings.HasPrefix(span, "[") {
			continue // a link's address alone means nothing at the end: the link's text stays without it
		}
		t += " " + segMark(i+1)
	}
	if kind == Cell {
		t = escapeCellPipes(t)
	}
	return t
}

// escapeCellPipes escapes the | a table cell's translation has outside its marks, so the row keeps its cells.
func escapeCellPipes(t string) string {
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		if t[i] == '\\' && i+1 < len(t) {
			b.WriteString(t[i : i+2])
			i++
			continue
		}
		if t[i] == '|' {
			b.WriteByte('\\')
		}
		b.WriteByte(t[i])
	}
	return b.String()
}

// Same: the model gave the block back as it was (already in the target language): its source stays.
func Same(masked, finished string) bool {
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	return norm(finished) == norm(masked)
}

// ── which language a block is in ────────────────────────

// segLetters counts a text's letters by writing system, and its Latin words.
type segLetters struct {
	han, kana, hangul, cyrillic, latin, other, latinWords, cyrillicWords int
}

func countLetters(s string) segLetters {
	var c segLetters
	inLatin, inCyrillic := false, false
	for _, r := range s {
		latin, cyrillic := false, false
		switch {
		case unicode.Is(unicode.Han, r):
			c.han++
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			c.kana++
		case unicode.Is(unicode.Hangul, r):
			c.hangul++
		case unicode.Is(unicode.Cyrillic, r):
			c.cyrillic++
			cyrillic = true
		case unicode.Is(unicode.Latin, r):
			c.latin++
			latin = true
		case unicode.IsLetter(r):
			c.other++
		}
		if latin && !inLatin {
			c.latinWords++
		}
		if cyrillic && !inCyrillic {
			c.cyrillicWords++
		}
		inLatin, inCyrillic = latin, cyrillic
	}
	return c
}

func (c segLetters) any() bool {
	return c.han+c.kana+c.hangul+c.cyrillic+c.latin+c.other > 0
}

// latinTarget: the target is written in Latin script.
func latinTarget(target string) bool {
	switch strings.SplitN(target, "-", 2)[0] {
	case "en", "fr", "de", "es", "pt":
		return true
	}
	return false
}

// segWorthTranslating: the block has words and is not already in the target language. Scripts decide first: a CJK
// character weighs about a word, so a Chinese sentence with a few English terms is Chinese. Latin script is told
// apart by common words (latinLanguage), the whole reply's language standing in for a block too short to tell. A
// block left in doubt goes to the model, which gives back what is already in the target language.
func segWorthTranslating(s, target, docLatin string) bool {
	c := countLetters(s)
	if !c.any() {
		return false
	}
	cjk := c.han + c.kana
	switch strings.SplitN(target, "-", 2)[0] {
	case "zh": // a block with kana is Japanese
		return !(c.han > 0 && c.kana*10 < c.han+c.kana && c.han >= c.latinWords+c.cyrillicWords+c.hangul)
	case "ja":
		return !(c.kana > 0 && cjk >= c.latinWords+c.cyrillicWords+c.hangul)
	case "ko":
		return !(c.hangul > 0 && c.hangul >= c.latinWords+c.cyrillicWords+cjk)
	case "ru":
		return !(c.cyrillicWords > 0 && c.cyrillicWords >= c.latinWords+cjk+c.hangul)
	}
	if !latinTarget(target) || c.latinWords == 0 || cjk+c.hangul+c.cyrillicWords+c.other > c.latinWords {
		return true
	}
	lang := latinLanguage(s)
	if lang == "" {
		lang = docLatin
	}
	return lang != strings.SplitN(target, "-", 2)[0]
}

var latinStopwords = map[string][]string{
	"en": strings.Fields("the and is are was you your to of in it that for with on this we i be have has can could would will please thanks thank hi hello not do does what when"),
	"fr": strings.Fields("le la les et est vous nous je de des une un pour que qui pas avec dans sur merci bonjour sont ce cette au aux"),
	"de": strings.Fields("der die das und ist nicht ich sie wir ein eine mit für auf zu den dem danke bitte wie sind auch es"),
	"es": strings.Fields("el la los las y es que de en un una por para con no gracias hola está son como pero del lo"),
	"pt": strings.Fields("o a os as e é que de em um uma para com não obrigado obrigada você do da dos das mas como"),
}

var latinAccents = map[string]string{"fr": "èêëàâîïôûùœ", "de": "äöüß", "es": "ñ¿¡", "pt": "ãõ"}

// latinLanguage is the language of Latin-script text by its common words and accents (the web's lib/translate.ts
// detectLanguage does the same): "en", "fr", "de", "es" or "pt", "" when it can't tell.
func latinLanguage(s string) string {
	lower := strings.ToLower(s)
	score := map[string]int{}
	words := strings.FieldsFunc(lower, func(r rune) bool { return !unicode.IsLetter(r) })
	for lang, list := range latinStopwords {
		for _, w := range words {
			if slices.Contains(list, w) {
				score[lang]++
			}
		}
		for _, r := range latinAccents[lang] {
			score[lang] += strings.Count(lower, string(r))
		}
	}
	langs := []string{"en", "fr", "de", "es", "pt"}
	slices.SortStableFunc(langs, func(a, b string) int { return score[b] - score[a] })
	if best := langs[0]; score[best] >= 2 && score[best] > score[langs[1]] {
		return best
	}
	return ""
}
