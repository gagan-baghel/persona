# PersonaNavigationSchedules

This Foundation-only Swift package supports two iOS settings for people who arrange their sidebar across devices
and set up recurring tasks. It builds independently of the app and provides typed state for the SwiftUI editors in
PR 2. The hub owns persisted preferences, schedule validation, the owner's time zone and run times.

```sh
swift test --package-path apple/Packages/PersonaNavigationSchedules -Xswiftc -warnings-as-errors
```

## PR 2 · sidebar arrangement

| View reads | App action |
| --- | --- |
| `NavigationViewState.confirmedArrangement` | Call `refresh()` after selecting a hub, on hello/reconnect and when reloading the screen. |
| `arrangement` and `hasDraft` | On drop, call `apply(.reorder(ids))` with the complete editable catalog in its new order. Call `apply(.setVisibility(id, .shown / .hidden / .automatic))` for explicit choices or restoring that page's default. |
| `access`, `isRefreshing`, `isSaving`, `refreshFailure` and `saveFailure` | Call `save()` to commit or retry a draft, and `discardDraft()` to revert it. When a new edit arrives during a save, it will be in the next draft. |
| Confirmed choices after another device edits the sidebar | Decode the scoped WebSocket envelope as `NavigationEvent` and call `receive(_:)`. A pages event triggers a fresh GET. A start or Overview event leaves the sidebar alone. |

- Keep one `NavigationStore` with an authenticated `NavigationClient` transport bound to the selected hub and link.
  Replace the store on a pairing, account or link change. Publish snapshots only from the current store, including
  after async completions, and feed socket events only from the same link. Use the app's actor-bound view model
  to publish local feedback when an action starts and update the snapshot afterward. The shell can use confirmed
  choices while the editor presents the draft immediately after `apply`.
- Supply the app's available page IDs in default order to `orderedPages(_:)`, using canonical keys such as
  `home`, `inbox`, `todos`, `routines` and `p:<extension>/<page>`. Resolve `.automatic` using the shell's defaults.
  Explicit hidden wins if a hub record names a page in both lists. Preserve the fixed Settings recovery entry
  outside the editable list and keep Assistant and Agents as the primary destinations.
- Pass the request's method, path and Encodable body to the scoped `APIClient.request` adapter. Wrap successful
  response bytes with status 200 and map `APIError.status` to the package response status so fallback can
  distinguish unsupported routes from failures. The wire format is `{"pages":{...}}` for PUT. The manager replaces the whole `pages` object and retains its
  sibling fields. Reordering the iOS list keeps the slots of unavailable IDs, and a visibility edit touches
  only that page. `more`, `groups`, `assign` and `removed` travel with the arrangement.
- Gate edit affordances on both `.editable` and the app's full-access role. A successful read without `pages`
  leaves defaults editable. A hidden-only response uses the legacy hidden flags. A missing GET (404/405) uses
  defaults. If only PUT is unsupported, the store keeps the readable choices and any draft, with writes
  disabled for that link. A new binding can probe again. Transport, authorization and decoding failures
  leave confirmed choices available and can be retried on the same binding.
- The route provides no revision or conditional write. The store fences superseded reads, serializes local writes
  and pulls again if a pages event or read overlapped a write. Pending edits replay over confirmed choices.
  Across devices the hub accepts the last PUT of the complete `pages` object.

## PR 2 · Scheduled Tasks

| View reads | App action |
| --- | --- |
| `CronSchedule(expression:)` initialized with the saved `cron` | Keep the expression as supplied when opening the form or changing other task fields. |
| `CronDescription.preset` | Build pickers from the associated values. On an explicit preset edit, construct `CronSchedule(preset:)` and handle any `CronPresetError`. |
| `.custom` or `.invalid(CronValidationError)` | Keep advanced text available. Rebuild `CronSchedule(expression:)` on text input and localize typed problems in en, zh-Hans and ja. |
| `validatedExpression` and the current hub preview | For a changed, locally valid Cron expression, request `GET /api/v1/assistant/tasks/cron?cron=<encoded expression>` through the same assistant client as the task. Debounce and match each response to its input and assistant before enabling Save. Save the expression with `repeat: "cron"` through the normal task route. |

- Render summaries from the typed preset and arguments using the app's localization catalog. Display the
  hub's `text`, `timezone` and `next_runs` for a valid preview. Date and time pickers select wall-clock components
  in the preview's zone, with the hub as the authority for calendar execution and daylight-saving changes.
  Weekly presets use Monday = 1 and Sunday = 7 and also recognize Sunday written as 0. Monthly day 31
  skips months without day 31.
- Cron interval presets express evenly spaced wall-clock steps within an hour or a day, with a five-minute floor.
  Keep scheduled tasks' existing elapsed interval mode (`repeat: "interval"`, `every_minutes`) as its own
  selection. A rule such as `*/25 * * * *` is valid custom Cron and has an uneven gap at the hour.
- Keep the raw expression through all editor state changes until the person explicitly picks or changes a preset
  or edits the advanced input. The local validator gives immediate feedback. The preview and save routes perform
  authoritative validation. Keep `task_cron` feature gating for authoring on older hubs.

## Contract sources

- Navigation route, partial updates and fixtures in [routes.go](../../../server/internal/assistant/navprefs/navprefshttp/routes.go),
  [navprefs.go](../../../server/internal/assistant/navprefs/navprefs.go)
  and [routes_test.go](../../../server/internal/assistant/navprefs/navprefshttp/routes_test.go), plus Web's
  [sidebar-pages.ts](../../../web/src/lib/sidebar-pages.ts) and [start-page.ts](../../../web/src/lib/start-page.ts).
- Cron field grammar, minimum gap and day matching in [cronrule.go](../../../server/internal/cronrule/cronrule.go)
  and [cronrule_test.go](../../../server/internal/cronrule/cronrule_test.go), plus Web's
  [cron-schedule.ts](../../../web/src/views/assistant/cron-schedule.ts) and
  [CronScheduleFields.tsx](../../../web/src/views/assistant/CronScheduleFields.tsx).
