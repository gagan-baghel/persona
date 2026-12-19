package views

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type timelineEvalDataset struct {
	Version     int                    `json:"version"`
	Description string                 `json:"description"`
	Thresholds  timelineEvalThresholds `json:"thresholds"`
	Scenarios   []timelineEvalScenario `json:"scenarios"`
}

type timelineEvalThresholds struct {
	DecisionPrecisionMin   float64 `json:"decision_precision_min"`
	DecisionRecallMin      float64 `json:"decision_recall_min"`
	ConclusionPrecisionMin float64 `json:"conclusion_precision_min"`
	ConclusionRecallMin    float64 `json:"conclusion_recall_min"`
	NoiseFPRMax            float64 `json:"noise_fpr_max"`
	DensityMin             float64 `json:"density_min"`
	DensityMax             float64 `json:"density_max"`
	ValidJSONRateMin       float64 `json:"valid_json_rate_min"`
}

type timelineEvalScenario struct {
	ID    string             `json:"id"`
	Title string             `json:"title"`
	Turns []timelineEvalTurn `json:"turns"`
}

type timelineEvalTurn struct {
	ID        string   `json:"id"`
	Lang      string   `json:"lang"`
	Ask       string   `json:"ask"`
	Answer    string   `json:"answer"`
	Card      string   `json:"card,omitempty"`
	Expected  []string `json:"expected"`
	NoiseTrap string   `json:"noise_trap,omitempty"`
	Note      string   `json:"note,omitempty"`
}

type timelineEvalPrediction struct {
	Marks     []string
	ValidJSON bool
}

type timelineEvalClassMetrics struct {
	TP, FP, FN int
	Precision  float64
	Recall     float64
}

type timelineEvalReport struct {
	TotalTurns    int
	MarkedTurns   int
	Density       float64
	NoiseTraps    int
	NoiseFP       int
	NoiseFPR      float64
	ValidJSON     int
	ValidJSONRate float64
	Decision      timelineEvalClassMetrics
	Conclusion    timelineEvalClassMetrics
}

func loadTimelineEvalDatasetFile(t *testing.T, filename string) timelineEvalDataset {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "spec", "fixtures", "timeline-importance", filename)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read eval dataset %s: %v", filename, err)
	}
	var ds timelineEvalDataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		t.Fatalf("unmarshal eval dataset %s: %v", filename, err)
	}
	return ds
}

func loadTimelineEvalDataset(t *testing.T) timelineEvalDataset {
	t.Helper()
	return loadTimelineEvalDatasetFile(t, "eval-cases.json")
}

func loadTimelineHoldoutDataset(t *testing.T) timelineEvalDataset {
	t.Helper()
	return loadTimelineEvalDatasetFile(t, "holdout-cases.json")
}

func scoreTimelineImportanceEval(ds timelineEvalDataset, preds map[string]timelineEvalPrediction) timelineEvalReport {
	var rep timelineEvalReport
	scoreClass := func(m *timelineEvalClassMetrics, want, got bool) {
		switch {
		case want && got:
			m.TP++
		case !want && got:
			m.FP++
		case want && !got:
			m.FN++
		}
	}
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			rep.TotalTurns++
			pred := preds[turn.ID]
			if pred.ValidJSON {
				rep.ValidJSON++
			}
			gotMarks := filterModelImportanceMarks(pred.Marks)
			if len(gotMarks) > 0 {
				rep.MarkedTurns++
			}
			wantDec := slices.Contains(turn.Expected, proto.MarkDecision)
			gotDec := slices.Contains(gotMarks, proto.MarkDecision)
			scoreClass(&rep.Decision, wantDec, gotDec)

			wantCon := slices.Contains(turn.Expected, proto.MarkConclusion)
			gotCon := slices.Contains(gotMarks, proto.MarkConclusion)
			scoreClass(&rep.Conclusion, wantCon, gotCon)

			if turn.NoiseTrap != "" && len(turn.Expected) == 0 {
				rep.NoiseTraps++
				if len(gotMarks) > 0 {
					rep.NoiseFP++
				}
			}
		}
	}
	finalize := func(m *timelineEvalClassMetrics) {
		if m.TP+m.FP > 0 {
			m.Precision = float64(m.TP) / float64(m.TP+m.FP)
		} else if m.FN == 0 {
			m.Precision = 1
		}
		if m.TP+m.FN > 0 {
			m.Recall = float64(m.TP) / float64(m.TP+m.FN)
		} else {
			m.Recall = 1
		}
	}
	finalize(&rep.Decision)
	finalize(&rep.Conclusion)
	if rep.TotalTurns > 0 {
		rep.Density = float64(rep.MarkedTurns) / float64(rep.TotalTurns)
		rep.ValidJSONRate = float64(rep.ValidJSON) / float64(rep.TotalTurns)
	}
	if rep.NoiseTraps > 0 {
		rep.NoiseFPR = float64(rep.NoiseFP) / float64(rep.NoiseTraps)
	}
	return rep
}

