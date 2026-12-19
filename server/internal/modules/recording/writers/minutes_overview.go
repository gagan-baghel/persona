package writers

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/nwverse/persona/server/extensions/recording/minutesalgo"
)

// The summary card (#6563): its build, normalization, bold-span and Markdown
// algorithms moved to the recording extension's minutesalgo package (Wave B2-3b,
// Tracking #34719). This file keeps the model's lenient JSON decode types and the
// writers' signatures as thin mapping delegates to the extension.

const (
	minutesTopics          = minutesalgo.Topics
	minutesConclusions     = minutesalgo.Conclusions
	minutesHeadlineRunes   = minutesalgo.HeadlineRunes
	minutesConclusionRunes = minutesalgo.ConclusionRunes
	minutesTopicRunes      = minutesalgo.TopicRunes
	minutesGroupRunes      = minutesalgo.GroupRunes
	minutesStrongRunes     = minutesalgo.StrongRunes
	minutesStrongMax       = minutesalgo.StrongMax
	// Named groups only with at least this many topics, in 2 to minutesGroupsMax groups.
	minutesGroupedTopics = minutesalgo.GroupedTopics
	minutesGroupsMax     = minutesalgo.GroupsMax
)

// minutesTopicIcons is what a topic's icon may be; anything else is general. The
// canonical list lives in the extension.
var minutesTopicIcons = minutesalgo.TopicIcons

// modelText is a string the model wrote; anything else (a number, an object) is "" rather than an unusable answer:
// a malformed headline or topic title costs only itself.
type modelText string

func (t *modelText) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) != nil {
		s = ""
	}
	*t = modelText(s)
	return nil
}

// modelList is a list the model wrote of what T decodes: not a list is none, and an entry T cannot decode is left out.
type modelList[T any] []T

func (l *modelList[T]) UnmarshalJSON(data []byte) error {
	*l = nil
	var raw []json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	for _, r := range raw {
		var x T
		if json.Unmarshal(r, &x) == nil {
			*l = append(*l, x)
		}
	}
	return nil
}

// answerTopics is the answer's topics: one that is not a list, or a member that is not an object (null too), makes the
// answer unusable, as a malformed points does. A null or missing topics is none, as for every list of the answer.
type answerTopics []answerTopic

func (l *answerTopics) UnmarshalJSON(data []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*l = nil
	for _, r := range raw {
		r = bytes.TrimSpace(r)
		if len(r) == 0 || r[0] != '{' {
			return &json.UnmarshalTypeError{Value: jsonKind(r), Type: reflect.TypeFor[answerTopic](), Field: "topics"}
		}
		var t answerTopic
		if err := json.Unmarshal(r, &t); err != nil {
			return err
		}
		*l = append(*l, t)
	}
	return nil
}

// jsonKind names the kind of the JSON value v, as encoding/json's type errors do.
func jsonKind(v []byte) string {
	switch {
	case len(v) == 0:
		return "nothing"
	case v[0] == '"':
		return "string"
	case v[0] == '[':
		return "array"
	case v[0] == 'n':
		return "null"
	case v[0] == 't' || v[0] == 'f':
		return "bool"
	}
	return "number"
}

// answerTopic is a topic of the model's answer: title, group and icon lenient, its points and decisions as strict as
// the answer's own (a malformed one makes the answer unusable).
type answerTopic struct {
	Title     modelText     `json:"title"`
	Group     modelText     `json:"group"`
	Icon      modelText     `json:"icon"`
	Points    []answerPoint `json:"points"`
	Decisions []answerItem  `json:"decisions"`
}

// answerConclusion is a conclusion of the model's answer; one that is not an object is left out (modelList).
type answerConclusion struct {
	Text     modelText     `json:"text"`
	Line     modelLine     `json:"line"`
	Photo    modelPhoto    `json:"photo"`
	Artifact modelArtifact `json:"artifact"`
}

// placed is a point or decision kept by buildMinutes with what the overview and debates need of it: the answer's topic
// it came in (-1: outside topics), its bold places, and the transcript line it cited (0 when it cited a photo).
type placed[T any] struct {
	item   T
	topic  int
	strong []string
	line   int
}

func placedItems[T any](list []placed[T]) []T {
	var out []T
	for _, p := range list {
		out = append(out, p.item)
	}
	return out
}

// stripSpeakerMarkers removes leaked transcript speaker markers (〔S…〕) from s.
func stripSpeakerMarkers(s string) string { return minutesalgo.StripSpeakerMarkers(s) }

// stripMarks is s without the model's ** marks and any leaked transcript speaker markers (〔S…〕).
func stripMarks(s string) string { return minutesalgo.StripMarks(s) }

