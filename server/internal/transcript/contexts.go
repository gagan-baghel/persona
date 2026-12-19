package transcript

import (
	"fmt"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"html"
	"sort"
	"strings"
)

// A message can carry <persona-context kind="…" title="…" url="…"> blocks: context picked on the phone, or everything
// a Feishu /agent request hands its agent (prompts/lark). The tag is being renamed <persona-context> (#3182): readers
// take either name. The apps show only the text outside the blocks as what the
// user wrote and fold the blocks into one row (docs/extensions/lark-agent.md "How it shows in the App").

// contextBlockRe is one attributed block (the bare snapshot, ContextRe, is dropped before this).
var contextBlockRe = lazyre.New(`(?s)(<` + compat.ContextPattern() + `\b[^>]*>)(.*?)(</` + compat.ContextPattern() + `>)`)

var contextAttrRe = lazyre.New(`\s+(\w+)="([^"]*)"`)

const interjectTitle = "插话" // i18n-ignore: canonical model-context title, not UI copy.

// StripInterject removes the node's model-only mid-turn acknowledgement note
// from presentation and echo matching. Keep owner-selected context inspectable;
// the input written to the model is unchanged. The canonical title is pinned by
// node.TestInterjectNote and recognized by the clients for older servers.
func StripInterject(s string) string {
	// Ordinary snapshots can be large. Avoid scanning and copying their blocks
	// unless the canonical title (possibly encoded as numeric entities) can occur.
	if !strings.Contains(s, "-context") || (!strings.Contains(s, interjectTitle) && !strings.Contains(s, "&#")) {
		return s
	}
	blocks := compat.FindContextBlocks(s)
	if len(blocks) == 0 {
		return s
	}
	var out strings.Builder
	prev := 0
	changed := false
	for _, b := range blocks {
		kind, title := "context", ""
		for _, attr := range contextAttrRe.FindAllStringSubmatch(b.Attrs(), -1) {
			switch attr[1] {
			case "kind":
				kind = html.UnescapeString(attr[2])
			case "title":
				title = html.UnescapeString(attr[2])
			}
		}
		if kind == "context" && title == interjectTitle {
			if !changed {
				out.Grow(len(s))
				changed = true
			}
			out.WriteString(s[prev:b.Start()])
			prev = b.End()
		}
	}
	if !changed {
		return s
	}
	out.WriteString(s[prev:])
	return out.String()
}

// StripAutomaticPromptContext removes quiet relay and segment handoff blocks
// from the leading context of a prompt being displayed or matched. Match the
// persisted template headers and opening instructions so a user quote with the
// same title remains visible. This runs on reads, including older transcripts.
func StripAutomaticPromptContext(s string) string {
	return stripAutomaticPromptContext(s, false)
}

// DisplayUserPrompt also handles a stored preview cut inside an automatic
// block. Its source can still be loaded through the item's existing reference.
func DisplayUserPrompt(it proto.Item) string {
	return stripAutomaticPromptContext(it.Text, it.FullSize > 0 || it.Stored != nil && !it.Stored.Complete)
}

var automaticContextOpen = lazyre.New(`^<` + compat.ContextPattern() + `\b([^<>]*)>`)
var nestedContextOpen = lazyre.New(`<` + compat.ContextPattern() + `\b`)

