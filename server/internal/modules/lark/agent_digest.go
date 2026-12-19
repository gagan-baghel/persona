package lark

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The agent digest keeps the #19008 timings under their historical names (the tests pin them); the
// values are the shared digest window/renotify/most used by the task digest too.
const (
	agentDigestWindow   = digestWindow
	agentDigestRenotify = digestRenotify
	agentDigestMost     = digestMost

	// agentDigestKey is the single window all background-Agent completions share (the historical
	// one-card stream in the owner DM). Task digests instead key by machine+session.
	agentDigestKey = "agent-digest"
)

type agentDigestEntry struct {
	machine, session       string
	head, text, place      string
	secondary, threadTitle string
}

// digestAgentDone records a routine background-Agent completion in the shared keyed coalescer's
// single agent window. The coalescer preserves the #19008 behavior: the first completion uses the
// ordinary single-Agent card, later ones edit it into a summary, a fresh summary is reposted after
// agentDigestRenotify or via the debounced trailing flush, with the same rate-limit/gone fallbacks.
func (l *Layer) digestAgentDone(ctx context.Context, to assistantwire.SessionRef, v assistantwire.LarkAgentDone) {
	l.done.Add(ctx, agentDigestKey, agentDigestEntry{
		machine: to.MachineID, session: to.SessionID,
		head: v.Head, text: v.Text, place: v.Place,
		secondary: v.Secondary, threadTitle: v.ThreadTitle,
	})
}

// agentDigestDriver adapts the agent completion stream to the shared coalescer's driver interface.
type agentDigestDriver struct{ l *Layer }

func (d agentDigestDriver) core() core { return d.l.chat() }

func (d agentDigestDriver) digestNow() time.Time { return d.core().h.PostNow() }

func (d agentDigestDriver) digestLater(delay time.Duration, f func()) { d.core().h.PostLater(delay, f) }

func (d agentDigestDriver) digestLog(format string, args ...any) {
	d.core().h.Logf("bots: agent digest: "+format, args...)
}

func (d agentDigestDriver) renderFirst(ctx context.Context, _ string, e agentDigestEntry) (*botcard.Card, string) {
	s := d.core()
	v := assistantwire.LarkAgentDone{
		Head: e.head, Text: e.text, Place: e.place,
		Secondary: e.secondary, ThreadTitle: e.threadTitle,
	}
	return agentDoneCard(s.botLang(ctx), v, s.openButton(ctx, e.machine, e.session))
}

func (d agentDigestDriver) renderSummary(ctx context.Context, _ string, entries []agentDigestEntry, total int) (*botcard.Card, string) {
	return agentDigestCard(d.core().botLang(ctx), d.core(), ctx, entries, total)
}

func (d agentDigestDriver) digestPost(ctx context.Context, card *botcard.Card, fallback string) (string, string, error) {
	s := d.core()
	mid, err := s.botPost(ctx, "", card, fallback)
	if err != nil {
		return mid, "", err
	}
	return mid, digestMessageKind(ctx, s, mid), nil
}

func (d agentDigestDriver) digestUpdate(ctx context.Context, messageID string, card *botcard.Card) error {
	return d.core().botUpdateCard(ctx, messageID, card)
}

// rememberFirst keeps the first card bound to that Agent's conversation and thread title, as the
// single-Agent card did before the coalescer extraction.
func (d agentDigestDriver) rememberFirst(ctx context.Context, messageID, _ string, e agentDigestEntry) {
	if e.threadTitle == "" {
		return
	}
	d.core().rememberBotThread(messageID, botTarget{Kind: targetAgent, MachineID: e.machine, SessionID: e.session}, e.threadTitle)
}

// rememberSummary rebinds a digest summary card to the main chat: replying to a card holding
// several agents is no longer a reply to the first one.
func (d agentDigestDriver) rememberSummary(ctx context.Context, messageID, _ string) {
	s := d.core()
	s.rememberBotThread(messageID, botTarget{Kind: targetMain}, i18n.T(s.botLang(ctx), "assistant-feishu_cards.agent_digest_title"))
}

func (d agentDigestDriver) flushContext(_ string) (context.Context, context.CancelFunc) {
	s := d.core()
	baseCtx := s.runCtx()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return context.WithTimeout(s.sendAs(baseCtx, "agent_done", "", ""), pushTimeout)
}

// flushAllowed keeps the #19008 switch re-check: a trailing flush only posts while pushes and the
// agent_done opt-in are still on.
func (d agentDigestDriver) flushAllowed(ctx context.Context) bool {
	f, ready := d.core().feishuFeatures(ctx)
	return ready && f.Pushes && f.AgentDone
}

func agentDigestCard(l i18n.Lang, s core, ctx context.Context, entries []agentDigestEntry, total int) (*botcard.Card, string) {
	title := i18n.T(l, "assistant-feishu_cards.agent_digest_title")
	head := title + " · " + strconv.Itoa(total)
	card := botcard.NewCard(head, botcard.Green, head).
		Subtitle(i18n.T(l, "assistant-feishu_cards.agent_digest_note", i18n.Args{"count": total}))
	var fb strings.Builder
	fb.WriteString(head + "\n")
	for i, e := range entries {
		if i > 0 {
			card.HR()
		}
		line := "**" + botcard.EscapeMarkdown(clip(oneLine(e.head), 80)) + "**"
		if e.place != "" {
			line += " · " + botcard.EscapeMarkdown(e.place)
		}
		card.Markdown(line)
		text := clip(sanitizeAgentDoneBody(oneLine(e.text)), 240)
		if text != "" {
			card.Markdown(botcard.CardMarkdown(text))
		}
		fb.WriteString("· " + clip(oneLine(e.head), 80) + "\n")
		if text != "" {
			fb.WriteString(text + "\n")
		}
		if i < 4 {
			if u := digestButtonURL(s.openButton(ctx, e.machine, e.session)); u != "" {
				card.AppendToLinks(botcard.PageBtn(clip(oneLine(e.head), 18), u))
			}
		}
	}
	if total > len(entries) {
		more := i18n.T(l, "assistant-feishu_cards.agent_digest_more", i18n.Args{"more": total - len(entries)})
		card.Note(more)
		fb.WriteString(more + "\n")
	}
	return card, strings.TrimSpace(fb.String())
}

// digestButtonURL is the page a link button opens; empty for a card without a web address.
func digestButtonURL(b botcard.Button) string {
	bs, _ := b["behaviors"].([]any)
	if len(bs) == 0 {
		return ""
	}
	m, _ := bs[0].(map[string]any)
	u, _ := m["default_url"].(string)
	return u
}