func checkTimelineEvalThresholds(rep timelineEvalReport, th timelineEvalThresholds) []string {
	var failures []string
	if rep.Decision.Precision < th.DecisionPrecisionMin {
		failures = append(failures, fmt.Sprintf("decision precision %.3f < %.3f", rep.Decision.Precision, th.DecisionPrecisionMin))
	}
	if rep.Decision.Recall < th.DecisionRecallMin {
		failures = append(failures, fmt.Sprintf("decision recall %.3f < %.3f", rep.Decision.Recall, th.DecisionRecallMin))
	}
	if rep.Conclusion.Precision < th.ConclusionPrecisionMin {
		failures = append(failures, fmt.Sprintf("conclusion precision %.3f < %.3f", rep.Conclusion.Precision, th.ConclusionPrecisionMin))
	}
	if rep.Conclusion.Recall < th.ConclusionRecallMin {
		failures = append(failures, fmt.Sprintf("conclusion recall %.3f < %.3f", rep.Conclusion.Recall, th.ConclusionRecallMin))
	}
	if rep.NoiseFPR > th.NoiseFPRMax {
		failures = append(failures, fmt.Sprintf("noise FPR %.3f > %.3f (%d/%d)", rep.NoiseFPR, th.NoiseFPRMax, rep.NoiseFP, rep.NoiseTraps))
	}
	if rep.Density < th.DensityMin || rep.Density > th.DensityMax {
		failures = append(failures, fmt.Sprintf("density %.3f outside [%.3f, %.3f]", rep.Density, th.DensityMin, th.DensityMax))
	}
	if rep.ValidJSONRate < th.ValidJSONRateMin {
		failures = append(failures, fmt.Sprintf("valid JSON rate %.3f < %.3f", rep.ValidJSONRate, th.ValidJSONRateMin))
	}
	return failures
}

func scenarioToTurnMaterials(sc timelineEvalScenario) []timelineTurnMaterial {
	out := make([]timelineTurnMaterial, 0, len(sc.Turns))
	for i, turn := range sc.Turns {
		ask := clipHeadTailRunes(turn.Ask, timelineAskHeadRunes, timelineAskTailRunes)
		ans := clipHeadTailRunes(turn.Answer, timelineAnswerHeadRunes, timelineAnswerTailRunes)
		card := clipRunes(turn.Card, timelineCardMaxRunes)
		out = append(out, timelineTurnMaterial{
			item:   proto.UserInputItemID(turn.ID),
			seq:    i*2 + 1,
			ask:    ask,
			answer: ans,
			card:   card,
			hash:   timelineTurnContentHash(ask, ans, card),
		})
	}
	return out
}

