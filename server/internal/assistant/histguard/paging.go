package histguard

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

var (
	ctxKindRe      = lazyre.New(`(?i)\bkind\s*=\s*["']([^"']+)["']`)
	leadResRe      = lazyre.New(`^(?:\s*(?:Content of ` + compat.ContextPattern() + `://[^\s<>]+:\r?\n|<persona-view-errors\b[^>]*>[\s\S]*?</persona-view-errors>))+`)
	schedTaskRe    = lazyre.New(`(?i)^<scheduled-task\b([^>]*)>([\s\S]*?)(?:</scheduled-task>|$)`)
	userInitAttrRe = lazyre.New(`(?i)\buser_initiated\s*=\s*(?:"true"|'true'|true\b)`)
)

// MaxSegmentBackwardPages bounds how many backward pages a turn-bounded logical history read will fetch within
// one physical segment before yielding back to the caller with has_more=true.
const MaxSegmentBackwardPages = 8

// MaxZeroPromptAutoPages caps consecutive backward pages within one segment that contain automated
// user turns (supervision, patrol, scheduled-task, wake, followup) and zero human page prompts,
// preventing automated-only sessions from fanning out into MaxSegmentBackwardPages serial RPCs.
const MaxZeroPromptAutoPages = 2

// LogicalPageLimit returns the per-page item cap for a conversation history read.
func LogicalPageLimit(hasThrough, hasAfter bool, turns, limit int) int {
	switch {
	case hasThrough:
		return 1000
	case hasAfter:
		return 500
	case turns > 0:
		return 2000
	}
	if limit > 0 && limit <= 500 {
		return limit
	}
	return 80
}

// PageWindow computes the inclusive (from, through] durable sequence bounds and direction for a history page read.
func PageWindow(tailSeq int, after, fromParam, throughParam, before *int) (from, through int, newest, ok bool) {
	from, through, newest = 0, tailSeq, after == nil
	if after != nil {
		from = max(0, *after)
	}
	if throughParam != nil {
		f := 0
		if fromParam != nil {
			f = *fromParam
		}
		from, through, newest = max(0, f-1), *throughParam, false
	}
	if before != nil && *before > 0 {
		through = min(through, *before-1)
	}
	return from, through, newest, through >= from
}

// NormalizeBackwardToSeq closes a synthetic coverage gap when a backward source page omits to_seq and drops
// trailing non-item lines before reqBefore on an inner or frozen-segment page.
func NormalizeBackwardToSeq(to, reqBefore int, toSeqNil, innerOrFrozen bool) int {
	if toSeqNil && reqBefore > 1 && to < reqBefore-1 && innerOrFrozen {
		return reqBefore - 1
	}
	return to
}

// BackwardPager tracks prompt progress and consecutive zero-prompt automated-turn pages across
// backward fetches within a single physical segment inside logicalhistory's Page.
type BackwardPager struct {
	zeroPromptAutoPages int
}

// Step evaluates one projected backward page (addedItems from sourceItems) inside logicalhistory's Page.
// It preserves full backward paging for multi-page single human turns (zero user turn starts) and
// mixed human+automated histories, while short-circuiting automated-only segments:
//   - Immediate page-0 stop when want >= 2 and a runtime-sdk page() fallback returned exactly one
//     automated user turn with no other user turns (including queued/task lines) and fewer than 200
//     source items (preventing false short-circuits on agypane or orcabridge 200-item page caps).
//   - Bounded stop after MaxZeroPromptAutoPages consecutive pages containing automated turns and
//     zero human prompts (covering wants of 1, capped backends, and runtimes counting automated turns).
func (p *BackwardPager) Step(
	allItems, addedItems []proto.Item,
	limit, turns, inner, reqBefore int,
	sourceItems []proto.Item,
	sourceHasMore bool,
	from int,
	hasOlderSegments bool,
) (nextBefore int, continueInner, moreOlder, stopSegments bool) {
	firstItemSeq := 0
	if len(sourceItems) > 0 {
		firstItemSeq = sourceItems[0].Seq
	}
	nextBefore, continueInner, moreOlder, stopSegments = BackwardPageStep(
		len(allItems), limit, turns,
		func() int {
			seen, _, _, _ := CountBackwardPageTurns(allItems)
			return seen
		},
		inner, reqBefore, firstItemSeq, sourceHasMore, from, hasOlderSegments,
	)
	if !continueInner || turns <= 0 {
		return nextBefore, continueInner, moreOlder, stopSegments
	}
	want := min(turns, 10)
	_, srcHuman, srcAuto, rawUserTurns := CountBackwardPageTurns(addedItems)
	if len(sourceItems) != len(addedItems) {
		_, _, _, rawUserTurns = CountBackwardPageTurns(sourceItems)
	}
	if srcHuman > 0 {
		p.zeroPromptAutoPages = 0
		return nextBefore, continueInner, moreOlder, stopSegments
	}
	if srcAuto > 0 {
		p.zeroPromptAutoPages++
		if (inner == 0 && want >= 2 && srcAuto == 1 && rawUserTurns == 1 && len(sourceItems) < 200) ||
			p.zeroPromptAutoPages >= MaxZeroPromptAutoPages {
			return 0, false, true, true
		}
	}
	return nextBefore, continueInner, moreOlder, stopSegments
}

