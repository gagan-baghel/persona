# Agents Highlights fixtures

Shared cross-client contract fixtures for `GET /api/v1/agents/highlights` (#18803, #18806).

Every fixture case pins the deterministic rule-based ranking (`mode: "rules"`), tier partitioning (`needs_you`, `focused`, `recent_quiet`), default fold state, half-life decay scoring, `reason_code` / `reason_arg`, `pinned`, `last_opened_at`, and lightweight `summary` shape produced by the Manager (`server/internal/assistant/agenthighlights` + `agenthighlightsadapt`) and consumed by Web and iOS clients.

| File | What it pins | Cases |
| --- | --- | --- |
| `ranking.json` | Records → `AgentsHighlights` JSON projection | 4: empty/excluded pool, full 3-tier mix with all major reason codes and exclusions, cold-start `seen_at` fallback with auto-unfolded `recent_quiet`, and stops on a restart or an error (only a fresh one of the owner's own appears in `needs_you`) with the owner's own sessions ahead of supervised and externally started sessions in `focused` |

## Format

`{"version": 1, "cases": [...]}`; each case is `{name, description, input, expected}`:

- `input.now`: RFC 3339 UTC timestamp used as the ranking clock.
- `input.records`: list of `agenthighlightsadapt.Record`-shaped JSON objects (`session`, optional `seen_at`, `last_opened_at`, `last_user_msg_at`, `open_ema`, `muted`, `pin_session`, `pin_space`, `folded`, `hidden_by_directory`, `is_botmux`, `show_botmux`, `todo_open`, `todo_urgent`, `todo_title`, `direction_member`, `direction_title`, `supervised`, `external`). The manager sets `external` when it has a recorded extension or scoped-token start.
- `expected`: exact `assistantwire.AgentsHighlights` JSON payload (`mode`, `generated_at`, `groups`).

All names, paths, and identifiers in these fixtures are synthetic.

## Run

```sh
(cd server && go test ./internal/assistant/agenthighlights/agenthighlightsadapt -run TestRankingFixtures)
```