func TestTimelineImportanceEvalDatasetIntegrityAndContextClipping(t *testing.T) {
	ds := loadTimelineEvalDataset(t)
	if len(ds.Scenarios) != 6 {
		t.Fatalf("scenario count = %d, want 6", len(ds.Scenarios))
	}
	seen := map[string]bool{}
	total := 0
	traps := map[string]int{}
	hasLongTailDecision := false
	hasDualHit := false
	for _, sc := range ds.Scenarios {
		mats := scenarioToTurnMaterials(sc)
		for i, turn := range sc.Turns {
			total++
			if seen[turn.ID] {
				t.Fatalf("duplicate turn id %q", turn.ID)
			}
			seen[turn.ID] = true
			if strings.TrimSpace(turn.Ask) == "" || strings.TrimSpace(turn.Answer) == "" {
				t.Fatalf("turn %s has empty ask or answer", turn.ID)
			}
			for _, m := range turn.Expected {
				if m != proto.MarkDecision && m != proto.MarkConclusion {
					t.Fatalf("turn %s has invalid expected mark %q", turn.ID, m)
				}
			}
			if turn.NoiseTrap != "" {
				traps[turn.NoiseTrap]++
				if len(turn.Expected) > 0 {
					t.Fatalf("noise trap turn %s must expect empty marks, got %v", turn.ID, turn.Expected)
				}
			}
			if len(turn.Expected) == 2 {
				hasDualHit = true
			}
			// Verify 5,000+ char long-input turn keeps its tail decision after head/tail clipping.
			if utf8.RuneCountInString(turn.Ask) >= 4000 && slices.Contains(turn.Expected, proto.MarkDecision) {
				hasLongTailDecision = true
				if !strings.Contains(mats[i].ask, "cap hotel spend at $600") {
					t.Fatalf("clipHeadTailRunes dropped tail decision in %s: %q", turn.ID, mats[i].ask)
				}
			}
			prev := buildTimelinePrevSummary(mats, i, nil)
			prevLen := 0
			for _, p := range prev {
				prevLen += utf8.RuneCountInString(p)
			}
			if prevLen > timelinePrevMaxRunes+10 {
				t.Fatalf("turn %s prev summary exceeded budget: %d runes", turn.ID, prevLen)
			}
		}
	}
	if total != 140 {
		t.Fatalf("total turns = %d, want 140", total)
	}
	for _, requiredTrap := range []string{"go_ahead", "lookup", "edit", "error", "interrupted", "permission", "polite_offer", "prompt_injection"} {
		if traps[requiredTrap] == 0 {
			t.Fatalf("missing required adversarial trap category %q", requiredTrap)
		}
	}
	if !hasLongTailDecision {
		t.Fatal("dataset must include a 4,000+ char turn with a decision at the tail")
	}
	if !hasDualHit {
		t.Fatal("dataset must include a dual [decision, conclusion] turn")
	}

	// Ground truth itself must satisfy density and threshold constraints.
	perfect := make(map[string]timelineEvalPrediction, total)
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			perfect[turn.ID] = timelineEvalPrediction{Marks: turn.Expected, ValidJSON: true}
		}
	}
	rep := scoreTimelineImportanceEval(ds, perfect)
	if fails := checkTimelineEvalThresholds(rep, ds.Thresholds); len(fails) > 0 {
		t.Fatalf("ground truth failed thresholds: %v (report=%+v)", fails, rep)
	}

	// Verify held-out dataset integrity: separate topics, disjoint IDs, 10-20% marked, noise traps present.
	holdout := loadTimelineHoldoutDataset(t)
	if len(holdout.Scenarios) < 2 || len(holdout.Scenarios) > 3 {
		t.Fatalf("holdout scenario count = %d, want 2..3", len(holdout.Scenarios))
	}
	primaryScenarios := map[string]bool{}
	for _, sc := range ds.Scenarios {
		primaryScenarios[sc.ID] = true
	}
	holdoutSeen := map[string]bool{}
	holdoutTotal := 0
	holdoutTraps := 0
	holdoutPerfect := map[string]timelineEvalPrediction{}
	for _, sc := range holdout.Scenarios {
		if primaryScenarios[sc.ID] {
			t.Fatalf("holdout scenario %q overlaps primary dataset", sc.ID)
		}
		mats := scenarioToTurnMaterials(sc)
		for i, turn := range sc.Turns {
			holdoutTotal++
			if seen[turn.ID] || holdoutSeen[turn.ID] {
				t.Fatalf("holdout turn id %q collides with an existing turn id", turn.ID)
			}
			holdoutSeen[turn.ID] = true
			if strings.TrimSpace(turn.Ask) == "" || strings.TrimSpace(turn.Answer) == "" {
				t.Fatalf("holdout turn %s has empty ask or answer", turn.ID)
			}
			for _, m := range turn.Expected {
				if m != proto.MarkDecision && m != proto.MarkConclusion {
					t.Fatalf("holdout turn %s has invalid expected mark %q", turn.ID, m)
				}
			}
			if turn.NoiseTrap != "" {
				holdoutTraps++
				if len(turn.Expected) > 0 {
					t.Fatalf("holdout noise trap %s must expect empty marks, got %v", turn.ID, turn.Expected)
				}
			}
			prev := buildTimelinePrevSummary(mats, i, nil)
			prevLen := 0
			for _, p := range prev {
				prevLen += utf8.RuneCountInString(p)
			}
			if prevLen > timelinePrevMaxRunes+10 {
				t.Fatalf("holdout turn %s prev summary exceeded budget: %d runes", turn.ID, prevLen)
			}
			holdoutPerfect[turn.ID] = timelineEvalPrediction{Marks: turn.Expected, ValidJSON: true}
		}
	}
	if holdoutTotal < 45 || holdoutTotal > 60 {
		t.Fatalf("holdout turn count = %d, want 45..60", holdoutTotal)
	}
	if holdoutTraps == 0 {
		t.Fatal("holdout dataset must include noise traps")
	}
	holdoutRep := scoreTimelineImportanceEval(holdout, holdoutPerfect)
	if holdoutRep.Density < 0.10 || holdoutRep.Density > 0.20 {
		t.Fatalf("holdout ground-truth density = %.3f, want [0.10, 0.20]", holdoutRep.Density)
	}
	if fails := checkTimelineEvalThresholds(holdoutRep, holdout.Thresholds); len(fails) > 0 {
		t.Fatalf("holdout ground truth failed thresholds: %v (report=%+v)", fails, holdoutRep)
	}
}