func stripAutomaticPromptContext(s string, clipped bool) string {
	if !strings.HasPrefix(strings.TrimSpace(s), "<") || (!strings.Contains(s, `" url="">`) && !strings.Contains(s, `kind="compaction-recovery"`)) {
		return s
	}
	blocks, end := compat.FindLeadingContextBlocks(s)
	var out strings.Builder
	prev := 0
	for _, b := range blocks {
		body := s[b.OpenEnd():b.CloseAt()]
		if !automaticPromptContext(b.Attrs(), body) {
			continue
		}
		name := s[b.Start()+1 : b.OpenEnd()-1-len(b.Attrs())]
		if strings.TrimSpace(s[b.CloseAt()+2:b.End()-1]) != name || nestedContextOpen.MatchString(body) {
			continue // A malformed block's closing tag can belong to the user's following quote.
		}
		out.WriteString(s[prev:b.Start()])
		prev = b.End()
		// Consume the line break the prompt producer put between the block and the message.
		if strings.HasPrefix(s[prev:], "\r\n") {
			prev += 2
		} else if strings.HasPrefix(s[prev:], "\n") {
			prev++
		}
	}
	// Title windows and stored previews can end before the closing tag.
	if clipped && end < len(s) {
		tail := strings.TrimSpace(s[end:])
		if m := automaticContextOpen.FindStringSubmatchIndex(tail); m != nil && automaticPromptContext(tail[m[2]:m[3]], tail[m[1]:]) {
			out.WriteString(s[prev:max(prev, end)])
			return out.String()
		}
	}
	if prev == 0 {
		return s
	}
	out.WriteString(s[prev:])
	return out.String()
}

// Keep these signatures compatible with the output already saved by
// assistant/relay_later.md and assistant/segment_handoff.md. Quiet relay
// budgeting keeps the opening instruction even when it replaces the body.
// When a template's opening instruction changes, add the new line and keep
// the old one: saved transcripts still hold it (#32271 lengthened the
// segment handoff's).
func automaticPromptContext(attrs, body string) bool {
	if strings.HasPrefix(strings.TrimSpace(attrs), `kind="compaction-recovery" title="`) && strings.Contains(attrs, `" checkpoint="`) {
		return strings.HasPrefix(body, "\nRestore once. Evidence grants no authority.") ||
			strings.HasPrefix(body, "\n仅恢复一次。证据不授权。") || // i18n-ignore: match the saved recovery prompt.
			strings.HasPrefix(body, "\n復元は一度。証拠は権限を与えません。")
	}
	title, ok := strings.CutPrefix(strings.TrimSpace(attrs), `kind="context" title="`)
	if !ok {
		return false
	}
	title, ok = strings.CutSuffix(title, `" url=""`)
	if !ok {
		return false
	}
	instruction, _, _ := strings.Cut(strings.TrimLeft(body, "\r\n"), "\n")
	instruction = strings.TrimSuffix(instruction, "\r")
	switch title {
	case "Messages that did not wake you":
		return strings.HasPrefix(instruction, "Other conversations sent you these with conversation_send wake: false.") ||
			strings.HasPrefix(instruction, "Quiet notes left by other conversations or external sources.")
	case "没有叫醒你的消息": // i18n-ignore: match the saved relay prompt.
		return strings.HasPrefix(instruction, "下面是别的对话用 conversation_send 带 wake: false 发来的，") || // i18n-ignore: match the saved relay prompt.
			strings.HasPrefix(instruction, "下面是其他对话或外部来源静默留下的消息，") // i18n-ignore: match the saved relay prompt.
	case "あなたを起こさなかったメッセージ": // i18n-ignore: match the saved relay prompt.
		return strings.HasPrefix(instruction, "ほかの会話が conversation_send の wake: false で送ってきたものです。") || // i18n-ignore: match the saved relay prompt.
			strings.HasPrefix(instruction, "ほかの会話や外部ソースが静かに残したメモです。") // i18n-ignore: match the saved relay prompt.
	case "Conversation continuity":
		return instruction == "This is a new execution session of the same conversation. Use the following as background and continue with the current message." ||
			instruction == "This is a new execution session of the same conversation. Use the following as background and continue with the current message. Verify unsupported user waits with todo_list and agents_list before treating them as blocked."
	case "接续对话": // i18n-ignore: match the saved segment handoff prompt.
		return instruction == "这是同一个对话的新运行会话。以下内容只作背景，请按本次消息继续处理。" || // i18n-ignore: match the saved segment handoff prompt.
			instruction == "这是同一个对话的新运行会话。以下内容只作背景，请按本次消息继续处理。对缺少依据的等用户事项，先用 todo_list 和 agents_list 核实再判断是否受阻。" // i18n-ignore: match the saved segment handoff prompt.
	case "会話の続き": // i18n-ignore: match the saved segment handoff prompt.
		return instruction == "同じ会話の別の実行セッションです。以下の内容を背景として、今回のメッセージに沿って続けてください。" || // i18n-ignore: match the saved segment handoff prompt.
			instruction == "同じ会話の別の実行セッションです。以下の内容を背景として、今回のメッセージに沿って続けてください。根拠のないユーザー待ちは todo_list と agents_list で確認してから判断してください。" // i18n-ignore: match the saved segment handoff prompt.
	}
	return false
}

