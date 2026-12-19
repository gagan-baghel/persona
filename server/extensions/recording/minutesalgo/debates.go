package minutesalgo

import (
	"cmp"
	"slices"
	"strings"
)

// Debate build/merge/render limits, copied verbatim from the writers'
// minutes_debates.go so the rule has one home.
const (
	DebatesMax      = 6   // disagreements kept per meeting
	DebatePosMin    = 2   // fewer valid positions drops the disagreement
	DebatePosMax    = 4   // positions kept per disagreement
	DebateAlsoMax   = 2   // supporting lines kept per position (#17674)
	DebateQRunes    = 200 // question at most, as conclusions
	DebateTextRunes = 400 // stance/outcome text at most (writers minutesTextRunes)
	DebateNoteRunes = 160 // merge-note text at most (writers minutesNoteRunes)
)

// ParseModelHolder reads a model-written speaker number ("S2", "S1?", "s3") as a
// lowercase canonical id ("s2", "s1", "s3"), or "" for anything else. It is a
// verbatim move of writers.parseModelHolder.
func ParseModelHolder(raw string) SpeakerID {
	s := strings.TrimSpace(raw)
	s = strings.TrimSpace(strings.TrimSuffix(s, "?"))
	if len(s) < 2 || len(s) > 10 {
		return ""
	}
	if s[0] != 'S' && s[0] != 's' {
		return ""
	}
	if s[1] < '1' || s[1] > '9' {
		return ""
	}
	for i := 2; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return ""
		}
	}
	return SpeakerID("s" + s[1:])
}

// FormatPromptSpeaker renders a canonical speaker id ("s2") as the uppercase
// label shown to the minutes model ("S2" or "S2?"), or "" when absent.
func FormatPromptSpeaker(id string, unsure bool) string {
	if id == "" {
		return ""
	}
	tag := strings.ToUpper(id)
	if unsure {
		return tag + "?"
	}
	return tag
}

// BuildDebates checks the model's disagreements against lineByN (transcript
// lines read, never photos), links settled outcomes to kept decisions citing
// the same transcript line, checks who with named, sets each debate's At to its
// earliest position's At, sorts by At, and caps at DebatesMax (and
// DebatePosMax positions each).
//
// decisionLines is the ordered cited transcript line of each kept decision
// (index = the decision index, so outcome.Decision links line to position).
// When storeSpan is true each position keeps its cited line's span and
// unreliable-timing flag; when numbered is true holder and up to
// DebateAlsoMax supporting lines are verified and stored. It is a verbatim move
// of writers.buildDebates; the caller supplies the name resolver and the
// strong line/answer shapes.
func BuildDebates(raw []Debate, lineByN map[int]Line, decisionLines []int, named func(string) string, storeSpan, numbered bool) []StoredDebate {
	if len(raw) == 0 {
		return nil
	}
	decisionByLine := map[int]int{}
	for i, dl := range decisionLines {
		if dl > 0 {
			if _, exists := decisionByLine[dl]; !exists {
				decisionByLine[dl] = i
			}
		}
	}
	seenQ := map[string]bool{}
	var out []StoredDebate
	for _, d := range raw {
		q := CardLine(d.Question, DebateQRunes)
		if q == "" {
			continue
		}
		qKey := strings.ToLower(q)
		if seenQ[qKey] {
			continue
		}
		seenStance := map[string]bool{}
		var positions []StoredPosition
		for _, pos := range d.Positions {
			if len(positions) == DebatePosMax {
				break
			}
			stance := CardLine(pos.Stance, DebateTextRunes)
			if stance == "" || seenStance[stance] {
				continue
			}
			ml, ok := lineByN[pos.Line]
			if !ok {
				continue
			}
			seenStance[stance] = true
			mp := StoredPosition{
				Stance: stance,
				At:     ml.At,
				Who:    named(pos.Who),
			}
			if storeSpan {
				end := ml.End
				if end < ml.At {
					end = ml.At
				}
				sp := Span{ml.At, end}
				mp.Span = &sp
				mp.Est = ml.UnreliableTiming
			}
			if numbered {
				mp.SaidBy = ParseModelHolder(pos.Holder)
				seenLines := map[int]bool{pos.Line: true}
				for _, al := range pos.Also {
					if len(mp.Also) == DebateAlsoMax {
						break
					}
					aln := al.Line
					if seenLines[aln] {
						continue
					}
					aml, ok := lineByN[aln]
					if !ok {
						continue
					}
					seenLines[aln] = true
					entry := StoredAlso{
						At:     aml.At,
						SaidBy: ParseModelHolder(al.Holder),
					}
					if storeSpan {
						aEnd := aml.End
						if aEnd < aml.At {
							aEnd = aml.At
						}
						sp := Span{aml.At, aEnd}
						entry.Span = &sp
						entry.Est = aml.UnreliableTiming
					}
					mp.Also = append(mp.Also, entry)
				}
			}
			positions = append(positions, mp)
		}
		if len(positions) < DebatePosMin {
			continue
		}
		SortPositionsByAt(positions)
		status := DebateOpen
		if strings.EqualFold(strings.TrimSpace(StripMarks(string(d.Status))), string(DebateSettled)) {
			status = DebateSettled
		}
		var outcome *StoredOutcome
		if status == DebateSettled {
			if o := d.Outcome; o != nil {
				text := CardLine(o.Text, DebateTextRunes)
				outLine := o.Line
				if oml, ok := lineByN[outLine]; ok && text != "" {
					outcome = &StoredOutcome{Text: text, At: oml.At}
					if idx, ok := decisionByLine[outLine]; ok {
						i := idx
						outcome.Decision = &i
					}
				}
			}
			if outcome == nil {
				status = DebateOpen
			}
		}
		seenQ[qKey] = true
		out = append(out, StoredDebate{
			Question:  q,
			Topic:     CardLine(d.Topic, TopicRunes),
			Status:    status,
			At:        positions[0].At,
			Positions: positions,
			Outcome:   outcome,
		})
	}
	if len(out) == 0 {
		return nil
	}
	SortDebatesByAt(out)
	return FirstN(out, DebatesMax)
}

