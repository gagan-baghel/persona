# Quick notes

The sample of `docs/extensions/core-only-features.md`: a feature added to a Persona Core install without changing
Core. It is an ordinary extension, installed onto a running core-only hub.

| It adds | Where |
| --- | --- |
| A page on the main navigation, **Quick notes** (en, zh-Hans, ja) | `persona-extension.json` (`ui`), `page.go`, `text.go`, `l10n/` |
| An app-facing route, `GET` and `POST /api/v1/quicknotes/notes` | `persona-extension.json` (`api`), `api.go` |
| A hub feature flag, `quicknotes` | `persona-extension.json` (`api.features`) |
| A stored value, `notes.json` in its data directory | `notes.go` |
| An assistant read tool, `quicknotes_find` | `persona-extension.json` (`mcp_tools`), `tools.go` |
| An assistant prompt section, `notes` (en, zh-Hans, ja) | `persona-extension.json` (`prompt_sections`), `assistant/notes.*.md` |

Switched off (`personad extension disable quicknotes`), the page, the route and the flag are gone and `notes.json`
stays as it is; switched on again, the same notes are back. Uninstall is different: it deletes `notes.json` unless
`--keep-data` is passed.

## For the assistant

The sample exercises the two assistant points an extension can declare (`docs/extensions/core-only-features.md`):

- **`quicknotes_find`** is a read tool under `contributes.mcp_tools`, served by `tools.go` through the generic
  `mcp_tools` namespace. Its one argument is `words`, a space-separated string. It keeps the notes whose text contains
  every given word (case does not matter), returns at most 20, newest first, as one line per note
  (`- YYYY-MM-DD <text>`), and answers `No quick note has all of these words.` when none match. Unknown argument
  fields and blank words are refused with a coded error; any method other than `call` answers `unknown_method`.
- **The `notes` prompt section** is declared under `contributes.prompt_sections` with one Markdown file per language
  (`assistant/notes.en.md`, `assistant/notes.zh-Hans.md`, `assistant/notes.ja.md`) and tied to `quicknotes_find`.
  Each three-sentence section tells the assistant to call the tool with two or three words from the question, quote
  what it returns, say it comes from Quick notes, and never invent a note. The hub puts the section in the main
  assistant's instructions only while the extension and the tool are switched on.

`go test ./...` runs the sample's own tests together with the SDK conformance checks `exttest.Check` (the protocol and
every page) and `exttest.CheckMCPTools` (the declared tool and the `mcp_tools` protocol).

Use the `sand` wrapper defined in `docs/extensions/core-only-features.md`: it gives every CLI command a clean
environment with the test home's explicit `PERSONA_HOME`, prints the resolved home and hub, and uses a read-only list
before each write. Do not change only `HOME`: an inherited `PERSONA_HOME` can otherwise send the install to another hub.

```sh
go test ./...                                 # its tests and the SDK's conformance check
sand extension test                           # the hub's checks, no hub needed
sand extension pack                           # dist/quicknotes-0.2.0.tar.gz
sand extension list                           # verify the printed sandbox target first
sand extension install "$PWD/dist/quicknotes-0.2.0.tar.gz" --yes
```

`python3 scripts/ci/core-sample.py` runs all of this on a core-only hub in a temporary home, then checks off, on again
and uninstall.

It builds against the SDK beside it (`../../go`); an extension of your own starts from `personad extension new`,
which writes a copy of the SDK next to your code.