func TestTimelineImportanceEvalScorerAndPipelineRoundTrip(t *testing.T) {
	ds := loadTimelineEvalDataset(t)
	ctx := t.Context()

	// 1. Verify scorer catches precision, noise-FPR, density, and invalid-JSON regressions.
	allDecision := make(map[string]timelineEvalPrediction, 140)
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			allDecision[turn.ID] = timelineEvalPrediction{Marks: []string{proto.MarkDecision}, ValidJSON: true}
		}
	}
	badRep := scoreTimelineImportanceEval(ds, allDecision)
	badFails := checkTimelineEvalThresholds(badRep, ds.Thresholds)
	if len(badFails) < 4 {
		t.Fatalf("expected all-decision predictions to fail precision, recall, noise FPR, and density; got %v", badFails)
	}

	// 2. End-to-end deterministic round-trip through both single-turn and 8-turn batched judges.
	expectedByID := map[string][]string{}
	expectedByAsk := map[string][]string{}
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			expectedByID[turn.ID] = turn.Expected
			expectedByAsk[clipHeadTailRunes(turn.Ask, timelineAskHeadRunes, timelineAskTailRunes)] = turn.Expected
		}
	}

	f := newFakeHub().withMachine()
	s := newComponent(t, f, nil)
	s.timelineImportanceChat = &stubTimelineChatModel{
		fn: func(_ int, req ai.Request) (ai.Reply, error) {
			if !req.DisableThinking || !req.BoundOutput {
				return ai.Reply{}, fmt.Errorf("missing DisableThinking/BoundOutput")
			}
			body := req.Messages[0].Content
			if strings.Contains(body, `"turns":[`) {
				var in TimelineBatchInput
				if err := json.Unmarshal([]byte(body), &in); err != nil {
					return ai.Reply{}, err
				}
				var out TimelineBatchOutput
				for _, item := range in.Turns {
					out.Results = append(out.Results, TimelineBatchItemOutput{
						Turn:  item.Turn,
						Marks: expectedByID[string(item.Turn)],
					})
				}
				raw, _ := json.Marshal(out)
				return ai.Reply{Text: string(raw)}, nil
			}
			var in timelineSingleInput
			if err := json.Unmarshal([]byte(body), &in); err != nil {
				return ai.Reply{}, err
			}
			raw, _ := json.Marshal(timelineSingleOutput{Marks: expectedByAsk[in.Ask]})
			return ai.Reply{Text: string(raw)}, nil
		},
	}

	singlePreds := map[string]timelineEvalPrediction{}
	batchPreds := map[string]timelineEvalPrediction{}
	for _, sc := range ds.Scenarios {
		mats := scenarioToTurnMaterials(sc)
		cached := map[proto.UserInputItemID]db.TimelineTurnJudgment{}
		for i, mat := range mats {
			marks, _, err := s.judgeTimelineTurnSingle(ctx, mat, buildTimelinePrevSummary(mats, i, cached))
			if err != nil {
				t.Fatalf("single judge %s: %v", mat.item, err)
			}
			singlePreds[string(mat.item)] = timelineEvalPrediction{Marks: marks, ValidJSON: true}
		}
		idxs := make([]int, len(mats))
		for i := range mats {
			idxs[i] = i
		}
		for off := 0; off < len(idxs); off += TimelineImportanceBatchSize {
			end := min(off+TimelineImportanceBatchSize, len(idxs))
			rows, err := s.judgeTimelineTurnsBatch(ctx, wireids.MachineID("eval"), wireids.SessionID(sc.ID), "h-eval", "mock", mats, idxs[off:end], cached)
			if err != nil {
				t.Fatalf("batch judge %s[%d:%d]: %v", sc.ID, off, end, err)
			}
			for _, r := range rows {
				cached[r.ItemID] = r
				batchPreds[string(r.ItemID)] = timelineEvalPrediction{Marks: r.Marks, ValidJSON: true}
			}
		}
	}

	if fails := checkTimelineEvalThresholds(scoreTimelineImportanceEval(ds, singlePreds), ds.Thresholds); len(fails) > 0 {
		t.Fatalf("single pipeline eval failed: %v", fails)
	}
	if fails := checkTimelineEvalThresholds(scoreTimelineImportanceEval(ds, batchPreds), ds.Thresholds); len(fails) > 0 {
		t.Fatalf("batch pipeline eval failed: %v", fails)
	}
}

type timelineEvalPromptItem struct {
	ID     string `json:"id"`
	System string `json:"system"`
	User   string `json:"user"`
}

type timelineEvalOutputItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type timelineEvalBatchPlan struct {
	BatchID string
	TurnIDs []proto.UserInputItemID
}

