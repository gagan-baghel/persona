package writers

import (
	"time"

	"github.com/nwverse/persona/server/extensions/recording/minutesalgo"
)

// A long meeting's minutes are its parts' notes merged by one more call. The
// coverage and tail algorithms moved to the recording extension's minutesalgo
// package (Wave B2-3b, Tracking #34719); this file keeps the writers' JSON/wire
// types and signatures as thin mapping delegates.

const (
	minutesCoverWindow     = minutesalgo.CoverWindow
	minutesPartTailSeconds = minutesalgo.PartTailSeconds
	minutesPartTailShare   = minutesalgo.PartTailShare
	minutesSameText        = minutesalgo.SameTextThreshold
)

// partAnswer is a part of a long meeting's transcript with its answer.
type partAnswer struct {
	lines []minutesLine
	ans   minutesAnswer
}

// lineTimes is when each line, photo and shared artifact of lines is, by its
// number. The maps live in the extension's pure Times value; this wrapper keeps
// the writers' citation model signatures.
type lineTimes struct{ t minutesalgo.Times }

func timesOf(lines []minutesLine) lineTimes {
	return lineTimes{t: minutesalgo.TimesOf(toExtLines(lines))}
}

// at is when what an item cites is, as buildMinutes resolves it (a photo, else a
// line, else an artifact).
func (t lineTimes) at(line modelLine, photo modelPhoto, artifact modelArtifact) (float64, bool) {
	return t.t.At(int(line), int(photo), artifact.n)
}

// cited is when each item of a cites something of t, debates included; latest is
// the last of them (-1 none).
func (t lineTimes) cited(a minutesAnswer) (times []float64, latest float64) {
	return t.t.Cited(toExtAnswer(a))
}

// partTail is the lines of a part after the last one its answer cites.
func partTail(lines []minutesLine, a minutesAnswer) []minutesLine {
	return fromExtLines(minutesalgo.PartTail(toExtLines(lines), toExtAnswer(a)))
}

// coverGap is a stretch of the meeting the merged answer left out and coverParts
// kept the parts' items of.
type coverGap struct {
	from, to float64 // seconds from the start: the first and last item kept
	items    int
}

func toExtGap(g coverGap) minutesalgo.Gap {
	return minutesalgo.Gap{From: g.from, To: g.to, Items: g.items}
}

func fromExtGaps(gaps []minutesalgo.Gap) []coverGap {
	if gaps == nil {
		return nil
	}
	out := make([]coverGap, len(gaps))
	for i, g := range gaps {
		out[i] = coverGap{from: g.From, to: g.To, items: g.Items}
	}
	return out
}

// coverParts adds to merged the parts' own items in the bare stretches, with the
// lines they cite added to read. The algorithm is minutesalgo.CoverParts.
func coverParts(merged minutesAnswer, read []minutesLine, parts []partAnswer) (minutesAnswer, []minutesLine, []coverGap) {
	ep := make([]minutesalgo.Part, len(parts))
	for i, p := range parts {
		ep[i] = minutesalgo.Part{Lines: toExtLines(p.lines), Answer: toExtAnswer(p.ans)}
	}
	out, outRead, gaps := minutesalgo.CoverParts(toExtAnswer(merged), toExtLines(read), ep)
	return fromExtAnswer(out), fromExtLines(outRead), fromExtGaps(gaps)
}

// joinParts is the parts' answers as one for the fallback when the merge is unusable.
func joinParts(parts []partAnswer) (minutesAnswer, []minutesLine) {
	ep := make([]minutesalgo.Part, len(parts))
	for i, p := range parts {
		ep[i] = minutesalgo.Part{Lines: toExtLines(p.lines), Answer: toExtAnswer(p.ans)}
	}
	a, read := minutesalgo.JoinParts(ep)
	return fromExtAnswer(a), fromExtLines(read)
}

func coverSlot(sec float64) int { return minutesalgo.CoverSlot(sec) }

// gapsText is gaps for the log: "HH:MM–HH:MM (n items)" each, in the user's zone.
func gapsText(gaps []coverGap, start time.Time, zone *time.Location) string {
	eg := make([]minutesalgo.Gap, len(gaps))
	for i, g := range gaps {
		eg[i] = toExtGap(g)
	}
	return minutesalgo.GapsText(eg, start, zone)
}

// sameText is the Dice bigram wording similarity, with the figures guard.
func sameText(a, b string) float64 { return minutesalgo.SameText(a, b) }

// figuresOf is the runs of digits in s, in order.
func figuresOf(s string) []string { return minutesalgo.FiguresOf(s) }

// spreadN spreads n of s evenly over it, first and last included.
func spreadN[T any](s []T, n int) []T { return minutesalgo.SpreadN(s, n) }

