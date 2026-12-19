# Rewind and in-place edit contract fixtures

Shared cross-platform fixtures pinning message edit/rewind eligibility and read-only history branch view state for
Web, iOS, Android, HarmonyOS, and the Go server (`Refs #18238`).

## Sources

- `docs/protocol/protocol.md` ("Rewinding to a message (#2436)", "Codex sources and capabilities")
- `docs/design/DESIGN_SYSTEM.md` ("In-place message editing and read-only history branches (#18238)")

## Files

### `eligibility.json`

`{ "version": 1, "cases": [...] }`

Each case defines:

- `input.session`: session metadata and `capabilities` (`read`, `send`, `rewind`, `rewind_code`, `edit_in_place`),
  runtime activity state (`idle`, `working`, `needs_you`, `offline`), `starting`,
  `pending_interactions`, `has_queued_messages`, `has_pending_input`, `switching`, `local_sending`, `assistant`,
  `assistant_kind`, `agent`, `source_kind`, `is_subagent`, `guest`, `archived`, `read_only`.
- `input.item`: candidate item metadata (`id`, `role`, `kind`, `text`, `has_images`, `image_only`, `queued`, `wake`,
  `from`, `injected`, `source_kind`, `before_compact`, `retired_segment`).
- `input.viewer_role`: caller access role (`full`, `read_only`, `answer_only`).
- `expected`:
  - `show_edit_action` (`bool`): whether the message menu shows an edit/resend entry.
  - `action_label` (`"edit" | "edit_as_new" | "none"`): exact action semantics. Plain `"edit"` is used only when the
    session and message support in-place rewind-and-replace; structurally non-rewindable targets use `"edit_as_new"`.
  - `can_edit_in_place` (`bool`): whether tapping the action opens the inline in-place editor right now.
  - `can_rewind` (`bool`): whether "Rewind to here" can execute right now.
  - `can_rewind_code` (`bool`): whether "Rewind Code and Chat" is offered alongside conversation-only rewind.
  - `block_reason` (`string | null`): canonical reason when `can_edit_in_place` or `can_rewind` is blocked:
    `read_only`, `archived`, `guest`, `non_user_item`, `unsupported`, `retired_segment`, `before_compact`,
    `offline`, `switching`, `needs_you`, `working`, `queued`, `image_only`, `images_unsupported`.
  - `confirm_notice` (`"agent_conversation" | "assistant_baseline" | null`):
    which notice the in-place edit / rewind confirmation shows (`assistant_baseline` states that already-issued tasks,
    messages, and settings are not automatically undone).

### `assistant-offline/eligibility.json`

Overlay for #22457 (allow Edit and Rewind to here on idle/offline Assistant conversations while keeping regular Agent
sessions blocked when `offline` or `starting`, and keeping `starting` Assistant conversations blocked as `working`).
Each case replaces the case of the same name in `eligibility.json` and appends the new cases after them. Clients that
adopt #22457 replay `eligibility.json` overlaid with `assistant-offline/eligibility.json` (keeping the top-level
`eligibility.json` unchanged so clients still adopting the rule stay green); the last client to adopt #22457 folds this
overlay into `eligibility.json` and removes `assistant-offline/`.

### `branch_view.json`

`{ "version": 1, "cases": [...] }`

Each case defines:

- `input.active_items`: ordered active `Item` list as returned by `GET /api/v1/sessions/{mid}/{sid}/items`, including
  optional `branch_group` metadata on edited user messages.
- `input.active_feed`: ordered active `assistant_feed` cards (cards attributed to archived branches are already
  excluded by the server).
- `input.tail_branches`: detached read-only branches from pure "Rewind to here" with no replacement message yet.
- `input.branch_payloads`: map of `branch_id` to lazy-fetched `GET /api/v1/assistant/conversations/{mid}/{sid}/branches/{branch_id}`
  responses (`items`, `feed`, `read_only`, `partial`, version metadata).
- `input.selected_branch`: `null` for the current active branch, or `{ "group_id", "branch_id" }` when viewing a
  historical branch.
- `expected`:
  - `viewing_history` (`bool`) and `composer_read_only` (`bool`): historical branches are strictly read-only.
  - `banner` (`null` or `{ "version_index", "total", "return_version_index" }`): read-only history banner state.
  - `visible_item_ids`: ordered item IDs rendered on screen (prefix up to anchor + selected branch items when viewing
    history).
  - `visible_feed_ids`: ordered feed card IDs rendered alongside the visible branch.
  - `switchers`: map of `item_id -> { "group_id", "current_index", "total", "can_prev", "can_next" }` for visible
    `‹ k/n ›` pills.
  - `tail_disclosure`: `null` or `{ "count", "branch_ids" }` for the bottom rewound-history row when viewing the active
    branch with unreplaced rewound tail branches.