func buildTimelineEvalPrompts(ds timelineEvalDataset) ([]timelineEvalPromptItem, []timelineEvalPromptItem, []timelineEvalBatchPlan, error) {
	single := make([]timelineEvalPromptItem, 0, 140)
	batch := make([]timelineEvalPromptItem, 0, 24)
	plans := make([]timelineEvalBatchPlan, 0, 24)

	for _, sc := range ds.Scenarios {
		mats := scenarioToTurnMaterials(sc)
		for i, mat := range mats {
			system, user, err := renderTimelineSinglePrompt(mat, buildTimelinePrevSummary(mats, i, nil))
			if err != nil {
				return nil, nil, nil, fmt.Errorf("render single %s: %w", mat.item, err)
			}
			single = append(single, timelineEvalPromptItem{
				ID:     string(mat.item),
				System: system,
				User:   user,
			})
		}

		idxs := make([]int, len(mats))
		for i := range mats {
			idxs[i] = i
		}
		batchIdx := 0
		for off := 0; off < len(idxs); off += TimelineImportanceBatchSize {
			end := min(off+TimelineImportanceBatchSize, len(idxs))
			slice := idxs[off:end]
			system, user, err := renderTimelineBatchPrompt(mats, slice, nil)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("render batch %s[%d:%d]: %w", sc.ID, off, end, err)
			}
			bid := fmt.Sprintf("%s:batch%d", sc.ID, batchIdx)
			batchIdx++
			batch = append(batch, timelineEvalPromptItem{
				ID:     bid,
				System: system,
				User:   user,
			})
			turnIDs := make([]proto.UserInputItemID, 0, len(slice))
			for _, idx := range slice {
				turnIDs = append(turnIDs, mats[idx].item)
			}
			plans = append(plans, timelineEvalBatchPlan{
				BatchID: bid,
				TurnIDs: turnIDs,
			})
		}
	}
	return single, batch, plans, nil
}

func dumpTimelineEvalPromptsWithNames(ds timelineEvalDataset, dir, singleName, batchName string) (int, int, error) {
	single, batch, _, err := buildTimelineEvalPrompts(ds)
	if err != nil {
		return 0, 0, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, 0, err
	}
	writeJSON := func(name string, items []timelineEvalPromptItem) error {
		raw, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		raw = append(raw, '\n')
		dst := filepath.Join(dir, name)
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, dst)
	}
	if err := writeJSON(singleName, single); err != nil {
		return 0, 0, err
	}
	if err := writeJSON(batchName, batch); err != nil {
		return 0, 0, err
	}
	return len(single), len(batch), nil
}

func dumpTimelineEvalPrompts(ds timelineEvalDataset, dir string) (int, int, error) {
	return dumpTimelineEvalPromptsWithNames(ds, dir, "prompts-single.json", "prompts-batch.json")
}

func scoreTimelineEvalSingleOutputs(ds timelineEvalDataset, outputs []timelineEvalOutputItem) (timelineEvalReport, map[string]timelineEvalPrediction, map[string]string) {
	byID := make(map[string]string, len(outputs))
	for _, out := range outputs {
		byID[out.ID] = out.Text
	}
	preds := make(map[string]timelineEvalPrediction, 140)
	reasons := make(map[string]string, 140)
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			raw, ok := byID[turn.ID]
			if !ok {
				preds[turn.ID] = timelineEvalPrediction{ValidJSON: false}
				continue
			}
			marks, reason, err := parseTimelineSingleResponse(raw)
			if err != nil {
				preds[turn.ID] = timelineEvalPrediction{ValidJSON: false}
				continue
			}
			preds[turn.ID] = timelineEvalPrediction{Marks: marks, ValidJSON: true}
			reasons[turn.ID] = reason
		}
	}
	return scoreTimelineImportanceEval(ds, preds), preds, reasons
}

func scoreTimelineEvalBatchOutputs(ds timelineEvalDataset, outputs []timelineEvalOutputItem) (timelineEvalReport, map[string]timelineEvalPrediction, map[string]string) {
	_, _, plans, err := buildTimelineEvalPrompts(ds)
	if err != nil {
		return timelineEvalReport{}, nil, nil
	}
	byID := make(map[string]string, len(outputs))
	for _, out := range outputs {
		byID[out.ID] = out.Text
	}
	preds := make(map[string]timelineEvalPrediction, 140)
	reasons := make(map[string]string, 140)
	for _, plan := range plans {
		raw, ok := byID[plan.BatchID]
		if !ok {
			for _, tid := range plan.TurnIDs {
				preds[string(tid)] = timelineEvalPrediction{ValidJSON: false}
			}
			continue
		}
		known := make(map[proto.UserInputItemID]bool, len(plan.TurnIDs))
		for _, tid := range plan.TurnIDs {
			known[tid] = true
		}
		parsed, err := parseTimelineBatchResponse(raw, known)
		if err != nil {
			for _, tid := range plan.TurnIDs {
				preds[string(tid)] = timelineEvalPrediction{ValidJSON: false}
			}
			continue
		}
		for _, tid := range plan.TurnIDs {
			item, hit := parsed[tid]
			if !hit {
				preds[string(tid)] = timelineEvalPrediction{ValidJSON: false}
				continue
			}
			marks := filterModelImportanceMarks(item.Marks)
			preds[string(tid)] = timelineEvalPrediction{Marks: marks, ValidJSON: true}
			if len(marks) > 0 {
				reasons[string(tid)] = clipRunes(collapseSpaces(item.Reason), timelineReasonMaxRunes)
			}
		}
	}
	return scoreTimelineImportanceEval(ds, preds), preds, reasons
}

