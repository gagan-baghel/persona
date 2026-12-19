package agentdelivery

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// RelayWords strips Persona context blocks from a transcript or relay message.
func RelayWords(s string) string {
	return strings.TrimSpace(compat.StripContextBlocks(s, "", true))
}

// RelayTranscriptPageParams starts at the latest turns and uses an exclusive sequence cursor for older items.
func RelayTranscriptPageParams(sessionID string, beforeSeq int) map[string]any {
	if beforeSeq == 0 {
		return map[string]any{"session_id": sessionID, "turns": 3, "limit": 120, "lazy_images": true}
	}
	return map[string]any{"session_id": sessionID, "before_seq": beforeSeq, "limit": 200, "lazy_images": true}
}

// ConfirmRelayTranscript reads backward until it finds the relay or covers the attempt window.
// It returns an error when a read fails or the scan cannot cover that window.
func ConfirmRelayTranscript(
	ctx context.Context,
	onceID, from, text, want, todoDeliveryID string,
	triedAt time.Time,
	clockSlack time.Duration,
	approvalResult, fromConversation bool,
	maxPages int,
	fetch func(ctx context.Context, page, beforeSeq int) (items []proto.Item, hasMore bool, err error),
) (bool, error) {
	if maxPages <= 0 {
		maxPages = 5
	}
	cutoff := triedAt.Add(-clockSlack)
	var beforeSeq int
	for page := range maxPages {
		if page > 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		items, hasMore, err := fetch(ctx, page, beforeSeq)
		if err != nil {
			return false, err
		}
		sawOlder := false
		for _, it := range items {
			if !it.TS.IsZero() && it.TS.Before(cutoff) {
				sawOlder = true
				continue
			}
			if it.Role != "user" || it.Kind != proto.KindText {
				continue
			}
			relayID := prompts.RelayMessageID(it.Text)
			// A Claude Code queued_command already in the transcript counts as delivery (#19292).
			clientID := proto.SegmentOnceIDPrefix + onceID
			if relayID != "" {
				if relayID == onceID && (it.ClientMsgID == "" || it.ClientMsgID == clientID) {
					return true, nil
				}
				continue
			}
			if todoDeliveryID != "" {
				continue // a to-do outbox acknowledgment requires the transcript envelope
			}
			if strings.HasPrefix(it.ClientMsgID, proto.SegmentOnceIDPrefix) {
				if it.ClientMsgID == clientID {
					return true, nil
				}
				continue
			}
			if fromConversation {
				if src := prompts.ItemSource(it); src == nil || src.Kind != proto.SourceConversation || src.ConversationID != from {
					continue
				}
			}
			if want == "" {
				// A relay sent before IDs were kept in the transcript must match its rendered context.
				if text == "" || !strings.HasSuffix(strings.TrimSpace(it.Text), text) {
					continue
				}
			}
			got := RelayWords(it.Text)
			if approvalResult {
				if it.From != "" || prompts.UserAuthoredContext(it.Text) || it.ClientMsgID != "" {
					continue
				}
				got = strings.TrimSpace(prompts.ApprovalResultBody(got))
			}
			if got == want {
				return true, nil
			}
		}
		if !hasMore || sawOlder {
			return false, nil
		}
		if len(items) == 0 {
			return false, fmt.Errorf("transcript verification truncated before %s (empty page with has_more)", triedAt.Format(time.RFC3339))
		}
		oldestSeq := items[0].Seq
		if oldestSeq <= 1 {
			return false, nil
		}
		if beforeSeq > 0 && oldestSeq >= beforeSeq {
			return false, fmt.Errorf("transcript verification cursor stalled before %s (seq=%d)", triedAt.Format(time.RFC3339), oldestSeq)
		}
		beforeSeq = oldestSeq
	}
	return false, fmt.Errorf("transcript verification truncated before %s (has_more)", triedAt.Format(time.RFC3339))
}