// CountBackwardPageTurns counts page prompts (matching runtime-sdk isPagePrompt for text and
// pure image-only user messages), non-automated human prompts, distinct automated user turn
// starts, and all raw user text/image/wake turn starts (including queued and task lines).
func CountBackwardPageTurns(items []proto.Item) (pagePrompts, humanPrompts, autoTurns, rawUserTurns int) {
	lastRawSeq := -1
	lastAutoSeq := -1
	lastHumanSeq := -1
	lastPromptSeq := -1
	for _, it := range items {
		isPrompt := transcript.IsPagePrompt(it)
		isImagePrompt := it.Role == "user" && it.Kind == proto.KindImage && it.ToolUseID == "" &&
			!it.Queued && !it.Wake && it.Injected == nil && it.Task == nil
		if isPrompt || isImagePrompt {
			if it.Seq <= 0 || it.Seq != lastPromptSeq {
				pagePrompts++
				if it.Seq > 0 {
					lastPromptSeq = it.Seq
				}
			}
		}
		if it.Role == "user" && it.ToolUseID == "" && (it.Kind == proto.KindText || it.Kind == proto.KindImage || it.Wake) {
			if it.Seq <= 0 || it.Seq != lastRawSeq {
				rawUserTurns++
				if it.Seq > 0 {
					lastRawSeq = it.Seq
				}
			}
		}
		if it.Role != "user" || it.Queued || it.ToolUseID != "" || (it.Task != nil && !it.Wake) {
			continue
		}
		if isImagePrompt {
			if it.Seq <= 0 || it.Seq != lastHumanSeq {
				humanPrompts++
				if it.Seq > 0 {
					lastHumanSeq = it.Seq
				}
			}
			continue
		}
		if it.Kind != proto.KindText && !it.Wake {
			continue
		}
		if isAutomatedPageTurn(it, isPrompt) {
			if it.Seq <= 0 || it.Seq != lastAutoSeq {
				autoTurns++
				if it.Seq > 0 {
					lastAutoSeq = it.Seq
				}
			}
			continue
		}
		if isPrompt {
			if it.Seq <= 0 || it.Seq != lastHumanSeq {
				humanPrompts++
				if it.Seq > 0 {
					lastHumanSeq = it.Seq
				}
			}
		}
	}
	return pagePrompts, humanPrompts, autoTurns, rawUserTurns
}

func isAutoSource(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "patrol", "supervise", "supervision", "followup", "scheduled_task", "extension":
		return true
	}
	return false
}

func isAutomatedPageTurn(it proto.Item, isPrompt bool) bool {
	if it.Wake || it.Injected != nil {
		return true
	}
	if it.ClientMsgID != "" || it.From != "" {
		return false
	}
	if it.Source != nil && isAutoSource(it.Source.Kind) {
		return true
	}
	autoCtx, humanCtx, end := classifyLeadingContexts(it.Text)
	if autoCtx {
		return true
	}
	if humanCtx {
		return false
	}
	if src := prompts.ItemSource(it); src != nil && isAutoSource(src.Kind) {
		return true
	}
	rest := it.Text[end:]
	if loc := leadResRe.FindStringIndex(rest); loc != nil {
		rest = rest[loc[1]:]
	}
	body := strings.TrimSpace(rest)
	if isAutomatedScheduledTaskText(body) {
		return true
	}
	return !isPrompt || prompts.ParseInjected(body) != nil
}

func classifyLeadingContexts(text string) (autoCtx, humanCtx bool, end int) {
	blocks, end := compat.FindLeadingContextBlocks(text)
	for _, b := range blocks {
		ctxKind := ""
		if m := ctxKindRe.FindStringSubmatch(b.Attrs()); m != nil {
			ctxKind = strings.ToLower(m[1])
		}
		if ctxKind != "" && isAutoSource(ctxKind) {
			return true, false, end
		}
		body := strings.TrimSpace(text[b.OpenEnd():b.CloseAt()])
		if ctxKind == "message-source" || strings.HasPrefix(body, "{") {
			var decoded any
			if err := json.Unmarshal([]byte(body), &decoded); err != nil {
				if ctxKind == "message-source" {
					return false, true, end
				}
				continue
			}
			raw, ok := decoded.(map[string]any)
			if !ok {
				continue
			}
			if author, _ := raw["author"].(string); author == "user" {
				return false, true, end
			}
			kind, _ := raw["kind"].(string)
			if kind != "" && isAutoSource(kind) {
				return true, false, end
			}
			if ctxKind == "message-source" && kind == "" {
				return false, true, end
			}
		}
	}
	return false, false, end
}

