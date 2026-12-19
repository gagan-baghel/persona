# A reply's language

Whether the apps offer **Translate** under a reply (#21695). The node reads the language a reply is written in off its
words (`server/internal/textlang` `Of`) and sets it as the item's `text_lang` on every path to the hub, which forwards
it to the apps (`server/internal/node/text_lang.go`); the apps only compare it with their interface language (the web's
`web/src/lib/reply-translation.ts` `offersTranslation`, the iPhone's `ReplyLanguage.offersTranslation`). All of them read
these cases. All data is made up.

## Rules

| Rule | Cases |
| --- | --- |
| Code blocks, inline code, link and image addresses, web addresses, paths, file names, mail addresses and HTML are not words. | `chinese_with_code_links_paths`, `english_with_code`, `code_only` |
| Han and kana count by character, Latin by word: a Chinese reply with English terms in it is Chinese, English prose with Chinese names is English. | `chinese_with_english_terms`, `english_with_chinese_names` |
| Kana a fifth of the Han and kana or more is Japanese; under a tenth, Chinese (a quoted Japanese word). | `japanese`, `japanese_with_english_terms`, `chinese_quoting_japanese` |
| Traditional Chinese is Chinese: zh-Hans and zh-Hant are one family, as the hub's translation treats them. | `traditional_chinese` |
| Latin text is English only when common English words are a fifth of its words; any other Latin language is no answer. | `english`, `french`, `latin_unclear` |
| The leading script needs twice the others together. | `half_and_half` |
| Too little text (under six Han or kana, under four Latin words), emoji or numbers only, or another script: no answer. | `short_chinese_sentence`, `very_short_chinese`, `very_short_english`, `emoji_only`, `numbers_only`, `korean`, `code_with_one_word` |
| A reply the hub cut for a page is read without the note it ends with. | `clipped_english` |
| No answer keeps the button in every language: a reply that needs translating is never hidden. | every case with `lang: null` |

## Format

`{"version": 1, "cases": [...]}`. Each case has `name`, `description`, `source`, `input` and `expected`. `input.text` is
the item's text as the hub has it, `input.full_size` is set when the hub cut it. `expected.lang` is the `text_lang` the
hub sends (`null` for none), `expected.offer` says for each interface language (`zh-Hans`, `en` and `ja`) whether the
reply gets the Translate button.

## Checks

- Server: `server/internal/textlang/textlang_test.go` (`Of`), `server/internal/node/text_lang_test.go` (the items going
  to the hub, clipped ones too).
- Web: `web/src/lib/reply-language.test.ts`.
- iPhone: `apple/PersonaTests/ReplyLanguageTests.swift`.
