# Web client

## Must

- Use design tokens and named font sizes such as `text-sm`. Add a missing token to the design system first.
- Give each optional shortcut one stable ID in the Go catalog and `web/src/lib/ui-placements-registry.ts`.
  Register shared slot bindings in `spec/ui-governance/slots.json` and render each shortcut in its slot.
- Ship `en`, `zh-Hans` and `ja` together in `web/src/i18n/locales/`. Use plain language in Assistant.
  Keep specialist terms in Agents or advanced settings.

## Must Not

- Never hardcode hex colors or `px` values in components. Never raise token or font baselines.
- Never move or expose controls on upgrade without the user's choice. New optional placements start `hidden` in every scope.

## Verify

Inspect every changed screen in light and dark mode. From the repository root, check the committed change.

```sh
python3 scripts/ci/changed_ratchets.py --ui-only --base origin/main --head HEAD &&
cd web && npm run typecheck && npm run lint
```

## Docs

- [Design tokens](../docs/design/DESIGN_SYSTEM.md#2-design-tokens) and [font sizes](../docs/design/task-cards.md#41-font-sizes)
- [Core UI registration](../docs/architecture/core-ui-governance.md#maintaining-a-change)