// legacyLarkAgentRe is a Feishu /agent prompt as hub wrote it before the instructions moved into a block: an intro line,
// then a request heading (what was asked), a context heading (blocks, plus a loose line or two), and a how-to heading (the rules).
var legacyLarkAgentRe = lazyre.New(`(?s)^([^\n]*(?:用 /agent 叫你|又(?:发|写)了一条 /agent 请求)[^\n]*)\n+## 请求\n+(.*?)\n+## 上下文\n+(.*)\n+## 怎么做\n+(.*?)\s*$`)

// legacyLarkAgent rewrites an old Feishu /agent prompt into today's shape, so conversations started before the change
// show the same way: the instructions and context in blocks, the request outside them.
func legacyLarkAgent(s string) string {
	// Every user message's text comes through here, and the regexp's submatch search grows faster than the text
	// (about 30 µs for 1 KB, 300 µs for 4 KB): text without the headings it needs is left as it is first.
	if !strings.Contains(s, "## 请求") || !strings.Contains(s, "## 怎么做") {
		return s
	}
	m := legacyLarkAgentRe.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	intro, task, ctx, rules := m[1], strings.TrimSpace(m[2]), m[3], m[4]
	found := compat.FindContextBlocks(ctx)
	blocks := make([]string, 0, len(found))
	for _, b := range found {
		blocks = append(blocks, ctx[b.Start():b.End()])
	}
	loose := strings.TrimSpace(compat.StripContextBlocks(ctx, "", false))
	var b strings.Builder
	// Still the old name until the apps that read <persona-context> are out (#3182).
	b.WriteString(`<persona-context kind="instructions" title="给 Agent 的说明">` + "\n" + intro + "\n")
	if strings.HasPrefix(task, "（") { // no request written: the note in its place is for the agent
		b.WriteString("\n" + task + "\n")
		task = "/agent"
	}
	b.WriteString("\n## 怎么做\n\n" + rules + "\n")
	if loose != "" {
		b.WriteString("\n" + loose + "\n")
	}
	b.WriteString("</persona-context>\n")
	for _, bl := range blocks {
		b.WriteString(bl + "\n")
	}
	b.WriteString(task)
	return b.String()
}

// messageSourceKindRe identifies provenance metadata, including the user-authored
// sentinel. Cutting its JSON changes authorship, so it is fixed-size context.
var messageSourceKindRe = lazyre.New(`\bkind\s*=\s*["']message-source["']`)

// lightContexts fits a message with context blocks into limit bytes by cutting the blocks' bodies, longest first,
// so what the user wrote and every block's title stay whole (a plain cut could end inside a block). ok is false when
// even that does not fit, or there is nothing to cut.
func lightContexts(s string, limit int) (string, bool) {
	all := compat.FindContextBlocks(s)
	locs := all[:0]
	for _, blk := range all {
		if !messageSourceKindRe.MatchString(blk.Attrs()) {
			locs = append(locs, blk)
		}
	}
	if len(locs) == 0 {
		return "", false
	}
	fixed := len(s)
	bodies := make([]int, len(locs)) // body lengths
	for i, l := range locs {
		bodies[i] = l.CloseAt() - l.OpenEnd()
		fixed -= bodies[i]
	}
	const note = "\n…（已截断，共 %d 字节）"
	budget := limit - fixed - len(locs)*(len(note)+8)
	if budget < len(locs)*64 {
		return "", false
	}
	// Water-fill: short bodies stay whole, the long ones share what is left equally.
	order := make([]int, len(locs))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return bodies[order[a]] < bodies[order[b]] })
	keep := make([]int, len(locs))
	left := budget
	for n, i := range order {
		share := left / (len(order) - n)
		keep[i] = min(bodies[i], share)
		left -= keep[i]
	}
	var b strings.Builder
	prev := 0
	for i, l := range locs {
		b.WriteString(s[prev:l.OpenEnd()])
		body := s[l.OpenEnd():l.CloseAt()]
		if keep[i] < len(body) {
			end := keep[i]
			for end > 0 && (body[end]&0xC0) == 0x80 {
				end--
			}
			if nl := strings.LastIndexByte(body[:end], '\n'); nl > end-256 && nl > 0 {
				end = nl
			}
			body = body[:end] + fmt.Sprintf(note, len(body)) + "\n"
		}
		b.WriteString(body)
		prev = l.CloseAt()
	}
	b.WriteString(s[prev:])
	if b.Len() > limit {
		return "", false
	}
	return b.String(), true
}