// SortPositionsByAt stable-sorts positions by their time.
func SortPositionsByAt(positions []StoredPosition) {
	slices.SortStableFunc(positions, func(x, y StoredPosition) int { return cmp.Compare(x.At, y.At) })
}

// SortDebatesByAt stable-sorts debates by their earliest position time.
func SortDebatesByAt(debates []StoredDebate) {
	slices.SortStableFunc(debates, func(x, y StoredDebate) int { return cmp.Compare(x.At, y.At) })
}

// DebateNotesForMerge extracts a chunk's disagreements for the merging call,
// keeping only transcript lines present in lines (never photos), ordered by
// earliest position and capped to limit. A single-position candidate is kept so
// the merging call can pair it with the opposing side from another part; final
// verification in BuildDebates still requires at least two positions. It is a
// verbatim move of writers.debateNotesForMerge.
func DebateNotesForMerge(a Answer, lines map[int]int, lineByN map[int]Line, limit int) []MergeDebate {
	if len(a.Debates) == 0 || limit <= 0 {
		return nil
	}
	type placedDebate struct {
		debate MergeDebate
		at     int
	}
	var list []placedDebate
	for _, d := range a.Debates {
		q := oneLine(StripMarks(d.Question), DebateNoteRunes)
		if q == "" {
			continue
		}
		var positions []MergeDebatePosition
		earliest := -1
		for _, pos := range d.Positions {
			if len(positions) == DebatePosMax {
				break
			}
			stance := oneLine(StripMarks(pos.Stance), DebateNoteRunes)
			if stance == "" {
				continue
			}
			at, ok := lines[pos.Line]
			if !ok {
				continue
			}
			if earliest < 0 || at < earliest {
				earliest = at
			}
			ml := lineByN[pos.Line]
			var also []MergeDebateAlso
			if len(pos.Also) > 0 {
				seenLines := map[int]bool{pos.Line: true}
				for _, al := range pos.Also {
					if len(also) == DebateAlsoMax {
						break
					}
					aln := al.Line
					if seenLines[aln] {
						continue
					}
					if _, ok := lines[aln]; !ok {
						continue
					}
					seenLines[aln] = true
					aml := lineByN[aln]
					also = append(also, MergeDebateAlso{
						Line:    aln,
						Speaker: FormatPromptSpeaker(aml.Speaker, aml.Unsure),
						Holder:  strings.ToUpper(string(ParseModelHolder(al.Holder))),
					})
				}
			}
			positions = append(positions, MergeDebatePosition{
				Line:    pos.Line,
				Stance:  stance,
				Who:     PlainLine(pos.Who),
				Speaker: FormatPromptSpeaker(ml.Speaker, ml.Unsure),
				Holder:  strings.ToUpper(string(ParseModelHolder(pos.Holder))),
				Also:    also,
			})
		}
		if len(positions) == 0 {
			continue
		}
		note := MergeDebate{
			Question:  q,
			Topic:     CardLine(d.Topic, TopicRunes),
			Positions: positions,
		}
		if strings.EqualFold(strings.TrimSpace(StripMarks(string(d.Status))), string(DebateSettled)) && d.Outcome != nil {
			outText := oneLine(StripMarks(d.Outcome.Text), DebateNoteRunes)
			if _, ok := lines[d.Outcome.Line]; ok && outText != "" {
				note.Settled = true
				note.OutcomeText = outText
				note.OutcomeLine = d.Outcome.Line
			}
		}
		list = append(list, placedDebate{debate: note, at: earliest})
	}
	if len(list) == 0 {
		return nil
	}
	slices.SortStableFunc(list, func(x, y placedDebate) int { return cmp.Compare(x.at, y.at) })
	var out []MergeDebate
	for _, x := range FirstN(list, limit) {
		out = append(out, x.debate)
	}
	return out
}

