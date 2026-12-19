package transcript

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func navigationTestItems() []proto.Item {
	return []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Hello world"},
		{ID: "u1#1", Seq: 1, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png", Lazy: true}},
		{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Reply one"},
		{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "> Comment 1\n> Selected text:\n> > quoted\n\nQuestion body"},
		{ID: "a2#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Working on it", Narration: true},
		{ID: "a2#1", Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "Second reply"},
		{ID: "sched", Seq: 6, Role: "user", Kind: proto.KindText, Text: "Scheduled", Source: &proto.MessageSource{Kind: proto.SourceScheduledTask}},
		{ID: "loop", Seq: 7, Role: "user", Kind: proto.KindText, Text: "/loop something"},
		{ID: "sup", Seq: 8, Role: "user", Kind: proto.KindText, Text: "Supervised", Source: &proto.MessageSource{Kind: proto.SourceSupervision}},
		{ID: "ask", Seq: 9, Role: "assistant", Kind: proto.KindToolUse, ToolName: "AskUserQuestion", ToolUseID: "call1", ToolInput: json.RawMessage(`{"question":"Pick"}`)},
		{ID: "answer", Seq: 10, Role: "user", Kind: proto.KindToolResult, ToolUseID: "call1", Text: "Accepted"},
		{ID: "pending", Seq: 11, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read", ToolUseID: "pending1", ToolInput: json.RawMessage(`{"path":"/tmp/x"}`)},
		{ID: "pending-out", Seq: 12, Role: "user", Kind: proto.KindToolResult, ToolUseID: "pending1", Text: "ok"},
		{ID: "wake", Seq: 13, Kind: proto.KindNotice, Wake: true, Text: "wake notice"},
		{ID: "u6#0", Seq: 14, Role: "user", Kind: proto.KindText, Text: "> Comment 2\n> File: a.go\n> > code\n\nFinal question"},
		{ID: "compact", Seq: 15, Role: "user", Kind: proto.KindText, Text: "compacted", Compact: &proto.Compact{}},
		{ID: "a3#0", Seq: 16, Role: "assistant", Kind: proto.KindText, Text: "Last answer"},
	}
}

func navigationTestRows(items []proto.Item) []logwire.NavigationRow {
	rows := make([]logwire.NavigationRow, 0, len(items))
	positions := map[int]int{}
	for _, it := range items {
		pos := positions[it.Seq]
		positions[it.Seq] = pos + 1
		rows = append(rows, NavigationRow(logwire.Item{Item: it, Complete: true, SourceBytes: 100}, pos))
	}
	return rows
}

func TestNavigationProjectionMatchesFullScan(t *testing.T) {
	items := navigationTestItems()
	rows := navigationTestRows(items)
	pending := []string{"pending1"}
	starred := []string{"a1#0", "wake"}
	for _, tc := range []struct {
		name       string
		metaOnly   bool
		highlights bool
	}{
		{"plain positions and excerpts", false, false},
		{"meta only", true, false},
		{"highlights meta only", true, true},
		{"highlights with excerpts", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := NavigationUserInputs(rows, "h1", tc.metaOnly, tc.highlights, pending, starred)
			var want proto.UserInputIndex
			switch {
			case tc.highlights:
				positions := UserInputPositionsWithHighlights(items, tc.metaOnly, pending, starred)
				if positions == nil {
					positions = []proto.UserInputPosition{}
				}
				want = proto.UserInputIndex{Total: len(positions), Inputs: positions, History: "h1"}
			case tc.metaOnly:
				var compact CompactInputIndex
				compact.Add(items)
				want = compact.Index("h1")
			default:
				positions := UserInputPositions(items)
				if positions == nil {
					positions = []proto.UserInputPosition{}
				}
				want = proto.UserInputIndex{Total: len(positions), Inputs: positions, History: "h1"}
			}
			if got.Total != want.Total || !slices.EqualFunc(got.Inputs, want.Inputs, proto.UserInputPosition.Equal) {
				t.Fatalf("navigation index mismatch:\n got: %+v\nwant: %+v", got, want)
			}
		})
	}
}

func TestNavigationProjectionPreviewsMatchFullScan(t *testing.T) {
	items := navigationTestItems()
	rows := navigationTestRows(items)
	for _, highlights := range []bool{false, true} {
		for _, before := range []int{0, 7} {
			positionsRequested := []proto.UserInputRef{{ID: "u1#0", Seq: 1}, {ID: "u2#0", Seq: 3}, {ID: "sched", Seq: 6}}
			if before > 0 {
				positionsRequested = []proto.UserInputRef{{ID: "u1#0", Seq: 1}, {ID: "sched", Seq: 6}}
			}
			req := proto.InputPreviewRequest{SessionID: "s", BeforeSeq: before,
				Positions: positionsRequested, Highlights: highlights}
			if !req.Valid() {
				t.Fatalf("invalid fixture request: %+v", req)
			}
			want, err := ReadInputPreviews(context.Background(), req, "h1", func(from, through int) ([]proto.Item, error) {
				var out []proto.Item
				for _, it := range items {
					if it.Seq >= from && it.Seq <= through {
						out = append(out, it)
					}
				}
				return out, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			// Mirror ReadInputPreviews grouping over projection rows.
			positions := slices.Clone(req.Positions)
			slices.SortStableFunc(positions, func(a, b proto.UserInputRef) int { return a.Seq - b.Seq })
			got := proto.InputPreviews{History: "h1", Inputs: []proto.UserInputPosition{}}
			for i := 0; i < len(positions); {
				seq := positions[i].Seq
				j := i + 1
				for j < len(positions) && positions[j].Seq == seq {
					j++
				}
				group := positions[i:j]
				i = j
				if through := req.Through(seq); through >= seq {
					var window []logwire.NavigationRow
					for _, row := range rows {
						if row.Seq >= seq && row.Seq <= through {
							window = append(window, row)
						}
					}
					got.Inputs = append(got.Inputs, NavigationInputPreviews(window, group, highlights)...)
				}
			}
			if !slices.EqualFunc(got.Inputs, want.Inputs, proto.UserInputPosition.Equal) || got.History != want.History {
				t.Fatalf("highlights=%v before=%d previews mismatch:\n got: %+v\nwant: %+v", highlights, before, got, want)
			}
		}
	}
}

func TestNavigationProjectionMarksUnsafeTruncatedRows(t *testing.T) {
	row := logwire.Item{Item: proto.Item{ID: "big", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "partial", FullSize: 90000}, Complete: false, SourceBytes: 100000}
	nav := NavigationRow(row, 0)
	if nav.SafeHighlight || !nav.SafePlain {
		// SafePlain is true for incomplete assistant text (plain metadata may omit answer text),
		// while SafeHighlight is false because highlights inspect reply text.
		t.Fatalf("safety flags = plain %v highlight %v", nav.SafePlain, nav.SafeHighlight)
	}
	fold := NavigationRow(logwire.Item{Item: proto.Item{ID: "f", Seq: 2, Kind: proto.KindFold, Fold: &proto.Fold{}}, Complete: false, SourceBytes: 100}, 0)
	if fold.SafePlain || fold.SafeHighlight {
		t.Fatalf("fold row reported safe: %+v", fold)
	}
}
