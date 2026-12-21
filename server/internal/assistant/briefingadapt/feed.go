package briefingadapt

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

// The `brief` item of a routine's conversation (docs/protocol/protocol.md "Tasks and the chat feed"): the facts of a
// run with facts on, written when the run is sent whether or not the Lark bot is on, so the apps show the same fixed
// part as the Lark card.

// Body is the facts as a `brief` item's JSON body. Existing fields retain their historical encoding; topic_progress is
// additive and omitted when empty.
func (r *Runner) Body(f *modapi.BriefSnapshot, title string) modapi.BriefBody {
	if f == nil {
		return modapi.BriefBody{}
	}
	b := baseFeedBody(f, title)
	for _, x := range f.Accept {
		out := feedRow(x)
		out.Title, out.Detail, out.AskedAt = r.feedTodoTitle(x.ID), cmp.Or(x.Detail, f.Changed[x.ID]), x.Asked
		out.EvidenceLink = x.EvidenceLink
		if a, ok := f.Asks[x.ID]; ok {
			out.Links = a.Links
			out.Verdict, out.Outcome = a.Verdict, a.Outcome
			if a.Decide {
				out.Recommend = a.Recommend
			}
		}
		if out.Detail == out.Verdict || out.Detail == out.Title {
			out.Detail = ""
		}
		b.Accept = append(b.Accept, out)
	}
	if r.todos != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, fup := range r.todos.StalePRFollowups(ctx, f.At, f.Lang) {
			if fup.Title == "" {
				fup.Title = r.feedTodoTitle(fup.TodoID)
			}
			b.PRFollowups = append(b.PRFollowups, fup)
		}
	}
	return b
}

func (r *Runner) feedTodoTitle(id string) string {
	if r.todos != nil {
		if title, ok := r.todos.TodoTitle(id); ok {
			return title
		}
	}
	return id
}

// baseFeedBody assembles the saved sections. Acceptance and follow-ups need current titles.
// Required lists must encode as [] even when no rows were collected.
func baseFeedBody(f *modapi.BriefSnapshot, title string) modapi.BriefBody {
	b := modapi.BriefBody{
		TopicProgress:       f.TopicProgress,
		DeferredSupervision: f.DeferredSupervision,
		Contributions:       f.Contributions,
		Confirmations:       f.Confirmations,
		Title:               title,
		At:                  f.At,
		Hours:               int(Window / time.Hour),
		WaitingUnknown:      f.WaitingUnknown,
		DoneTotal:           f.DoneTotal,
		Failed:              f.Failed,
		FailedTotal:         f.FailedTotal,
		Waiting:             feedChatRows(f.Waiting),
		LaterTotal:          f.LaterTotal,
		Done:                []modapi.BriefBodyDone{},
		Accept:              []modapi.BriefBodyRow{},
		ProgressTotal:       f.ProgressTotal,
		Progress:            []modapi.BriefBodyProgress{},
		Directions:          f.Directions,
		DisabledRoutines:    f.DisabledRoutines,
	}
	if b.Failed == nil {
		b.Failed = []modapi.BriefFailure{}
	}
	if b.Confirmations.Sources == nil {
		b.Confirmations.Sources = []modapi.BriefConfirmationCount{}
	}
	lines := f.NorthStarLines
	if lines == nil {
		lines = f.NorthStar.Lines
	}
	if lines == nil {
		lines = []string{}
	}
	b.NorthStar = modapi.BriefBodyNorthStar{
		Lines:                  lines,
		Interruptions:          f.NorthStar.Interruptions,
		InterruptionsYesterday: f.NorthStar.InterruptionsYesterday,
		Partial:                f.NorthStar.Partial,
		Availability:           f.NorthStar.Availability,
		AvailabilityYesterday:  f.NorthStar.AvailabilityYesterday,
		Attempts:               f.NorthStar.Attempts,
		OK:                     f.NorthStar.OK,
	}
	if len(f.Later) > 0 {
		b.Later = feedChatRows(f.Later)
	}
	if f.Setup != nil {
		b.Setup = f.Setup.Suggestions
	}
	for _, d := range f.Done {
		b.Done = append(b.Done, modapi.BriefBodyDone{ID: d.ID, Title: d.Title, At: d.At})
	}
	for _, p := range f.Progress {
		b.Progress = append(b.Progress, modapi.BriefBodyProgress{ID: p.ID, Title: p.Title, Stage: p.Stage, StageKind: p.StageKind})
	}
	return b
}

func feedRow(x modapi.BriefBoardRow) modapi.BriefBodyRow {
	return modapi.BriefBodyRow{
		ID: x.ID, Title: x.Summary, From: x.From, Link: x.Link,
		WaitedS: int64(x.Waited / time.Second), Nudged: x.Nudged,
	}
}

// Waiting and Later open the source chat. Acceptance rows open only their to-do.
func feedChatRows(rows []modapi.BriefBoardRow) []modapi.BriefBodyRow {
	out := make([]modapi.BriefBodyRow, len(rows))
	for i, x := range rows {
		out[i] = feedRow(x)
		if x.Session != "" {
			out[i].MachineID, out[i].SessionID = x.Machine, x.Session
		}
	}
	return out
}

// writeFeed writes a run's facts into its conversation, with the time it was sent as its time: after the run's ⏰ message.
func (r *Runner) writeFeed(ctx context.Context, run modapi.BriefScheduleRun, title, notice string, f *modapi.BriefSnapshot, prefix string) {
	if r.delivery.appendOnce == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// Use the scheduled occurrence rather than the process-local start time: a
	// redelivery after restart must resolve to the same chat entry.
	id := prefix + FallbackID(run.RefID, run.Due)
	body := r.Body(f, title)
	body.Notice = notice
	if err := r.delivery.appendOnce(ctx, id, run.SessionID, modapi.FeedKindBrief, run.RefID, body); err != nil {
		r.logf("brief: the feed item of %s: %v", run.RefID, err)
	} else {
		r.supervisionBriefed(ctx, f)
	}
	r.writeSourceSync(ctx, run, f)
}

func sourceSyncText(f *modapi.BriefSnapshot) string {
	return i18n.T(i18n.Lang(f.Lang), "source-sync.heading") + "\n" + strings.Join(f.SourceSync, "\n")
}

// Both the normal and fallback brief keep the same adjacent notice. The chat's
// existing notice renderer also displays it on clients that predate this section.
func (r *Runner) writeSourceSync(ctx context.Context, run modapi.BriefScheduleRun, f *modapi.BriefSnapshot) {
	if len(f.SourceSync) == 0 {
		return
	}
	id := "feed_brief_source_sync_" + FallbackID(run.RefID, run.Due)
	body := assistantwire.FeedNoticeBody{Text: sourceSyncText(f)}
	if err := r.delivery.appendOnce(ctx, id, run.SessionID, assistantwire.FeedNotice, "", body); err != nil {
		r.logf("brief: could not write source sync facts: %v", err)
	}
}

func (r *Runner) supervisionBriefed(ctx context.Context, f *modapi.BriefSnapshot) {
	if r.todos == nil || f == nil || len(f.DeferredSupervision) == 0 {
		return
	}
	ids := make([]string, 0, len(f.DeferredSupervision))
	for _, row := range f.DeferredSupervision {
		ids = append(ids, string(row.ID))
	}
	r.todos.SupervisionBriefed(ctx, ids, f.At)
}
