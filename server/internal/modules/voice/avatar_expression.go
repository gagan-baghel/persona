package voice

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Which expression the avatar shows with a reply (docs/assistant/voice.md 5.13 "Controls"). The voice model chooses it:
// a session whose text output the TTS speaks is told the names the avatar's service declared (Plugin.avatarExpressions,
// voice/avatar_tags), and opens a reply that shows one with its name as a tag, "[smile] Sure!". The tag is cut from the
// reply's text before anything else takes it (the TTS, the app's captions, the call's lines and its archive), as the
// text comes: what may still be a tag is held for the few bytes it takes, which the TTS would not speak before its next
// piece anyway. Without a tag whose name the current session declared (a neutral reply, a session that was not told, a
// call whose upstream speaks itself and is never told), a rule on the reply's opening chooses: its first sentence, as
// the TTS was given it (or the upstream's caption says it) by the time its audio goes to the avatar. Nothing waits for
// either: the tag and the text come before the audio they are spoken in, and the expression goes on the session's sender
// right before the reply's stream, so it starts with the reply's first sound. The rule knows tones, not avatars: each
// tone lists the contract's expression names that show it, preferred first, and the first one the service declared is
// sent; a tone none of whose names it declared gives way to the next tone with a cue; a reply with none of the cues
// sends nothing. Each reply the avatar speaks with expressions declared logs where its expression came from (tag, rule
// or none) and its name, never the reply's words.

// avatarTagMost bounds what a tag takes ("[", a name of at most 32, ":" and a weight, "]"), in bytes after the spaces
// before it: an opening that is not one by then is none.
const avatarTagMost = 48

// readAvatarTag reads a reply's text so far for the tag it opens with, after any spaces: "[name]" or "[name:weight]",
// the name an expression name in any case, the weight a number from 0 to 1 (controls v1 carries none: it is read and
// dropped). decided is false while the text may still become one (held); decided with a name, it opens with one: the
// name, in lower case, and n, the bytes the tag takes with the spaces around it; decided without, it opens with none.
func readAvatarTag(text string) (name string, n int, decided bool) {
	i := len(text) - len(strings.TrimLeftFunc(text, unicode.IsSpace))
	switch {
	case i == len(text):
		return "", 0, false
	case text[i] != '[':
		return "", 0, true
	}
	j := i + 1
	for j < len(text) && j-i-1 < avatarCtlNameMost && (isASCIILetter(text[j]) || j > i+1 && (isASCIIDigit(text[j]) || text[j] == '_')) {
		j++
	}
	switch {
	case j == len(text):
		return "", 0, false
	case j == i+1:
		return "", 0, true // "[1]", "[ ": no name
	}
	name = strings.ToLower(text[i+1 : j])
	if text[j] == ':' {
		k := j + 1
		for k < len(text) && k-j <= 5 && (isASCIIDigit(text[k]) || text[k] == '.') {
			k++
		}
		if k == len(text) {
			return "", 0, false
		}
		if w, err := strconv.ParseFloat(text[j+1:k], 64); err != nil || w < 0 || w > 1 {
			return "", 0, true
		}
		j = k
	}
	if text[j] != ']' || j-i >= avatarTagMost {
		return "", 0, true
	}
	j++
	return name, j + len(text[j:]) - len(strings.TrimLeftFunc(text[j:], unicode.IsSpace)), true
}

// avatarCtlNameMost is the longest expression name (avatarExpressionName).
const avatarCtlNameMost = 32