// injectedBlockRes are the non-context blocks Persona and Claude Code put into a user message around what the user
// wrote: <persona-view-errors> feedback and <system-reminder>s. Context blocks are stripped with compat.StripContextBlocks.
var injectedBlockRes = []*lazyre.Regexp{
	lazyre.New(`(?s)<persona-view-errors\b[^>]*>.*?</persona-view-errors>`),
	lazyre.New(`(?s)<system-reminder\b[^>]*>.*?</system-reminder>`),
}

// clippedContextOpenRe matches an unclosed context block that was cut off by clipping: at the start of a line
// followed by a newline after '>' or truncated before its closing '>'. Ordinary inline prose mentioning
// <persona-context> is left intact.
var clippedContextOpenRe = lazyre.New(`(?:^|\n)<` + compat.ContextPattern() + `(?:\b[^<>]*(?:>\r?\n|$)|$)`)

// injectedOpenRe is one of the non-context injected blocks left open by a clip.
var injectedOpenRe = lazyre.New(`<(?:persona-view-errors|system-reminder)\b`)

// StripInjected is what the user wrote in a message, for a line that shows it (a title, a notification): without the
// injected blocks, a block cut off by a clip, and the paste wrappers (what was pasted stays). "" when nothing is left.
func StripInjected(s string) string {
	if !strings.Contains(s, "<") {
		return strings.TrimSpace(s)
	}
	s = compat.StripContextBlocks(s, " ", false)
	for _, re := range injectedBlockRes {
		s = re.ReplaceAllString(s, " ")
	}
	if loc := clippedContextOpenRe.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	if loc := injectedOpenRe.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	s = cutPartialTag(s)
	return strings.TrimSpace(pastedRe.ReplaceAllString(s, ""))
}

// injectedNames are the injected blocks' tag names, for an opening tag a clip cut inside its name.
var injectedNames = append(compat.ContextNames(), "persona-view-errors", "system-reminder")

// cutPartialTag drops an opening tag clipped before its name ended ("…<persona-con…"), which injectedOpenRe cannot
// tell from text: what follows the last "<" is a start of one of the names, behind which a clip's "…" ends the text
// (or which is long enough not to be someone's "<p").
func cutPartialTag(s string) string {
	i := strings.LastIndexByte(s, '<')
	if i < 0 {
		return s
	}
	rest := strings.TrimSpace(s[i+1:])
	clipped := strings.HasSuffix(rest, "…") || strings.HasSuffix(rest, "...")
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "…"), "...")
	if rest == "" || (!clipped && len(rest) < 4) {
		return s
	}
	for _, name := range injectedNames {
		if strings.HasPrefix(name, rest) {
			return s[:i]
		}
	}
	return s
}

// blockTitleRe is an attributed block's whole opening tag with its title.
var blockTitleRe = lazyre.New(`<` + compat.ContextPattern() + `\b[^>]*?\stitle="([^"]*)"[^>]*>`)

const startScriptFilename = `agent-start-\d+\.sh`

