package writers

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/extensions/recording/minutesalgo"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Disagreements in meeting minutes (#16728, docs/assistant/meeting-minutes.md "Disagreements (#16728)"):
// answerDebate decodes the model's debates leniently (reusing modelText, modelLine and modelList); the pure
// verification, merge-note, clearing, remapping and Markdown algorithms moved to the recording extension's
// minutesalgo package (Wave B2-3c, Tracking #34719). This file keeps the writers' JSON/wire types and the
// Core-coupled speaker attribution/debate display, and exposes the original signatures as thin mapping delegates.

const (
	minutesDebatesMax       = minutesalgo.DebatesMax
	minutesDebatePosMin     = minutesalgo.DebatePosMin
	minutesDebatePosMax     = minutesalgo.DebatePosMax
	minutesDebateAlsoMax    = minutesalgo.DebateAlsoMax
	minutesDebateQRunes     = minutesalgo.DebateQRunes
	minutesMergeDebateTotal = 24 // total debate notes budget across parts (separate from minutesMergeItems)
)

// answerDebateAlso is an additional transcript line where another person explicitly backs the same position (#17674).
type answerDebateAlso struct {
	Line   modelLine `json:"line"`
	Holder modelText `json:"holder"`
}

// answerDebatePosition is one side of a disagreement in the model's answer.
type answerDebatePosition struct {
	Stance modelText                   `json:"stance"`
	Line   modelLine                   `json:"line"`
	Who    modelText                   `json:"who"`
	Holder modelText                   `json:"holder"`
	Also   modelList[answerDebateAlso] `json:"also"`
}

// parseModelHolder reads a model-written speaker number ("S2", "S1?", "s3") as a lowercase hub SpeakerID ("s2", "s1",
// "s3"), or "" for anything else. The algorithm is minutesalgo.ParseModelHolder.
func parseModelHolder(raw string) SpeakerID {
	return SpeakerID(minutesalgo.ParseModelHolder(raw))
}

// formatPromptSpeaker renders a merged SpeakerID ("s2") as the uppercase label shown to the minutes model ("S2" or
// "S2?"), or "" when absent. The algorithm is minutesalgo.FormatPromptSpeaker.
func formatPromptSpeaker(id SpeakerID, unsure bool) string {
	return minutesalgo.FormatPromptSpeaker(string(id), unsure)
}

// answerDebateOutcome is how a settled disagreement ended in the model's answer.
type answerDebateOutcome struct {
	Text modelText `json:"text"`
	Line modelLine `json:"line"`
}

// modelDebateOutcome reads a debate's outcome leniently: a non-object value (string, number, array, null) becomes nil
// rather than failing the enclosing debate or answer.
type modelDebateOutcome struct {
	val *answerDebateOutcome
}

func (o *modelDebateOutcome) UnmarshalJSON(data []byte) error {
	o.val = nil
	b := bytes.TrimSpace(data)
	if len(b) == 0 || b[0] != '{' {
		return nil
	}
	var x answerDebateOutcome
	if json.Unmarshal(b, &x) == nil {
		o.val = &x
	}
	return nil
}

// answerDebate is a disagreement of the model's answer; malformed entries are dropped by modelList.
type answerDebate struct {
	Question  modelText                       `json:"question"`
	Topic     modelText                       `json:"topic"`
	Status    modelText                       `json:"status"`
	Positions modelList[answerDebatePosition] `json:"positions"`
	Outcome   modelDebateOutcome              `json:"outcome"`
}

// buildDebates checks the model's disagreements against lineByN (transcript lines read, never photos), links settled
// outcomes to kept decisions citing the same transcript line, checks who with named, sets each debate's At to its
// earliest position's At, sorts by At, and caps at minutesDebatesMax (and minutesDebatePosMax positions each).
// The algorithm is minutesalgo.BuildDebates; this maps the writers' types onto the extension value shapes.
func buildDebates(raw []answerDebate, lineByN map[int]minutesLine, decisions []placed[MinutesItem], named func(string) string, storeSpan, numbered bool) []MinutesDebate {
	extLines := make(map[int]minutesalgo.Line, len(lineByN))
	for n, l := range lineByN {
		extLines[n] = toExtLine(l)
	}
	decisionLines := make([]int, len(decisions))
	for i, d := range decisions {
		decisionLines[i] = d.line
	}
	extRaw := toExtDebates(modelList[answerDebate](raw))
	out := minutesalgo.BuildDebates(extRaw, extLines, decisionLines, named, storeSpan, numbered)
	return fromExtStoredDebates(out)
}

// debateNotesForMerge extracts a chunk's disagreements for the merging call, keeping only transcript lines present in
// lines (never photos), ordered by earliest position and capped to limit. The algorithm is
// minutesalgo.DebateNotesForMerge.
func debateNotesForMerge(a minutesAnswer, lines map[int]int, lineByN map[int]minutesLine, limit int) []prompts.KBMinutesDebate {
	extLines := make(map[int]minutesalgo.Line, len(lineByN))
	for n, l := range lineByN {
		extLines[n] = toExtLine(l)
	}
	out := minutesalgo.DebateNotesForMerge(toExtAnswer(a), lines, extLines, limit)
	return fromExtMergeDebates(out)
}

// minutesDebateOptions builds the reused disagreement-section render options for the pure minutes Markdown renderer:
// the translated labels and the Core speaker-who suffix stay here, while the structure and wording assembly are
// minutesalgo.RenderDebatesMarkdown. The clock and layout escape are the minutes renderer's own.
func minutesDebateOptions(l i18n.Lang, clock func(float64) string, esc func(string) string, debateWho func(MinutesDebatePosition, i18n.Lang, func(string) string) string) minutesalgo.DebateRenderOptions {
	return minutesalgo.DebateRenderOptions{
		Labels: minutesalgo.DebateLabels{
			Heading:       i18n.T(l, "kb-minutes.debates"),
			StatusOpen:    i18n.T(l, "kb-minutes.debate_status", i18n.Args{"status": i18n.T(l, "kb-minutes.debate_open")}),
			StatusSettled: i18n.T(l, "kb-minutes.debate_status", i18n.Args{"status": i18n.T(l, "kb-minutes.debate_settled")}),
			Outcome:       i18n.T(l, "kb-minutes.debate_outcome"),
		},
		Clock: clock,
		Esc:   esc,
		Who: func(p minutesalgo.StoredPosition) string {
			wp := fromExtStoredPosition(p)
			if debateWho != nil {
				return debateWho(wp, l, esc)
			}
			if wp.Who != "" {
				return i18n.T(l, "kb-minutes.who", i18n.Args{"who": esc(wp.Who)})
			}
			return ""
		},
	}
}

// clearDebateAttribution clears computed timeline attribution (over, speaker, speaker_unsure) while keeping span, est,
// said_by and also so a later speaker timeline can still attribute positions without a model call. The algorithm is
// minutesalgo.ClearDebateAttribution.
func clearDebateAttribution(m *Minutes) {
	if m == nil {
		return
	}
	ext := toExtStoredDebates(m.Debates)
	minutesalgo.ClearDebateAttribution(ext)
	m.Debates = fromExtStoredDebates(ext)
}

// clearDebateSpeakerData removes all speaker attribution fields from m's debate positions once speakers are cleared.
// The algorithm is minutesalgo.ClearDebateSpeakerData.
func clearDebateSpeakerData(m *Minutes) {
	if m == nil {
		return
	}
	ext := toExtStoredDebates(m.Debates)
	minutesalgo.ClearDebateSpeakerData(ext)
	m.Debates = fromExtStoredDebates(ext)
}

// attributeDebates computes speaker attribution on every disagreement position in m under the store lock. This stays
// in the writers because it calls the Core speaker domain service.
func (e *engine) attributeDebates(m *Minutes, speakers *MeetingSpeakers, turns *SpeakerTurnsFile, timing TranscriptTiming, trimmed bool) {
	if m == nil || len(m.Debates) == 0 {
		return
	}
	if speakers != nil && speakers.State == SpeakerStateCleared {
		clearDebateSpeakerData(m)
		return
	}
	if speakers == nil || speakers.State != SpeakerStateReady {
		clearDebateAttribution(m)
		return
	}
	in := recordingwire.SpeakerDebatesAttrInput{
		Debates:  m.Debates,
		Speakers: *speakers,
		Timing:   timing,
		Trimmed:  trimmed,
	}
	if !trimmed {
		if turns == nil {
			in.Trimmed = true
		} else {
			in.Turns = turns.Turns
			in.Covered = turns.Covered
		}
	}
	out, err := e.Store.core.AttributeDebateSpeakers(in)
	if err != nil {
		e.logf("minutes: attribute debate speakers: %v", err)
		return
	}
	m.Debates = out.Debates
}

// debateWhoFunc returns the Markdown speaker-suffix formatter for disagreement positions when speakers is ready, or nil
// otherwise (leaving no-timeline Markdown byte-for-byte unchanged). It stays in the writers because it resolves through
// the Core speaker display service.
func (e *engine) debateWhoFunc(speakers *MeetingSpeakers) func(MinutesDebatePosition, i18n.Lang, func(string) string) string {
	if speakers == nil || speakers.State != SpeakerStateReady {
		return nil
	}
	return func(p MinutesDebatePosition, l i18n.Lang, esc func(string) string) string {
		labels := e.Store.core.ResolveDebateDisplays(recordingwire.SpeakerDisplayInput{
			Speakers: speakers,
			Position: p,
		})
		if len(labels) == 0 {
			return ""
		}
		names := make([]string, 0, len(labels))
		for _, lb := range labels {
			switch lb.Kind {
			case recordingwire.SpeakerDisplayName, recordingwire.SpeakerDisplayWho:
				if lb.Value != "" {
					names = append(names, esc(lb.Value))
				}
			case recordingwire.SpeakerDisplayNumbered:
				if lb.Number > 0 {
					names = append(names, esc(i18n.T(l, "kb-minutes.speaker", i18n.Args{"n": lb.Number})))
				}
			}
		}
		if len(names) == 0 {
			return ""
		}
		return i18n.T(l, "kb-minutes.who", i18n.Args{"who": strings.Join(names, i18n.T(l, "kb-minutes.list_sep"))})
	}
}

// ---- writers stored-debate <-> minutesalgo strong value mapping ----

func toExtStoredDebates(in []MinutesDebate) []minutesalgo.StoredDebate {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.StoredDebate, len(in))
	for i, d := range in {
		out[i] = toExtStoredDebate(d)
	}
	return out
}

