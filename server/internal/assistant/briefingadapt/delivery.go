package briefingadapt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func FallbackKey(refID string, due time.Time) string {
	return refID + "@" + due.UTC().Format(time.RFC3339Nano)
}

func FallbackID(refID string, due time.Time) string {
	sum := sha256.Sum256([]byte(refID + "\x00" + due.UTC().Format(time.RFC3339Nano)))
	return hex.EncodeToString(sum[:16])
}

type delivery struct {
	target     func(context.Context, modapi.BriefTaskInfo, modapi.BriefScheduleRun) (string, modapi.BriefDevice, bool)
	claim      func(context.Context, string) bool
	appendOnce func(context.Context, string, string, string, string, any) error
	fallback   func(context.Context, modapi.BriefFallbackSend)
	listed     func(*modapi.BriefSnapshot)
	mirror     func(context.Context, assistantwire.LarkMirror, string, []modapi.BriefCardPage, string, func())
}

func newDelivery(schedule schedule, feed feedWriter, port channels) delivery {
	var out delivery
	if schedule != nil {
		out.claim = schedule.ClaimFallbackReceipt
	}
	if feed != nil {
		out.appendOnce = feed.AppendOnce
	}
	if port != nil {
		out.target = port.ResolveFallbackTarget
		out.fallback = port.SendFallback
		out.listed = port.MarkListed
		out.mirror = func(ctx context.Context, to assistantwire.LarkMirror, lang string, pages []modapi.BriefCardPage, key string, sent func()) {
			cards, fallbacks := make([]*assistantwire.BotCard, len(pages)), make([]string, len(pages))
			for index, page := range pages {
				cards[index], fallbacks[index] = page.Card, page.Fallback
			}
			port.PostMirror(ctx, to, lang, cards, fallbacks, key, sent)
		}
	}
	return out
}

func (r *Runner) admit(channel, occurrence string) string {
	if occurrence == "" || r.delivery.claim == nil {
		r.logf("briefing channel=%s receipt=not_submitted: missing occurrence or receipt store", channel)
		return ""
	}
	key := "sent:" + channel + ":" + occurrence
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !r.delivery.claim(ctx, key) {
		return ""
	}
	return key
}

func (r *Runner) PostMirror(ctx context.Context, to assistantwire.LarkMirror, lang string, pages []modapi.BriefCardPage, key, receipt string, sent func()) {
	if r.delivery.mirror != nil {
		r.delivery.mirror(ctx, to, lang, pages, key, func() {
			// The mirror confirms its first card. Continuations have separate keys.
			r.logf("briefing key=%q channel=mirror delivery=confirmed scope=first_card", receipt)
			sent()
		})
	}
}

// ObservePush joins the asynchronous hub answer to the original receipt. Even
// an accepted device route is a handoff, not proof that the push arrived.
func (r *Runner) ObservePush(key string, after func(context.Context, assistantwire.NotifyResult, error)) func(context.Context, assistantwire.NotifyResult, error) {
	if key == "" || r == nil {
		return after
	}
	return func(ctx context.Context, res assistantwire.NotifyResult, err error) {
		switch {
		case err != nil:
			r.logf("briefing key=%q channel=push delivery=unknown timeout=%t", key, errors.Is(err, context.DeadlineExceeded))
		case res.Devices != nil && *res.Devices > 0:
			r.logf("briefing key=%q channel=push delivery=unknown handoff=confirmed", key)
		default:
			r.logf("briefing key=%q channel=push delivery=unknown held=%t queued=%t kept=%d", key, res.Held, res.Queued, res.Kept)
		}
		if after != nil {
			after(ctx, res, err)
		}
	}
}
