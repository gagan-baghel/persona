# Integrations data on iOS

This package serves the iOS Settings experience for people managing the services connected to their assistant.
The package supplies the data and editor state for the GA Integrations entry in [#18024](https://github.com/nwverse/persona/issues/18024).

## Wire and routing

| Operation | Contract |
| --- | --- |
| Negotiate for the selected assistant | Read `GET /api/v1/managers`. The selected online roster entry's `integrations_projection_v1: true` selects the authoritative projection. A missing or false field on an online entry selects the older domain collections. An offline or unknown entry reports its own failure. A bare 404 for the roster allows the built-in `assistant` on a pre-roster hub. |
| Read the projection | `GET /api/v1/assistant/integrations` for the catalog, and `GET /api/v1/assistant/integrations/{kind}/{id}` for on-demand detail. The server's counts, capabilities, order, availability, edit affordances and section references drive the views. An alias can resolve to its owner when the requested reference appears in the returned sections. |
| Read older domain collections | `GET /api/v1/channels`, `GET /api/v1/connectors`, `GET /api/v1/subscriptions` and `GET /api/v1/extensions` (or `/api/v1/plugins` according to the hub hello). These collections carry independent failures. They have no projection counts or section descriptors. |
| Read or save channel routing | `GET` and `PUT /api/v1/channels/{id}`. The PUT carries the edited fields and the editor's `expected_revision`. A response supplies the saved routing detail, including the revision. The saved `target` and the effective `target_override` are distinct fields. |
| Read or save extension configuration | `GET /api/v1/extensions/{id}/-/?entry_lists=1` and `PUT /api/v1/extensions/{id}/-/config?entry_lists=1`. For old names use the same suffix under `/api/v1/plugins`. The PUT carries the full `config` object and the editor's `expected_revision`. The entry-list opt-in applies to the full configuration editor. |

Every assistant operation carries `X-Persona-Manager` with the resolved ID, including requests to the default assistant.
The roster read is hub-scoped. References in a projected response, and any owner stamps in domain responses, must match the request.
A failed projected read stays a projected read failure. Closed wire values from newer managers decode as `.unknown` and
the UI can omit their unsupported affordances. Swift projection types are generated from
[the shared schema](../../schema/wire/integrations-projection.schema.json) by `scripts/gen/extension_schema.py`.

Protocol sources are [the assistant routes](../../server/internal/assistant/integration_routes.go),
[channel revision tests](../../server/internal/assistant/channels_revision_test.go),
[extension compatibility](../../server/internal/extmgr/extension_compat.go),
[extension configuration routes](../../server/internal/extmgr/extension_routes.go),
[Web projection decoding](../../web/src/lib/integrations-projection.ts) and
[Web capability negotiation](../../web/src/views/settings/integrations/useIntegrationProjection.ts).
The GA behavior also follows [the server settings compatibility rule](../../server/internal/assistant/integrationscompat/integrations_compat.go).

## Store contract for the Settings UI

Use the `@MainActor @Observable` `IntegrationsStore` as the page's state owner. Observe its immutable
`viewState` and send `IntegrationsAction` values. The first state change happens before the network call.
Capture the complete `IntegrationRef` in a row or form action. Its identity is the manager, kind and resource ID together.

| View state | Actions and rendering |
| --- | --- |
| `manager` and `catalog` | Send `.selectManager(id)` when opening the surface or switching assistants. Render the catalog's idle, loading, loaded and failed states. For loaded projection use the server's rows and filter counts. For loaded legacy collections use their individual results and the existing domain pages. Use `.refreshCatalog(id)` for retry or reload. |
| `detail` | Send `.openDetail(ref)` for a projected row or owned link, and `.closeDetail(ref)` when leaving. Render `detail.content` and use each returned section's reference, `edit`, availability and configuration groups to build its panels. File-managed credentials can still coexist with editable service controls. |
| `editor.base` and `editor.draft` | Send `.showEditor(ref)` with the channel section's or extension configuration section's reference. Build the form from the saved domain detail and keep edits in `.edit(ref, draft)`. Channel drafts are patches. Extension drafts contain the full saved configuration plus the user's changes, including fields outside the visible group. `.discardDraft(ref)` clears an ordinary draft, and `.closeEditor(ref)` closes the form. |
| `editor.activity`, `editor.failure` and `editor.canSave` | Send `.save(ref)` when `canSave` is true. Show reading and saving immediately. A successful write replaces the base with the server response and clears the draft. To update the catalog or detail after saving, refresh the corresponding view. A failed write keeps the draft available. |
| `editor.conflict` | A 409 with `code: "settings_moved"` keeps the original base and draft and blocks saving. Offer `.refreshEditor(ref)` to fetch the current full detail. Once `conflict.latest` is present, offer `.resolveConflict(ref, .useLatest)` to discard the local edit or `.resolveConflict(ref, .merge(mergedDraft))` to adopt the new base and keep the user's merged edits. The next explicit save uses the new revision. Show refresh errors beside the retained conflict so the user can retry. |

The app's device-role affordances also apply to legacy domain panels. `editor.canSave` describes editor readiness.
The extension conflict body can include `current.config` and `current.revision`. The Store waits for an explicit GET so a
merge also sees the latest form and read-only state. When an older domain detail has no nonempty revision, the client
omits `expected_revision` and uses the server's legacy save semantics. Open forms and unsaved drafts are held in memory.
Switching assistants hides the previous editor and fences late catalog and detail replies. Pending writes finish against
their originating editor. Reopening that exact reference restores its draft or conflict.

## Wire into Xcode

Add the local package to the `packages` block of `apple/project.yml` and add its product to `targets.Persona.dependencies`.
For the iOS Settings composition, use the same target-conditional import pattern as the iOS-only packages in that project.

```yaml
packages:
  PersonaIntegrations:
    path: Packages/PersonaIntegrations
# Inside targets.Persona.dependencies
      - package: PersonaIntegrations
```

Construct the client in a Settings-owned adapter from a snapshot of the active hub's request route and credentials.
Pass the routed hub base URL before `/api/v1` and the hub hello's `extensions` feature. Supply the app's authenticated
transport with the existing authorization, locale, TLS and tunnel configuration. Give it the request built by the package,
preserve its manager header, and return the raw HTTP response with its status and body. Keep redirects disabled for these
requests. Create a new client and Store when the hub or credential changes. Use the actual selected manager ID from the
roster and keep the Store while switching assistants on the same hub. UI copy belongs in the Apple localization catalog.

This package's editor covers channel routing and full extension configuration. Connection flows, external-source editors,
extension lifecycle and information access continue to use their owning domain contracts.

Run the package tests from the repository root.

```sh
swift test --package-path apple/Packages/PersonaIntegrations -Xswiftc -warnings-as-errors
```