func toExtStoredDebate(d MinutesDebate) minutesalgo.StoredDebate {
	ed := minutesalgo.StoredDebate{
		Question:  d.Question,
		Topic:     d.Topic,
		Status:    minutesalgo.DebateStatus(d.Status),
		At:        d.At,
		Positions: toExtStoredPositions(d.Positions),
	}
	if d.Outcome != nil {
		ed.Outcome = &minutesalgo.StoredOutcome{Text: d.Outcome.Text, At: d.Outcome.At, Decision: d.Outcome.Decision}
	}
	return ed
}

func toExtStoredPositions(in []MinutesDebatePosition) []minutesalgo.StoredPosition {
	if in == nil {
		return nil
	}
	out := make([]minutesalgo.StoredPosition, len(in))
	for i, p := range in {
		out[i] = toExtStoredPosition(p)
	}
	return out
}

func toExtStoredPosition(p MinutesDebatePosition) minutesalgo.StoredPosition {
	ep := minutesalgo.StoredPosition{
		Stance:        p.Stance,
		At:            p.At,
		Est:           p.Est,
		SaidBy:        minutesalgo.SpeakerID(p.SaidBy),
		Speaker:       minutesalgo.SpeakerID(p.Speaker),
		SpeakerUnsure: p.SpeakerUnsure,
		Who:           p.Who,
		Over:          toExtOver(p.Over),
	}
	if p.Span != nil {
		sp := minutesalgo.Span(*p.Span)
		ep.Span = &sp
	}
	if p.Also != nil {
		ep.Also = make([]minutesalgo.StoredAlso, len(p.Also))
		for i, a := range p.Also {
			ea := minutesalgo.StoredAlso{
				At:            a.At,
				Est:           a.Est,
				SaidBy:        minutesalgo.SpeakerID(a.SaidBy),
				Speaker:       minutesalgo.SpeakerID(a.Speaker),
				SpeakerUnsure: a.SpeakerUnsure,
				Over:          toExtOver(a.Over),
			}
			if a.Span != nil {
				sp := minutesalgo.Span(*a.Span)
				ea.Span = &sp
			}
			ep.Also[i] = ea
		}
	}
	return ep
}

