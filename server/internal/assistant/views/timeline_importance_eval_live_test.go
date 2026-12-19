//go:build eval

package views

import (
	"cmp"
	"context"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// TestTimelineImportanceLiveEval runs the 140-turn synthetic benchmark against an explicit model endpoint
// configured via environment variables (never reading ~/.persona/hub.json or any real conversation data).
//
// Example:
//
//	cd server && TIMELINE_EVAL_BASE_URL=https://api.example.com TIMELINE_EVAL_API_KEY=... \
//	  TIMELINE_EVAL_MODEL=glm-5.3-flash TIMELINE_EVAL_API=chat \
//	  go test -tags eval -v -count=1 -timeout 15m -run TestTimelineImportanceLiveEval ./internal/assistant/...
func TestTimelineImportanceLiveEval(t *testing.T) {
	baseURL := os.Getenv("TIMELINE_EVAL_BASE_URL")
	apiKey := os.Getenv("TIMELINE_EVAL_API_KEY")
	model := os.Getenv("TIMELINE_EVAL_MODEL")
	apiKind := cmp.Or(os.Getenv("TIMELINE_EVAL_API"), "chat")
	if baseURL == "" || apiKey == "" || model == "" {
		t.Skip("set TIMELINE_EVAL_BASE_URL, TIMELINE_EVAL_API_KEY, and TIMELINE_EVAL_MODEL to run live eval")
	}

	ds := loadTimelineEvalDataset(t)
	client := ai.New(ai.Config{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   model,
		API:     apiKind,
	})
	s := newComponent(t, newFakeHub().withMachine(), nil)
	s.timelineImportanceChat = client

	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Minute)
	defer cancel()

	for _, mode := range []string{"single", "batch"} {
		t.Run(mode, func(t *testing.T) {
			started := time.Now()
			preds := make(map[string]timelineEvalPrediction, 140)
			for _, sc := range ds.Scenarios {
				mats := scenarioToTurnMaterials(sc)
				cached := map[proto.UserInputItemID]db.TimelineTurnJudgment{}
				if mode == "single" {
					for i, mat := range mats {
						marks, reason, err := s.judgeTimelineTurnSingle(ctx, mat, buildTimelinePrevSummary(mats, i, cached))
						if err != nil {
							preds[string(mat.item)] = timelineEvalPrediction{ValidJSON: false}
							continue
						}
						preds[string(mat.item)] = timelineEvalPrediction{Marks: marks, ValidJSON: true}
						cached[mat.item] = db.TimelineTurnJudgment{ItemID: mat.item, Marks: marks, Reason: reason}
					}
					continue
				}
				idxs := make([]int, len(mats))
				for i := range mats {
					idxs[i] = i
				}
				for off := 0; off < len(idxs); off += TimelineImportanceBatchSize {
					end := min(off+TimelineImportanceBatchSize, len(idxs))
					rows, err := s.judgeTimelineTurnsBatch(ctx, wireids.MachineID("eval"), wireids.SessionID(sc.ID), "h-eval", model, mats, idxs[off:end], cached)
					if err != nil {
						for _, idx := range idxs[off:end] {
							preds[string(mats[idx].item)] = timelineEvalPrediction{ValidJSON: false}
						}
						continue
					}
					seen := map[proto.UserInputItemID]bool{}
					for _, r := range rows {
						seen[r.ItemID] = true
						cached[r.ItemID] = r
						preds[string(r.ItemID)] = timelineEvalPrediction{Marks: r.Marks, ValidJSON: true}
					}
					for _, idx := range idxs[off:end] {
						if !seen[mats[idx].item] {
							preds[string(mats[idx].item)] = timelineEvalPrediction{ValidJSON: false}
						}
					}
				}
			}
			rep := scoreTimelineImportanceEval(ds, preds)
			t.Logf("model=%s mode=%s elapsed=%s turns=%d marked=%d (%.1f%%) decision(P=%.1f%% R=%.1f%%) conclusion(P=%.1f%% R=%.1f%%) noiseFPR=%.1f%% (%d/%d) validJSON=%.1f%%",
				model, mode, time.Since(started).Round(time.Millisecond), rep.TotalTurns, rep.MarkedTurns, rep.Density*100,
				rep.Decision.Precision*100, rep.Decision.Recall*100,
				rep.Conclusion.Precision*100, rep.Conclusion.Recall*100,
				rep.NoiseFPR*100, rep.NoiseFP, rep.NoiseTraps, rep.ValidJSONRate*100)
			if fails := checkTimelineEvalThresholds(rep, ds.Thresholds); len(fails) > 0 {
				t.Fatalf("live eval missed launch thresholds: %v", fails)
			}
		})
	}
}