// plainLine is a short field the model writes on one line and without marks.
func plainLine(s string) string { return minutesalgo.PlainLine(s) }

// cardLine is s without marks on one line, at most n runes.
func cardLine(s string, n int) string { return minutesalgo.CardLine(s, n) }

// clipAtMost is s cut to at most n runes, the last of them "…" when it was cut.
func clipAtMost(s string, n int) string { return minutesalgo.ClipAtMost(s, n) }

// topicIcon is icon when it is one of minutesTopicIcons, else general.
func topicIcon(icon string) string { return minutesalgo.TopicIcon(icon) }

// strongText returns the plain one-line text and the bold places the model marked.
func strongText(s string, n int) (string, []string) { return minutesalgo.StrongText(s, n) }

// strongEdge reports whether a rune moves out of a bold place's end.
func strongEdge(r rune) bool { return minutesalgo.StrongEdge(r) }

// strongSpans are the byte ranges text bolds for strong.
func strongSpans(text string, strong []string) [][2]int { return minutesalgo.StrongSpans(text, strong) }

// cardMarkdown renders the summary card's Markdown with the strong places bold.
func cardMarkdown(text string, strong []string) string { return minutesalgo.CardMarkdown(text, strong) }

func escapeStars(s string) string { return minutesalgo.EscapeStars(s) }

// buildOverview builds the summary card from the kept points and decisions, or returns why none exists.
func buildOverview(a minutesAnswer, points []placed[MinutesPoint], decisions []placed[MinutesItem], lineAt, photoAt, artifactAt map[int]float64,
	title string) (*MinutesOverview, string) {
	pp := make([]minutesalgo.PlacedPoint, len(points))
	for i, p := range points {
		pp[i] = minutesalgo.PlacedPoint{
			Text:     p.item.Text,
			At:       p.item.At,
			Photo:    p.item.Photo,
			Artifact: p.item.Artifact,
			Who:      p.item.Who,
			Topic:    p.topic,
			Strong:   p.strong,
		}
	}
	dd := make([]minutesalgo.PlacedItem, len(decisions))
	for i, d := range decisions {
		dd[i] = minutesalgo.PlacedItem{
			Text:     d.item.Text,
			At:       d.item.At,
			Photo:    d.item.Photo,
			Artifact: d.item.Artifact,
			Topic:    d.topic,
			Strong:   d.strong,
		}
	}
	o, why := minutesalgo.BuildOverview(toExtAnswer(a), pp, dd, lineAt, photoAt, artifactAt, title)
	return fromExtOverview(o), why
}

// ---- wire card types <-> minutesalgo card value mapping ----

func toExtOverview(o *MinutesOverview) *minutesalgo.Overview {
	if o == nil {
		return nil
	}
	eo := &minutesalgo.Overview{Headline: o.Headline}
	for _, c := range o.Conclusions {
		eo.Conclusions = append(eo.Conclusions, minutesalgo.CardConclusion{
			Text: c.Text, Strong: c.Strong, At: c.At, Photo: c.Photo, Artifact: c.Artifact,
		})
	}
	for _, g := range o.Groups {
		eg := minutesalgo.CardGroup{Title: g.Title}
		for _, t := range g.Topics {
			et := minutesalgo.CardTopic{Title: t.Title, Icon: t.Icon}
			for _, b := range t.Bullets {
				et.Bullets = append(et.Bullets, minutesalgo.CardBullet{
					Text: b.Text, Strong: b.Strong, At: b.At, Photo: b.Photo, Artifact: b.Artifact, Who: b.Who, Decision: b.Decision,
				})
			}
			eg.Topics = append(eg.Topics, et)
		}
		eo.Groups = append(eo.Groups, eg)
	}
	return eo
}

func fromExtOverview(o *minutesalgo.Overview) *MinutesOverview {
	if o == nil {
		return nil
	}
	wo := &MinutesOverview{Headline: o.Headline}
	for _, c := range o.Conclusions {
		wo.Conclusions = append(wo.Conclusions, MinutesConclusion{
			Text: c.Text, Strong: c.Strong, At: c.At, Photo: c.Photo, Artifact: c.Artifact,
		})
	}
	for _, g := range o.Groups {
		wg := MinutesGroup{Title: g.Title}
		for _, t := range g.Topics {
			wt := MinutesTopic{Title: t.Title, Icon: t.Icon}
			for _, b := range t.Bullets {
				wt.Bullets = append(wt.Bullets, MinutesBullet{
					Text: b.Text, Strong: b.Strong, At: b.At, Photo: b.Photo, Artifact: b.Artifact, Who: b.Who, Decision: b.Decision,
				})
			}
			wg.Topics = append(wg.Topics, wt)
		}
		wo.Groups = append(wo.Groups, wg)
	}
	return wo
}
