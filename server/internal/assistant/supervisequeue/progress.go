package supervisequeue

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	progressPartMost  = 200 // characters of each part
	progressLinksMost = 5
)

const (
	// briefLeaderProgressFresh is how long a leader_progress reads as the current summary in the
	// Leaders line; an older one only contributes its last-update timestamp and stale marker.
	briefLeaderProgressFresh = 24 * time.Hour
	// BriefLeaderParkLong is the park age at which an explicit external wait earns a compact mention
	// in the Leaders line (the same "over a day" bar as the inbox's long-wait list).
	BriefLeaderParkLong = 24 * time.Hour
)

// NormalizeProgress applies the same normalization to MCP, HTTP and node CLI reports.
func NormalizeProgress(a assistantwire.LeaderProgressInput, at time.Time) (assistantwire.LeaderProgressSnapshot, error) {
	p := assistantwire.LeaderProgressSnapshot{Reached: textfmt.Clip(textfmt.OneLine(a.Reached), progressPartMost), Doing: textfmt.Clip(textfmt.OneLine(a.Doing), progressPartMost),
		NeedsYou: textfmt.Clip(textfmt.OneLine(a.NeedsYou), progressPartMost), At: at}
	for _, l := range a.Links {
		if l = strings.TrimSpace(l); l != "" && !slices.Contains(p.Links, l) && len(p.Links) < progressLinksMost {
			p.Links = append(p.Links, textfmt.Clip(l, 500))
		}
	}
	if p.Reached == "" && p.Doing == "" && p.NeedsYou == "" {
		return assistantwire.LeaderProgressSnapshot{}, errors.New("say at least one of reached, doing and needs_you")
	}
	return p, nil
}

func ProgressEvent(p assistantwire.LeaderProgressSnapshot, l i18n.Lang, lead, slug, level string, private bool) assistantwire.LeaderReportEvent {
	var parts []string
	for _, x := range []struct{ key, text string }{{"progress_reached", p.Reached}, {"progress_doing", p.Doing}, {"progress_needs_you", p.NeedsYou}} {
		if x.text != "" {
			parts = append(parts, i18n.T(l, "assistant-reports."+x.key, i18n.Args{"text": x.text}))
		}
	}
	key := "progress|" + lead + "|" + p.At.Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(key))
	ev := assistantwire.LeaderReportEvent{ID: "lrep_" + hex.EncodeToString(sum[:8]), Leader: lead, Kind: assistantwire.LeaderProgress,
		Text: textfmt.Clip(strings.Join(parts, "\n"), assistantwire.LeaderReportTextMost), At: p.At, Reached: p.Reached, Doing: p.Doing,
		NeedsYou: p.NeedsYou, Links: p.Links, Level: level}
	if len(p.Links) > 0 {
		ev.Link = p.Links[0]
	}
	if slug != "" {
		ev.Scope, ev.SpaceSlug = "space", slug
	}
	if private { // a direction seat has no slug and is private by its conversation's space (#35196)
		ev.Text, ev.Link, ev.Reached, ev.Doing, ev.NeedsYou, ev.Links = ev.Kind, "", "", "", "", nil
	}
	return ev
}
func BriefProgress(p assistantwire.LeaderProgressSnapshot, bl *prompts.BriefLeader, now time.Time, loc *time.Location, private bool) {
	if !p.At.IsZero() && !private {
		bl.UpdatedAt = p.At.In(loc).Format("01-02 15:04")
		if now.Sub(p.At) < briefLeaderProgressFresh {
			bl.Reached, bl.Doing, bl.NeedsYou = textfmt.Clip(p.Reached, 120), textfmt.Clip(p.Doing, 120), textfmt.Clip(p.NeedsYou, 120)
		} else {
			bl.Stale = true
		}
	}
}
