# UI placement fixtures

These synthetic cases pin the UI placements contract of [#28869](https://github.com/nwverse/persona/issues/28869) for every client. The region and entry IDs are sample domain declarations.

| File | What to replay |
| --- | --- |
| [scope-ids.json](scope-ids.json) | Check the same accepted and rejected scope IDs against the wire pattern and the domain. |
| [behavior.json](behavior.json) | Replay each historical baseline in both Web sizes. `before` and `after` are the effective IDs around a meter-only edit; the dock lists include native defaults. The trailing entries in `web.hidden` belong to the composer inventory and stay out of the visible toolbar and overflow. For each dock, set all six choices to their last variant, apply the visibility steps and let V1 reorder the status bucket after the first step. The first variant is the recommended default. Check model availability per mobile and desktop scope, and replay the sidebar write without changing the omission mask. |
| [wire.json](wire.json) | A canonical request and receipt cover every named operation, including an explicit zero limit. The invalidation names the edited scopes. |
| [upgrades.json](upgrades.json) | Evaluate each accepted layout against both recommendations. Each expected projection is a server result for one scope. The host filters that result by its implementation ID and compares visible IDs, region, order, group and variant. |
| [writes.json](writes.json) | Submit the steps in order, carrying the row forward only after a successful write. Omitted input layout or recommendation uses the canonical example in `wire.json`. An omitted expected layout means the input row must survive unchanged. Compare the full stored JSON, including unknown scopes, nested fields, enums and array order, and project any expected views from the saved row. |
| [activation.json](activation.json) | Apply two candidate initializations to one existing Hub. The first supplied baseline wins. The retired mode appears only in the old navigation input. A separate explicitly created Hub starts with the current recommendation. For reconnect, replay the old client's write on its navigation row and compare both records, including the explicit empty phone pins. |

Go runs the domain and preserving storage adapter against the same rows. A database-gated Go test also runs first initialization through `db.UpdateSetting` using independent connections. The Web tests consume the canonical projection and request types and exercise the existing reconnect writer. Translation of older layout contracts, transport delivery and tests with previously shipped binaries are tracked in subsequent phases.

`behavior.json` also freezes the regular Web header in `header_upgrade`. Replay the saved order with and without accepting the new binding. The server projects it as hidden when accepted and omits it until adoption. Offer it to the Web host in both cases and with no placement data from an old Hub: it must be hidden, never in More. Only the old Hub uses the bundled pin order.

Each sheet applies global, form-factor and client layers in that order. Explicit overrides apply after the entire accepted baseline. A client without a bucket inherits its form factor and the shared layer. Newly recommended entries stay out of an existing projection until their binding is adopted at an applicable scope.
