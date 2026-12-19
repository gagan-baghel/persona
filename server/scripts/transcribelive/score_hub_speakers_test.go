package main

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

// hubDetailJSON is a recording's detail with the hub's labels on segs and its speaker timeline.
func hubDetailJSON(t *testing.T, segs []map[string]any, people []map[string]any, spans [][3]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"detail": map[string]any{
		"meta":     map[string]any{"duration": 60.0},
		"segments": segs,
		"speakers": map[string]any{"state": "ready", "quality": "ok", "people": people, "spans": spans, "covered": [][2]float64{{0, 50}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Each hub speaker is named after the voice that speaks most in its turns; each final sentence is then right, wrong,
// unsure or unlabelled by the hub's own label.
func TestScoreHubSpeakers(t *testing.T) {
	script := []line{
		{Voice: "A", Lang: "zh", Text: "我们先看第一个议题的进度", Start: 0, End: 10},
		{Voice: "A", Lang: "zh", Text: "测试环境下周一之前要准备好", Start: 10, End: 25},
		{Voice: "B", Lang: "zh", Text: "我这边的接口已经全部联调完了", Start: 30, End: 45},
		{Voice: "B", Lang: "zh", Text: "文档还差最后两个章节没有写", Start: 45, End: 55},
		{Voice: "B", Lang: "zh", Text: "周三之前可以全部交给你们看", Start: 55, End: 60},
	}
	var final []hubSentence
	labels := []struct {
		speaker string
		unsure  bool
	}{{"s1", false}, {"s1", true}, {"s2", false}, {"s1", false}, {"", false}}
	var segs []map[string]any
	for i, l := range script {
		final = append(final, hubSentence{Start: l.Start, End: l.End, Text: l.Text})
		segs = append(segs, map[string]any{"start": l.Start, "end": l.End, "text": l.Text, "source": "hub",
			"speaker": labels[i].speaker, "speaker_unsure": labels[i].unsure})
	}
	detail := hubDetailJSON(t, segs, []map[string]any{{"id": "s1"}, {"id": "s2"}, {"id": "s3", "minor": true}},
		[][3]any{{0, 25, "s1"}, {30, 45, "s2"}, {45, 55, "s1"}, {26, 27, "s3"}})
	r, err := scoreHubSpeakers(script, final, detail)
	if err != nil || r == nil {
		t.Fatalf("score: %+v %v", r, err)
	}
	if r.State != "ready" || r.Quality != "ok" || r.CoveredSeconds != 50 || r.Duration != 60 || r.Speakers != 2 || r.Voices != 2 ||
		len(r.MergedVoices) != 0 || r.Names["s1"] != "A" || r.Names["s2"] != "B" {
		t.Fatalf("report %+v", r)
	}
	s := r.All
	if s.N != 5 || !near(s.Right, 0.4) || !near(s.Wrong, 0.2) || !near(s.Unsure, 0.2) || !near(s.Unlabelled, 0.2) {
		t.Fatalf("shares %+v", s)
	}
	if r.Substantive.N != 5 {
		t.Fatalf("substantive %+v", r.Substantive)
	}
	if line := speakersResult(r); !strings.Contains(line, "right 40.0% wrong 20.0% unsure or unlabelled 40.0% (n 5), 2 hub speaker(s) for 2 voice(s), 0 merged") {
		t.Fatalf("result %q", line)
	}
}

// A voice that says over a minute and names no hub speaker is merged into another; a recording without speakers
// scores nothing.
func TestScoreHubSpeakersMerged(t *testing.T) {
	script := []line{
		{Voice: "A", Lang: "en", Text: "Let us start with the release plan", Start: 0, End: 80},
		{Voice: "B", Lang: "en", Text: "The migration is ready for review", Start: 80, End: 150},
	}
	final := []hubSentence{{Start: 0, End: 80, Text: script[0].Text}, {Start: 80, End: 150, Text: script[1].Text}}
	segs := []map[string]any{
		{"start": 0, "end": 80, "text": script[0].Text, "source": "hub", "speaker": "s1"},
		{"start": 80, "end": 150, "text": script[1].Text, "source": "hub", "speaker": "s1"},
	}
	r, err := scoreHubSpeakers(script, final, hubDetailJSON(t, segs, []map[string]any{{"id": "s1"}}, [][3]any{{0, 150, "s1"}}))
	if err != nil || r == nil || !slices.Equal(r.MergedVoices, []string{"B"}) || r.Speakers != 1 || !near(r.All.Right, 0.5) || !near(r.All.Wrong, 0.5) {
		t.Fatalf("report %+v (%v)", r, err)
	}
	none, _ := json.Marshal(map[string]any{"detail": map[string]any{"segments": segs}})
	if r, err := scoreHubSpeakers(script, final, none); r != nil || err != nil {
		t.Fatalf("no speakers: %+v %v", r, err)
	}
	if line := speakersResult(nil); line != "; speakers: none" {
		t.Fatalf("result %q", line)
	}
}
