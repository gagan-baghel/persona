# Timeline highlights contract fixtures

Shared cross-client fixtures pinning deterministic turn highlight extraction (`marks` and `origin`)
for `GET /api/v1/sessions/{mid}/{sid}/items?user_inputs=1&meta_only=1&highlights=1`.

## Sources

- `server/internal/proto/user_inputs.go` (`UserInputPosition`, `MergeHighlightMarks`, `SanitizeHighlightMarks`)
- `server/internal/transcript/timeline_highlights.go` (`UserInputPositionsWithHighlights`)
- `server/internal/assistant/saved/starred.go` (`StarInput.Seq`)
- `server/internal/assistant/views/timeline_highlights.go` (`Component.OverlayTimelineHighlights`)
- `server/internal/assistant/views/timeline_importance.go` (background model judgment for `decision` and `conclusion`)
- `docs/protocol/protocol.md` ("Chat navigation reads")

## Schema

`cases.json` holds `{ "version": 1, "cases": [...] }`. Each case supplies:

- `input.items`: ordered `proto.Item` array representing one or more exchanges.
- `input.pending_tool_use_ids` (optional): active pending interaction `tool_use_id`s from the manager.
- `input.starred_item_ids` (optional): starred `item_id`s from `assistant.starred_messages`.
- `expected.inputs`: expected `proto.UserInputPosition` list (`id`, `seq`, and optional `marks`, `origin`)
  in ascending sequence order, with `marks` ordered by canonical priority:
  `needs_you` > `starred` > `decision` > `conclusion`.

Legacy Phase 1 marks (`error`, `interrupted`, `delivered`, `changed_files`) are no longer emitted and
are stripped by manager-side sanitization during rolling upgrades.

`star-seq-cases.json` holds `{ "version": 1, "cases": [...] }` pinning additive `StarInput.seq` turn mapping for cold,
non-persisted node sessions (matching `inputs[i].seq <= star.seq < inputs[i+1].seq`, enforcing non-empty
`source_fingerprint` on positional IDs, and keeping legacy unsequenced stars backward compatible).
