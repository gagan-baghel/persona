# Handoff missing-to-do synchronization

Shared cases for the moment a plan task or live task item names a `todo_id` that the client's current list does not
hold. All three clients replay `cases.json`:

- Web: `web/src/lib/handoff-todo-sync.test.ts`
- Apple: `apple/PersonaTests/HandoffTodoWatermarkTests.swift`
- Android: `android/core/domain/src/test/kotlin/persona/core/domain/tasks/HandoffTodoSyncFixtureTest.kt`

`entry_write_seq` is the optional `todo_write_seq` on the plan task or feed item. `synced_write_seq` comes from the
last complete list read's `X-Persona-Todo-Write-Seq` header or `todo_write_seq` body field. A null entry sequence
means an older hub, where `legacy_refetch_done` and `legacy_elapsed_ms` replace the watermark proof. A zero synced
sequence likewise selects the legacy path when a mixed-manager hub cannot provide one fleet-wide watermark.

`refresh_pending` covers both an in-flight list read and a pending push-driven refresh. A non-empty local list or a
previous `todosLoaded` flag is deliberately not an input: neither proves that this newly created id has arrived.
