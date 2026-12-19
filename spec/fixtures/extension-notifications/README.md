# Extension alert categories fixtures

These samples pin the `ExtensionAlertCategories` list in `schema/wire/extension-notifications.schema.json`
(#13402; the notification-categories extension point is documented in `docs/extensions/extensions.md`). The
generated Go, TypeScript, Swift and Kotlin types are produced from that schema by
`scripts/gen/extension_schema.py`.

`categories.json` is `{"version": 1, "cases": [...]}`; each case holds `expected.categories`, one
`ExtensionAlertCategories` answer of `GET /api/v1/extensions/-/notification-categories`. The single case
`two_extensions_every_priority_and_switch_state` uses two synthetic extensions and pins:

- all three priorities `P0`, `P1` and `P2`;
- one category with `enabled: false` (the owner muted it through the existing contribution switch);
- one category with `can_disable: false` (a category the product requires);
- the shared `ExtensionID` reference on `extension` and the localized `extension_name` / `title` strings.

All extension, category and title values are synthetic placeholders. `python3 scripts/test/test_wire_schema.py`
checks the sample against the schema and that every definition is reached;
`cd server && go test ./internal/extwire -run TestExtensionAlertCategoriesRoundTrip` reads the case into the
generated Go type and writes it back as the same JSON.
