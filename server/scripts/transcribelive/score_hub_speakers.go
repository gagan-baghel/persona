package main

import (
	"encoding/json"
	"fmt"
	"sort"
)

// The hub's own speaker labels against the script (docs/operations/testing.md "Speakers from the final pass"): what
// the owner sees on each final transcript line, scored by #16726's rule. Each hub speaker is named after the script
// voice that speaks most inside its turns; each matched final sentence is then right (a sure label naming its voice),
// wrong (a sure label naming another), unsure (a label with speaker_unsure), unlabelled, or mixed (its script lines are
// more than one voice).

// mergedVoiceSec is how much a voice says, in seconds, before having no hub speaker of its own counts as merged.
const mergedVoiceSec = 60.0

// hubSpeakersReport is report.json's "speakers".
type hubSpeakersReport struct {
	State          string            `json:"state"`
	Quality        string            `json:"quality"`
	QualityWhy     string            `json:"quality_why,omitempty"`
	CoveredSeconds float64           `json:"covered_seconds"`
	Duration       float64           `json:"duration"`
	Speakers       int               `json:"speakers"`      // hub speakers neither minor nor merged
	Voices         int               `json:"voices"`        // script voices with at least labelMinorSec of speech
	MergedVoices   []string          `json:"merged_voices"` // voices over mergedVoiceSec that name no hub speaker
	Names          map[string]string `json:"names"`         // hub speaker -> the voice that speaks most in its turns
	All            labelShares       `json:"all"`
	Substantive    labelShares       `json:"substantive"`
}

// hubDetail is what the scoring reads of GET /api/v1/kb/recordings/{id}.
type hubDetail struct {
	Detail struct {
		Meta struct {
			Duration float64 `json:"duration"`
		} `json:"meta"`
		Segments []struct {
			Start         float64 `json:"start"`
			End           float64 `json:"end"`
			Text          string  `json:"text"`
			Source        string  `json:"source"`
			Speaker       string  `json:"speaker"`
			SpeakerUnsure bool    `json:"speaker_unsure"`
		} `json:"segments"`
		Speakers *struct {
			State      string `json:"state"`
			Quality    string `json:"quality"`
			QualityWhy string `json:"quality_why"`
			People     []struct {
				ID         string `json:"id"`
				MergedInto string `json:"merged_into"`
				Minor      bool   `json:"minor"`
			} `json:"people"`
			Spans   [][3]json.RawMessage `json:"spans"`
			Covered [][2]float64         `json:"covered"`
		} `json:"speakers"`
	} `json:"detail"`
}

// scoreHubSpeakers scores the speaker labels in detail (the recording as GET /api/v1/kb/recordings/{id} returned it)
// on the final sentences (hub_segments.json) matched to the script. Nil when the recording has no speakers.
func scoreHubSpeakers(script []line, final []hubSentence, detail []byte) (*hubSpeakersReport, error) {
	var d hubDetail
	if err := json.Unmarshal(detail, &d); err != nil {
		return nil, fmt.Errorf("detail.json: %w", err)
	}
	sp := d.Detail.Speakers
	if sp == nil {
		return nil, nil
	}
	r := &hubSpeakersReport{State: sp.State, Quality: sp.Quality, QualityWhy: sp.QualityWhy, Duration: d.Detail.Meta.Duration,
		Names: map[string]string{}, MergedVoices: []string{}}
	for _, c := range sp.Covered {
		r.CoveredSeconds += max(0, c[1]-c[0])
	}
	tl := buildSpeakerTimeline(script)
	// Each hub speaker's overlap with each voice, from its turns.
	over := map[string]map[string]float64{}
	for _, s := range sp.Spans {
		var from, to float64
		var id string
		if json.Unmarshal(s[0], &from) != nil || json.Unmarshal(s[1], &to) != nil || json.Unmarshal(s[2], &id) != nil {
			return nil, fmt.Errorf("detail.json: a span %s", s)
		}
		if over[id] == nil {
			over[id] = map[string]float64{}
		}
		for _, v := range tl.voices {
			for _, iv := range tl.byVoice[v] {
				if o := min(to, iv.end) - max(from, iv.start); o > 0 {
					over[id][v] += o
				}
			}
		}
	}
	for id, by := range over {
		best, bestO := "", 0.0
		for _, v := range tl.voices {
			if by[v] > bestO {
				best, bestO = v, by[v]
			}
		}
		if best != "" {
			r.Names[id] = best
		}
	}
	named := map[string]bool{}
	for _, p := range sp.People {
		if !p.Minor && p.MergedInto == "" {
			r.Speakers++
			if v, ok := r.Names[p.ID]; ok {
				named[v] = true
			}
		}
	}
	for _, v := range tl.voices {
		if tl.voiceTotal[v]+floatEps >= labelMinorSec {
			r.Voices++
		}
		if tl.voiceTotal[v] > mergedVoiceSec && !named[v] {
			r.MergedVoices = append(r.MergedVoices, v)
		}
	}
	sort.Strings(r.MergedVoices)

	type label struct {
		speaker string
		unsure  bool
	}
	labels := map[string]label{}
	key := func(start, end float64, text string) string { return fmt.Sprintf("%.3f|%.3f|%s", start, end, text) }
	for _, sg := range d.Detail.Segments {
		if sg.Source == "hub" {
			labels[key(sg.Start, sg.End, sg.Text)] = label{sg.Speaker, sg.SpeakerUnsure}
		}
	}
	var all, sub labelTally
	m := alignByText(script, final)
	for _, g := range m.Groups {
		if len(g.ScriptIdx) == 0 || len(g.HubIdx) == 0 {
			continue
		}
		truth := script[g.ScriptIdx[0]].Voice
		mixed := false
		for _, si := range g.ScriptIdx[1:] {
			mixed = mixed || script[si].Voice != truth
		}
		trueStart, trueEnd := script[g.ScriptIdx[0]].Start, script[g.ScriptIdx[len(g.ScriptIdx)-1]].End
		for _, hi := range g.HubIdx {
			h := final[hi]
			l := labels[key(h.Start, h.End, h.Text)]
			outcome := outcomeSure
			switch {
			case l.speaker == "":
				outcome = outcomeUnlabelled
			case l.unsure:
				outcome = outcomeUnsure
			}
			all.addOutcome(r.Names[l.speaker], outcome, truth, mixed)
			if isSubstantive(trueStart, trueEnd, h.Text) {
				sub.addOutcome(r.Names[l.speaker], outcome, truth, mixed)
			}
		}
	}
	r.All, r.Substantive = all.shares(), sub.shares()
	return r, nil
}

// speakersResult is the RESULT line's part for the hub's speakers.
func speakersResult(r *hubSpeakersReport) string {
	if r == nil {
		return "; speakers: none"
	}
	s := r.Substantive
	return fmt.Sprintf("; speakers %s/%s: substantive right %.1f%% wrong %.1f%% unsure or unlabelled %.1f%% (n %d), %d hub speaker(s) for %d voice(s), %d merged",
		r.State, r.Quality, 100*s.Right, 100*s.Wrong, 100*(s.Unsure+s.Unlabelled), s.N, r.Speakers, r.Voices, len(r.MergedVoices))
}