var startScriptTitleRe = lazyre.New(`^(?:\.|source)[ \t]+(?:` +
	`(?:[^'" \t\r\n;&|<>]*[/\\])?` + startScriptFilename + `|` +
	`'(?:[^'\r\n]*[/\\])?` + startScriptFilename + `'|` +
	`"(?:[^"\r\n]*[/\\])?` + startScriptFilename + `"` +
	`)(?:[ \t]+&&(?:[ \t]+(?:t|tr|tru|true(?:[ \t]+[A-Za-z0-9_.-]+)?))?)?(?:…|\.\.\.)?$`)

// IsStartScriptTitle recognizes the shell echo of Persona's sourced startup script, including clipped echoes.
func IsStartScriptTitle(title string) bool {
	title = strings.TrimSpace(title)
	return (strings.HasPrefix(title, ".") || strings.HasPrefix(title, "source")) && startScriptTitleRe.MatchString(title)
}

// Title is a message (or a title someone made of one) as a title or a preview line: what the user wrote, else the
// title of the first attributed block ("Continuing the old main chat" for a main conversation handed over), else "" (the caller
// falls back to the agent's project). A tag cut off by a clip ("<persona-context kind="context" title="Continuing…") has
// no title to take: it is dropped. Strip first, then clip: a clip first can end inside a tag.
func Title(s string) string {
	s = stripAutomaticPromptContext(s, true)
	if t := dropLeadingBlocks(StripInjected(s)); t != "" {
		if IsStartScriptTitle(t) {
			return ""
		}
		return t
	}
	if m := blockTitleRe.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(html.UnescapeString(m[1]))
	}
	return ""
}

// listTitleWindow is how much of an over-long title ListTitle strips before it cuts: the blocks in front of what the
// user wrote go within it, at a bounded cost however long the title is (a whole pasted prompt can be hundreds of KB,
// and the node lists its sessions about every second). A leading block longer than the window is dropped as a block a
// clip cut off is (Title).
const listTitleWindow = 16 * proto.TitleMax

// ListTitle is title as a list of sessions carries it (#16343): as it is when it has at most proto.TitleMax runes,
// else what Title makes of its first listTitleWindow runes (stripped first, so the cut never ends inside an injected
// block) cut to proto.TitleMax runes, on a rune boundary. A title that long is an opening prompt an agent stored as its
// title; the transcript keeps it whole. A shorter title only has automatic prompt context removed here.
func ListTitle(title string) string {
	if !moreRunes(title, proto.TitleMax) {
		return stripAutomaticPromptContext(title, true)
	}
	return textfmt.Cut(Title(textfmt.Cut(title, listTitleWindow)), proto.TitleMax)
}

// moreRunes says whether s has more than n runes, reading no further than rune n+1.
func moreRunes(s string, n int) bool {
	if len(s) <= n { // n bytes are at most n runes
		return false
	}
	runes := 0
	for range s {
		if runes == n {
			return true
		}
		runes++
	}
	return false
}

// leadingTagRe is an opening tag with attributes at the start of a message (`<memory-index file="MEMORY.md">`), or one a
// clip cut off before its ">": markup a tool wrote into the first message, not words a person typed. Like a custom element
// the name has a "-" or "_", so HTML someone pasted (`<a href="…">`) stays.
var leadingTagRe = lazyre.New(`^<([A-Za-z][\w.]*[-_][\w.-]*)(?:\s+[\w:.-]+="[^"]*(?:"|$))+\s*(?:>|$)`)

// dropLeadingBlocks is a title without the blocks other tools put in front of what the user wrote: each one up to its
// closing tag, or to the end when a clip cut it off. Persona's own blocks are gone already (StripInjected).
func dropLeadingBlocks(s string) string {
	for {
		// Most titles start with words: skip the regexp for them, it allocates on every call (the session lists title
		// every row, #2371).
		if !strings.HasPrefix(s, "<") {
			return s
		}
		m := leadingTagRe.FindStringSubmatchIndex(s)
		if m == nil {
			return s
		}
		end := "</" + s[m[2]:m[3]] + ">"
		i := strings.Index(s[m[1]:], end)
		if i < 0 {
			return ""
		}
		s = strings.TrimSpace(s[m[1]+i+len(end):])
	}
}
