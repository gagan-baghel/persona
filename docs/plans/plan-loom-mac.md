# Plan: a native Mac app written in Loom (#23942)

A native macOS client for Persona whose screens are written in [Loom](https://github.com/TelegramMessenger/Loom), a
declarative UI language rendered with Core Animation and Metal. It sits next to the Electron shell in `desktop/`, which
stays as it is; the earlier native Mac app was retired in #6770, and this one is built so it does not drift the way that
one did. Code: `apple/Mac` (a standalone SwiftPM package). Parity table: `apple/Mac/parity.json`.

## Goals

- Everything the web client does is reachable from the app on day one: the everyday screens are native, the rest open
  the hub's own web page at the same route.
- Mac-only features the browser can't offer: a menu bar item, notifications with Allow and Deny, open at login,
  `persona://` deep links, a notch island, keyboard shortcuts, a Dock badge, keep running with the window closed.
- Following the web is a checklist, not a search: a new web route, module or socket feature fails a test until the
  parity table says what the Mac does with it.
- No change to Persona Core, the hub, iOS, desktop or the web client.

## Architecture

| Layer | What it is | Depends on |
|---|---|---|
| `PersonaMacKit` | Pairing (`persona://pair`, pinned P-256 certificate), the REST client (only `/api/v1/` paths), the event socket, web route parsing, the shortcut table, the island and counts model | Foundation, Security, CryptoKit, `PersonaWire` (keychain, generated `CountsView`) |
| `PersonaMacLoom` | The Loom host profile in `Profile/` (prelude components, the `hub` and `app` library declarations, strings in en, zh-Hans and ja), the screens in `Screens/`, the JSON bridge | `LoomCore`, `LoomCompiler` |
| `PersonaMac` | The app: main window (sidebar and screen), menu bar, notifications, login item, deep links, island, menus | AppKit, `LoomUI` |

Screens are server-driven. A screen calls the generic `hub.get/post/put/patch/delete(path, body)` with paths from
`docs/protocol/protocol.md` and reads the hub's JSON as Loom records, so a screen needs no per-feature Swift types and
the same payloads feed the web and the Mac. The host calls `on appear()` and forwards every socket event to
`on hubEvent(type, event)`; route parameters arrive in the `params` state slot.

The profile folder is the one `loomc --profile` uses, so each screen's `*.test.loom` and `*.mock.json` run with
`loomc test` and render with `loomc shot` exactly as the app compiles them.

## Following the web

- `scripts/test/test_mac_web_parity.py` reads the web's `Route` union (`web/src/lib/router.ts`), its modules
  (`web/src/modules`) and `CLIENT_FEATURES` (`web/src/lib/api.ts`), and fails on any the parity file does not list.
- Each entry is `native`, `hybrid` (a screen for the everyday part, the web page for the rest, with a note saying
  which), `web` or `none` (with a reason). A screen named after a route must be listed as native or hybrid.
- Every literal `/api/v1/…` path in a screen must appear in `docs/protocol/protocol.md`.
- Moving a route from `web` to `native` is one `.loom` file, its test and mock, its strings and one parity edit.

## Phases

| Phase | Scope | State |
|---|---|---|
| 1 | Package, pairing, REST and socket, host profile, sidebar, Persona chat, Needs you, Agents, session | In this PR |
| 2 | To-dos, inbox, computers, terminal snapshot, knowledge, starred, routines, settings | In this PR |
| 3 | Menu bar, notifications, login item, deep links, island, shortcuts, Dock badge | In this PR |
| 4 | App bundle (`apple/Mac/scripts/make-app.sh`, ad hoc signed) in this PR; Developer ID signing and CI on a macOS runner (`swift test`, `loomc test`, `loomc shot`) | Bundle in this PR; CI needs a macOS runner |
| 5 | More native screens in the order people use them (new chat, tool views, history, screen sharing) | Follow-ups |

## Dictation

Mac only (`parity.json` → `mac.dictation`), off until turned on in Settings › Dictation:

- **Trigger**: hold right Option (or right Command, or fn) anywhere. NSEvent global and local monitors watch
  `flagsChanged` and `keyDown`; there is no event tap. `DictationTrigger` (PersonaMacKit) starts on a lone press, stops on
  release after 0.25 s, and cancels on a shorter tap or when another key is pressed while it is held.
- **Recognition**: `SFSpeechRecognizer` with `requiresOnDeviceRecognition`, fed from `AVAudioEngine`. A language without an
  on-device model fails with `on_device_unavailable` rather than using Apple's servers; nothing goes to the hub.
- **Insertion** (`DictationInsertion.plan`): with Accessibility and pasting on, the transcript goes on the pasteboard
  (marked `org.nspasteboard.TransientType`), ⌘V is posted with `CGEvent`, and `DictationClipboard` puts the previous
  items back unless something else wrote to the pasteboard in between. Without Accessibility, or with pasting off, the
  transcript is left on the pasteboard. A password field (`AXSecureTextField`, or secure keyboard entry on) gets nothing
  and the pasteboard is not touched.
- **HUD**: the `dictation` Loom screen in a non-activating panel that ignores the mouse, so the target app keeps focus.
- **Permissions**: microphone and speech recognition (usage strings in `make-app.sh`), Accessibility for pasting.
  Settings shows each one with an Allow button (the system prompt the first time, then the System Settings pane).
- Zero `unsafe`: no pointer APIs, no `Unmanaged`; AX attribute reads use `inout CFTypeRef?`.

## Building and testing

- `swift build` and `swift test` in `apple/Mac` on macOS 15 or later with Xcode (Loom compiles a Metal shader, so the
  Command Line Tools alone are not enough). Xcode 26 and later download the Metal compiler separately:
  `xcodebuild -downloadComponent MetalToolchain`.
- `apple/Mac/scripts/make-app.sh` builds `PersonaMac.app` with `Loom_LoomUI.bundle` (the compiled `default.metallib`)
  and `PersonaMac_PersonaMacLoom.bundle` (profile and screens) in `Contents/Resources`, and registers `persona://`.
- `loomc` comes from the Loom checkout: `swift build --package-path apple/Mac/.build/checkouts/Loom --product loomc`.
- `loomc check|test --profile apple/Mac/Sources/PersonaMacLoom/Profile apple/Mac/Sources/PersonaMacLoom/Screens`
- `loomc shot <screen>.loom --profile apple/Mac/Sources/PersonaMacLoom/Profile --all <dir>` renders every mock
  scenario in light and dark. `--profile` carries no strings, so the shots show localization keys unless the mock
  file has a `strings` record.
- `python3 scripts/test/test_mac_web_parity.py` runs anywhere.

## Risks

- Loom (`TelegramMessenger/Loom`) has no LICENSE file at the pinned revision, so its terms of use are unclear. The
  package is pinned to one commit; this needs a decision before a release.
- Loom is young and changes fast; the pin keeps builds reproducible and is moved on purpose.
