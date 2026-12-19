# PersonaWire

## Question reads

This part of PersonaWire is for the Apple chat integration in [#23394](https://github.com/nwverse/persona/issues/23394). The Hub routes and the [approved cross-client behavior](https://github.com/nwverse/persona/issues/18592#issuecomment-7299143273) define the contract. See [Question reads](../../../docs/protocol/protocol.md#question-reads-13021) and the Web implementation in `web/src/lib/question-reads.ts` and `web/src/views/chat/useQuestionMarks.ts`.

### PR 2 integration

1. Keep one `QuestionReadsReporter` in the chat lifecycle owner per paired Hub. Keep it across conversation openings so pending IDs can retry on reopen. Drop it when the pairing changes. Adapt the existing authenticated `APIClient` for that Hub with `QuestionReadsClient`:

   ```swift
   let client = QuestionReadsClient { request in
       do {
           return try await api.request(request.method.rawValue, request.percentEncodedPath, body: request.body)
       } catch let error as APIError {
           throw QuestionReadsClient.HTTPFailure(status: error.status)
       }
   }
   ```

   Pass the path through as already escaped. Use the same session routing and credential handling as the existing transcript requests.

2. When the selected conversation opens, create a fresh `QuestionReadsReporter.Conversation(session:)` using the transcript's `AgentRef`. Call `open(_:isActive:)`, forward changes with `setConversationActive(_:for:)`, and call `close(_:)` on exit. Send lifecycle and read events from the same ordered chat coordinator, and carry the captured `Conversation` with callbacks or jump work. The foreground gate is chat shown **and** `scenePhase == .active`. A newly active opening starts GET, and a later activation resumes queued work. A request already on the wire can finish after leaving the chat.

3. Start with the lazy list's existing drawn targets and clipped viewport (`ChatView`'s `scratch.drawnLines` and `scratch.listFrame`). Treat target IDs as candidates. For answers split into lazy parts, resolve the owning exchange and measure against its full bounds in the viewport's coordinate space. Avoid any fixed row-percentage prefilter that can exclude an exchange already covering half the viewport. Apply `QuestionReadVisibility.countsAsRead(.visible(answer:viewport:), isActive:)` to the completed exchanges and coalesce newly qualified IDs into one `markRead(_:in:)` per observation. Re-evaluate visible candidates on foreground return and when their available bounds change. Use the owning user input's transcript entry ID, dropping the `#n` part suffix. Keep tracking outside row bodies, with no per-row geometry readers, full-history scans, polling, or observable scroll state added for receipts.

4. When a user-initiated jump resolves to a completed answer in the current conversation, evaluate `.jump` and record that answer's input ID at the jump action. The `jumpToInput` branch that resolves a line before `jumpToLine` is one such hook. It works before visibility samples or animation completion. Exclude queued and running exchanges and automatic scrolls from the jump hook.

`markRead` retains IDs before any network result. `snapshot(for:)` exposes the in-memory IDs, the optional `since` cutoff, and the local-only state for a chat that needs them. As on Web, completed answers that ended before a known `since` already count as read. Unsent marks survive a later mark, activation, or reopen within the reporter's lifetime. After a 404 or 405 that session keeps local marks for the same lifetime. The existing session-level `/seen` flow continues independently.

The reporter starts no work until a lifecycle or read event arrives. In PR 2, verify that reading on iOS clears the corresponding Web marks, and measure scroll behavior when wiring the existing list callbacks.

## Morning Overview

