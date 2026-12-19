package transcript

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// IsCompactionMetaItem reports whether an item is compaction maintenance meta
// only (no wake, task, injection, tool call or named turn duration). The second
// return is true when the item carries one of the stable generic compaction
// notices, the evidence that a transcript tail is a compaction fragment.
func IsCompactionMetaItem(it proto.Item) (meta bool, compactNotice bool) {
	if it.Wake || it.Task != nil || it.Injected != nil || it.ToolUseID != "" || it.ToolName != "" {
		return false, false
	}
	switch it.Kind {
	case proto.KindNotice:
		switch strings.TrimSpace(it.Text) {
		case CompactNotice, CompactedNotice, CompactSummaryNotice:
			return true, true
		}
		// A notice with no text is meta (e.g. a bridge's compact marker that
		// carries its wording in a structured field). A text-bearing notice
		// that is not one of the three stable compaction strings is treated as
		// possible new activity and refuses.
		return strings.TrimSpace(it.Text) == "", false
	case "turn_duration":
		// A later turn duration closes a later stretch: not a compaction tail.
		return false, false
	default:
		return false, false
	}
}

// CompactionSuffixOnly reports whether every item after closeIndex is
// compaction maintenance meta and the suffix contains at least one stable
// compaction notice. An empty suffix is the ordinary stopped-turn state and
// returns false.
func CompactionSuffixOnly(items []proto.Item, closeIndex int) bool {
	sawNotice := false
	for _, it := range items[closeIndex+1:] {
		meta, compact := IsCompactionMetaItem(it)
		if !meta {
			return false
		}
		if compact {
			sawNotice = true
		}
	}
	return sawNotice
}

// CompactionTailNoticeAt reports whether items ends with a closed turn
// (turn_duration or InterruptedNotice) followed solely by compaction
// maintenance meta containing at least one compaction notice. When true, it
// returns the closed turn key and the latest compaction notice timestamp.
// A compaction that happens during a real open turn (with a user prompt,
// assistant output, tool call, or wake after the previous close) returns ok=false.
func CompactionTailNoticeAt(items []proto.Item) (turnKey string, noticeAt time.Time, ok bool) {
	closeIndex := -1
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind == "turn_duration" {
			turnKey = it.ID
			if d := it.TurnDuration; d != nil && d.TurnID != "" {
				turnKey = d.TurnID
			}
			closeIndex = i
			break
		}
		if it.Kind == proto.KindNotice && it.Text == InterruptedNotice {
			turnKey = it.ID
			closeIndex = i
			break
		}
		meta, compact := IsCompactionMetaItem(it)
		if !meta {
			return "", time.Time{}, false
		}
		if compact && it.TS.After(noticeAt) {
			noticeAt = it.TS
		}
	}
	if closeIndex < 0 || !CompactionSuffixOnly(items, closeIndex) {
		return "", time.Time{}, false
	}
	return turnKey, noticeAt, true
}

// HasOpenTurn reports whether items contains an unclosed turn (a user prompt, assistant output,
// tool call/result, thinking, image, wake, task notice, or injected item) after the latest native
// turn end (turn_duration or InterruptedNotice). Empty transcripts or transcripts containing only
// notices/compaction meta after a closed turn return false.
func HasOpenTurn(items []proto.Item) bool {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		switch {
		case it.Kind == "turn_duration", it.Kind == proto.KindNotice && it.Text == InterruptedNotice:
			return false
		case it.Kind == proto.KindText, it.Kind == proto.KindToolUse, it.Kind == proto.KindToolResult,
			it.Kind == proto.KindThinking, it.Kind == proto.KindImage,
			it.Role == "user", it.Wake, it.Task != nil, it.Injected != nil:
			return true
		}
	}
	return false
}
