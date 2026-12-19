package briefingadapt

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func ExternalInputsAbsent(ctx context.Context, call func(context.Context, string, string, any, any) error) bool {
	// The stock prompts can query calendars, messages and mail beyond the fixed snapshot. The connector snapshot
	// omits unreadable providers and has no history or tomorrow coverage. Only skip when those external inputs
	// are absent. Calling a phone calendar could wake the phone, so read only its advertised capabilities here.
	var connectors struct {
		Connectors []string `json:"connectors"`
		LarkCLI    bool     `json:"lark_cli"`
	}
	if err := call(ctx, assistantwire.AppConnectors, assistantwire.ConnectorsSignedIn, struct{}{}, &connectors); err != nil ||
		connectors.Connectors == nil || len(connectors.Connectors) != 0 || connectors.LarkCLI {
		return false
	}
	var phone struct {
		Tools []proto.Tool `json:"tools"`
	}
	return call(ctx, assistantwire.AppPhone, assistantwire.PhoneTools, struct{}{}, &phone) == nil && phone.Tools != nil &&
		!slices.ContainsFunc(phone.Tools, func(tool proto.Tool) bool { return tool.Name == "phone_calendar_events" })
}

type factSource interface {
	fleetReady() bool
	read(context.Context, time.Time, string) factRead
	day(context.Context, time.Time, *time.Location) *modapi.BriefDay
}

type factRead struct {
	snapshot     modapi.BriefSnapshot
	waiting, due factRows[modapi.BriefFollow]
	truncated    bool
}

type hostFacts struct {
	tasks    taskReader
	todos    todoReader
	inbox    inboxReader
	later    laterReader
	dayRecap dayReader
}

func (source hostFacts) fleetReady() bool {
	return source.tasks == nil || source.tasks.FleetReady()
}

func (source hostFacts) day(ctx context.Context, now time.Time, loc *time.Location) *modapi.BriefDay {
	if source.dayRecap == nil {
		return nil
	}
	return dayFrom(source.dayRecap.TodaysRecordings(ctx, now, loc), now, loc)
}

func (source hostFacts) read(ctx context.Context, now time.Time, self string) factRead {
	var read factRead
	facts := &read.snapshot
	facts.At, facts.Loc = now, time.UTC
	facts.Changed = make(map[string]string)
	facts.Asks = make(map[string]modapi.BriefAsk)
	var skip map[string]bool
	if tasks := source.tasks; tasks != nil {
		facts.Lang, facts.Web = tasks.BotLang(ctx), tasks.WebBase(ctx)
		if loc := tasks.Location(ctx); loc != nil {
			facts.Loc = loc
		}
		facts.WaitingUnknown = !tasks.FleetReady()
		facts.Card = tasks.FeishuPushesOn(ctx)
		if digest, err := tasks.OverviewDigest(ctx, "category", RowsMax); err == nil {
			facts.Overview = &digest
		}
		facts.OverviewCharts = tasks.FeishuCardChartsEnabled(ctx)
		board := tasks.BoardRows(ctx, facts.Lang, facts.Web, now)
		facts.Waiting, facts.Accept, skip = boardSections(board, facts.WaitingUnknown)
		for _, row := range facts.Accept {
			if ask, ok := tasks.AskCopy(row.ID, facts.Lang); ok {
				ask.Links = slices.Clone(ask.Links)
				facts.Changed[row.ID], facts.Asks[row.ID] = ask.Changed, ask
			}
		}
		since := now.Add(-Window)
		finished := tasks.TodayFinished(ctx, since, facts.Loc)
		failed, total := tasks.TodayFailures(ctx, since, facts.Loc)
		facts.Done, facts.DoneTotal = listed(finished, len(finished), func(row modapi.BriefDone) bool { return skip[row.ID] })
		facts.Failed, facts.FailedTotal = listed(failed, total, func(row modapi.BriefFailure) bool {
			return row.Kind == "routine" && row.ID == self
		})
		facts.NorthStar = tasks.NorthStar(ctx, now, facts.Loc, facts.Lang)
		facts.NorthStarLines = facts.NorthStar.Lines
		facts.Confirmations = tasks.Confirmations(ctx, now, facts.Loc, facts.Lang)
		facts.ConfirmationLines = facts.Confirmations.Lines
		facts.Leaders = tasks.Leaders(ctx, now)
		facts.Directions, facts.DisabledRoutines = tasks.Directions(ctx, now, facts.Lang, facts.Web)
		facts.TopicProgress = tasks.TopicProgress(ctx, self)
		facts.Captures = tasks.Captures(ctx, facts.Lang, since)
	}
	if source.later != nil {
		rows, total := source.later.Rows(ctx, facts.Lang, facts.Web, now, RowsMax)
		facts.Later, facts.LaterTotal = listed(rows, total, nil)
	}
	if source.todos != nil {
		facts.Progress, facts.ProgressTotal = progress(source.todos.OpenProgressTodos(ctx), skip)
		if self == "morning" || self == "evening" {
			facts.DeferredSupervision = source.todos.DeferredSupervision(ctx, now)
		}
	}
	if source.inbox != nil {
		facts.SourceSync = source.inbox.SourceSyncFacts(ctx, now, facts.Lang)
		read.waiting, read.due = following(source.inbox.FollowingSignals(ctx), now, facts.Loc)
	}
	return read
}
