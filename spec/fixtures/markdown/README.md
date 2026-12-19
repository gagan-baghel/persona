# Markdown strikethrough fixtures

Shared cross-platform Markdown strikethrough contract (`#23667`): single-tilde strikethrough (`~text~`) is disabled across Web, Apple, Android, and Server (Go) so approximations and numeric ranges (`~14~16 ms`, `(-15~18 ms) ... (-5~7 ms)`) stay literal, while standard double-tilde strikethrough (`~~text~~`) continues to render as `<del>`.

| Rule | Cases |
| --- | --- |
| Single tildes around numbers, ranges, or words stay literal (including in CJK prose). | `approx_range_single_tilde`, `two_ranges_same_paragraph`, `cjk_approx_range`, `cjk_two_ranges`, `single_tilde_word`, `home_paths_with_tildes` |
| Standard double-tilde `~~...~~` parses as strikethrough, including around inner single tildes and alongside single-tilde prose. | `double_tilde_strikethrough`, `double_tilde_with_inner_single_tilde`, `mixed_single_and_double_tilde` |
| Runs of 3+ tildes, inline code spans, link labels/URLs, escaped tildes, and mismatched single/double tildes do not become strikethrough. | `triple_tilde_inline`, `tilde_in_inline_code`, `tilde_in_link_label_and_url`, `escaped_tilde_and_backslash`, `unpaired_double_between_singles` |

## Structure and comparison

- File: `strikethrough.json` (`{"version": 1, "cases": [...]}`).
- `input.markdown`: source Markdown text.
- `expected.struck`: ordered list of strikethrough node plain texts (`[]` when none).
- `expected.text`: visible plain text after Markdown parsing.
- All data is synthetic.

## Verification commands

- Web (`remark-gfm-parse`): `cd web && npx vitest run src/ui/remark-gfm-parse.test.tsx`
- Server (`textfmt.GFM`): `cd server && go test ./internal/textfmt/... -run TestSharedMarkdownStrikethroughFixtures`
- Android (`PersonaGfmFlavourDescriptor`): `cd android && ./gradlew :core:designsystem:testDebugUnitTest --tests persona.core.designsystem.PersonaMarkdownFlavourTest`
- Apple (`SingleTildeEscape`): `cd apple/Packages/PersonaKit && swift test --filter SingleTildeEscapeTests`
- Harmony (`Markdown.ts` non-strikethrough baseline): `cd harmony && node --test tests/markdown.test.mjs`