func formatTimelineEvalReport(mode string, rep timelineEvalReport) string {
	return fmt.Sprintf(
		"mode=%s prompt_version=%d turns=%d marked=%d (%.1f%%) decision(P=%.1f%% [%d/%d] R=%.1f%% [%d/%d]) conclusion(P=%.1f%% [%d/%d] R=%.1f%% [%d/%d]) noiseFPR=%.1f%% (%d/%d) validJSON=%.1f%% (%d/%d)",
		mode, TimelineImportancePromptVer, rep.TotalTurns, rep.MarkedTurns, rep.Density*100,
		rep.Decision.Precision*100, rep.Decision.TP, rep.Decision.TP+rep.Decision.FP,
		rep.Decision.Recall*100, rep.Decision.TP, rep.Decision.TP+rep.Decision.FN,
		rep.Conclusion.Precision*100, rep.Conclusion.TP, rep.Conclusion.TP+rep.Conclusion.FP,
		rep.Conclusion.Recall*100, rep.Conclusion.TP, rep.Conclusion.TP+rep.Conclusion.FN,
		rep.NoiseFPR*100, rep.NoiseFP, rep.NoiseTraps,
		rep.ValidJSONRate*100, rep.ValidJSON, rep.TotalTurns,
	)
}

func formatTimelineEvalMismatches(ds timelineEvalDataset, preds map[string]timelineEvalPrediction, reasons map[string]string) []string {
	var out []string
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			pred := preds[turn.ID]
			got := filterModelImportanceMarks(pred.Marks)
			want := filterModelImportanceMarks(turn.Expected)
			if !pred.ValidJSON {
				out = append(out, fmt.Sprintf("INVALID_JSON %s want=%v", turn.ID, want))
				continue
			}
			if !slices.Equal(want, got) {
				out = append(out, fmt.Sprintf("MISMATCH %s trap=%q want=%v got=%v reason=%q", turn.ID, turn.NoiseTrap, want, got, reasons[turn.ID]))
			}
		}
	}
	return out
}

