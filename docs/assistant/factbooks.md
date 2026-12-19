# Managed factbooks

**Who it serves.** The owner, through the Agents side and advanced settings: a managed factbook is a named,
owner-established ledger scope in which a generic open-source extension mirrors its managed fact entries (for example
an extension that keeps a local fact log and reconciles it with the hub). Nothing here appears in Assistant's everyday
screens, and the hub gives the facts no meaning of its own. This slice adds the ledger admission path: it lets an
extension mirror, list, withdraw and receive change notifications for managed facts. It adds no new table, column or
index; one minimal idempotent migration widens the legacy ledger `by` CHECK so the publisher may be an extension id
slug as well as the four historical values.

## Where the facts live

There is no table of their own. Each fact is a `type: "fact"` entry of the unified ledger
(`assistant_entries.body`, `docs/extensions/extensions.md` "Unified entries ledger") with a structured `fact` part.
The `type` constraint already includes `fact`, and the structured part is stored inside the existing `body` JSONB.
The legacy `assistant_entries` CHECK on `body->>'by'` allowed only `user`, `agent`, `enkeep` and `import`; migration
`20261206134033_assistant_entries_by_ext.sql` replaces that check (locating the anonymous legacy constraint by its
definition, so the migration is idempotent) with `assistant_entries_by_check`, which keeps the four values and also
accepts `^[a-z0-9][a-z0-9_-]{0,127}$` — the same slug shape the Go validation uses for extension ids.

| Field | Meaning | Bound |
| --- | --- | --- |
| `book` | The factbook slug the owner set up; required, `^[a-z0-9][a-z0-9_-]{0,63}$`; mirrored as the tag `factbook:<book>` so the ledger tag filter finds the book's entries | ≤ 64 bytes |
| `slot` | The stable slot key within the book (a namespaced subject/predicate-style key is typical) | ≤ 128 bytes |
| `kind` | The extension-defined fact category; the hub keeps the vocabulary open and passes unknown kinds through | ≤ 64 bytes |
| `value` | The slot or event value as the extension publishes it | ≤ 2048 bytes |
| `qual` | Optional qualification or qualifier that scopes the value | ≤ 512 bytes |
| `vt` | Optional validity-time block `{f, t, p, b}`: interval endpoints (`YYYY`, `YYYY-MM` or `YYYY-MM-DD`), precision (`day`/`month`/`year`/`unknown`) and time basis (`stated`/`event`/`calendar`/`observed`) | each ≤ 64 bytes |
| `ch` | Optional channel marker describing how the fact was observed | ≤ 64 bytes |
| `fp` | Event fingerprint / deduplication key of an append-only fact event | ≤ 128 bytes |
| `schema` | Optional version marker of the fact sub-structure | ≤ 64 bytes |

Every field is a bounded string (or the nested `vt` object). The write boundary decodes entries through
`AssistantEntry.UnmarshalJSONStrict`: an unknown field at the top level, inside `fact`, or inside `fact.vt` rejects the
whole write. The storage read path stays lenient, so entries a newer hub wrote still load during a rolling upgrade.
Entries without a `fact` part are unchanged and remain fully backward compatible.

Lifecycle is the ledger's: a change appends a successor (`supersedes`), a withdrawal appends a `superseded` or `wrong`
record, and nothing is updated in place or deleted.

## Setting them up

The assistant setting `assistant.factbooks` (default `[]`) is the list of factbooks, changed through `persona_settings`
with the usual approval card (the same mechanism as `assistant.rulebooks`). Each entry is:

```json
{
  "slug": "example-facts",
  "title": "Example facts",
  "description": "Optional owner-facing note.",
  "scope": {"executor": "assistant", "machine": [], "project": [], "personal": false},
  "extension_self_write": true,
  "allowed_extensions": ["example-extension"]
}
```

- `slug` uses the same shape as a rulebook slug and is never a file path; at most 16 books.
- `title` defaults to the slug; title ≤ 120 bytes, description ≤ 2000 bytes.
- `scope` uses the same shape as a rulebook scope; `executor` is `system`, `assistant` (the default) or `any` (which
  requires `personal: true`).
- `extension_self_write` is the owner's explicit opt-in for extension self-writes. It defaults to `false`, and while
  false every fact write and withdrawal to the book is refused.
- `allowed_extensions` optionally names the extension ids that may self-write the book (at most 32, each the manifest
  id shape). An empty list means every extension that holds the live `assistant.entries.write` grant may write.