func isAutomatedScheduledTaskText(body string) bool {
	m := schedTaskRe.FindStringSubmatch(body)
	if m == nil {
		return false
	}
	if userInitAttrRe.MatchString(m[1]) {
		return false
	}
	trimmed := strings.TrimSpace(m[2])
	if strings.HasPrefix(trimmed, "{") {
		var meta struct {
			UserInitiated bool `json:"user_initiated"`
		}
		if json.Unmarshal([]byte(trimmed), &meta) == nil && meta.UserInitiated {
			return false
		}
	}
	return true
}

// BackwardPageStep decides the next step after projecting one backward physical segment page inside
// logicalhistory's Page. It ensures turn-bounded reads keep paging backward within a segment that still has unread
// items (for example when a runtime omits from_seq and counts injected supervision rounds toward turns) instead
// of skipping over unread items into an older segment, and preserves has_more when older lines remain.
func BackwardPageStep(
	itemCount, limit, turns int,
	countPrompts func() int,
	inner, reqBefore, firstItemSeq int,
	sourceHasMore bool,
	from int,
	hasOlderSegments bool,
) (nextBefore int, continueInner, moreOlder, stopSegments bool) {
	segmentHasOlder := sourceHasMore || from > 0
	if itemCount >= limit {
		return 0, false, segmentHasOlder || hasOlderSegments, true
	}
	if turns > 0 && countPrompts != nil && countPrompts() >= min(turns, 10) {
		return 0, false, segmentHasOlder || hasOlderSegments, true
	}
	if !segmentHasOlder {
		return 0, false, false, false
	}
	// This segment still has unread older items. Never skip over them into an older segment:
	// keep paging backward within this segment for turn-bounded reads, or stop with has_more=true.
	if turns > 0 && inner+1 < MaxSegmentBackwardPages && firstItemSeq > 1 && (reqBefore == 0 || firstItemSeq < reqBefore) {
		return firstItemSeq, true, false, false
	}
	return 0, false, true, true
}

// PersistWithRetry saves a fetched history page and reconciles concurrent ErrConversationHistoryChanged outcomes:
//   - Same generation with a newer already-persisted tail: treats the stale tail as a no-op.
//   - Same generation otherwise: retries once against the latest stored snapshot with max(sourceRevision, latestRevision).
//   - Different generation (runtime rotated): invokes onRotated (mark dirty + wake sync) without surfacing log spam.
func PersistWithRetry[H any](
	previous H,
	sourceHistory string,
	tail bool,
	sourceRevision int64,
	save func(previous H, revision int64) error,
	loadLatest func() (latest H, history string, revision int64, ok bool),
	isChanged func(error) bool,
	isUnavailable func(error) bool,
	onRotated func(),
) error {
	err := save(previous, sourceRevision)
	if err == nil || (isUnavailable != nil && isUnavailable(err)) {
		return err
	}
	if isChanged != nil && isChanged(err) && loadLatest != nil {
		if latest, latestHistory, latestRevision, ok := loadLatest(); ok {
			if latestHistory == sourceHistory {
				if tail && sourceRevision != 0 && latestRevision > sourceRevision {
					return nil
				}
				retryErr := save(latest, max(sourceRevision, latestRevision))
				if retryErr == nil || isChanged(retryErr) || (isUnavailable != nil && isUnavailable(retryErr)) {
					return nil
				}
				return retryErr
			}
			if onRotated != nil {
				onRotated()
			}
			return nil
		}
	}
	return err
}

// TailCommitted is a source page's committed_to_seq (the end of its exported prefix; projected live steps follow it)
// on the logical numbering, or nil when the segment read does not cover the live tail. The live tail is the newest
// segment (last: first in backward order, last in forward order) while it is active (not frozen), read either as its
// newest backward page (inner 0) or forward from a cursor; a read capped by before_seq or through_seq (bounded) is not
// one. A missing or negative watermark is nil too. Readers that catch up forward need it as much as the newest page
// does: without it every step up to to_seq looks exported.
func TailCommitted(forward, bounded, last, frozen bool, inner, offset int, committed *int) *int {
	if frozen || bounded || !last || !forward && inner != 0 || committed == nil || *committed < 0 {
		return nil
	}
	projected := offset + *committed
	return &projected
}