func isASCIILetter(b byte) bool { return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' }
func isASCIIDigit(b byte) bool  { return '0' <= b && b <= '9' }

// avatarTagCut cuts the tag a reply's line opens with from its text as the text comes, one per source of the text (a
// service may send the same words as a transcript and as text). The zero value is a line not begun.
type avatarTagCut struct {
	held    string // what came of the line while it may still open with a tag (deltas)
	decided bool   // its opening said whether it is a tag
	tag     string // the name its tag gave ("" none)
	trim    bool   // its tag was cut and no word came after it yet: the spaces before the first go too
}

// take is what of text (a delta, or the line so far when replace) goes on, the line's tag ("" none) and whether
// anything goes on at all: not while its opening may still be a tag, nor a tag's spaces alone. final ends the line: an
// opening that was still to decide then is no tag, and goes on as it came.
func (t *avatarTagCut) take(text string, replace, final bool) (out, tag string, pass bool) {
	switch {
	case replace:
		name, n, decided := readAvatarTag(text)
		switch {
		case !decided && !final:
			return "", "", false
		case name != "":
			out, t.tag, t.trim = text[n:], name, n == len(text)
		default:
			out = text
		}
		t.decided, t.held = true, ""
	case !t.decided:
		t.held += text
		name, n, decided := readAvatarTag(t.held)
		switch {
		case !decided && !final:
			return "", "", false
		case name != "":
			out, t.tag, t.trim = t.held[n:], name, true
		default:
			out = t.held
		}
		t.decided, t.held = true, ""
	default:
		out = text
	}
	if t.trim && !replace {
		out = strings.TrimLeftFunc(out, unicode.IsSpace)
	}
	if out != "" {
		t.trim = false
	}
	tag = t.tag
	if final {
		*t = avatarTagCut{}
	}
	return out, tag, out != "" || final || text == ""
}

// avatarTagged cuts the expression tag of the model's words e (an evAssistant on a call that negotiated the avatar;
// mu held): e with its text without the tag and its tag, or false while its line's opening may still be one. Each
// source has its own line; the next reply begins them again (avatarTagsReset).
func (c *conversation) avatarTagged(e event) (event, bool) {
	if c.tagCuts == nil {
		c.tagCuts = map[string]*avatarTagCut{}
	}
	cut := c.tagCuts[e.name]
	if cut == nil {
		cut = &avatarTagCut{}
		c.tagCuts[e.name] = cut
	}
	text, tag, pass := cut.take(e.text, e.replace, e.final)
	e.text, e.tag = text, tag
	return e, pass
}

// avatarTagsReset begins the model's next line on every source (a reply begins, ends or is cut off; mu held): what an
// opening held then was half a tag of a reply that is over, and goes nowhere.
func (c *conversation) avatarTagsReset() { clear(c.tagCuts) }

// expressionTags are the expression names a session starting with in is told to open its replies with as tags
// (voice/avatar_tags): the ones the avatar service's last session declared (Plugin.avatarExpressions), on a call that
// negotiated the avatar whose TTS speaks the session's output, text only. None elsewhere: an upstream that speaks itself
// (no TTS, or a service that refused text-only output) would say the tag aloud, and there the rule alone chooses, from
// its caption. Like avatar_expression, they are learnt from an avatar session's start answer, and kept across the
// extension's restarts (avatar_controls_kept.go), so even the first call's first session after a restart is told them;
// only a service never seen before, or one whose character changed, is told them from the session after its first.
func (c *conversation) expressionTags(in prompts.VoiceInstructions, textOnly bool) []string {
	if !in.TTS || !textOnly || !c.typed.Load() || c.meeting != nil {
		return nil
	}
	return c.pl.knownExpressions()
}

// avatarLeadMost is how much of a reply's opening the rule reads, in runes.
const avatarLeadMost = 80

// avatarTone is one tone a reply's opening can have: the expressions that show it (the contract's v1 names, the
// preferred first), and its cues. words are English, whole words or phrases in lower case; marks Chinese words and
// emoji; ja Japanese words, read only in an opening with kana (a Chinese one has none, and some Japanese words are
// Chinese ones too: 最高 is "highest" in "最高十二度"); all are the model's own words, not text shown to anyone. A tone's
// cues count anywhere in the opening, or, start, only at its very start (an answer's "yes"), after any interjection it
// opens with (avatarFillers); a start mark of one character, or one of pause, only before a pause or a particle ("对的",
// "在呢"). No names: a tone that shows nothing (an apology, bad news), which ends the search.
type avatarTone struct {
	names []string
	words []string
	marks []string
	ja    []string
	pause []string
	start bool
}

// avatarTones are tried in this order; the first with a cue in the opening and a name the service declared is the
// reply's.
var avatarTones = []avatarTone{
	{ // sorry or bad news: no smile, no nod
		words: []string{"sorry", "unfortunately", "i'm afraid", "i apologize", "apologies"},
		marks: []string{"对不起", "抱歉", "不好意思", "遗憾", "可惜"}, // i18n-ignore: the model's words
		ja:    []string{"すみません", "ごめん", "申し訳", "残念"},     // i18n-ignore: the model's words
	},
	{ // surprise
		names: []string{"surprised", "eyes_wide"},
		words: []string{"wow", "whoa", "woah", "oh my", "no way", "amazing", "incredible", "unbelievable", "what a surprise"},
		marks: []string{"哇", "天哪", "天啊", "我的天", "居然", "竟然", "没想到", "真的吗", "不会吧", "惊讶", "吃惊", // i18n-ignore: the model's words
			"😮", "😲", "😯", "🤯"},
		ja: []string{"えっ", "わあ", "うわ", "まさか", "びっくり", "驚"}, // i18n-ignore: the model's words
	},
	{ // joy, thanks, a laugh
		names: []string{"smile"},
		words: []string{"haha", "hahaha", "hehe", "lol", "glad", "happy", "great", "awesome", "wonderful", "fantastic",
			"congrats", "congratulations", "thanks", "thank you", "you're welcome", "nice", "love", "yay", "delighted",
			"excellent", "perfect"},
		marks: []string{"哈哈", "嘿嘿", "嘻嘻", "太好了", "真好", "开心", "高兴", "恭喜", "谢谢", "感谢", "不客气", "真棒", "好棒", // i18n-ignore: the model's words
			"太棒", "喜欢", "😊", "😄", "😀", "😁", "🙂", "😆", "🥳", "😂"}, // i18n-ignore: the model's words
		ja: []string{"はは", "ふふ", "よかった", "良かった", "嬉しい", "うれしい", "おめでとう", "ありがとう", "どういたしまして", // i18n-ignore: the model's words
			"楽しい", "素敵", "すてき", "最高"}, // i18n-ignore: the model's words
	},
	{ // a greeting
		names: []string{"smile", "nod"},
		words: []string{"hi", "hello", "hey", "good morning", "good afternoon", "good evening", "nice to meet you"},
		marks: []string{"你好", "您好", "嗨", "哈喽", "哈啰", "早上好", "中午好", "下午好", "晚上好", "早安", "早啊", "早呀"}, // i18n-ignore: the model's words
		ja:    []string{"こんにちは", "こんばんは", "おはよう", "はじめまして"},                                        // i18n-ignore: the model's words
		start: true,
	},
	{ // yes: an answer that agrees, takes it on, or says it is there
		names: []string{"nod", "smile"},
		words: []string{"yes", "yeah", "yep", "sure", "okay", "ok", "exactly", "absolutely", "definitely", "certainly",
			"of course", "got it", "understood", "alright", "all right", "will do", "sounds good", "indeed", "correct",
			"agreed", "i'm here"},
		marks: []string{"好的", "好啊", "好呀", "好嘞", "好", "可以", "没问题", "对", "是的", "明白", "收到", "当然", "行", "嗯嗯", // i18n-ignore: the model's words
			"了解", "知道了", "没错", "是啊", "是呀", "我在", "在"}, // i18n-ignore: the model's words
		pause: []string{"我在"},                                                           // i18n-ignore: the model's words ("我在想" is not "I'm here")
		ja:    []string{"はい", "ええ", "うん", "わかりました", "分かりました", "もちろん", "承知", "かしこまりました"}, // i18n-ignore: the model's words
		start: true,
	},
	{ // thinking it over, not sure
		names: []string{"thinking", "tilt"},
		words: []string{"hmm", "hmmm", "let me think", "let me see", "let me check", "i think", "i guess", "maybe",
			"perhaps", "probably", "not sure", "i wonder", "it depends", "good question"},
		marks: []string{"让我想想", "我想想", "想一想", "我看看", "让我看看", "我查一下", "也许", "或许", "大概", "可能", "不确定", // i18n-ignore: the model's words
			"说不准", "🤔"}, // i18n-ignore: the model's words
		ja: []string{"うーん", "えーと", "ええと", "えっと", "そうですね", "考えて", "かもしれ", "たぶん", "多分"}, // i18n-ignore: the model's words
	},
}

// avatarAsking is the tone of an opening that asks the user something (its first sentence is a question).
var avatarAsking = []string{"tilt", "thinking"}

// avatarFillers are the interjections an answer may open with before its first word ("嗯，好的", "Oh, sure"), which a
// start cue is read after: English words, and marks that count only before a pause.
var (
	avatarFillerWords = []string{"um", "umm", "uh", "uhh", "er", "erm", "oh", "ah", "well"}
	avatarFillerMarks = []string{"嗯", "呃", "额", "啊", "哦", "噢", "喔", "唔", "诶", "欸", "哎", "那个", // i18n-ignore: the model's words
		"あ", "ああ", "あっ", "あの", "あのう", "えー"} // i18n-ignore: the model's words
)

// avatarParticles end a one-character answer as a pause does ("对的", "好呀", "在呢").
const avatarParticles = "呢的呀啊哦嘛啦哈" // i18n-ignore: the model's words

// avatarLeadEnds are what ends a reply's first sentence.
const avatarLeadEnds = ".!?。！？…\n" // i18n-ignore: CJK sentence-end punctuation for tone detection, not UI text

// avatarLead is text's opening: its first sentence with what ends it, at most avatarLeadMost runes, trimmed.
func avatarLead(text string) string {
	text = strings.TrimSpace(text)
	n := 0
	for i, r := range text {
		if n == avatarLeadMost {
			return text[:i]
		}
		n++
		if strings.ContainsRune(avatarLeadEnds, r) {
			end := i + utf8.RuneLen(r)
			for end < len(text) { // "!?", "……": the end is all of it
				next, size := utf8.DecodeRuneInString(text[end:])
				if !strings.ContainsRune(avatarLeadEnds, next) {
					break
				}
				end += size
			}
			return text[:end]
		}
	}
	return text
}

// avatarLeadReady: text has a whole first sentence after the interjections it opens with ("嗯……" is none yet), or as
// much as the rule reads.
func avatarLeadReady(text string) bool {
	text = avatarSkipFillers(strings.TrimSpace(text))
	return strings.ContainsAny(text, avatarLeadEnds) || utf8.RuneCountInString(text) >= avatarLeadMost
}

// avatarOpening is a reply's opening as the rule reads it: lead, its first sentence after the interjection marks it
// opens with ("嗯……好的。" is "好的。"; the whole of it when it is nothing else), and words, that sentence's English
// words between single spaces; startWords the same after the English interjections it opens with; ja: it has kana.
type avatarOpening struct {
	lead, words, startWords string
	ja                      bool
}

func readAvatarOpening(text string) avatarOpening {
	text = strings.TrimSpace(text)
	if rest := avatarSkipFillers(text); rest != "" {
		text = rest
	}
	lead := avatarLead(text)
	o := avatarOpening{lead: lead, words: avatarWords(lead)}
	o.startWords = o.words
	for cut := true; cut; {
		cut = false
		for _, f := range avatarFillerWords {
			if rest, ok := strings.CutPrefix(o.startWords, " "+f+" "); ok {
				o.startWords, cut = " "+rest, true
				break
			}
		}
	}
	o.ja = strings.ContainsFunc(lead, func(r rune) bool { return unicode.In(r, unicode.Hiragana, unicode.Katakana) })
	return o
}

// avatarWords are s's English words in lower case between single spaces, with one before the first and after the last.
func avatarWords(s string) string {
	words := " " + strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '’')
	}), " ") + " "
	return strings.ReplaceAll(words, "’", "'")
}

