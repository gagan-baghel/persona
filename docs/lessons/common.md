# Common cross-module pitfalls

These are the cross-module traps that Agents hit most often. The topic index and the full lessons are in
[README.md](README.md); read the file for the area you touch before changing it.

<!-- moved-from: CLAUDE.md "Most common pitfalls" -->
## Most common pitfalls

- **Several Agents share this repository**: work in your own worktree from `origin/main`, stage only your files, and check that
  `git diff origin/main...HEAD --stat` lists only them before pushing. Use your own simulator and mock hub port (check with `lsof`; stop a
  mock by its port; `scripts/test/test_banned_commands.py`). Name a new database migration by its UTC second, `$(date -u +%Y%m%d%H%M%S)_<name>.sql`,
  never a hand-picked number (`docs/lessons/workflow.md`).
- Scripts that wait for background jobs or logs always have a timeout and end with a one-line verdict on success, failure and timeout.
- **Simulators only through `scripts/app/sim-boot.sh`** (`--profile default|watch|live-activity|stock`, slimmed by default;
  `scripts/test/test_banned_commands.py` holds scripts to it), and never reboot someone else's. At most 3 simulators are booted per Mac (a fourth
  boot waits, then exits 75): reuse one that exists (a new name adopts a shut-down `Persona …` simulator), `xcrun simctl shutdown <udid>`
  the moment you are done, and `xcrun simctl delete <udid>` when the task ends. A failure only on a slim simulator gets rerun on
  `--profile stock` first; a "no system prompt appeared" test proves something only on stock. UI tests launch with `app.launchPinned()` (`scripts/test/test_apple_design_rules.py`).
- A DEBUG launch argument's name must not equal any Swift identifier, or `release.sh`'s strings check blocks TestFlight: name switches
  `open…` / `show…` and add each on its own line, in order, to `scripts/release/debug_switches.txt`.
- Release builds need `SWIFT_REFLECTION_METADATA_LEVEL = all`, or every App Intents / Shortcuts parameter is empty and the app crashes;
  Debug and the simulator never show it (`docs/lessons/ios.md`).
- A missing keychain group shared with extensions silently falls back on devices but works in the simulator: release ipas must pass
  `scripts/release/entitlements.py check` (`docs/operations/release.md`). Everything a Live Activity draws goes in its ContentState or
  App Group files; its extension can't use the keychain on a phone (`docs/apple/live-activity.md`).
- Don't write frequently changing state to UserDefaults (every write recomputes every `@AppStorage` view); use `StateCache`, and
  `@StoredValue` for heavy Mac views (`docs/lessons/macos.md`).
- App targets default to MainActor: closures the system calls on another queue are `{ @Sendable … in`, or they crash; plain data types in
  `apple/Shared` are `nonisolated`. Polling and read receipts use `.tabActiveTask` / `.onTabVisibility`, since hidden pages never get `onDisappear`.
- On the Mac, a constantly running `TimelineView(.animation)` relayouts the window every frame; hand persistent animations to Core Animation.
- **Minimum compiler is Xcode 26.0 (Swift 6.2)**: wrap newer-SDK APIs in `#if compiler(>=6.4)` with the old behavior in `#else`
  (`#available` covers only runtime). Build with 26.0 when you have it; otherwise note the Xcode you used and "26.0 not verified" in the
  PR. Raising the minimum is the user's decision (`docs/lessons/ios.md`, "Minimum compatible compiler").
- The watch app targets watchOS 10 and compiles all of `Shared/`: only watchOS 10 APIs, with `#available` fallbacks (`Color.blended`, not `Color.mix`);
  `sim.sh` leaves the watch out, so check a `Shared/` change with `sim.sh --with-watch` (it says so; `docs/operations/testing.md`, "Development builds").
- The iPhone and iPad app targets iOS 18.6 (#6730): an iOS 26 API gets `if #available(iOS 26.0, *)` with the older behavior, or a
  `SystemCompat.swift` helper; toolbar items choose on the view, since `ToolbarContentBuilder` can't (`docs/lessons/ios.md`, "iOS 18.6 floor").
- Someone else's redeploy can wipe the hub's memory at any time: flows that span requests must be self-contained or persisted.
- The hub's port belongs to `personad.socket` (socket activation) and versions switch blue-green with `personad hub switch`. Before going
  back to a binary that doesn't understand `LISTEN_FDS`, run `PERSONA_HUB_SOCKET=0 scripts/deploy/hub-systemd.sh`; to stop the hub, stop the
  socket too (`docs/operations/hub-restart.md`).
- Behind a container port mapping every connection can look like the bridge gateway, and a same-machine reverse proxy makes internet
  traffic look like loopback: never trust the source address alone (`containerGateway`, `security.proxy_protocol`; `docs/operations/network.md`).
- Claude Code's config directory isn't always `~/.claude` (`CLAUDE_CONFIG_DIR`), and one session id can exist in two; take the most
  recently modified. Verify transcript or sync changes against real transcripts and bump the app's `ChatCache` version when items change
  (`docs/lessons/agents.md`, `docs/lessons/transcript.md`).
- Claude Code's transcript and hook `cwd` follow the model's Bash `cd`: place assistant and health conversations by the directory they
  started in, never their latest cwd (`docs/lessons/transcript.md`, #2368).