The iPhone and iPad Overview serves anyone checking their computers, tokens, knowledge base and schedule at the start of the day. This is the headless contract for the SwiftUI page and sidebar entry in PR 2. [#23301](https://github.com/nwverse/persona/issues/23301)

### Inputs and outputs

| Tile | Input the feature supplies | Output for the view |
| --- | --- | --- |
| Computers | Current, scoped `ResourcesFleetMachine` values with latest `/api/v1/metrics` snapshots. Pass each online machine's `machineMetrics(id, range: .day).points` in `historyByMachine`, keyed by the same machine ID. | `OverviewSummary.Computers.compute` returns `fleet` with CPU and memory now and severity-ordered busy/offline exceptions. `cpuTrend` aligns samples in elapsed half-hour buckets from device-local midnight. It averages each contributing machine within a bucket, then weights those averages by core count. Keep nil percentages as line gaps. An empty trend means there are no usable samples. |
| Tokens | `usageHours(1)` (`GET /api/v1/usage/hours`: today's hours and the Hub's `pace`, #21788), the computer cards' `UsageCard`s from `/api/v1/metrics` as the fallback, and the result of `usageWindows()`. | `OverviewSummary.Tokens.compute` returns optional `today`, `aheadPercent` and `tightestQuota`. `today` follows the Resources page's first card (`ResourcesTodaySummary`): the pace's today, else today's hours, else the cards' today. `aheadPercent` is the pace's today against a usual day by this time of day, so it always compares the number shown; it is absent without a pace. Today so far is never set against whole days (that read -100% every morning, #23635). The quota carries the selected account and exact window, stale state, remaining percentage, headroom, tone and the selected window's reset time. |
| Knowledge base | The `KBStats` response when available and the unfiltered knowledge list timestamps when available. See the read contract below. | `OverviewSummary.KnowledgeBase.compute` returns optional `totalEntries`, positive bar `segments` and optional `recent`. Switch on `KBStats.Segment.kind` (`.known(KBStats.EntryKind)`, `.unknown(String)` for future kinds, or `nil` for the unclassified remainder). Each `fraction` is in 0…1. |
| Calendar | Normalized `OverviewScheduleItem` values from available calendar or Hub agenda data. The main chat's Today card has timed `TodayBody.Meeting` records; read the copy the device already holds, never `POST …/today`, which makes the day's card in the main chat. Supply a wider schedule when the feature has one so the tile can show a later day's meeting. | `OverviewSummary.CalendarTile.compute` returns nil if there is no active or upcoming timed meeting. An active meeting takes precedence over an upcoming one. Simultaneous meetings are ordered by start and ID. Start is inclusive and end is exclusive with a supplied end. A start-only meeting can supply a countdown until its start. Both status values carry seconds for the view to format. |

Render each tile from its own input snapshot. Capture the same `now` and local `Calendar` for the Computers and Today projections. Refresh time-sensitive projections while the page is visible and refresh usage history when its Hub day rolls over. Keep network reads, appointment normalization, projections and formatting outside SwiftUI `body`.

### Knowledge base reads

- Use the selected Hub's authenticated API client. Feature-gate the stats request on `KBStats.feature` and decode `KBStats.path` as `KBStats`. If the advertised route answers 404, `KBStats.isUnsupported(statusCode:)` identifies the compatibility fallback. Pass nil stats and keep showing any available list activity. Keep auth and service failures in the feature's normal error handling.
- Stats carry counts, disk use and search index state. The Hub total is authoritative. A missing total leaves the total label unavailable while reported positive counts can still draw the bar. A reported total above the sum of known counts fills the remainder with an unclassified segment.
- For the activity snapshot, decode the unfiltered `/api/v1/kb/{kind}` responses as `KBStats.ActivityList` off the main actor. Flatten the complete list responses across `KBStats.EntryKind.allCases`, keeping meetings and recordings as separate Hub entries. Pass nil when a list request or its `items` field is missing and a complete snapshot is unavailable. A successful empty snapshot yields zero changes.
- `recent.newOrChanged` counts each entry once in the elapsed 24 hours ending at `now`, including both endpoints. The lists supply `modified_at` where available, with `updated` as the older activity or occurrence timestamp. They supply no creation timestamp. Show the combined count from the lists. `recent.added` is available when the source provides creation timestamps for every entry through the normalized `EntryActivity` initializer.

### Today and Needs you

- Use source-qualified occurrence IDs. Send timed items with their absolute start and optional exclusive end. For all-day items, resolve date-only values with the same local calendar used by the timeline. Supply local day start and optional exclusive end for multi-day items.
- `TodayTimeline.compute` includes items overlapping the local day and returns independent `allDay` and `timed` arrays ordered by start and then ID. An overnight item remains visible on both days it overlaps. Display all-day items first. Insert the now line before `timed[nowIndex]`, or after the last timed item when `nowIndex == timed.count`. The line falls after items starting exactly at `now`. Use the empty presentation when both arrays are empty.
- Render Needs you from the Hub's existing owner-waiting data. The Web recap, follow-up ranking and one-line headline are deferred to the server-owned projection. [#23192](https://github.com/nwverse/persona/pull/23192)

## Inbox Folders

PR 2 of [#23577](https://github.com/nwverse/persona/issues/23577) brings folders to people organizing their iOS Inbox. See [Inbox folders](../../../docs/assistant/inbox.md#folders-2026-11-09-2463) for the Hub contract.

- Decode `folder` as `String?` and `folder_by` as `FolderBy?` on `InboxItem`. Older hubs omit both. Pass the visible source's list rows to the `InboxFolders` projections as `InboxFolderItemFields` with their `doneAt` values. Compute the folder bar outside SwiftUI view bodies. Use `""` for All folders and `InboxFolders.unfiledFilter` for Unfiled. Apply the same filter to the list, its sections and bulk cleanup. Waiting Agents appear only in All folders.
- Pass an `InboxFolderRequest`'s `method.rawValue`, `percentEncodedPath`, `query` and `body` to the existing authenticated `APIClient`. Load and update `InboxFolderState` on the default manager, using `.all` when connector sources are in scope. A 404 on load leaves automatic filing off for an older hub. Retry transient failures on a later load. The hub's exact-path totals may cover more done items than the loaded list used for folder chips.
- Use `folderCrumbs` and `childFolders` for navigation, `folderName` for row badges and `knownFolders` for move suggestions. Use `normalizeFolder` to preview or validate a typed path. Send the move to the item's manager with `.path(input)`, `.unfiled` or `.letAIDecide`. The last two encode `""` and JSON `null` respectively. Decode the move response as the updated `InboxItem` and reconcile the row from that response. The hub owns automatic filing and preserves manual choices, including manual Unfiled.