// avatarSkipFillers is s after the interjection marks it opens with, each before a pause, and the pauses.
func avatarSkipFillers(s string) string {
	pause := func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) }
	for cut := true; cut; {
		cut = false
		for _, f := range avatarFillerMarks {
			rest, ok := strings.CutPrefix(s, f)
			if r, _ := utf8.DecodeRuneInString(rest); ok && rest != "" && pause(r) {
				s, cut = strings.TrimLeftFunc(rest, pause), true
				break
			}
		}
	}
	return s
}

// avatarExpressionFor is the expression the rule chooses for a reply that begins with text, among the ones the
// service declared ("" none).
func avatarExpressionFor(text string, declared []string) string {
	if len(declared) == 0 {
		return ""
	}
	o := readAvatarOpening(text)
	if o.lead == "" {
		return ""
	}
	for _, tone := range avatarTones {
		if !tone.cued(o) {
			continue
		}
		if len(tone.names) == 0 {
			return "" // an apology or bad news shows nothing
		}
		if n := firstDeclared(tone.names, declared); n != "" {
			return n
		}
	}
	// i18n-ignore: full-width question mark for tone detection, not UI text
	if strings.HasSuffix(o.lead, "?") || strings.HasSuffix(o.lead, "？") {
		return firstDeclared(avatarAsking, declared)
	}
	return ""
}

