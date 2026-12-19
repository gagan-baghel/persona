//persona:layer application
package activityread

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/agentdays"
	"github.com/nwverse/persona/server/internal/assistant/availability"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/source"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	maxWords       = 200
	maxProjects    = 100
	maxMeetings    = 10
	maxDays        = 200
	maxConclusions = 150
	maxBytes       = 128 << 10
	dayBytes       = 24 << 10
	envelopeBytes  = 128
)

type Host interface {
	agentdays.Host
	ActivityConversations(context.Context) (map[[2]string]string, error)
	ActivityAgent(context.Context, string, string) (string, string, bool)
	ActivityVisible(context.Context, proto.Session) bool
	ActivityKnowledge(context.Context) (*kb.Engine, error)
}

type eventStore interface {
	WorkEventsBetween(context.Context, time.Time, time.Time, []string) ([]db.WorkEvent, error)
}

type wordStore interface {
	SearchUserItemsBetween(context.Context, time.Time, time.Time, int) ([]db.SearchHitRow, error)
}

func Read(ctx context.Context, host Host, request wire.ActivityReadParams) (wire.ActivityReadResult, error) {
	location := host.Location(ctx)
	from, to := request.From.In(location), request.To.In(location)
	days := 1
	if request.Selector == wire.ActivityReadParamsOwnerActivity {
		days = 28
	}
	if !request.Selector.Valid() || from.IsZero() || !from.Before(to) || to.After(from.AddDate(0, 0, days)) {
		return wire.ActivityReadResult{}, &rpc.Error{Code: bus.CodeInvalidParams, Message: "invalid activity selector or window"}
	}
	result := wire.ActivityReadResult{Selector: wire.ActivityReadResultSelector(request.Selector)}
	var err error
	switch request.Selector {
	case wire.ActivityReadParamsOwnerActivity:
		result.Hours, err = hours(ctx, host, from, to)
	case wire.ActivityReadParamsOwnerWords:
		result.Words, result.Truncated, err = OwnerWords(ctx, host, from, to, maxWords)
		result.Words = bounded(result.Words, maxBytes, &result.Truncated)
	case wire.ActivityReadParamsOwnerAgentWords:
		result.AgentWords, result.Truncated, err = agentWords(ctx, host, from, to)
		result.AgentWords = bounded(result.AgentWords, maxBytes, &result.Truncated)
	case wire.ActivityReadParamsAgentConclusions:
		lines, partial, readErr := agentdays.New(host).Read(ctx, from, to, maxConclusions, host.ActivityVisible)
		result.Truncated, err = partial, readErr
		for _, line := range lines {
			result.Conclusions = append(result.Conclusions, wire.ActivityConclusion{At: line.At, Agent: line.Agent, Line: line.Line})
		}
		result.Conclusions = bounded(result.Conclusions, dayBytes, &result.Truncated)
	case wire.ActivityReadParamsChatDays, wire.ActivityReadParamsProjectActivity, wire.ActivityReadParamsMeetingMinutes:
		engine, openErr := host.ActivityKnowledge(ctx)
		if errors.Is(openErr, knowledge.ErrKBOff) {
			return wire.ActivityReadResult{}, &rpc.Error{Code: assistantwire.CodeKBDisabled, Message: "knowledge base disabled"}
		}
		if openErr == nil {
			switch request.Selector {
			case wire.ActivityReadParamsChatDays:
				result.Days, result.Truncated, err = ChatDays(ctx, engine, from, to, dayBytes)
			case wire.ActivityReadParamsProjectActivity:
				result.Projects, result.Truncated = Projects(engine.Store, from, to, maxProjects)
				result.Projects = bounded(result.Projects, maxBytes, &result.Truncated)
			case wire.ActivityReadParamsMeetingMinutes:
				result.Meetings, result.Truncated, err = Meetings(engine.Store, from, to, maxMeetings)
				result.Meetings = bounded(result.Meetings, maxBytes, &result.Truncated)
			}
		}
		if openErr != nil || err != nil {
			return wire.ActivityReadResult{}, &rpc.Error{Code: assistantwire.CodeKBUnavailable, Message: "knowledge base unavailable"}
		}
	}
	if err != nil || ctx.Err() != nil {
		return wire.ActivityReadResult{}, &rpc.Error{Code: "activity_unavailable", Message: "activity source unavailable"}
	}
	return result, nil
}

func bounded[Item any](items []Item, limit int, truncated *bool) []Item {
	remaining := limit - envelopeBytes
	for index, item := range items {
		raw, err := json.Marshal(item)
		remaining -= len(raw) + 1
		if err != nil || remaining < 0 {
			*truncated = true
			return items[:index]
		}
	}
	if items == nil {
		return []Item{}
	}
	return items
}

func events(ctx context.Context, host Host, from, to time.Time, kind string) ([]db.WorkEvent, error) {
	store, ok := host.Store().(eventStore)
	if !ok {
		return nil, errors.New("no work event store")
	}
	return store.WorkEventsBetween(ctx, from, to, []string{kind})
}

func hours(ctx context.Context, host Host, from, to time.Time) ([]wire.ActivityHour, error) {
	visible, err := host.ActivityConversations(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := events(ctx, host, from, to, availability.ReplyWaitEvent)
	if err != nil {
		return nil, err
	}
	counts := make(map[string][24]int)
	for _, event := range rows {
		if _, ok := visible[[2]string{event.MachineID, event.SessionID}]; !ok || event.Kind != availability.ReplyWaitEvent || event.At.Before(from) || !event.At.Before(to) {
			continue
		}
		local := event.At.In(from.Location())
		date := local.Format(time.DateOnly)
		day := counts[date]
		day[local.Hour()]++
		counts[date] = day
	}
	out := []wire.ActivityHour{}
	for _, date := range Dates(from, to, from.Location()) {
		for hour, count := range counts[date] {
			if count > 0 {
				out = append(out, wire.ActivityHour{Date: date, Hour: hour, Count: count})
			}
		}
	}
	return out, nil
}

func OwnerWords(ctx context.Context, host Host, from, to time.Time, limit int) ([]wire.ActivityOwnerWord, bool, error) {
	store, ok := host.Store().(wordStore)
	if !ok {
		return nil, false, errors.New("no message index")
	}
	titles, err := host.ActivityConversations(ctx)
	if err != nil {
		return nil, false, err
	}
	rows, err := store.SearchUserItemsBetween(ctx, from, to, 2*limit+1)
	if err != nil {
		return nil, false, err
	}
	partial := len(rows) > 2*limit
	rows = slices.DeleteFunc(rows, func(row db.SearchHitRow) bool { return row.TS.Before(from) || !row.TS.Before(to) })
	words := source.OwnerWords(rows, func(machine, session string) (string, bool) {
		title, ok := titles[[2]string{machine, session}]
		return title, ok
	}, limit+1)
	return words[:min(len(words), limit)], partial || len(words) > limit, nil
}

func agentWords(ctx context.Context, host Host, from, to time.Time) ([]wire.ActivityAgentWord, bool, error) {
	rows, err := events(ctx, host, from, to, source.OwnerInputEvent)
	if err != nil {
		return nil, false, err
	}
	words := source.OwnerAgentWords(rows, from, to, func(machine, session string) (string, string, bool) {
		return host.ActivityAgent(ctx, machine, session)
	}, maxWords+1)
	return words[max(0, len(words)-maxWords):], len(words) > maxWords, nil
}
