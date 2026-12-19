// The stale-card topic rules in this file classify owner replies that arrive
// inside a topic opened by an acceptance/decision card and throttle the
// "already handled" receipt. They are deterministic and dependency-light, so
// they live with the other acceptance landing rules in this leaf package.
package acceptlanding

import (
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// newQuestionPattern recognizes an owner's NEW question or summon inside an
// old card's topic, as opposed to an answer to that dead card. Question marks,
// an @mention and explicit interrogative words are the signals. A bare
// approval ("通过") or a card option never matches. This deliberately errs
// toward answering the owner: a free question reaching the main conversation
// is better than a stale "already handled" receipt.
//
// i18n-ignore: CJK forms match owner-input question patterns, never display copy.
var newQuestionPattern = lazyre.New(`[?？]|@|有没有|是不是|能不能|可不可以|行不行|好不好|对不对|怎么|怎样|如何|为何|干嘛|干啥|咋|为什么|为啥|什么|啥|哪里|哪儿|哪个|哪些|哪样|哪种|多少|是否|能否|可否|难道|谁|几个|几次|几号|几点|几分|几名|几位|几种|几回|[吗呢嘛](?:[。.!！\s]|$)|(?i)\b(what|why|how|when|where|who|which|whether|whom|whose|is there|are there|is this|can you|could you|would you|do you|does it|did you|is it|are you)\b`)

// IsNewQuestion reports whether a free-text reply reads as a new question or
// a summon rather than an answer to the card it is attached to.
func IsNewQuestion(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && newQuestionPattern.MatchString(text)
}

// passPattern accepts bare approval, optionally prefixed with the Chinese word
// for "verify" and followed by one or two Chinese completion particles. Question
// particles stay out, and both full-width and ASCII question marks are neither
// particles nor stops, so questions still route to the agent; negations never
// match because the regex anchors on the approval word.
// PassPattern matches a bare approval word (an answer to a card). It is
// exported so the root package's shared passWords matcher is the same rule.
var PassPattern = lazyre.New(`(?i)^\s*(验收)?(通过|没问题|可以|好的?|ok|okay|lgtm|pass(ed)?|approved?|👍)(?:[了啦呀咯喽呗哒啊]{1,2})?\s*[。.!！]?\s*$`) // i18n-ignore: matches owner approval words, not display copy

// Anchor identifies the topic a stale-card receipt belongs to: the message's
// root (the topic), else its parent, else the replied message itself. Every
// follow-up in one Feishu topic shares the root. The ids are the reply's
// parent and root as passed to acceptReply.
func Anchor(ids ...string) string {
	if len(ids) >= 2 && ids[1] != "" {
		return ids[1] // root
	}
	for _, id := range ids {
		if id != "" {
			return id
		}
	}
	return ""
}

// DefaultWindow is how long one task/topic may suppress a repeated identical
// "already handled" receipt. It covers a burst of the owner's follow-ups; a
// later, genuinely separate reply gets the receipt again.
const DefaultWindow = 5 * time.Minute

// Receipts throttles identical "already handled" receipts per key for a short
// window. It is in-memory UX state only: the correctness of an answer never
// depends on it.
type Receipts struct {
	mu     sync.Mutex
	seen   map[string]time.Time
	window time.Duration
	now    func() time.Time
}

// NewReceipts builds a throttle with the given suppression window.
func NewReceipts(window time.Duration) *Receipts {
	return &Receipts{seen: map[string]time.Time{}, window: window, now: time.Now}
}

// Allow reports whether a receipt for key should be sent now. The first call
// in a window records the key and returns true; repeats inside the window
// return false. Expired entries are swept lazily.
func (r *Receipts) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if last, ok := r.seen[key]; ok && now.Sub(last) < r.window {
		return false
	}
	for k, at := range r.seen {
		if now.Sub(at) >= r.window {
			delete(r.seen, k)
		}
	}
	if r.seen == nil {
		r.seen = map[string]time.Time{}
	}
	r.seen[key] = now
	return true
}

// defaultReceipts is the process-wide UX throttle for stale-card receipts. It
// is intentionally in-memory only: a restart may repeat one receipt, which is
// harmless and never affects answer correctness.
var defaultReceipts = NewReceipts(DefaultWindow)

// HandledOnce reports whether the identical receipt key may be sent now.
func HandledOnce(key string) bool { return defaultReceipts.Allow(key) }

// WithSuffix appends a localized suffix (e.g. the media-dropped note) to a
// note when the reply carried media; otherwise returns the note unchanged.
func WithSuffix(note, suffix string, media bool) string {
	if !media {
		return note
	}
	return note + "\n" + suffix
}

// MediaDropped appends the localized "media did not reach the agent" line when
// the reply carried pictures or files.
func MediaDropped(lang i18n.Lang, note string, media bool) string {
	return WithSuffix(note, i18n.T(lang, "assistant-reports.accept_media_dropped"), media)
}

// ReceiptKey builds the dedup key for one stale-card receipt.
func ReceiptKey(todoID, text string, ids ...string) string {
	return todoID + "\x00" + Anchor(ids...) + "\x00" + text
}
