package transcript

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// queuedNoticePrefix starts a system notice Claude Code queues like input (a cross-session message it held and then
// released): something it wrote, not the user.
const queuedNoticePrefix = "[Cross-session delivery notice]"

// queuedInput is an entry of the queue Claude Code keeps while it works; a system notice stays in the order (a dequeue
// takes the first entry, whoever wrote it) but is not shown.
type queuedInput struct {
	text   string
	notice bool
}

func (m *Meta) applyQueue(op, content string) {
	// Queued text keeps the <pasted_content> wrapper of long / voice input; show what the user wrote.
	content = strings.TrimSpace(dropTagged(pastedRe, "pasted_content", content))
	notice := strings.HasPrefix(content, queuedNoticePrefix)
	if from, body, ok := CrossSession(content); ok {
		if from == PersonaPeer {
			if sender, _, relayed := prompts.PeerRelayBody(body); relayed && sender != "" {
				from = sender // someone else's words Persona relayed, under their name (peerItem, #25790)
			}
			body = personaWords(body) // the words without Persona's head, as the chat shows them (peerItem)
		}
		content = "【来自 " + from + "】" + body
	}
	removeOne := func() bool {
		for i, q := range m.queued {
			if q.text == content {
				m.queued = append(m.queued[:i:i], m.queued[i+1:]...)
				return true
			}
		}
		return false
	}
	switch op {
	case "enqueue":
		if content != "" {
			m.queued = append(m.queued[:len(m.queued):len(m.queued)], queuedInput{content, notice})
		}
	case "dequeue":
		if len(m.queued) > 0 {
			m.queued = m.queued[1:]
		}
	case "remove", "popOne", "popAll":
		if content == "" || !removeOne() {
			if op == "popAll" {
				m.queued = nil
			} else if len(m.queued) > 0 {
				m.queued = m.queued[1:]
			}
		}
	}
	m.Queue = nil
	for _, q := range m.queued {
		if q.notice {
			continue
		}
		if text := StripAutomaticPromptContext(q.text); text != "" {
			m.Queue = append(m.Queue, text)
		}
	}
}

// caveatRe drops Claude Code's note that the lines around it came from a local command (context for the model).
var caveatRe = lazyre.New(`(?s)<local-command-caveat>.*?</local-command-caveat>`)
var inlineReferenceRe = lazyre.New(`(?m)(?:^|\r?\n\r?\n)<!-- persona-inline-v1 \[[^\r\n]*`)

// WithoutInlineReferenceAnchors removes the web composer's anchor map from visible user prose.
// A page clipped in the middle of the anchor line can still show the preceding text.
func WithoutInlineReferenceAnchors(text string) string {
	return dropTagged(inlineReferenceRe, "<!-- persona-inline-v1 ", text)
}

var teammateRe = lazyre.New(`(?s)<teammate-message([^>]*)>\s*(.*?)\s*</teammate-message>`)
var teammateIDRe = lazyre.New(`teammate_id="([^"]*)"`)

