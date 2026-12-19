package transcript

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// What an agent's last reply asks the user (docs/protocol/agent-states.md "Awaiting your reply", #5096): its closing question ("要不要推到
// beta？", "A 还是 B？"), or a closing sentence that hands a decision over ("你定一下用哪个方案", "Let me know which one").
// Only words: no model is asked, so it costs nothing and runs on every list. A reply that only reports ("修好了，测试都过了")
// asks nothing. The node reads the whole reply (the list's last_text is only its first 200 runes, and the question
// is usually at the end).

// askMost is how many runes of the question are kept.
const askMost = 120

// askTail is how many of the reply's last sentences may hold the question: a question followed by a line on how to
// answer ("回复 1 或 2 即可") still counts; one asked early and answered by the agent itself further down does not.
const askTail = 3

// askClosers may follow a sentence's end: closing brackets and quotes.
const askClosers = `)）」』"'”’*_`

var (
	askFence    = lazyre.NewGated("(?s)```.*?```|~~~.*?~~~") // gated: most replies hold no code block, and give the text back uncopied
	askMarkdown = strings.NewReplacer("**", "", "__", "", "`", "", "~~", "")
	// Sentences that say nothing is asked ("没有需要你拍板的问题").
	askNone = lazyre.NewGated(`没有(?:需要你|要你|什么要你)|不需要你|无需你|nothing (?:for you|needs you)|no (?:questions|decisions?) for you`)
	// Inline code and links are no prose: "the `user?.name` crash", "…/pull/9?w=1" ask nothing (shield).
	askInline = lazyre.NewGated("`[^`\n]*`|https?://\\S+")
	// Sayings that hand a decision to the user, matched on a lower-cased sentence. Only whole sayings: 要我 alone is in
	// "需要我们", 告诉我 in "日志告诉我们", 你想 in "如果你想看细节"; a sentence that ends in 吗 is a question anyway.
	// The whether-words are apart (askWhether).
	askPhrases = lazyre.NewGated(`你(?:来定|定一下|决定一下|看要不要|看行不行|看怎么样|选一个|选一下)|` +
		`请(?:确认|选择|决定|告诉我|回复|指示)|告诉我(?:你|一下|要|用|选)|回我一下|你回我|跟我说一声|和我说一声|你(?:选定|定了|确认|同意)(?:后|以后|之后)|` +
		`选定后|等你(?:决定|确认|回复|拍板)|选哪|哪个方案|哪种方案|` +
		`\bshould i\b|\bshall i\b|\bdo you want\b|\bwould you like\b|\bwant me to\b|\blet me know\b|\bwhich (?:one|option|approach) (?:do|would|should)\b|` +
		`\bplease (?:confirm|choose|pick|decide)\b|\byour call\b|` +
		`ますか|ですか|でしょうか|しましょうか|教えてください|確認してください`)
	// The whether-words: they ask a yes-or-no question, but also make an indirect one inside a statement that says who
	// decides ("要不要返工，由负责人决定。": whether to redo it is the person in charge's call, #22188). Such a sentence
	// asks only when it names no decider but the user (askDecider).
	askWhether = lazyre.NewGated(`要不要|是否(?:需要|要|继续|同意|可以)`)
	// Who decides, or what it comes down to: 由 / 等 … 决定 (the verb is needed: 由 and 等 are common), 交给 / 交由 / 留给 …
	// (group 1 or 2 is the decider), 取决于 … (group 3: a statement wherever it stands). A clause ends the decider.
	askDecider = lazyre.NewGated(`(?:由|等)([^，,；;。！!？?]{1,10}?)(?:来|去|自行)?(?:决定|定夺|拍板|裁定|判断|定)` +
		`|(?:交给|交由|留给)([^，,；;。！!？?]{1,10})|取决于([^，,；;。！!？?]{1,10})`)
	// Courtesy closers (#4110): a polite, open-ended line an agent ends a finished turn with ("Let me know if you have any
	// questions.", "Anything else?", "有问题随时告诉我。", "还有什么需要帮忙的吗？", "Would you like me to explain more?").
	// They offer more but wait on nothing, so they are no question to the user. Matched on a whole lower-cased sentence
	// (anchored at both ends, punctuation and emoji after it aside), so an offer that names a step ("Let me know if you
	// want me to merge it.", "要不要我推到 beta？") or a choice is still read as one. Every alternative starts with a
	// literal: the pattern keeps its gate.
	askCourtesy = lazyre.NewGated(`^(?:` +
		// English: "let me know / feel free to ask … if you have any questions", "…if anything comes up", "…if this helps".
		`(?:let me know|just let me know|please let me know|feel free to (?:let me know|ask|reach out|ping me)|` +
		`(?:don't|do not) hesitate to (?:let me know|ask|reach out))` +
		`(?: (?:if|whenever|should|in case) (?:` +
		`(?:you (?:have|need|run into|hit|want|would like|'d like|see|spot|notice|find)|there (?:is|are)|there's)(?: any)?(?: other| more| further| additional)? ` +
		`(?:questions?|issues?|problems?|concerns?|feedback|thoughts|help|clarification|changes|tweaks|adjustments|anything(?: else)?|else)` +
		`|(?:anything|something)(?: else)? (?:comes up|is unclear|looks off|breaks|needs (?:changing|adjusting|a tweak))` +
		`|(?:this|that|it) (?:works|helps)(?: for you)?` +
		`)(?: (?:about|on|with) (?:this|that|it|these|them))?)?` +
		`|(?:is there anything else|anything else)(?: (?:i can (?:help|do)(?: for you)?(?: with)?|you(?:'d like| would like| want| need)(?: me to (?:do|look at|help with|change))?))?(?: today| for now)?` +
		`|any (?:other |more |further )?(?:questions|thoughts|feedback|concerns)` +
		`|(?:do you have|got) any (?:other |more |further )?(?:questions|thoughts|feedback|concerns)` +
		`|(?:would you like|do you want|want|shall i|should i)(?: me)?(?: to)? (?:explain|elaborate|expand|go deeper|go into more detail|dig deeper|walk you through)(?: (?:on|any of) (?:this|that|it|these|them))?(?: (?:further|more|in more detail))?` +
		// Chinese: "还有什么需要帮忙的吗", "有问题随时告诉我", "如有其他需要欢迎随时提出", "需要我详细解释一下吗".
		`|还有(?:什么|其他|其它|别的)[^，,；;]{0,12}` +
		`|(?:有|还有)(?:任何|其他|其它|别的|什么)?(?:问题|疑问)(?:吗|么|嘛)?` +
		`|(?:如果|如|若|要是|假如|有|任何|还有|随时)[^，,；;？?]{0,12}?(?:问题|疑问|不清楚|不明白|其他需要|其它需要|别的需要|任何需要|需要调整|需要修改|想法|反馈)` +
		`[^，,；;]{0,4}?(?:的话)?[，,\s]*(?:随时|欢迎|请|可以|再|直接)[^，,；;]{0,6}?(?:告诉我|找我|叫我|问我|联系我|说|提出|提|反馈|沟通)[^，,；;]{0,3}` +
		`|随时(?:告诉我|找我|叫我|问我|联系我)[^，,；;]{0,3}` +
		`|(?:需要|要不要|要)我(?:再)?(?:详细|进一步|具体)?(?:解释|说明|讲讲|展开讲|展开说|介绍)[^，,；;]{0,6}` +
		// Japanese: "他に何かあれば教えてください", "ご不明な点があればお気軽にどうぞ", "他に何かありますか".
		`|(?:他に|ほかに|何か|ご不明な点|不明な点|ご質問|質問)[^、，,]{0,12}?(?:あれば|ございましたら|ありましたら)[、，,\s]*[^、]{0,10}?(?:教えてください|お知らせください|お気軽に[^、]{0,8}|ご連絡ください|聞いてください)` +
		`|(?:他に|ほかに)(?:何か)?(?:ありますか|ございますか|お手伝いできることはありますか)` +
		`)[^\p{L}\p{N}]*$`)
	// A Chinese question without its question mark: the sentence ends in 吗 (punctuation aside). Not 么 / 呢: "…为什么。",
	// "CI 还在跑呢。" are statements. Gated: endsAsking tries it on each closing sentence, most of which hold no 吗.
	askParticle = lazyre.NewGated(`吗[。.！!~～]*$`)
)