func toExtOver(in map[SpeakerID]float64) map[minutesalgo.SpeakerID]float64 {
	if in == nil {
		return nil
	}
	out := make(map[minutesalgo.SpeakerID]float64, len(in))
	for k, v := range in {
		out[minutesalgo.SpeakerID(k)] = v
	}
	return out
}

func fromExtStoredDebates(in []minutesalgo.StoredDebate) []MinutesDebate {
	if in == nil {
		return nil
	}
	out := make([]MinutesDebate, len(in))
	for i, d := range in {
		out[i] = fromExtStoredDebate(d)
	}
	return out
}

func fromExtStoredDebate(d minutesalgo.StoredDebate) MinutesDebate {
	wd := MinutesDebate{
		Question:  d.Question,
		Topic:     d.Topic,
		Status:    DebateStatus(d.Status),
		At:        d.At,
		Positions: fromExtStoredPositions(d.Positions),
	}
	if d.Outcome != nil {
		wd.Outcome = &MinutesDebateOutcome{Text: d.Outcome.Text, At: d.Outcome.At, Decision: d.Outcome.Decision}
	}
	return wd
}

func fromExtStoredPositions(in []minutesalgo.StoredPosition) []MinutesDebatePosition {
	if in == nil {
		return nil
	}
	out := make([]MinutesDebatePosition, len(in))
	for i, p := range in {
		out[i] = fromExtStoredPosition(p)
	}
	return out
}

