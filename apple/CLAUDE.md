# Apple clients

## Must

- Read [the performance rules](../docs/apple/performance.md#rules-at-a-glance) before editing. Keep I/O off
  the main actor and computation out of SwiftUI `body`. Measure performance changes in an optimized build.
- Cap interface text at `.xxxLarge`. Apply `.readingContent()` only to reading or editing content so it reaches AX5.
- Use `String(localized:)` or `Text`. After building, run `python3 scripts/i18n/apple_l10n.py sync <DerivedData>`
  and complete `en`, `zh-Hans` and `ja` in `apple/Shared/Localization/Localizable.xcstrings` together.
- Keep `client_protocol` accurate and `min_hub_protocol` at 1 for N-1. Gate new features on advertised capabilities.

## Must Not

- Never import, link or weak-link CallKit or use its types in any target. Use LiveCommunicationKit for calls.
- Never branch on AX sizes in capped interface code or lift the cap on a whole screen.

## Verify

Inspect changed screens in light and dark mode, including watchOS where affected. On macOS, run the
source checks and Xcode tests from the repository root.

```sh
python3 scripts/test/test_apple_no_callkit.py &&
python3 scripts/test/test_apple_ax_branches.py &&
python3 scripts/test/test_apple_reading_content.py &&
scripts/ci/apple.sh
```

## Docs

- [Dynamic Type](../docs/design/DESIGN_SYSTEM.md#62-dynamic-type)
- [Protocol negotiation](../docs/protocol/rolling-upgrade-compatibility.md#negotiation-rules-shared-by-every-side)
