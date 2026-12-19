package weeklyreview

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"
)

const (
	narrativeTimeout = 3 * time.Minute
	narrativeTokens  = 2500
	highlightsMax    = 6
	nextMax          = 5
	itemTextMax      = 400
	scriptMax        = 1500
)

type narrative struct {
	Highlights []narrativeItem   `json:"highlights"`
	Next       []narrativeItem   `json:"next"`
	Scripts    map[string]string `json:"scripts"`
}

type narrativeItem struct {
	Text   string `json:"text"`
	Detail string `json:"detail"`
}

type narrativeInput struct {
	Pages   []narrativePage `json:"pages"`
	Digests []narrativeDay  `json:"digests"`
}

type narrativePage struct {
	Kind     string            `json:"kind"`
	Title    string            `json:"title"`
	Lead     string            `json:"lead,omitempty"`
	Items    []narrativeLine   `json:"items,omitempty"`
	More     int               `json:"more,omitempty"`
	Measures []narrativeNumber `json:"measures,omitempty"`
}

type narrativeLine struct {
	Text    string `json:"text"`
	Detail  string `json:"detail,omitempty"`
	Project string `json:"project,omitempty"`
}

type narrativeNumber struct {
	Label string `json:"label"`
	Value int    `json:"value"`
}

type narrativeDay struct {
	Date   string `json:"date"`
	Points string `json:"points"`
}

func (svc *service) narrate(ctx context.Context, lang string, pages []reviewPage, days []digest) []reviewPage {
	in := narrativeInput{Pages: make([]narrativePage, 0, len(pages)), Digests: []narrativeDay{}}
	for _, page := range pages {
		np := narrativePage{Kind: page.Kind.String(), Title: page.Title, Lead: page.Lead, More: page.More}
		for _, it := range page.Items {
			np.Items = append(np.Items, narrativeLine{Text: it.Text, Detail: it.Detail, Project: it.Project})
		}
		for _, measure := range page.Measures {
			np.Measures = append(np.Measures, narrativeNumber{Label: measure.Label, Value: measure.Value})
		}
		in.Pages = append(in.Pages, np)
	}
	for _, day := range days {
		if day.Text != "" {
			in.Digests = append(in.Digests, narrativeDay{Date: day.Date, Points: day.Text})
		}
	}
	user, _ := json.Marshal(in)
	cctx, cancel := context.WithTimeout(ctx, narrativeTimeout)
	defer cancel()
	answer, err := svc.summarize(cctx, "narrative", renderPrompt("narrative", promptData{Language: languageName(lang), Assistant: svc.assistantName(ctx)}), user, narrativeTokens, narrativeTimeout)
	if err != nil {
		log.Printf("narrative: %v", err)
		return pages
	}
	result, ok := readNarrative(answer)
	if !ok {
		log.Printf("narrative: the model's answer is not the JSON asked for (%d bytes)", len(answer))
		return pages
	}
	return withNarrative(lang, pages, result)
}

func readNarrative(answer string) (narrative, bool) {
	var result narrative
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end <= start || json.Unmarshal([]byte(answer[start:end+1]), &result) != nil {
		return narrative{}, false
	}
	return result, len(result.Highlights)+len(result.Next)+len(result.Scripts) > 0
}

func withNarrative(lang string, pages []reviewPage, result narrative) []reviewPage {
	translate := func(key string) string { return textFor(lang, key) }
	listed := func(kind reviewPageKind, title string, items []narrativeItem, most int) (reviewPage, bool) {
		page := reviewPage{Kind: kind, Title: title}
		for _, it := range items {
			text := clip(strings.TrimSpace(it.Text), itemTextMax)
			if text == "" {
				continue
			}
			if len(page.Items) == most {
				break
			}
			page.Items = append(page.Items, reviewItem{Text: text, Detail: clip(strings.TrimSpace(it.Detail), itemTextMax)})
		}
		return page, len(page.Items) > 0
	}
	highlights, hasHighlights := listed(reviewPageKindHighlights, translate("page_highlights"), result.Highlights, highlightsMax)
	next, hasNext := listed(reviewPageKindNext, translate("page_next"), result.Next, nextMax)
	out := make([]reviewPage, 0, len(pages)+2)
	for _, page := range pages {
		if page.Kind == reviewPageKindSources && hasNext {
			out = append(out, next)
		}
		out = append(out, page)
		if page.Kind == reviewPageKindSummary && hasHighlights {
			out = append(out, highlights)
		}
	}
	for index := range out {
		out[index].Script = clip(strings.TrimSpace(result.Scripts[out[index].Kind.String()]), scriptMax)
	}
	return out
}