func fromExtStoredPosition(p minutesalgo.StoredPosition) MinutesDebatePosition {
	wp := MinutesDebatePosition{
		Stance:        p.Stance,
		At:            p.At,
		Est:           p.Est,
		SaidBy:        SpeakerID(p.SaidBy),
		Speaker:       SpeakerID(p.Speaker),
		SpeakerUnsure: p.SpeakerUnsure,
		Who:           p.Who,
		Over:          fromExtOver(p.Over),
	}
	if p.Span != nil {
		sp := SpeakerSpan(*p.Span)
		wp.Span = &sp
	}
	if p.Also != nil {
		wp.Also = make([]MinutesDebateAlso, len(p.Also))
		for i, a := range p.Also {
			wa := MinutesDebateAlso{
				At:            a.At,
				Est:           a.Est,
				SaidBy:        SpeakerID(a.SaidBy),
				Speaker:       SpeakerID(a.Speaker),
				SpeakerUnsure: a.SpeakerUnsure,
				Over:          fromExtOver(a.Over),
			}
			if a.Span != nil {
				sp := SpeakerSpan(*a.Span)
				wa.Span = &sp
			}
			wp.Also[i] = wa
		}
	}
	return wp
}

func fromExtOver(in map[minutesalgo.SpeakerID]float64) map[SpeakerID]float64 {
	if in == nil {
		return nil
	}
	out := make(map[SpeakerID]float64, len(in))
	for k, v := range in {
		out[SpeakerID(k)] = v
	}
	return out
}

func fromExtMergeDebates(in []minutesalgo.MergeDebate) []prompts.KBMinutesDebate {
	if in == nil {
		return nil
	}
	out := make([]prompts.KBMinutesDebate, len(in))
	for i, d := range in {
		wd := prompts.KBMinutesDebate{
			Question:    d.Question,
			Topic:       d.Topic,
			Settled:     d.Settled,
			OutcomeText: d.OutcomeText,
			OutcomeLine: d.OutcomeLine,
		}
		if d.Positions != nil {
			wd.Positions = make([]prompts.KBMinutesDebatePosition, len(d.Positions))
			for j, p := range d.Positions {
				wp := prompts.KBMinutesDebatePosition{
					Line:    p.Line,
					Stance:  p.Stance,
					Who:     p.Who,
					Speaker: p.Speaker,
					Holder:  p.Holder,
				}
				if p.Also != nil {
					wp.Also = make([]prompts.KBMinutesDebateAlso, len(p.Also))
					for k, a := range p.Also {
						wp.Also[k] = prompts.KBMinutesDebateAlso{Line: a.Line, Speaker: a.Speaker, Holder: a.Holder}
					}
				}
				wd.Positions[j] = wp
			}
		}
		out[i] = wd
	}
	return out
}