// cued: opening o has one of the tone's cues.
func (t avatarTone) cued(o avatarOpening) bool {
	for _, w := range t.words {
		if t.start && strings.HasPrefix(o.startWords, " "+w+" ") || !t.start && strings.Contains(o.words, " "+w+" ") {
			return true
		}
	}
	marks := t.marks
	if o.ja {
		marks = slices.Concat(t.marks, t.ja)
	}
	for _, m := range marks {
		if !t.start {
			if strings.Contains(o.lead, m) {
				return true
			}
			continue
		}
		rest, ok := strings.CutPrefix(o.lead, m)
		if !ok {
			continue
		}
		// One character alone ("好", "对", "行") is the answer only before a pause or a particle: "对不起" and "行程" are
		// not; nor is a pause mark ("我在想").
		if utf8.RuneCountInString(m) > 1 && !slices.Contains(t.pause, m) || avatarPause(rest) {
			return true
		}
	}
	return false
}

// avatarPause: rest, what follows an answer's first word, begins with a pause (nothing, a punctuation mark, a space, a
// symbol such as an emoji) or a particle.
func avatarPause(rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || unicode.IsPunct(r) || unicode.IsSpace(r) || unicode.IsSymbol(r) || strings.ContainsRune(avatarParticles, r)
}

