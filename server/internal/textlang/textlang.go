// Package textlang tells which language a reply is written in, without a model, so the apps offer Translate only
// under a reply that is not already in the reader's language (#21695). The hub puts the answer on assistant text items
// on their way to the apps (proto.Item.TextLang); the apps compare it with their interface language.
//
// The check reads the words a reader reads: code blocks, inline code, link and image addresses, web addresses, paths,
// file names, mail addresses and HTML tags are left out, and numbers, punctuation and emoji count for nothing. Letters
// are counted by writing system, Han and kana by character and Latin by word (a Chinese character carries about as
// much as a short English word, so a Chinese reply with a few English terms in it is Chinese). The leading script
// needs at least twice the others together; then
//
//   - kana a fifth of the Han and kana or more: Japanese; kana under a tenth: Chinese (a Japanese word quoted in a
//     Chinese reply); between: no answer;
//   - Latin: English when common English words make up a fifth of the words; any other Latin language is no answer;
//   - any other script: no answer (the interface languages are Chinese, English and Japanese).
//
// Too little text (under six Han or kana, under four Latin words) is no answer. No answer keeps the Translate button:
// a reply that needs translating is never hidden behind a guess. spec/fixtures/reply-language pins the cases; the web
// and iPhone tests read the same file.
//
//persona:layer library
package textlang

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Languages Of answers.
const (
	Chinese  = "zh"
	Japanese = "ja"
	English  = "en"
)

// sampleBytes is how much of a long reply is read: its opening says what language it is in.
const sampleBytes = 8 << 10

// Of is the language text is written in: Chinese, Japanese or English, or "" when it can't tell.
func Of(text string) string {
	if len(text) > sampleBytes {
		cut := sampleBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return count(prose(text)).language()
}

// letters is a text's letters by writing system.
type letters struct {
	han, kana, latinWords, englishWords, others int
}

func (c letters) language() string {
	cjk := c.han + c.kana
	lead := max(cjk, c.latinWords, c.others)
	if lead == 0 || lead < 2*(cjk+c.latinWords+c.others-lead) {
		return ""
	}
	switch lead {
	case cjk:
		switch {
		case cjk < 6:
			return ""
		case c.kana*5 >= cjk:
			return Japanese
		case c.kana*10 < cjk:
			return Chinese
		}
	case c.latinWords:
		if c.latinWords >= 4 && c.englishWords >= 2 && c.englishWords*5 >= c.latinWords {
			return English
		}
	}
	return ""
}

// count counts s's letters. A Latin word is a run of Latin letters, digits, underscores and apostrophes with a letter
// in it; letters of other scripts (Hangul, Cyrillic, Arabic…) count one each.
func count(s string) letters {
	var c letters
	var word strings.Builder
	latin := false
	end := func() {
		if latin {
			c.latinWords++
			w, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(word.String()), "’", "'"), "'") // I'm, it's, you're
			if english[w] {
				c.englishWords++
			}
		}
		word.Reset()
		latin = false
	}
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			c.han++
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			c.kana++
		case unicode.Is(unicode.Latin, r):
			latin = true
			word.WriteRune(r)
			continue
		case unicode.IsDigit(r) || r == '_' || r == '\'' || r == '’':
			if word.Len() > 0 || latin {
				word.WriteRune(r)
			}
			continue
		case unicode.IsLetter(r):
			c.others++
		}
		end()
	}
	end()
	return c
}

// english are common English words that French, German, Spanish, Portuguese and Italian prose seldom has (no "a",
// "in", "on", "was", "do", "no"): a fifth of a text's words or more is English prose, not a list of names or terms.
var english = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("the and or but if is are were be been i you he she it we they them my your his her " +
		"its our their this that these those to of at for with from by not does did have has had can could would " +
		"should may might must what which who when where why how there all some any more than then just also only " +
		"about into out please thanks thank hi hello yes") {
		m[w] = true
	}
	return m
}()