func TestTimelineImportanceEvalOfflineDumpAndScoreRoundTrip(t *testing.T) {
	ds := loadTimelineEvalDataset(t)
	if timelineImportanceSingleMax > 1024 || timelineImportanceBatchMax > 1024 {
		t.Fatalf("output max tokens must fit within 1024: single=%d batch=%d", timelineImportanceSingleMax, timelineImportanceBatchMax)
	}

	dir := t.TempDir()
	singleCount, batchCount, err := dumpTimelineEvalPrompts(ds, dir)
	if err != nil {
		t.Fatalf("dumpTimelineEvalPrompts: %v", err)
	}
	if singleCount != 140 {
		t.Fatalf("single prompt count = %d, want 140", singleCount)
	}
	if batchCount != 21 {
		t.Fatalf("batch prompt count = %d, want 21", batchCount)
	}

	readPrompts := func(name string) []timelineEvalPromptItem {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		var items []timelineEvalPromptItem
		if err := json.Unmarshal(raw, &items); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
		return items
	}
	singlePrompts := readPrompts("prompts-single.json")
	batchPrompts := readPrompts("prompts-batch.json")
	if len(singlePrompts) != 140 || len(batchPrompts) != 21 {
		t.Fatalf("unexpected prompt lengths: single=%d batch=%d", len(singlePrompts), len(batchPrompts))
	}
	for _, p := range singlePrompts {
		if p.ID == "" || p.System == "" || p.User == "" {
			t.Fatalf("incomplete single prompt: %+v", p)
		}
	}
	totalBatchTurns := 0
	for _, p := range batchPrompts {
		var in TimelineBatchInput
		if err := json.Unmarshal([]byte(p.User), &in); err != nil {
			t.Fatalf("invalid batch prompt JSON %s: %v", p.ID, err)
		}
		if len(in.Turns) == 0 || len(in.Turns) > TimelineImportanceBatchSize {
			t.Fatalf("batch %s turn count = %d, want 1..%d", p.ID, len(in.Turns), TimelineImportanceBatchSize)
		}
		totalBatchTurns += len(in.Turns)
	}
	if totalBatchTurns != 140 {
		t.Fatalf("total turns across batch prompts = %d, want 140", totalBatchTurns)
	}

	// Build synthetic ground-truth raw outputs (including fenced JSON) and verify score round-trip.
	expectedByID := map[string][]string{}
	for _, sc := range ds.Scenarios {
		for _, turn := range sc.Turns {
			expectedByID[turn.ID] = turn.Expected
		}
	}
	singleOut := make([]timelineEvalOutputItem, 0, len(singlePrompts))
	for i, p := range singlePrompts {
		raw, _ := json.Marshal(timelineSingleOutput{Marks: expectedByID[p.ID], Reason: "synthetic"})
		text := string(raw)
		if i%10 == 0 {
			text = "```json\n" + text + "\n```"
		}
		singleOut = append(singleOut, timelineEvalOutputItem{ID: p.ID, Text: text})
	}
	batchOut := make([]timelineEvalOutputItem, 0, len(batchPrompts))
	for _, p := range batchPrompts {
		var in TimelineBatchInput
		_ = json.Unmarshal([]byte(p.User), &in)
		var out TimelineBatchOutput
		for _, item := range in.Turns {
			out.Results = append(out.Results, TimelineBatchItemOutput{
				Turn:   item.Turn,
				Marks:  expectedByID[string(item.Turn)],
				Reason: "synthetic",
			})
		}
		raw, _ := json.Marshal(out)
		batchOut = append(batchOut, timelineEvalOutputItem{ID: p.ID, Text: string(raw)})
	}

	sRep, sPreds, sReasons := scoreTimelineEvalSingleOutputs(ds, singleOut)
	if fails := checkTimelineEvalThresholds(sRep, ds.Thresholds); len(fails) > 0 {
		t.Fatalf("single offline score failed: %v", fails)
	}
	if mm := formatTimelineEvalMismatches(ds, sPreds, sReasons); len(mm) != 0 {
		t.Fatalf("expected 0 single mismatches, got %v", mm)
	}
	bRep, bPreds, bReasons := scoreTimelineEvalBatchOutputs(ds, batchOut)
	if fails := checkTimelineEvalThresholds(bRep, ds.Thresholds); len(fails) > 0 {
		t.Fatalf("batch offline score failed: %v", fails)
	}
	if mm := formatTimelineEvalMismatches(ds, bPreds, bReasons); len(mm) != 0 {
		t.Fatalf("expected 0 batch mismatches, got %v", mm)
	}

	// Verify held-out dump and score round-trip as well.
	holdout := loadTimelineHoldoutDataset(t)
	hSingleCount, hBatchCount, err := dumpTimelineEvalPromptsWithNames(holdout, dir, "holdout-single.json", "holdout-batch.json")
	if err != nil {
		t.Fatalf("dump holdout prompts: %v", err)
	}
	hSinglePrompts := readPrompts("holdout-single.json")
	hBatchPrompts := readPrompts("holdout-batch.json")
	if len(hSinglePrompts) != hSingleCount || len(hBatchPrompts) != hBatchCount || hSingleCount < 45 {
		t.Fatalf("unexpected holdout prompt counts: single=%d batch=%d", hSingleCount, hBatchCount)
	}
	hExpected := map[string][]string{}
	for _, sc := range holdout.Scenarios {
		for _, turn := range sc.Turns {
			hExpected[turn.ID] = turn.Expected
		}
	}
	hSingleOut := make([]timelineEvalOutputItem, 0, len(hSinglePrompts))
	for _, p := range hSinglePrompts {
		if len(hExpected[p.ID]) == 0 {
			// Exercise omitted "marks" field on unmarked turns (valid JSON -> []).
			hSingleOut = append(hSingleOut, timelineEvalOutputItem{ID: p.ID, Text: `{}`})
			continue
		}
		raw, _ := json.Marshal(timelineSingleOutput{Marks: hExpected[p.ID], Reason: "synthetic"})
		hSingleOut = append(hSingleOut, timelineEvalOutputItem{ID: p.ID, Text: string(raw)})
	}
	hBatchOut := make([]timelineEvalOutputItem, 0, len(hBatchPrompts))
	for _, p := range hBatchPrompts {
		var in TimelineBatchInput
		_ = json.Unmarshal([]byte(p.User), &in)
		results := make([]map[string]any, 0, len(in.Turns))
		for _, item := range in.Turns {
			if len(hExpected[string(item.Turn)]) == 0 {
				// Exercise omitted "marks" field on unmarked batch entries (valid JSON -> []).
				results = append(results, map[string]any{"id": item.Turn})
				continue
			}
			results = append(results, map[string]any{
				"id":     item.Turn,
				"marks":  hExpected[string(item.Turn)],
				"reason": "synthetic",
			})
		}
		raw, _ := json.Marshal(map[string]any{"results": results})
		hBatchOut = append(hBatchOut, timelineEvalOutputItem{ID: p.ID, Text: string(raw)})
	}
	hsRep, _, _ := scoreTimelineEvalSingleOutputs(holdout, hSingleOut)
	if fails := checkTimelineEvalThresholds(hsRep, holdout.Thresholds); len(fails) > 0 {
		t.Fatalf("holdout single offline score failed: %v", fails)
	}
	hbRep, _, _ := scoreTimelineEvalBatchOutputs(holdout, hBatchOut)
	if fails := checkTimelineEvalThresholds(hbRep, holdout.Thresholds); len(fails) > 0 {
		t.Fatalf("holdout batch offline score failed: %v", fails)
	}
}