// dropTagged removes re's matches from s, every one of which holds lit. A replacement copies s even when nothing
// matches, and every user line comes through here: a line without lit is given back as it is.
// WholePaste is the text of a prompt that is one paste and nothing else, as Claude Code writes a long one
// (<pasted_content id="…">…</pasted_content id="…">). false when words were typed around the paste, or there is none.
func WholePaste(s string) (string, bool) {
	s = strings.TrimSpace(s)
	tags := pastedRe.FindAllStringIndex(s, -1)
	if len(tags) != 2 || tags[0][0] != 0 || tags[1][1] != len(s) || strings.ContainsAny(s[:tags[0][1]], `/\`) ||
		!strings.HasPrefix(s[tags[1][0]:], "</") {
		return "", false
	}
	return strings.TrimSpace(s[tags[0][1]:tags[1][0]]), true
}

func dropTagged(re *lazyre.Regexp, lit, s string) string {
	if !strings.Contains(s, lit) {
		return s
	}
	return re.ReplaceAllString(s, "")
}

// noticeKey is what Meta.notified keeps of a notification: a digest, not the text, which can be kilobytes.
type noticeKey [16]byte

func noticeKeyOf(s string) noticeKey {
	sum := sha256.Sum256([]byte(s))
	return noticeKey(sum[:16])
}

func userText(mk func(int, string, string) proto.Item, s string, meta *Meta) []proto.Item {
	s = StripInterject(withoutT3CodeNote(s, meta.Entrypoint))
	s = dropTagged(caveatRe, "<local-command-caveat>", dropTagged(pastedRe, "pasted_content", StripSnapshot(dropTagged(ViewErrorsRe, "<persona-view-errors", s))))
	trimmed := legacyLarkAgent(strings.TrimSpace(s))
	if trimmed == "" {
		return nil
	}
	if from, body, ok := CrossSession(trimmed); ok {
		it := mk(0, "user", proto.KindText)
		it.Text, it.From = clip(body), from
		return []proto.Item{it}
	}
	if m := teammateRe.FindStringSubmatch(trimmed); m != nil { // agent teams: a teammate reporting to the lead
		from := "队友"
		if n := teammateIDRe.FindStringSubmatch(m[1]); n != nil && n[1] != "" {
			from = n[1]
		}
		it := mk(0, "user", proto.KindText)
		it.Text, it.From = clip(teammateNote(strings.TrimSpace(m[2]))), from
		return []proto.Item{it}
	}
	// "! cmd" typed in Claude Code runs the command directly: the input reads as the user's own line, its output
	// as a Bash call under it (the input line comes first; its command is kept for the output's call).
	if strings.HasPrefix(trimmed, "<bash-input>") {
		cmd := strings.TrimSpace(firstTag(trimmed, "bash-input"))
		meta.bashInput, meta.localInput = strings.Clone(cmd), true // kept until its output: not the whole line
		it := mk(0, "user", proto.KindText)
		it.Text = clip("! " + cmd)
		return []proto.Item{it}
	}
	if strings.HasPrefix(trimmed, "<bash-stdout>") || strings.HasPrefix(trimmed, "<bash-stderr>") {
		out := strings.TrimSpace(strings.TrimSpace(firstTag(trimmed, "bash-stdout")) + "\n" + strings.TrimSpace(firstTag(trimmed, "bash-stderr")))
		input, _ := json.Marshal(map[string]string{"command": meta.bashInput})
		meta.bashInput = ""
		meta.endLocalTurn()
		use := mk(0, "assistant", proto.KindToolUse)
		id := strings.TrimSuffix(use.ID, "#0") + "-bash"
		use.ToolUseID, use.ToolName, use.ToolInput = id, "Bash", input
		res := mk(1, "user", proto.KindToolResult)
		res.ToolUseID, res.Text, res.IsError = id, clip(out), strings.TrimSpace(firstTag(trimmed, "bash-stderr")) != ""
		res.Outcome = &proto.ToolOutcome{Status: proto.OutcomeOK, Tail: outputTail(out)} // no exit code is recorded
		if res.IsError {
			res.Outcome.Status = proto.OutcomeFailed
		}
		return []proto.Item{use, res}
	}
	if strings.HasPrefix(trimmed, "<command-name>") || strings.HasPrefix(trimmed, "<command-message>") {
		name := firstTag(trimmed, "command-name")
		args := firstTag(trimmed, "command-args")
		if name == "/effort" && isUltracodeCommand(args) && !meta.tree.sidechain {
			// The command's confirmed output becomes one notice; the command itself is not a user prompt.
			meta.localInput = true
			return nil
		}
		if strings.TrimSpace(name) == "/model" && meta.systemCommand && !meta.tree.sidechain {
			// A switch of the model (Persona's own live switch, a /model typed into the terminal) is no message to
			// the agent and none the owner wrote: its confirmation becomes one notice that names the model
			// (Item.ModelSwitch), which the apps draw as a marker on the next reply (#26534). Only the system line a
			// newer Claude Code writes: an older one's user line is in Claude's /rewind list, so it stays a message
			// there and here (rewindlist.go), and its confirmation still names the switch.
			meta.localInput = true
			meta.modelSwitch = strings.TrimSpace(args)
			meta.LastTurnWake = false // as the message it used to be did: the owner acted after a background task's turn
			return nil
		}
		if strings.TrimSpace(name) == "/compact" {
			// Persona compacts assistant conversations with instructions (node/assistant_compact.go,
			// node/assistant_reap.go) and users may run /compact with focus text: a notice, not a user
			// message, so it folds into the compaction divider and does not mark the conversation unread.
			it := mk(0, "system", proto.KindNotice)
			it.Text = CompactNotice
			return []proto.Item{it}
		}
		if strings.TrimSpace(name) == "/model" && !meta.tree.sidechain {
			// an older Claude Code's user-line /model stays a message (above), and still names the switch its
			// confirmation reports by the id it passed, not by the name Claude Code shows ("`seed Lite`")
			meta.modelSwitch = strings.TrimSpace(args)
		}
		meta.localInput = true
		it := mk(0, "user", proto.KindText)
		it.Text = strings.TrimSpace(name + " " + args)
		return []proto.Item{it}
	}
	if strings.HasPrefix(trimmed, "<local-command-stdout>") || strings.HasPrefix(trimmed, "<local-command-stderr>") {
		meta.endLocalTurn()
		it := mk(0, "system", proto.KindNotice)
		it.Text = clip(strings.TrimSpace(ansiRe.ReplaceAllString(tagRe.ReplaceAllString(trimmed, "$2"), "")))
		if it.Text == "" {
			return nil
		}
		meta.claudeGoalOutput(it.Text, meta.Updated)
		switched := meta.modelSwitch
		meta.modelSwitch = ""
		if strings.HasPrefix(trimmed, "<local-command-stdout>") && !meta.tree.sidechain {
			if to, ok := strings.CutPrefix(it.Text, "Set model to "); ok {
				meta.clearModelFallback()
				// with no id passed (a pick in Claude Code's own menu), the model as it confirms it, without its
				// Markdown and what it adds after ("`Opus 5.5` and saved as your default for new sessions")
				it.ModelSwitch = cmp.Or(switched, confirmedModel(to))
			}
			if items, ok := meta.claudeUltracodeOutput(it.Text, it.TS, it); ok {
				return items
			}
		}
		return []proto.Item{it}
	}
	if strings.HasPrefix(trimmed, "<task-notification>") {
		key := noticeKeyOf(trimmed)
		if meta.notified[key] {
			return nil
		}
		if meta.notified == nil {
			meta.notified = map[noticeKey]bool{}
		}
		meta.notified[key] = true
		it := mk(0, "system", proto.KindNotice)
		it.Task, it.Text = taskNote(trimmed)
		meta.noteCall(it.Task)
		meta.reportFor(it.Task)
		meta.agentNotification(&it)
		return []proto.Item{it}
	}
	if trimmed == "[Request interrupted by user]" || trimmed == "[Request interrupted by user for tool use]" {
		it := mk(0, "system", proto.KindNotice)
		meta.clearTurnError() // A user interrupt must not leave an older gateway failure eligible for recovery.
		meta.resumesSaid = true
		meta.endTurn(it.Seq, it.TS)
		it.Text = InterruptedNotice
		return []proto.Item{it}
	}
	text := tagRe.ReplaceAllStringFunc(trimmed, func(m string) string {
		if strings.HasPrefix(m, "<system-reminder>") {
			return ""
		}
		return m
	})
	text = strings.TrimSpace(StripAutomaticPromptContext(text))
	if text == "" {
		return nil
	}
	it := mk(0, "user", proto.KindText)
	clipUserText(&it, text)
	return []proto.Item{it}
}

// endLocalTurn: a local command's output came, so the turn it started (no agent reply in between) is over and the
// turn state is what it was before the command: Claude Code writes no turn_duration for it (#4661).
func (m *Meta) endLocalTurn() {
	if m.localTurn && m.TurnOpen {
		m.TurnOpen, m.TurnClosed = m.beforeLocal[0], m.beforeLocal[1]
	}
	m.localTurn = false
}

// confirmedModel is the model in Claude Code's "Set model to …" (ANSI styling already gone), without the Markdown it
// wraps a name in and what it says after it: "`Opus 5.5` and saved as your default for new sessions" is "Opus 5.5".
// The apps name it (modelname.Clean reads the same); this package stays a leaf library and does not import it.
func confirmedModel(to string) string {
	if i := strings.Index(strings.ToLower(to), " and saved as "); i > 0 {
		to = to[:i]
	}
	for {
		t := strings.TrimSpace(strings.Trim(strings.TrimSpace(to), "`*\"'"))
		if t == to {
			return to
		}
		to = t
	}
}