// prose is s without what a reader does not read as words: fenced code blocks, inline code, link and image addresses,
// HTML tags and autolinks, and runs (outside Chinese and Japanese text) that are web addresses, paths, file names or mail
// addresses.
func prose(s string) string {
	var b strings.Builder
	fence := ""
	for line := range strings.Lines(s) {
		marker := fenceMarker(line)
		if fence != "" {
			if marker != "" && marker[0] == fence[0] && len(marker) >= len(fence) {
				fence = ""
			}
			continue
		}
		if marker != "" {
			fence = marker
			continue
		}
		b.WriteString(words(dropTargets(dropInlineCode(line))))
		b.WriteByte('\n')
	}
	return b.String()
}

// fenceMarker is the ``` or ~~~ run a fence line starts with (inside a quote or a list item too), "" for another line
// (a line with more backticks after its first run is inline code).
func fenceMarker(line string) string {
	t := strings.TrimLeft(line, " \t>")
	t = strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(t, "- "), "* "), "+ "), " ")
	for _, c := range []byte{'`', '~'} {
		n := 0
		for n < len(t) && t[n] == c {
			n++
		}
		if n >= 3 && (c == '~' || !strings.Contains(t[n:], "`")) {
			return t[:n]
		}
	}
	return ""
}

// dropInlineCode removes code spans: a run of backticks to the next run of the same length.
func dropInlineCode(line string) string {
	if !strings.Contains(line, "`") {
		return line
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		closing := -1
		for j := i + n; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			k := 0
			for j+k < len(line) && line[j+k] == '`' {
				k++
			}
			if k == n {
				closing = j
				break
			}
			j += k
		}
		if closing < 0 {
			i += n // an unmatched run is only punctuation
			continue
		}
		b.WriteByte(' ')
		i = closing + n
	}
	return b.String()
}

// dropTargets removes link and image addresses ("](…)") and HTML tags and autolinks ("<…>").
func dropTargets(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case strings.HasPrefix(line[i:], "]("):
			if end := strings.IndexByte(line[i:], ')'); end > 0 {
				b.WriteByte(' ')
				i += end
				continue
			}
		case line[i] == '<' && i+1 < len(line) && (isASCIILetter(line[i+1]) || line[i+1] == '/' || line[i+1] == '!'):
			if end := strings.IndexByte(line[i:], '>'); end > 0 {
				b.WriteByte(' ')
				i += end
				continue
			}
		}
		b.WriteByte(line[i])
	}
	return b.String()
}

// words drops the runs of line that are addresses rather than words: a run is what lies between white space and
// Chinese or Japanese text (which has no spaces around an English term), and it goes when it holds a slash or a
// backslash (a web address, a path), an @ (a mail address) or a dot between two letters or digits (a file name, a
// domain, a version).
func words(line string) string {
	var b strings.Builder
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		if run := line[start:end]; !address(run) {
			b.WriteString(run)
		}
		b.WriteByte(' ')
		start = -1
	}
	for i, r := range line {
		if unicode.IsSpace(r) || cjk(r) {
			flush(i)
			if !unicode.IsSpace(r) {
				b.WriteRune(r)
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	flush(len(line))
	return b.String()
}

func address(run string) bool {
	if strings.ContainsAny(run, `/\@`) {
		return true
	}
	for i := 1; i+1 < len(run); i++ {
		if run[i] == '.' && isASCIIAlnum(run[i-1]) && isASCIIAlnum(run[i+1]) {
			return true
		}
	}
	return false
}

// cjk: a character of Chinese or Japanese text, or their punctuation, around which no space separates a term.
func cjk(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r >= 0x3000 && r <= 0x303f || r >= 0xff00 && r <= 0xffef
}

func isASCIILetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isASCIIAlnum(c byte) bool { return isASCIILetter(c) || c >= '0' && c <= '9' }