// AskOf is the question text's last words put to the user, cleaned of Markdown and cut to a line; "" when they ask
// nothing. Words alone: what a session asks also depends on the reply's closeout (closeout.AskOf, which the node and
// the manager call). That rule is not here because the hub's program links this package (#4371).
func AskOf(text string) string {
	last, n := askSentences(text)
	if n == 0 {
		return ""
	}
	tail := last[:n]
	var lowered [askTail]string // each sentence lower-cased once, when first needed (a sentence is never "")
	// says: the sayings re match sentence i lower-cased. An ASCII sentence holding none of their words is read as it is
	// (MayMatchLowered), so a reply that asks nothing, most of them, is not copied to be lowered.
	says := func(re *lazyre.Regexp, i int) bool {
		if !re.MayMatchLowered(tail[i]) {
			return false
		}
		if lowered[i] == "" {
			lowered[i] = strings.ToLower(tail[i])
		}
		return re.MatchString(lowered[i])
	}
	// The last question mark wins; else the last sentence with a saying that asks.
	for i := len(tail) - 1; i >= 0; i-- {
		if endsAsking(tail[i]) && !says(askNone, i) && !says(askCourtesy, i) {
			return clipAsk(tail[i])
		}
	}
	if says(askNone, len(tail)-1) {
		return "" // the close says there is nothing else to decide: a saying earlier is an offer, not a question
	}
	for i := len(tail) - 1; i >= 0; i-- {
		if (says(askPhrases, i) || says(askWhether, i) && !leftToOthers(tail[i])) && !says(askNone, i) && !says(askCourtesy, i) {
			return clipAsk(tail[i])
		}
	}
	return ""
}