// ClearDebateAttribution clears computed timeline attribution (Over, Speaker,
// SpeakerUnsure) while keeping span, est, saidBy and also so a later speaker
// timeline can still attribute positions without a model call.
func ClearDebateAttribution(list []StoredDebate) {
	for di := range list {
		for pi := range list[di].Positions {
			p := &list[di].Positions[pi]
			p.Over = nil
			p.Speaker = ""
			p.SpeakerUnsure = false
			for ai := range p.Also {
				p.Also[ai].Over = nil
				p.Also[ai].Speaker = ""
				p.Also[ai].SpeakerUnsure = false
			}
		}
	}
}

// ClearDebateSpeakerData removes all speaker attribution fields from every
// debate position once speakers are cleared.
func ClearDebateSpeakerData(list []StoredDebate) {
	for di := range list {
		for pi := range list[di].Positions {
			p := &list[di].Positions[pi]
			p.Span = nil
			p.Est = false
			p.Over = nil
			p.SaidBy = ""
			p.Speaker = ""
			p.SpeakerUnsure = false
			p.Also = nil
		}
	}
}

// RemapDebateDecisions updates each settled debate's Outcome.Decision index
// after photo-citing decisions leave (dropPhotos): remap[old] is the new index,
// or -1 if that decision was removed.
func RemapDebateDecisions(list []StoredDebate, remap []int) {
	for i := range list {
		o := list[i].Outcome
		if o == nil || o.Decision == nil {
			continue
		}
		old := *o.Decision
		if old < 0 || old >= len(remap) || remap[old] < 0 {
			o.Decision = nil
		} else {
			n := remap[old]
			o.Decision = &n
		}
	}
}

// RenderDebatesMarkdown writes the Disagreements section of minutes.md into b,
// or nothing when list is empty (keeping minutes without disagreements byte for
// byte unchanged). It renders the same structure for both the legacy and
// overview layouts; the layout difference is carried by Esc and Who.
func RenderDebatesMarkdown(b *strings.Builder, list []StoredDebate, opts DebateRenderOptions) {
	if len(list) == 0 {
		return
	}
	b.WriteString("\n## " + opts.Labels.Heading + "\n")
	for _, d := range list {
		b.WriteString("\n### " + opts.Esc(d.Question))
		switch d.Status {
		case DebateOpen:
			b.WriteString(opts.Labels.StatusOpen)
		case DebateSettled:
			b.WriteString(opts.Labels.StatusSettled)
		}
		b.WriteByte('\n')
		for _, p := range d.Positions {
			b.WriteString("- " + opts.Clock(p.At) + opts.Esc(p.Stance))
			if opts.Who != nil {
				b.WriteString(opts.Who(p))
			}
			b.WriteByte('\n')
		}
		if d.Status == DebateSettled && d.Outcome != nil && d.Outcome.Text != "" {
			b.WriteString("- " + opts.Clock(d.Outcome.At) + opts.Labels.Outcome + opts.Esc(d.Outcome.Text) + "\n")
		}
	}
}
