# Android client

## Must

- Connect optional modules through `:core:moduleapi`. Only `:app` may depend on `:module:*`, and only
  `Modules.kt` in the app may name module code. Keep the app working with no modules.
- Give each optional Core UI action one stable ID in the Go catalog and Android bindings.
  Register shared slots in `spec/ui-governance/slots.json`. Start every new placement scope `hidden`.
- Ship `en`, `zh-Hans` and `ja` together in the owning module's `strings.xml` resources under `values`,
  `values-zh` and `values-ja`. Keep Assistant copy free of jargon.

## Must Not

- Never depend on `:feature:*`, `:platform:*` or `:app` from `:core:*`.
- Never bypass the placement registry or override a user's choices.
- Never raise lint, module guard or UI baselines. Fix new violations and remove obsolete allowances.

## PICO Space Pro headset (`:spacepro`)

`android/spacepro/` is the standalone PICO Space Pro spatial APK (Kotlin + Jetpack Spatial Compose), not a phone
`feature/*` or `module/*` Gradle module. Its [CLAUDE.md](spacepro/CLAUDE.md) (also `spacepro/AGENTS.md`) maps the packages and the
staged UI-governance relaxation: `page_root: android/spacepro/` relaxes non-core workbenches and secondary panes; the 22 explicit
`exclude` files stay governed — the 11 registered `android-spacepro` window hosts, the conversation/composer, top-level Settings and
host control-builder sources, and the 5 protected-name files. Register headset controls in `spec/ui-governance/slots.json` (`client: "android-spacepro"`); the manifest is authoritative.

## Verify

Inspect changed screens in light and dark mode. From the repository root, check the committed change.

```sh
python3 scripts/ci/changed_ratchets.py --ui-only --base origin/main --head HEAD &&
cd android && ./gradlew test lint :app:moduleGuard &&
./gradlew -Ppersona.modules= :app:testDebugUnitTest :app:lintDebug
```

## Docs

- [Module boundaries](../docs/android/android.md#modules)
- [Core UI registration](../docs/architecture/core-ui-governance.md#maintaining-a-change)
- [PICO Space Pro client](spacepro/CLAUDE.md) and [headset guide](../docs/android/pico-space-pro.md)