// leftToOthers: sentence s names a decider, and none of them is the user (你 / 您 / 主人 / 用户, alone or among others):
// a whether-word in it is an indirect question, not one put to the user. 由于 ("because") and 等于 ("equals") name nobody,
// and a 由 / 等 / 交给 … right after the whether-word is what it asks ("要不要等明天再决定", "要不要由负责人来定").
func leftToOthers(s string) bool {
	if !askDecider.MatchString(s) {
		return false
	}
	others := false
	for _, m := range askDecider.FindAllStringSubmatchIndex(s, -1) {
		var who string
		for g := 1; g <= 3; g++ {
			if m[2*g] >= 0 {
				who = strings.TrimSpace(s[m[2*g]:m[2*g+1]])
			}
		}
		switch {
		case strings.HasPrefix(who, "于"):
		case m[6] < 0 && asksAbout(s[:m[0]], s[m[0]:]):
		case strings.ContainsAny(who, "你您") || strings.Contains(who, "主人") || strings.Contains(who, "用户"):
			return false
		default:
			others = true
		}
	}
	return others
}

// asksAbout: before, the text ahead of the decider clause rest, ends on a whether-word that takes rest as its object, a
// 先 / 再 or the agent itself (我 / 我们) aside, and 继续 before a 等 ("是否继续等…再定": whether to keep waiting). 是否继续
// before a 由 is whole: "是否继续由 PM 拍板" says who decides whether to go on.
func asksAbout(before, rest string) bool {
	before = strings.TrimRight(before, " 先再我们")
	if strings.HasPrefix(rest, "等") {
		before = strings.TrimRight(strings.TrimSuffix(before, "继续"), " 先再我们")
	}
	for _, w := range [...]string{"要不要", "是否", "是否需要", "是否要", "是否可以", "是否同意"} {
		if strings.HasSuffix(before, w) {
			return true
		}
	}
	return false
}

