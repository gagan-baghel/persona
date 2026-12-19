package schedule

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/transcript"
)

// What the schedule uses of the root package's small helpers, here so it does not reach back for them. Each is a copy
// of the root's (named after it), which keeps its own: the request's body, the settings' compare-and-swap, what a
// turn's items say, and a few of the turn and time rules.

// randomHex is n random bytes in hex. The root's service.go.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeBodyErr answers a body decodeBody could not use: 413 (proto.CodeTooLarge) when err is over the limit, else 400
// with bad (the caller's own message, or err itself). The root's body.go.
func writeBodyErr(w http.ResponseWriter, err, bad error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		apierr.WriteCode(w, http.StatusRequestEntityTooLarge, proto.CodeTooLarge, fmt.Errorf("request body is larger than %d bytes", tooLarge.Limit))
		return
	}
	apierr.Write(w, http.StatusBadRequest, bad)
}

// marshalCanonicalJSON is v as JSON, nil when it does not marshal. The root's state_cas.go.
func marshalCanonicalJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// settingJSONEqual: a and b marshal to the same JSON. The root's state_cas.go.
func settingJSONEqual(a, b any) bool {
	return bytes.Equal(marshalCanonicalJSON(a), marshalCanonicalJSON(b))
}

// cloneViaJSON is a deep copy of v through JSON; v itself when it does not round-trip. The root's state_cas.go.
func cloneViaJSON[T any](v T) T {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

// mergeMapDelta applies the keys changed from base to target onto fresh: a key target dropped goes, one it added or
// changed takes target's value. The root's state_cas.go.
func mergeMapDelta[V any](base, target, fresh map[string]V) map[string]V {
	if len(base) == 0 && len(target) == 0 && len(fresh) == 0 {
		return nil
	}
	out := maps.Clone(fresh)
	if out == nil {
		out = map[string]V{}
	}
	for k := range base {
		if _, ok := target[k]; !ok {
			delete(out, k)
		}
	}
	for k, tv := range target {
		bv, existed := base[k]
		if !existed || !settingJSONEqual(bv, tv) {
			out[k] = cloneViaJSON(tv)
		}
	}
	return out
}

// settingRevisionCAS is the row-revision compare-and-set interface exposed by *db.DB and repositorystore.Store.
// The root's writer_lease.go.
type settingRevisionCAS interface {
	SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error)
	CompareSettingRevision(ctx context.Context, key string, expectedRev int64, value any) (int64, bool, error)
}

// splitLastTurn splits items at the last turn's prompt (the last user message not queued, as the node counts turns):
// all of them are the last turn when no prompt is among them. The root's done.go.
func splitLastTurn(items []proto.Item) (earlier, last []proto.Item) {
	for i := len(items) - 1; i > 0; i-- {
		if it := items[i]; it.Role == "user" && it.Kind == proto.KindText && !it.Queued && strings.TrimSpace(it.Text) != "" {
			return items[:i], items[i:]
		}
	}
	return nil, items
}

// turnExchange is what a turn's items say: the user's ask (its first user message; "" when none) and the agent's
// last reply ("" when none). The root's done.go.
func turnExchange(items []proto.Item) (ask, answer string) {
	for _, it := range items {
		if it.Kind == proto.KindText && it.Role == "user" && strings.TrimSpace(it.Text) != "" {
			ask = strings.TrimSpace(it.Text)
			break
		}
	}
	reply := taskReplyItem(items)
	return ask, turnReplyText(reply.Text, reply.FullSize > 0)
}

// taskReplyItem is the last assistant text in items, the zero item when none. The root's done.go.
func taskReplyItem(items []proto.Item) proto.Item {
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Kind == proto.KindText && it.Role == "assistant" && strings.TrimSpace(it.Text) != "" {
			return it
		}
	}
	return proto.Item{}
}

