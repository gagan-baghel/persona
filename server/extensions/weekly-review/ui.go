package weeklyreview

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

func button(title, action string) wire.Component {
	return wire.Component{Type: "button", Title: title, Action: &wire.Action{ID: action}}
}

func (svc *service) render(ctx context.Context, request *ext.UIRequest) (*wire.View, error) {
	lang := language(request.Locale)
	switch request.State {
	case "settings":
		settings, _, err := svc.settings(ctx)
		if err != nil {
			return nil, err
		}
		return settingsView(lang, settings), nil
	case "":
		index, _, err := svc.list(ctx)
		if err != nil {
			return nil, err
		}
		rows := wire.Section{}
		for _, line := range index.Reviews {
			subtitle := localTime(line.From) + " – " + localTime(line.To)
			if line.State == reviewStatePreparing {
				subtitle = textFor(lang, "preparing")
			}
			rows.Items = append(rows.Items, wire.Component{Type: "row", Title: line.Title, Subtitle: subtitle, Action: &wire.Action{ID: "open:" + line.ID.String()}})
		}
		if len(rows.Items) == 0 {
			rows.Items = []wire.Component{{Type: "text", Text: textFor(lang, "empty")}}
		}
		return &wire.View{Title: textFor(lang, "history"), Sections: []wire.Section{{Items: []wire.Component{button(textFor(lang, "prepare"), "prepare"), button(textFor(lang, "settings"), "settings")}}, rows}}, nil
	default:
		if !validWeek(request.State) {
			return nil, errReviewNotFound
		}
		review, err := svc.current(ctx).detail(ctx, weekID(request.State))
		if err != nil {
			return nil, err
		}
		return reviewView(lang, review), nil
	}
}

func settingsView(lang string, settings reviewSettings) *wire.View {
	toggle := func(name, label string, on bool) wire.Component {
		return wire.Component{Type: "field", Kind: "toggle", Name: name, Label: textFor(lang, label), Value: strconv.FormatBool(on)}
	}
	weekday := wire.Component{Type: "field", Kind: "choice", Name: "weekday", Label: textFor(lang, "weekday"), Value: strconv.Itoa(settings.Weekday)}
	for day := 1; day <= 7; day++ {
		value := strconv.Itoa(day)
		weekday.Choices = append(weekday.Choices, wire.Choice{Title: textFor(lang, "day"+value), Value: value})
	}
	sources := settings.Sources
	return &wire.View{Title: textFor(lang, "settings"), State: "settings", Sections: []wire.Section{
		{Items: []wire.Component{toggle("enabled", "enabled", settings.Enabled), weekday, {Type: "field", Kind: "time", Name: "time", Label: textFor(lang, "time"), Value: settings.Time}, toggle("ring", "ring", settings.Call == reviewCallModeRing)}},
		{Title: textFor(lang, "page_sources"), Items: []wire.Component{toggle("todos", "source_todos", sources.Todos), toggle("assistant", "source_assistant", sources.Assistant), toggle("conversations", "source_conversations", sources.Conversations), toggle("agents", "source_agents", sources.Agents), toggle("chats", "source_chats", sources.Chats), toggle("knowledge", "source_knowledge", sources.Knowledge)}},
		{Items: []wire.Component{{Type: "button", Title: textFor(lang, "save"), Action: &wire.Action{ID: "save", Submit: true}}}},
	}}
}

func localTime(stamp string) string {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return stamp
	}
	return at.Format("2006-01-02 15:04")
}

