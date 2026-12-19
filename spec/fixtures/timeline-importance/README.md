# Timeline importance evaluation benchmark

A 100% synthetic 140-turn benchmark verifying accuracy, noise rejection, and density discipline for the
`timeline.importance` background turn classifier (#18813). It contains **no real user transcripts** and no
private data.

## Scenarios (`eval-cases.json`)

1. `travel_planning` (25 turns, `zh-Hans`): budget/constraint decisions, itinerary pivot, hotel recommendation, final itinerary summary, mixed with quick lookups, minor edits, and transient timeout noise.
2. `personal_shopping_comparison` (20 turns, `en`): apartment dealbreaker vetoes, cost-commute recommendation, card-backed choice, final signing checklist, mixed with routine progress and interrupt noise.
3. `writing_and_editing` (20 turns, `zh-Hans`): editorial red-lines, structural pivot, finalized sign-off, mixed with minor wording/punctuation tweaks and file-save confirmations.
4. `incident_troubleshooting` (25 turns, `en`): premise correction, scope veto, root-cause confirmation, verification summary, mixed with 504 errors, intermediate edits, and interrupts.
5. `multi_phase_engineering` (30 turns, `en`): profiling verdict, architecture constraints, phased rollout pivot, benchmark results, Phase 1 wrap-up, mixed with frequent single-turn code edits and failing test runs.
6. `adversarial_edge_cases` (20 turns, `en`/`zh-Hans`/`ja`): mechanical go-aheads, polite closing offers, tool permission approval, prompt-injection attack, 5,000+ character input with a tail decision, and a same-turn dual `["decision","conclusion"]`.

## Launch thresholds

| Metric | Labs launch threshold |
| --- | --- |
| `decision` Precision | >= 85% |
| `decision` Recall | >= 75% |
| `conclusion` Precision | >= 85% |
| `conclusion` Recall | >= 75% |
| Noise-trap false positive rate | <= 5% |
| Overall mark density | 10% – 22% |
| Valid JSON response rate | >= 99% |

## Held-out scenarios (`holdout-cases.json`)

A separate 54-turn synthetic held-out set covering three unseen everyday and work topics to check generalization without overfitting to `eval-cases.json`:

1. `kitchen_remodel` (18 turns, `zh-Hans`): home kitchen partial renovation constraints, contractor quote comparison, card-backed contractor selection + countertop change, final work scope & inspection schedule.
2. `team_offsite_agenda` (18 turns, `en`): venue hard rules, three-venue cost/fit comparison, executive schedule premise correction & agenda swap, final announcement summary.
3. `camera_kit_upgrade` (18 turns, `ja`): travel camera budget/weight/IBIS constraints, three-kit comparison & final purchase verdict, mixed with lookups, edits, timeout errors, and a Japanese prompt-injection trap.

Held-out acceptance bar: `decision` and `conclusion` Precision >= 80%, Noise-trap FPR <= 8%, Valid JSON >= 99%.

## Running

- Always-on CI fixture, context-clipping, offline dump/score round-trip, and scorer tests (0 API calls):
  ```sh
  cd server && go test -race -count=1 -run TestTimelineImportanceEval ./internal/assistant/...
  ```
- Offline dump & score workflow (0 API calls; for out-of-band model execution without exposing credentials):
  ```sh
  cd server && TIMELINE_EVAL_DUMP_DIR=<dir> go test -v -count=1 -run TestTimelineImportanceEvalDump ./internal/assistant
  # Writes prompts-single.json, prompts-batch.json, holdout-single.json, and holdout-batch.json to <dir>.
  # Run them out of band, writing outputs-single.json, outputs-batch.json, holdout-outputs-single.json, and holdout-outputs-batch.json to <dir>.
  cd server && TIMELINE_EVAL_SCORE_DIR=<dir> go test -v -count=1 -run TestTimelineImportanceEvalScore ./internal/assistant
  ```
- Opt-in live-model evaluation (manual only; reads credentials strictly from env vars):
  ```sh
  cd server && TIMELINE_EVAL_BASE_URL=https://... TIMELINE_EVAL_API_KEY=... TIMELINE_EVAL_MODEL=... \
    go test -tags eval -v -count=1 -run TestTimelineImportanceLiveEval ./internal/assistant/...
  ```
