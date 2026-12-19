//go:build eval && (!assistant_shard || assistant_inbox)

package assistant

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/modeleval"
)

// TestNotifyJudgmentLiveEval runs the notify judgment sets against an explicit model endpoint configured through
// environment variables (it never reads hub.json or any real conversation). It speaks the Messages API, like the
// supervision behaviour check, and offers the assistant's real tool list. The delegate sets call the model for JSON.
//
//	cd server && NOTIFY_EVAL_BASE_URL=https://api.example.com NOTIFY_EVAL_API_KEY=... NOTIFY_EVAL_MODEL=... \
//	  go test -tags eval -v -count=1 -timeout 60m -run TestNotifyJudgmentLiveEval ./internal/assistant
//
// Optional: NOTIFY_EVAL_CASES=id1,id2 runs only those cases; NOTIFY_EVAL_BEARER=1 sends the key as a bearer token; NOTIFY_EVAL_SETS=notify-eval,notify-holdout limits
// the sets; NOTIFY_EVAL_RUNS (default 1) runs each case that many times and pools the runs; NOTIFY_EVAL_PARALLEL
// (default 4) bounds concurrent model calls. Without the three required variables it skips.
func TestNotifyJudgmentLiveEval(t *testing.T) {
	baseURL, apiKey, model := os.Getenv("NOTIFY_EVAL_BASE_URL"), os.Getenv("NOTIFY_EVAL_API_KEY"), os.Getenv("NOTIFY_EVAL_MODEL")
	if baseURL == "" || apiKey == "" || model == "" {
		t.Skip("set NOTIFY_EVAL_BASE_URL, NOTIFY_EVAL_API_KEY and NOTIFY_EVAL_MODEL to run the live notify judgment eval")
	}
	cfg := ai.Config{BaseURL: baseURL, APIKey: apiKey, Model: model, API: "messages", Bearer: os.Getenv("NOTIFY_EVAL_BEARER") == "1"}
	runs, parallel := 1, 4
	if n, err := strconv.Atoi(os.Getenv("NOTIFY_EVAL_RUNS")); err == nil && n > 0 {
		runs = n
	}
	if n, err := strconv.Atoi(os.Getenv("NOTIFY_EVAL_PARALLEL")); err == nil && n > 0 {
		parallel = n
	}
	only := os.Getenv("NOTIFY_EVAL_SETS")
	// NOTIFY_EVAL_CASES limits the run to those case ids (a smoke test of the endpoint).
	wanted := func(id string) bool {
		f := os.Getenv("NOTIFY_EVAL_CASES")
		return f == "" || strings.Contains(","+f+",", ","+id+",")
	}
	tools := modeleval.Tools(t, filepath.Join("..", "hub"))
	client := ai.New(cfg)
	// A filter that names nothing that exists is a mistake, not an empty pass.
	sets := loadNotifyEvalSets(t)
	known := map[string]bool{}
	for _, s := range sets {
		known[s.Name] = true
	}
	for _, name := range strings.FieldsFunc(only, func(r rune) bool { return r == ',' }) {
		if !known[name] {
			t.Fatalf("NOTIFY_EVAL_SETS names %q: the sets are %s", name, strings.Join(notifyEvalSetNames, ", "))
		}
	}
	matched := 0
	for _, s := range sets {
		if only != "" && !strings.Contains(","+only+",", ","+s.Name+",") {
			continue
		}
		for _, id := range s.ids() {
			if wanted(id) {
				matched++
			}
		}
	}
	if matched == 0 {
		t.Fatalf("NOTIFY_EVAL_SETS=%q NOTIFY_EVAL_CASES=%q matched no case", only, os.Getenv("NOTIFY_EVAL_CASES"))
	}
	for _, s := range sets {
		if only != "" && !strings.Contains(","+only+",", ","+s.Name+",") {
			continue
		}
		t.Run(s.Name, func(t *testing.T) {
			started := time.Now()
			var mu sync.Mutex
			var wg sync.WaitGroup
			var preds []notifyEvalPrediction
			slots := make(chan struct{}, parallel)
			add := func(p notifyEvalPrediction) { mu.Lock(); preds = append(preds, p); mu.Unlock() }
			if s.Kind == kindDelegate {
				for _, sc := range s.File.Scenarios {
					if !wanted(sc.Name) {
						continue
					}
					for range runs {
						slots <- struct{}{}
						wg.Add(1)
						go func() {
							defer wg.Done()
							defer func() { <-slots }()
							ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
							defer cancel()
							res, err := sc.judge(ctx, client)
							if err != nil {
								add(notifyEvalPrediction{ID: sc.Name, Invalid: []string{"error: " + err.Error()}})
								return
							}
							add(delegatePrediction(sc, res))
						}()
					}
				}
			} else {
				for _, c := range s.File.Cases {
					if !wanted(c.ID) {
						continue
					}
					system, user := notifyEvalPrompt(c)
					for range runs {
						slots <- struct{}{}
						wg.Add(1)
						go func() {
							defer wg.Done()
							defer func() { <-slots }()
							calls, _, err := modeleval.Run(cfg, system, user, tools, nil)
							p := s.predict(c.ID, calls, "")
							if err != nil {
								p.Invalid = append(p.Invalid, "error: "+err.Error())
							}
							add(p)
						}()
					}
				}
			}
			wg.Wait()
			expect, boundary := s.expectations()
			for id := range expect {
				if !wanted(id) {
					delete(expect, id)
				}
			}
			rep := scoreNotifyEval(expect, boundary, preds, runs)
			t.Logf("model=%s runs=%d elapsed=%s\n%s", model, runs, time.Since(started).Round(time.Second), formatNotifyEvalReport(s.Name, rep))
			for _, m := range rep.Misses {
				t.Logf("  miss %s", m)
			}
			if fails := checkNotifyEvalThresholds(s.Kind, rep, s.File.Thresholds); len(fails) > 0 {
				t.Errorf("%s missed its thresholds: %s", s.Name, strings.Join(fails, ", "))
			}
		})
	}
}