// Indentation is significant in a Markdown report. A clipped excerpt ending exactly at its rule
// still has more text after it and cannot be read as the final report. The root's done.go.
func turnReplyText(text string, clipped bool) string {
	if !strings.Contains(text, "### Persona ") {
		return strings.TrimSpace(text)
	}
	if clipped {
		if _, ok := textfmt.FinalWorkReport(text); ok {
			return text + "\n…"
		}
	}
	return text
}

// userStoppedNotice is the notice the transcript reader puts where the user stopped a turn (Claude Code's "[Request
// interrupted by user]", Codex's turn_aborted; transcript/user_text.go, codex.go). The root's done.go.
const userStoppedNotice = transcript.InterruptedNotice

// silentTurn: a turn the node could read (it has items, at least the prompt) in which the agent neither replied nor
// called a tool. Claude Code ends a turn so, without an error, when the model service answers 200 with nothing in it
// (it retries once with a hidden "no visible output" prompt, then stops); Codex's rollout maps to the same items.
// Thinking alone is no output: the user sees nothing. The root's done.go.
func silentTurn(items []proto.Item) bool {
	none, stopped := turnWithoutOutput(items)
	return none && !stopped // stopped: the user stopped it (Esc), no failure to report
}

// turnWithoutOutput: a turn the node could read (none: it has items, at least the prompt) in which the agent neither
// replied nor called a tool, and whether the transcript says it was stopped (the interrupted notice). Thinking alone
// is no output. The root's done.go.
func turnWithoutOutput(items []proto.Item) (none, stopped bool) {
	if len(items) == 0 {
		return false, false // nothing to go by (an older node, a runtime that does not page items): not judged silent
	}
	for _, it := range items {
		if it.Kind == proto.KindNotice && it.Text == userStoppedNotice {
			stopped = true
		}
		if it.Role != "assistant" {
			continue
		}
		switch it.Kind {
		case proto.KindToolUse, proto.KindImage:
			return false, stopped
		case proto.KindText:
			if strings.TrimSpace(it.Text) != "" {
				return false, stopped
			}
		}
	}
	return true, stopped
}

// sameOptionalTime: a and b are both unset, or the same time. The root's receipt_rechecks.go.
func sameOptionalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// nodeOutdated: the hub refused a call for something the node is too old for. The root's start_profile.go.
func nodeOutdated(err error) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == proto.CodeNodeOutdated
}

// lastRunes is the end of s, at most n characters, starting with … where it was cut. The root's chat_reply.go.
func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n+1:])
}

// The root's own words and numbers the schedule names, here so they are not interface methods: a constant is no
// collaborator (#24453). Each is a copy of the root's, which keeps its own, and its comment names the file it has to
// agree with.

// silentTurnErrorIn is the interrupted receipt's detail for a turn with no output at all, in l. The root's
// tasks_follow.go.
func silentTurnErrorIn(l i18n.Lang) string { return i18n.T(l, "assistant-tasks.silent_turn") }

// skillReferenceError is the refusal a task carrying a skill reference it may not gets. The root's skill_mentions.go.
func skillReferenceError() error {
	return &rpc.Error{Code: "skill_unavailable", Message: assistantskills.ErrReference.Error(),
		Data: []byte(`{"delivered":"none","retryable":false}`)}
}

// maxSettingCASAttempts is how many times a settings compare-and-swap is replayed. The root's state_cas.go.
const maxSettingCASAttempts = 16

// meetingProfile is the profile a meeting's conversation starts with. The root's start_profile.go.
const meetingProfile = "legacy"

// The card sources a scheduled run's notices carry (docs/assistant/assistant.md "Scheduled tasks"). The root's
// card_layers.go, which lists them with every other source.
const (
	cardBriefFallback      = "brief_fallback"       // the briefing itself, when its run failed
	cardScheduleFailed     = "schedule_failed"      // a scheduled run failed
	cardScheduleLimitRetry = "schedule_limit_retry" // a run waiting out a usage limit
	cardScheduleRecovered  = "schedule_recovered"   // a task that completed after an alerted failure
	cardScheduleSkipped    = "schedule_skipped"     // a skipped scheduled run
	cardScheduleStreak     = "schedule_streak"      // scheduled runs failing in a row
)