// ---- writers <-> minutesalgo strong value mapping ----

func toExtLines(lines []minutesLine) []minutesalgo.Line {
	if lines == nil {
		return nil
	}
	out := make([]minutesalgo.Line, len(lines))
	for i, l := range lines {
		out[i] = toExtLine(l)
	}
	return out
}

func toExtLine(l minutesLine) minutesalgo.Line {
	return minutesalgo.Line{
		N:                l.N,
		Photo:            l.Photo,
		Artifact:         l.Artifact,
		At:               l.At,
		End:              l.End,
		Text:             l.Text,
		Speaker:          string(l.Speaker),
		Unsure:           l.Unsure,
		Persona:          l.Persona,
		UnreliableTiming: l.UnreliableTiming,
	}
}

func fromExtLines(lines []minutesalgo.Line) []minutesLine {
	if lines == nil {
		return nil
	}
	out := make([]minutesLine, len(lines))
	for i, l := range lines {
		out[i] = minutesLine{
			N:                l.N,
			Photo:            l.Photo,
			Artifact:         l.Artifact,
			At:               l.At,
			End:              l.End,
			Text:             l.Text,
			Speaker:          SpeakerID(l.Speaker),
			Unsure:           l.Unsure,
			Persona:          l.Persona,
			UnreliableTiming: l.UnreliableTiming,
		}
	}
	return out
}

func toExtCitation(line modelLine, photo modelPhoto, artifact modelArtifact) minutesalgo.Citation {
	return minutesalgo.Citation{Line: int(line), Photo: int(photo), Artifact: artifact.n}
}

func toExtAnswer(a minutesAnswer) minutesalgo.Answer {
	return minutesalgo.Answer{
		Title:       a.Title,
		Where:       a.Where,
		Attendees:   a.Attendees,
		Headline:    string(a.Headline),
		Conclusions: toExtConclusions(a.Conclusions),
		Topics:      toExtTopics(a.Topics),
		Points:      toExtPoints(a.Points),
		Decisions:   toExtItems(a.Decisions),
		Actions:     toExtActions(a.Actions),
		Open:        toExtItems(a.Open),
		Debates:     toExtDebates(a.Debates),
	}
}

func fromExtAnswer(a minutesalgo.Answer) minutesAnswer {
	return minutesAnswer{
		Title:       a.Title,
		Where:       a.Where,
		Attendees:   a.Attendees,
		Headline:    modelText(a.Headline),
		Conclusions: fromExtConclusions(a.Conclusions),
		Topics:      fromExtTopics(a.Topics),
		Points:      fromExtPoints(a.Points),
		Decisions:   fromExtItems(a.Decisions),
		Actions:     fromExtActions(a.Actions),
		Open:        fromExtItems(a.Open),
		Debates:     fromExtDebates(a.Debates),
	}
}

func toExtTopics(in answerTopics) []minutesalgo.Topic {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.Topic, len(in))
	for i, t := range in {
		out[i] = minutesalgo.Topic{
			Title:     string(t.Title),
			Group:     string(t.Group),
			Icon:      string(t.Icon),
			Points:    toExtPoints(t.Points),
			Decisions: toExtItems(t.Decisions),
		}
	}
	return out
}

func fromExtTopics(in []minutesalgo.Topic) answerTopics {
	if in == nil {
		return nil
	}
	out := make(answerTopics, len(in))
	for i, t := range in {
		out[i] = answerTopic{
			Title:     modelText(t.Title),
			Group:     modelText(t.Group),
			Icon:      modelText(t.Icon),
			Points:    fromExtPoints(t.Points),
			Decisions: fromExtItems(t.Decisions),
		}
	}
	return out
}

func toExtPoints(in []answerPoint) []minutesalgo.Point {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.Point, len(in))
	for i, x := range in {
		out[i] = minutesalgo.Point{
			Text:     x.Text,
			Who:      x.Who,
			Citation: toExtCitation(x.Line, x.Photo, x.Artifact),
		}
	}
	return out
}

func fromExtPoints(in []minutesalgo.Point) []answerPoint {
	if in == nil {
		return nil
	}
	out := make([]answerPoint, len(in))
	for i, x := range in {
		out[i] = answerPoint{
			Text:     x.Text,
			Who:      x.Who,
			Line:     modelLine(x.Line),
			Photo:    modelPhoto(x.Photo),
			Artifact: modelArtifact{n: x.Artifact},
		}
	}
	return out
}

func toExtItems(in []answerItem) []minutesalgo.Item {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.Item, len(in))
	for i, x := range in {
		out[i] = minutesalgo.Item{Text: x.Text, Citation: toExtCitation(x.Line, x.Photo, x.Artifact)}
	}
	return out
}