func reviewView(lang string, review reviewData) *wire.View {
	view := &wire.View{Title: review.Title, State: review.ID.String()}
	if review.State != reviewStateReady {
		message := review.Problem
		if review.State == reviewStatePreparing {
			message = textFor(lang, "preparing")
			view.RefreshAfter = 30
		}
		view.Sections = []wire.Section{{Items: []wire.Component{{Type: "text", Text: message}, button(textFor(lang, "refresh"), "refresh")}}}
		return view
	}
	for _, page := range review.Pages {
		section := wire.Section{Title: page.Title}
		if page.Lead != "" {
			section.Items = append(section.Items, wire.Component{Type: "text", Text: page.Lead})
		}
		for _, measure := range page.Measures {
			section.Items = append(section.Items, wire.Component{Type: "metric", Label: measure.Label, Value: strconv.Itoa(measure.Value)})
		}
		for _, item := range page.Items {
			details := []string{}
			for _, part := range []string{item.Project, item.Detail, localTime(item.At)} {
				if part != "" {
					details = append(details, part)
				}
			}
			section.Items = append(section.Items, wire.Component{Type: "row", Title: item.Text, Subtitle: strings.Join(details, " · ")})
		}
		for _, day := range page.Days {
			total := 0
			for _, count := range day.Hours {
				total += count
			}
			section.Items = append(section.Items, wire.Component{Type: "row", Title: day.Date, Value: strconv.Itoa(total)})
		}
		if page.More > 0 {
			section.Footer = textFor(lang, "more", arguments{"count": strconv.Itoa(page.More)})
		}
		if len(section.Items) > 0 {
			view.Sections = append(view.Sections, section)
		}
	}
	if meeting := review.Meeting; meeting != nil {
		section := wire.Section{Title: textFor(lang, "meeting")}
		if meeting.State == reviewMeetingStateBooked {
			section.Items = append(section.Items, wire.Component{Type: "text", Text: textFor(lang, "booked", arguments{"at": localTime(meeting.At)})})
			if meeting.Call != (reviewMeetingCall{}) {
				section.Items = append(section.Items, wire.Component{Type: "text", Text: textFor(lang, "call_state", arguments{"state": textFor(lang, meeting.Call.String())})})
			}
			if meeting.Call != reviewMeetingCallEnded && meeting.Call != reviewMeetingCallRinging && meeting.Call != reviewMeetingCallAnswered {
				section.Items = append(section.Items, button(textFor(lang, "call"), "call"))
			}
		}
		for _, slot := range meeting.Slots {
			section.Items = append(section.Items, button(localTime(slot), "slot:"+slot))
		}
		section.Items = append(section.Items, button(textFor(lang, "document"), "document"), button(textFor(lang, "skip"), "skip"))
		view.Sections = append(view.Sections, section)
	}
	return view
}

func (svc *service) action(ctx context.Context, request *ext.UIRequest) (*wire.ActionResult, error) {
	lang := language(request.Locale)
	action, value, _ := strings.Cut(request.Action, ":")
	var err error
	switch action {
	case "settings":
		return &wire.ActionResult{Push: &wire.Push{State: "settings"}}, nil
	case "open":
		if !validWeek(value) {
			return nil, errReviewNotFound
		}
		return &wire.ActionResult{Push: &wire.Push{State: value}}, nil
	case "prepare":
		var review reviewData
		review, err = svc.current(ctx).begin(ctx, svc.now(), false)
		if err == nil {
			return &wire.ActionResult{Push: &wire.Push{State: review.ID.String()}}, nil
		}
	case "save":
		day, _ := strconv.Atoi(request.Values["weekday"])
		settings := reviewSettings{Enabled: request.Bool("enabled"), Weekday: day, Time: request.Values["time"], Call: reviewCallModeNotify,
			Sources: reviewSettingsSources{Todos: request.Bool("todos"), Assistant: request.Bool("assistant"), Conversations: request.Bool("conversations"), Agents: request.Bool("agents"), Chats: request.Bool("chats"), Knowledge: request.Bool("knowledge")}}
		if request.Bool("ring") {
			settings.Call = reviewCallModeRing
		}
		raw, _ := json.Marshal(settings)
		_, err = svc.updateSettings(ctx, raw)
		if err == nil {
			return &wire.ActionResult{Pop: true}, nil
		}
	case "refresh":
		return nil, nil
	case "call", "document", "skip", "slot":
		if !validWeek(request.State) {
			return nil, errReviewNotFound
		}
		var review reviewData
		review, err = svc.current(ctx).pick(ctx, weekID(request.State), reviewMeetingPick{Choice: reviewMeetingChoice{wireText{action}}, At: value})
		if err == nil {
			return &wire.ActionResult{View: reviewView(lang, review)}, nil
		}
	default:
		err = errPickInvalid
	}
	_, key := problem(err)
	return &wire.ActionResult{Toast: textFor(lang, key)}, nil
}
