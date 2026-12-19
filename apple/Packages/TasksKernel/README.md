# Tasks Kernel on Apple

The headless package supplies data for people following Agent tasks, organizing tasks by direction, and managing their
own checklists. `TasksKernel` is the Core library. `PersonalTodos` and `TaskWorkspace` are independent optional libraries
for their respective modules. All three use schema-generated records from `PersonaWire` and take a host-supplied
`TaskTransport` for the current Hub connection.

## Availability and routing

- Read `GET /api/v1/managers` with `CoreTasksClient.roster()`. Feed that roster and the Hub hello's `features` into
  `TasksDiscovery`. For a named manager, its online state and `tasks_contracts_v1` / `tasks_write_routes_v1` flags are
  authoritative. The fleet scope uses all online managers and falls back to the Hub's fleet flags before the roster arrives.
- The Labs preference comes from `CoreTasksClient.settings(for:)`. An omitted `tasks_kernel` means unsupported. An
  enabled preference and active routes are separate facts. `setExperiment(enabled:for:)` sends the server's
  `{ "tasks_kernel": true | false }` shape. The current Assistant write endpoint has no CAS field for this preference.
- From the optional library, `discovery.personalTodos(for:)` uses the selected manager's `module_features` marker
  `modules` and flag `module.personal-todos`. The hello can supply the default manager's flags when its own publication
  is missing. `.unannounced` keeps missing discovery distinct from an explicit opt-out.
- `discovery.taskWorkspace(for:)` checks `module.task-workspace` for the selected manager in the same way. Feed live
  discovery to `TaskWorkspaceStore` with `.setDiscovery`. It accepts reads and moves when that manager reports the module
  available. Both requests carry the selected manager's header.
- Pass `X-Persona-Manager` through unchanged using the supplied `URLRequest`. Fleet reads intentionally omit it.
  Every detail or write targets one manager. The explicit Core detail identity is `TaskAddress(manager:id:)`.

## List and detail contract

| Library | Observed state | Store actions |
| --- | --- | --- |
| TasksKernel | `filter`, `list`, `selectedTask`, `detail` | `refresh`, `setFilter`, `loadNextPage`, `openDetail`, `closeDetail`, `reset` |
| PersonalTodos | `manager`, `list`, `selectedItem`, `detail` | `refresh`, `openDetail`, `closeDetail`, `reset` |
| TaskWorkspace | `access`, `query`, `board`, `reorganization` | `setDiscovery`, `setQuery`, `refresh`, `reorganize`, `reset` |

The stores are main-actor observable. `send(_:) async` publishes loading with the previous value for the same query
while the client actor performs the request. State is idle, loading, loaded, or failed with an optional previous value.
Open details directly by ID, including items outside fetched pages. Closing a detail or resetting a store invalidates
its outstanding results. Create a new store when the Hub, credentials, or manager scope changes. Reset inactive stores to
release retained data. Subscribe to the host's hello, roster change, and Assistant settings change events for discovery.

Core's list exposes server-ordered rows, server counts, the current revision and continuation status. Its Store asks for
50 rows and drops the earliest loaded rows once its 500-row window is full. Refresh starts
from the first page. A list refresh retains all loaded rows only when the first page returns 304 with the same revision.
A 304 with a different revision retains the first page and discards the older continuation. A continuation with an absent
or different revision leaves the existing rows visible with `requiresRefresh`. Send `.refresh` to restart. Request
deduplication uses the task's manager and ID together. Personal list order and calendar day assignments are server values.

## Commands and errors

For Core and Personal To-dos writes, call the feature client and refresh the affected Store after success. Preserve the
user's draft if a request fails. The Core client exposes create, edit, delete, seen and quiet operations and cold reads
for timeline and private images. Use the same operation ID for a Core create retry. For edits/deletes, capture the owning manager's
`/tasks/revision` token with the edit snapshot. A mismatched validator rejects the command before it is sent, and the
client permits one in-flight Core write per manager. Any separate Hub writer can still change data between the revision
read and the command. The server's conditional validators apply to GET. Fetch a new snapshot before retrying a conflict.

The Personal module provides item CRUD, scheduling, calendar, reminder import, delegation and handoff. It does not
advertise cursor, ETag or revision headers. The server owns its conflicts and returns HTTP 409 where appropriate.
Use `PersonalTodoDateChange` to distinguish an omitted date from a cleared date. Delegation returns an explicit Core
`TaskAddress` in the same manager. Open that address through the Core detail action. A recorded handoff follows an
already delivered message. The Main handoff sends the message itself.

The Task Workspace Store sends reorganizations and refreshes the current board query after success. `directionOverride(for:)`
provides the explicit direction to display while a move is pending or while the refreshed board is unavailable. On a
rejected move the pending override is dropped. The refreshed board supplies effective directions, ordering, and counts.

Run `swift test --package-path apple/Packages/TasksKernel -Xswiftc -warnings-as-errors` from the repository root.