// firstDeclared is the first of names the service declared ("" none).
func firstDeclared(names, declared []string) string {
	for _, n := range names {
		if slices.Contains(declared, n) {
			return n
		}
	}
	return ""
}

// Where a reply's expression came from, for its log line.
const (
	exprFromTag  = "tag"
	exprFromRule = "rule"
	exprFromNone = "none"
)

// avatarExpressionOf is the expression of a reply whose line opened with tag ("" none) and with lead, among declared,
// and where it came from: the tag when the service declared its name, else the rule on lead.
func avatarExpressionOf(tag, lead string, declared []string) (name, from string) {
	if tag != "" && slices.Contains(declared, tag) {
		return tag, exprFromTag
	}
	if n := avatarExpressionFor(lead, declared); n != "" {
		return n, exprFromRule
	}
	return "", exprFromNone
}

// avatarExpressNew chooses the expression of reply t as it begins at the avatar (mu held): from the tag its TTS turn's
// text opened with and what that turn was given so far, or the upstream's caption of it once its tag or its first
// sentence came (avatarUpText chooses it later otherwise). Without expressions declared, or with controls refused, it
// shows none and logs nothing; within avatarAskedHold of an expression the user asked for (the avatar_expression tool,
// avatar_controls.go), which its own would replace, none either. One log line per reply chosen.
func (c *conversation) avatarExpressNew(t *avatarTurn) {
	a := c.av
	if len(a.ctl.expressions) == 0 || a.ctlOff {
		t.exprSet = true
		return
	}
	var tag, lead string
	switch {
	case t.tts != 0:
		tt := c.ttsTurnLocked(t.tts)
		if tt == nil {
			return
		}
		tag, lead = tt.tag, tt.lead
	case a.upLeadDone:
		tag, lead = a.upTag, a.upLead
	default:
		return
	}
	t.exprSet = true
	if !a.asked.IsZero() && time.Since(a.asked) < avatarAskedHold {
		c.logf("avatar: reply %d expression: none (an asked one shows)", t.gen)
		return
	}
	name, from := avatarExpressionOf(tag, lead, a.ctl.expressions)
	t.expr = name
	said := from
	if name != "" {
		said += " " + name
	}
	if from != exprFromTag && tag != "" {
		said += " (tag " + tag + " not declared)" // a name: readAvatarTag takes nothing else
	}
	c.logf("avatar: reply %d expression: %s", t.gen, said)
}

// avatarOpenTurn queues reply t's stream at the avatar (mu held), with its expression right before it: the expression
// lands on the reply's first audio.
func (c *conversation) avatarOpenTurn(t *avatarTurn) {
	a := c.av
	if t.expr != "" {
		c.avatarControl(avatarCtlExpression, t.expr, map[string]any{"name": t.expr}, nil)
		t.expr = ""
	}
	a.send.add(avatarOp{kind: opOpen, turn: t, rate: t.rate})
}

// avatarUpText takes a piece of the upstream's caption of its reply (a call without TTS; mu held), without the tag
// its line opened with (tag, "" none): once that tag names an expression the session declared, or the first sentence is
// in, the reply's expression is chosen, and sent at once when its stream is open already (it lands where the reply's
// audio has reached at the avatar). Only on a service that marks its replies: without that, a caption cannot be told to
// belong to the reply the avatar speaks.
func (c *conversation) avatarUpText(text, tag string, replace, final bool) {
	a := c.av
	if !c.turnsEnd || a.upLeadDone {
		return
	}
	if tag != "" {
		a.upTag = tag
	}
	if replace {
		a.upLead = text
	} else if utf8.RuneCountInString(a.upLead) < avatarLeadMost {
		a.upLead += text
	}
	if !final && !slices.Contains(a.ctl.expressions, a.upTag) && !avatarLeadReady(a.upLead) {
		return
	}
	a.upLeadDone = true
	t := a.up
	if t == nil || t.exprSet {
		return // its audio has not gone to the avatar yet: chosen as it does (avatarExpressNew)
	}
	c.avatarExpressNew(t)
	if !t.waiting && t.expr != "" && a.send != nil {
		c.avatarControl(avatarCtlExpression, t.expr, map[string]any{"name": t.expr}, nil)
		t.expr = ""
	}
}