// askSentences splits the reply's prose into sentences, code blocks and blank lines left out, each line on its own (a
// list's items are separate even without full stops), and keeps the last askTail of them, in order, in last[:n]: only
// those may hold the question, so the rest are not collected.
func askSentences(text string) (last [askTail]string, n int) {
	text = askFence.ReplaceAllString(text, "\n")
	if i := strings.Index(text, "```"); i >= 0 { // a block left open (a cut reply): what follows its fence is code
		text = text[:i]
	}
	text = askInline.ReplaceAllStringFunc(text, shield) // their '?' and '.' end no sentence; their words are kept
	keep := func(s string) {
		if n == askTail {
			copy(last[:], last[1:])
			n--
		}
		last[n] = s
		n++
	}
	for line := range strings.SplitSeq(text, "\n") {
		if quotedOrMarkup(line) {
			continue
		}
		line = cutListMark(line)
		if strings.ContainsAny(line, askMarkup) { // the replacer copies every line it is given, marked up or not
			line = askMarkdown.Replace(line)
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.Trim(line, "-=*_|: ") == "" { // rules, table borders
			continue
		}
		start := 0
		for i, r := range line {
			if r == '。' || r == '！' || r == '？' || (r == '!' || r == '?' || r == '.') && englishStop(line, i) {
				end := i + utf8.RuneLen(r)
				for end < len(line) {
					c, n := utf8.DecodeRuneInString(line[end:])
					if !strings.ContainsRune(askClosers, c) {
						break
					}
					end += n
				}
				if s := strings.TrimSpace(line[start:end]); s != "" {
					keep(s)
				}
				start = end
			}
		}
		if s := strings.TrimSpace(line[start:]); s != "" {
			keep(s)
		}
	}
	return last, n
}

// quotedOrMarkup: line is no sentence of the agent's own to the user (#4110): a quote ("> Why does it fail?", someone
// else's words), a Markdown heading ("## Why did it fail?", a title the reply then answers) or a table row
// ("| Deployed? | yes |", a report's cells).
func quotedOrMarkup(line string) bool {
	i := skipSpace(line, 0)
	if i == len(line) {
		return false
	}
	switch line[i] {
	case '>', '|':
		return true
	case '#':
		j := i
		for j < len(line) && line[j] == '#' {
			j++
		}
		return j-i <= 6 && (j == len(line) || line[j] == ' ' || line[j] == '\t')
	}
	return false
}

// askMarkup holds the first byte of each of askMarkdown's marks: a line with none of them is left as it is.
const askMarkup = "*_`~"

// cutListMark is line without its list, quote or heading mark ("- ", "> ", "## ", "1. ", "2) ", "3、") and the white
// space around it; line itself when it starts with none. It is the regexp `^\s*(?:[-*+>#]+|\d+[.)、])\s*` replaced
// by "", written out: that ran on every line of every session's last words and copied each line twice.
func cutListMark(line string) string {
	i := skipSpace(line, 0)
	j := i
	for j < len(line) && strings.IndexByte("-*+>#", line[j]) >= 0 {
		j++
	}
	if j == i {
		for j < len(line) && '0' <= line[j] && line[j] <= '9' {
			j++
		}
		switch {
		case j == i:
			return line
		case j < len(line) && (line[j] == '.' || line[j] == ')'):
			j++
		case strings.HasPrefix(line[j:], "、"):
			j += len("、")
		default:
			return line
		}
	}
	return line[skipSpace(line, j):]
}

// skipSpace is the index of the first byte at or after i that is not regexp's \s ([\t\n\f\r ]).
func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\f' || s[i] == '\r') {
		i++
	}
	return i
}

// englishStop: the ASCII '.', '!' or '?' at i ends a sentence: a space or the line's end after it, and not a number's point.
func englishStop(line string, i int) bool {
	return (i+1 == len(line) || line[i+1] == ' ') && i > 0 && !(line[i] == '.' && unicode.IsDigit(rune(line[i-1])))
}

// endsAsking: s ends with a question mark (closing quotes, brackets and emoji after it aside).
func endsAsking(s string) bool {
	s = strings.TrimRightFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(askClosers, r) || r > 0x2600 && !unicode.IsLetter(r) && r != '？'
	})
	return strings.HasSuffix(s, "?") || strings.HasSuffix(s, "？") || askParticle.MatchString(s)
}

// The stand-ins shield puts for the marks that end a sentence, inside inline code and links (private-use runes).
const shieldQ, shieldDot, shieldBang = '\ue000', '\ue001', '\ue002'

// shield hides the sentence-ending marks of inline code or a link; clipAsk puts them back.
func shield(s string) string {
	return strings.NewReplacer("?", string(shieldQ), ".", string(shieldDot), "!", string(shieldBang)).Replace(s)
}

func clipAsk(s string) string {
	s = strings.NewReplacer(string(shieldQ), "?", string(shieldDot), ".", string(shieldBang), "!").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= askMost {
		return s
	}
	r := []rune(s)
	return string(r[:askMost]) + "…"
}