func fromExtItems(in []minutesalgo.Item) []answerItem {
	if in == nil {
		return nil
	}
	out := make([]answerItem, len(in))
	for i, x := range in {
		out[i] = answerItem{
			Text:     x.Text,
			Line:     modelLine(x.Line),
			Photo:    modelPhoto(x.Photo),
			Artifact: modelArtifact{n: x.Artifact},
		}
	}
	return out
}

func toExtActions(in []answerAction) []minutesalgo.Action {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.Action, len(in))
	for i, x := range in {
		out[i] = minutesalgo.Action{
			Who:      x.Who,
			What:     x.What,
			By:       x.By,
			DueDate:  x.DueDate,
			Citation: toExtCitation(x.Line, x.Photo, x.Artifact),
		}
	}
	return out
}

func fromExtActions(in []minutesalgo.Action) []answerAction {
	if in == nil {
		return nil
	}
	out := make([]answerAction, len(in))
	for i, x := range in {
		out[i] = answerAction{
			Who:      x.Who,
			What:     x.What,
			By:       x.By,
			DueDate:  x.DueDate,
			Line:     modelLine(x.Line),
			Photo:    modelPhoto(x.Photo),
			Artifact: modelArtifact{n: x.Artifact},
		}
	}
	return out
}

func toExtConclusions(in modelList[answerConclusion]) []minutesalgo.Conclusion {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.Conclusion, len(in))
	for i, c := range in {
		out[i] = minutesalgo.Conclusion{Text: string(c.Text), Citation: toExtCitation(c.Line, c.Photo, c.Artifact)}
	}
	return out
}

func fromExtConclusions(in []minutesalgo.Conclusion) modelList[answerConclusion] {
	if in == nil {
		return nil
	}
	out := make(modelList[answerConclusion], len(in))
	for i, c := range in {
		out[i] = answerConclusion{
			Text:     modelText(c.Text),
			Line:     modelLine(c.Line),
			Photo:    modelPhoto(c.Photo),
			Artifact: modelArtifact{n: c.Artifact},
		}
	}
	return out
}

func toExtDebates(in modelList[answerDebate]) []minutesalgo.Debate {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.Debate, len(in))
	for i, d := range in {
		ed := minutesalgo.Debate{
			Question:  string(d.Question),
			Topic:     string(d.Topic),
			Status:    minutesalgo.DebateStatus(d.Status),
			Positions: toExtDebatePositions(d.Positions),
		}
		if o := d.Outcome.val; o != nil {
			ed.Outcome = &minutesalgo.DebateOutcome{Text: string(o.Text), Line: int(o.Line)}
		}
		out[i] = ed
	}
	return out
}

func toExtDebatePositions(in modelList[answerDebatePosition]) []minutesalgo.DebatePosition {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.DebatePosition, len(in))
	for i, p := range in {
		ep := minutesalgo.DebatePosition{
			Stance: string(p.Stance),
			Line:   int(p.Line),
			Who:    string(p.Who),
			Holder: string(p.Holder),
		}
		if p.Also != nil {
			ep.Also = make([]minutesalgo.DebateAlso, len(p.Also))
			for j, a := range p.Also {
				ep.Also[j] = minutesalgo.DebateAlso{Line: int(a.Line), Holder: string(a.Holder)}
			}
		}
		out[i] = ep
	}
	return out
}

func fromExtDebates(in []minutesalgo.Debate) modelList[answerDebate] {
	if in == nil {
		return nil
	}
	out := make(modelList[answerDebate], len(in))
	for i, d := range in {
		wd := answerDebate{
			Question:  modelText(d.Question),
			Topic:     modelText(d.Topic),
			Status:    modelText(d.Status),
			Positions: fromExtDebatePositions(d.Positions),
		}
		if d.Outcome != nil {
			wd.Outcome = modelDebateOutcome{val: &answerDebateOutcome{Text: modelText(d.Outcome.Text), Line: modelLine(d.Outcome.Line)}}
		}
		out[i] = wd
	}
	return out
}

func fromExtDebatePositions(in []minutesalgo.DebatePosition) modelList[answerDebatePosition] {
	if in == nil {
		return nil
	}
	out := make(modelList[answerDebatePosition], len(in))
	for i, p := range in {
		wp := answerDebatePosition{
			Stance: modelText(p.Stance),
			Line:   modelLine(p.Line),
			Who:    modelText(p.Who),
			Holder: modelText(p.Holder),
		}
		if p.Also != nil {
			wp.Also = make(modelList[answerDebateAlso], len(p.Also))
			for j, a := range p.Also {
				wp.Also[j] = answerDebateAlso{Line: modelLine(a.Line), Holder: modelText(a.Holder)}
			}
		}
		out[i] = wp
	}
	return out
}