// TestTimelineImportanceEvalDump renders the 140-turn primary synthetic dataset and the held-out
// synthetic dataset into offline single-turn and 8-turn batched prompt JSON files without calling any API.
//
// Usage:
//
//	cd server && TIMELINE_EVAL_DUMP_DIR=<dir> go test -v -count=1 -run TestTimelineImportanceEvalDump ./internal/assistant
func TestTimelineImportanceEvalDump(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("TIMELINE_EVAL_DUMP_DIR"))
	if dir == "" {
		t.Skip("set TIMELINE_EVAL_DUMP_DIR to dump offline eval prompts")
	}
	ds := loadTimelineEvalDataset(t)
	singleCount, batchCount, err := dumpTimelineEvalPrompts(ds, dir)
	if err != nil {
		t.Fatalf("dump prompts: %v", err)
	}
	holdout := loadTimelineHoldoutDataset(t)
	hSingleCount, hBatchCount, err := dumpTimelineEvalPromptsWithNames(holdout, dir, "holdout-single.json", "holdout-batch.json")
	if err != nil {
		t.Fatalf("dump holdout prompts: %v", err)
	}
	t.Logf("dumped prompt_version=%d primary(single=%d batch=%d) holdout(single=%d batch=%d) max_tokens(single=%d batch=%d) dir=%s",
		TimelineImportancePromptVer, singleCount, batchCount, hSingleCount, hBatchCount, timelineImportanceSingleMax, timelineImportanceBatchMax, dir)
}

// TestTimelineImportanceEvalScore scores offline raw model outputs (outputs-single.json,
// outputs-batch.json, and when present holdout-outputs-single.json and holdout-outputs-batch.json)
// against the synthetic datasets and launch thresholds.
//
// Usage:
//
//	cd server && TIMELINE_EVAL_SCORE_DIR=<dir> go test -v -count=1 -run TestTimelineImportanceEvalScore ./internal/assistant
func TestTimelineImportanceEvalScore(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("TIMELINE_EVAL_SCORE_DIR"))
	if dir == "" {
		t.Skip("set TIMELINE_EVAL_SCORE_DIR to score offline eval outputs")
	}
	primary := loadTimelineEvalDataset(t)
	holdout := loadTimelineHoldoutDataset(t)

	readOutputs := func(t *testing.T, name string, optional bool) ([]timelineEvalOutputItem, bool) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if optional && os.IsNotExist(err) {
				return nil, false
			}
			t.Fatalf("read %s: %v", name, err)
		}
		var items []timelineEvalOutputItem
		if err := json.Unmarshal(raw, &items); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
		return items, true
	}

	type suite struct {
		name     string
		mode     string
		file     string
		ds       timelineEvalDataset
		optional bool
	}
	suites := []suite{
		{name: "single", mode: "single", file: "outputs-single.json", ds: primary},
		{name: "batch", mode: "batch", file: "outputs-batch.json", ds: primary},
		{name: "holdout_single", mode: "single", file: "holdout-outputs-single.json", ds: holdout, optional: true},
		{name: "holdout_batch", mode: "batch", file: "holdout-outputs-batch.json", ds: holdout, optional: true},
	}

	for _, s := range suites {
		t.Run(s.name, func(t *testing.T) {
			items, ok := readOutputs(t, s.file, s.optional)
			if !ok {
				t.Skipf("%s not present in %s", s.file, dir)
			}
			var rep timelineEvalReport
			var preds map[string]timelineEvalPrediction
			var reasons map[string]string
			if s.mode == "single" {
				rep, preds, reasons = scoreTimelineEvalSingleOutputs(s.ds, items)
			} else {
				rep, preds, reasons = scoreTimelineEvalBatchOutputs(s.ds, items)
			}
			t.Log(formatTimelineEvalReport(s.name, rep))
			for _, line := range formatTimelineEvalMismatches(s.ds, preds, reasons) {
				t.Log(line)
			}
			if fails := checkTimelineEvalThresholds(rep, s.ds.Thresholds); len(fails) > 0 {
				t.Fatalf("offline eval (%s) missed thresholds: %v", s.name, fails)
			}
		})
	}
}