`assistant.rulebooks.list` (`assistant.entries.read`) returns the factbooks in its additive `factbooks` field alongside
`rulebooks`, so an extension can discover the books the owner configured.

## Who may write

`assistant.entries.write` is granted by name only (the legacy full-hub grant never covers it) and the extension
manager checks the caller's live grant before relaying. The assistant then admits a `fact` write only when all hold:

1. the entry carries a typed `fact` part and `type` is `fact` (a `fact` part on another type, or both `rule` and
   `fact`, is `invalid_params`);
2. `fact.book` names a factbook the owner set up in `assistant.factbooks` and that passes validation;
3. the calling extension's authenticated id is non-empty and the book's `extension_self_write` is on, and the id is in
   `allowed_extensions` when that list is non-empty;
4. every `supersedes` id and every `replace_ids` id is an existing `type: fact` entry of the same book; a rule entry,
   another factbook, or a missing id is refused (`permission_denied` or `not_found`).

The hub decides the publisher: the stored entry gets `by` set to the calling extension's authenticated id (the
transport identity the extension manager put in the context; request JSON cannot assert it) and `trust` forced to
`agent`. A request that claims `by: "user"` or `trust: "user_verbatim"` is overwritten. An owner UI token has no
factbook writer meaning: factbooks are extension-mirrored scopes, not owner screen edits. `caller_session`, when
given, is kept as `source.session` for traceability.

`assistant.entries.withdraw` applies the same book, grant and self-write checks to the target entry: it must be a
managed fact of the named book. The withdrawal appends a record superseding the target with status `superseded` or
`wrong`; the reason (required, at most 2000 bytes) is kept on the withdrawal record's `text`. A legacy `type: "fact"`
entry without a `fact` part is not a managed factbook entry and is refused, exactly as unmanaged rules are.

## One write, one transaction

Fact writes reuse the same atomic managed-book transaction as rule writes (`db.WriteAssistantManagedEntry`, the
single primitive behind both `assistant.entries.write` and `assistant.entries.withdraw`):

- the ledger advisory lock serializes appends;
- the record id is derived from the book family (`factbook`), the operation, the extension id and the
  `idempotency_key`, so a repeated key replays the first write with `deduplicated: true`; a missing key gets a random
  id;
- `expected_head_id` and `supersedes` must still be the newest entry of their chain, otherwise `conflict` with
  `{current_head_id, existing_id}`;
- each `replace_ids` entry gets a stable `superseded` retirement record in the same transaction, preserving the
  predecessor's `fact` part, type and book tag;
- the rulebook-only one-active-entry-per-`rule.key` rule does not apply to facts: fact events use the extension's
  union/merge semantics and the write idempotency key / `fp` fingerprint for deduplication.

Each committed change publishes `assistant.entries.changed` with the entry ids, status and the `factbook` name (the
event's additive `factbook` field; rulebook events keep using `rulebook`). Subscribed extensions with
`assistant.entries.read` receive the notification; it is an invalidation hint with ids only, so a reconnecting
extension rescans with `assistant.entries.list`.

## Reading

An authorized extension lists the book's facts with the existing list call and filters:

```json
{"method": "assistant.entries.list", "params": {"type": "fact", "tag": "factbook:example-facts", "limit": 200, "status": "all"}}
```

The tag filter is a JSONB array containment predicate on `body->'tag'`; the same query works over HTTP
(`GET /api/v1/assistant/entries?type=fact&tag=factbook:example-facts`). The response entries carry the typed `fact`
part. The list's personal-data boundary and the extension trust/category projection apply exactly as for every other
ledger entry.

## What this slice deliberately does not do

- No new table, column or index. The only schema change is the one idempotent migration that widens the existing
  `assistant_entries` `by` CHECK to accept extension-id slugs; the append-only trigger, the type/status/trust checks and
  the indexes are untouched.
- The assembly paths (`memory_assemble`, `memory_handoff` and the other context builders) do not read `fact`; writing a
  fact does not put it into any assistant context.
- No quote verification, no slot projection API and no Hub-side attribute semantics, validity interpretation,
  channel grading or settlement/replacement rules. Those stay in the extension that owns the fact ontology.
- The no-production-caller `standingMemory()` read path is not wired up.
- Factbooks have no rendered Markdown, no `rulebook_read` tool and no computer materialization copy; they are ledger
  mirror scope only.

Rulebooks keep their separate setting (`assistant.rulebooks`), structured `rule` part, `rulebook:<slug>` tag, writer
roles and owner-screen flow; their behavior and wire bytes are unchanged by this slice. The two models share only the
ledger transaction, event and list machinery.
