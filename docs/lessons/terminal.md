# Lessons: terminal

Pitfalls, odd behavior, and the tradeoffs made at the time (originally in `CLAUDE.md`; index in `docs/lessons/README.md`). Add new lessons to the relevant section, or start a section if none fits.

- A herdr workspace label is not task ownership (#4786): directory basenames and user renames make it ambiguous. Record
  `task_id` and the actual `workspace_id` with every task session, select resumes by that ID, and require the same pair
  before `workspace.close`. A label is needed only to create or recreate the task workspace. `worktree.create`'s
  `open_workspace` defaults to true; task checkouts on classic herdr and grouped Orca workers can set it false, with the Agent tab opening in
  the shared task workspace instead. Older herdr versions have no checkout-only RPC, so the node uses its existing Git
  fallback for this path. Closing that workspace is not deleting its Git checkout.
- herdr `pane read --source recent` returns at most about 1000 lines (even with a larger --lines), has no offset or scrolling API, and does not persist them: terminal history can only be read in chunks within those 1000 lines; the transcript holds the complete history.
- For keys that distinguish single tap / quick double tap / hold (terminal key-bar modifiers), do not track press and release with `DragGesture(minimumDistance: 0)`: it misses the second tap of a quick double tap
  (XCUITest's doubleTap sends only one down / up pair). Overlay a UIView that overrides touchesBegan / Ended (`TouchArea` in `TerminalKeys.swift`).
- Writing a wide character into a grid takes two steps: write the left half normally; the right half (a zero-width placeholder cell) must not use the rule "overwriting the right half of a wide character clears its left half".
  Otherwise rewriting a wide character at the same position clears the character just written. This is exactly how herdr redraws streaming Chinese, causing whole passages to lose characters on the phone (`TerminalGrid.putRightHalf`).
  Always validate terminal parser changes by replaying recorded real frames and comparing line by line with `herdr pane read` (`TerminalWrapTests`).
- When a custom view receives keyboard input directly (`UITextInput`), keep `hasText` true, or the keyboard automatically switches to uppercase for an empty document. Pinyin uses marked text.
  Selecting a candidate may call `insertText`, or `setMarkedText` + `unmarkText`; treat both as commits (`TerminalInput.swift`).
- Measure the Agent's redraw cadence separately from transport pacing. Claude Code 2.1.312 redraws about every
  110 ms while streaming, while classic herdr observe can emit a frame every 16 ms. See section 10 of
  `docs/integrations/terminal.md` for measurements and the current pacing targets.
- Phone terminal takeover uses `herdr terminal session control <pane> --cols --rows` (a pipe, not a PTY; shares the slot with `terminal attach`):
  herdr puts the pane back to its own size when stdin closes or the process is killed (including -9) **only while a herdr client is attached** (the computer's herdr window, a web Full view).
  With none attached, herdr leaves the pane at the controller's size, and `pane.layout` then reports herdr's headless default (120 × 40), not what the pane's programs see.
  So the node reads the pane's terminal size from its tty before taking it (`herdr.Client.TermSize`) and resizes back to it before releasing (`CloseAt`, #5339); a node killed outright still leaves the phone's size until a herdr client attaches.
  The same goes for observing: `--cols/--rows` at the layout's 120 × 40 cut a larger pane's right edge and bottom rows, so the herdr host's `PaneSize` is the terminal's size too (#5409).
  herdr never provides the program's raw bytes (attach also sends its redrawn grid), and there is no scrollback during takeover. The phone must accumulate history by comparing frames (`TerminalGrid.scrolled`);
  a different terminal emulator library will not solve this. Keys must use RPC events (methods run concurrently on the peer and can arrive out of order). See section 11 of `docs/integrations/terminal.md`.
- Claude Code (2.1.312, default mode) clears terminal scrollback on a resize and redraws only the current screen. During takeover, its output also does not enter herdr history (a 70-line response still leaves herdr history at 0).
  The user considers clearing pre-takeover history normal; do not splice in transcripts again (tried it; the user does not want it). Scroll like Moshi: finger swipes become wheel events through hub → node → herdr `terminal.scroll`.
  herdr passes them to programs with mouse reporting enabled (Claude's full-screen renderer redraws earlier conversation and shows "Jump to bottom"; Claude 2.1.312's fullscreen trial may enable itself without configuration); otherwise it scrolls herdr's own history.
  Do not tell the user "you need to configure fullscreen": Moshi needs no setup; the herdr client receives mouse events. See section 12 of `docs/integrations/terminal.md`.
  For programs with mouse reporting, herdr's `terminal.scroll` **sends only one wheel event per command (`lines` is ignored)**. Without `column` / `row`, it lands at 1;1:
  Codex pins the current question to row 0, which does not accept wheel events, so phone swipes do nothing. node splits the request into multiple commands by line, targeting the cell under the initial touch (or the screen center if unavailable). See section 16.
  Takeover must wait for the terminal view's first layout to measure the phone's columns × rows before subscribing. The terminal view must exist even before the first frame (a spinner can only overlay it).
  build 21 replaced the view with a spinner, so tapping "Terminal" when already connected to the hub spun forever. UI tests opening it directly with `-openPane terminal` first fetched the screen over HTTP and missed this
  (`TerminalTypingTests/testOpeningTheTerminalWhenConnectedDrivesIt` enters the session first, connects, then taps "Terminal").
- Open herdr's observe stream at the pane's actual size (smaller `--cols/--rows` crops the top-left, not reflows); reopen after a pane resize. `terminal attach` changes the pane size and occupies the only slot; do not use it (`docs/integrations/terminal.md`).
- A terminal write can stall on the node's link. Merge the frames that arrive during the stall and keep the gate
  lock free during writes. Request a redraw before the waiting buffer fills. If output still outruns the writer,
  pause the host reader at the backlog limit so the queued VT bytes stay in order. See section 17 of
  `docs/integrations/terminal.md`.
- If a session has a real host pane but reports `has no terminal`, check `isAssistantSession` first, not just WebSocket or Herdr versions.
  The working directory `~/.persona/assistant` and transcript directory are only fallback clues for a headless assistant; users can also restore terminal sessions in those directories.
  A nonempty `PaneID` in the current host snapshot should take precedence over directory inference, but a headless assistant process explicitly owned by node still takes priority (so a stale pane does not override ownership).
  Validate by subscribing through hub and receiving a complete terminal frame, not just a successful WebSocket handshake or `pane_id` in the session list.
  Hub's `decorated` also reclassifies `assistant`, and the phone's Agents list filters by that field. Fixing only node lets the terminal open but still leaves the session missing from the list.
  Hub listing, sending, and renaming must share a classification that includes `PaneID`. Acceptance checks must verify `assistant:false` in HTTP, regular WebSocket, and incremental WebSocket snapshots; assistants without panes remain true.
- Web terminal app shortcuts (⌘K / Ctrl+K, etc., #2330) must pass through before xterm: when `attachCustomKeyEventHandler` returns `false`, xterm returns directly from `_keyDown` without `preventDefault` or `stopPropagation`.
  The event continues bubbling to window, so the page's keydown listener receives it. For keys returning `true`, xterm handles them and calls `stopPropagation`; the page never sees them, which is why Ctrl+K kept sending `\x0b` to the program.
  Pass through only registered keys with Mod (`passesToApp`). Mac ⌥ combinations produce other characters (⌥B → ∫); page dispatch must call `preventDefault` or the character still enters xterm's textarea.
  Identify digits and punctuation by physical key (`event.code`), letters by `event.key`, falling back to `code` only when ⌥ produces a nonletter. Exclude AltGr (Ctrl+Alt on Windows), or typing `@` triggers Mod+Alt.
  Validate in a real browser against the fake hub's `/mock/terminal_input`: pressing Ctrl+K must not add `\x0b`, while Ctrl+C / Ctrl+R / Alt+B still arrive normally.
- `@xterm/addon-search` with decorations (needed for match counts and `onDidChangeResults`) requires `allowProposedApi: true`, or `findNext` throws. It writes new options to its state before comparing them,
  so changing only "Match case" with an unchanged search term does not recompute highlights. Call `clearDecorations()` before a new search (section 20 of `docs/integrations/terminal.md`).
- Focused xterm swallows keys it handles (`stopPropagation`), so window-level Esc / arrow listeners for menus and overlays do not receive them. Blur xterm first.
  During takeover, Ctrl+F belongs to the program (readline, vim); the find shortcut must not steal it.
- Web terminal drag-and-drop (#2333): setting `dropEffect` to `none` in `dragover` prevents the browser from firing `drop`, so the drop explanation ("Take over the terminal before pasting files") never appears; only a forbidden cursor does. For drags that should explain rejection at drop time (file-panel entries), still use `copy` in `dragover`, and decide whether to type in `drop`.
  On the standalone terminal page, opening the file panel beside the terminal can leave the terminal only about 100px wide, stuck at "Connecting terminal" because it cannot compute a usable grid. Use an 1800px-wide window for end-to-end tests.
- Full herdr UI (`herdr session attach` in node's PTY, #2357): herdr's layout, program dimensions in panes, and the focused tab are **shared by the whole session**. The latest action (connect, resize, type) wins—while a browser is connected, Claude on the computer reflows to the browser's dimensions; typing a key on the computer changes it back.
  Test only in your own temporary session (`herdr --session <name>`, then `session stop` + `session delete` when done); attaching to a user's session changes their pane dimensions. See section 24 of `docs/integrations/terminal.md`.
- A PTY client must leave "no process once the view ends": close the PTY master (hangup) → TERM the process group → KILL the process group, waiting at each step. For floods such as `yes`, the PTY reader must stop reading when the ack window fills if no acks arrive, or node accumulates unlimited data. A test passes only when `pgrep` finds no leftovers.
- With xterm's DOM renderer and line height greater than 1, herdr's box lines (`│`) become dashed (box-drawing characters cannot fill the interline gap). Full UI uses line height 1. The single-pane line height remains the old 1.15.
- Capturing transition states with Playwright: taking one screenshot takes about as long as the 220 ms transition. Capture immediately after clicking, then confirm both UIs are still on the page; if missed, try the opposite direction (`transition_shot` in `web_herdr_full_e2e.py`).
- On Windows / Linux, xterm.js sends Ctrl+V as `^V` and cancels the key. The browser does not paste or fire a `paste` event, so clipboard screenshots never reach the page (⌘V and Ctrl+Shift+V do). Intercept it in `attachCustomKeyEventHandler`, read `navigator.clipboard.read()` first, then send `^V` if no files are present (`isCtrlV` in `terminal-conflicts.ts`, #2700).
- Right-click in the full UI must call `preventDefault`: xterm's mouse reporting sends the press to herdr, but the browser's context menu still covers herdr's menu (check `defaultPrevented` on the last `contextmenu` event in e2e). Disable xterm's `rightClickSelectsWord`, which defaults on for Mac. herdr's prefix Ctrl+B and Persona's "Right panel" (Mod+B, Ctrl+B on Windows / Linux) use the same key; both global shortcut dispatch and xterm key handling must pass it through. (Section 26 of `docs/integrations/terminal.md`)
- xterm's DOM renderer adjusts letter spacing by measuring a character repeated 32 times. The browser's `text-spacing-trim: normal` (default in Chrome 123+) compresses adjacent full-width punctuation to half-width: `「「「…` measures as one cell, but is two cells between Chinese characters. The computed letter spacing makes `「` take 2.97 cells, shifting everything after it (row borders in lines containing `「」（）、，：；！？` shift by 1–3 cells, making neighboring pane borders jagged). `.xterm { text-spacing-trim: space-all }` fixes it (`text-autospace: no-autospace` similarly); this has nothing to do with fonts, line height, or scaling in `cjk.ts`. Do not get sidetracked by "font issues": use Range to measure each `│` position minus its buffer column; this is faster than inspecting screenshots (section 27 of `docs/integrations/terminal.md`, #2751).
- herdr writes `ESC[r;cH` before every wide character, so disagreements between xterm's width table and herdr do not misalign buffer columns; they leave stale cells. herdr assumes an emoji takes two cells and does not write the second, while xterm's default Unicode 6 assigns one, leaving old content in the second cell. Use `@xterm/addon-unicode-graphemes` (an exact version; loading it activates `15-graphemes` automatically). Scanning 8266 characters found 1283 differences from herdr for Unicode 6, 160 for Unicode 11, 99 for Unicode 15, and 85 with grapheme clusters (characters added after Unicode 15). Do not guess herdr's width table: capture PTY output from `herdr session attach <temporary-session>`; the column to which the immediately following marker character moves gives the width. When reading bytes, do not take only a character's first occurrence (it may also appear in the sidebar), or a wide character can be measured as one cell.
- In an e2e test for "a frame failed to clear cells from the preceding frame", the second frame must not send `ESC[2J` again (herdr redraws only changed cells), or a clear-screen hides stale cells and the check always passes.
- herdr's focus events do not identify who changed focus (the entire event schema in 0.9.5 has no client field). A focus change always emits three events (`workspace_focused` / `tab_focused` / `pane_focused`; unchanged focus emits none). Web "Follow" needs node's heuristic attribution (a full client just typed into / a focus change we just requested), or any activity in a computer window makes the page follow it. Exclude mouse movement (herdr enables all-motion reporting; moving the mouse in the browser sends `ESC[<35;x;yM`) and page responses to herdr (colors, DA1, dimensions, focus `CSI I/O`) when detecting "just typed", or it stays permanently true (`node/focus.go`, section 28 of `docs/integrations/terminal.md`).
- herdr 0.9.5 has `pane.focus {pane_id}` over the socket, but CLI `herdr pane focus` has only `--direction`; focus by ID must use the socket. Old documentation claiming "herdr cannot focus by pane ID" applies only to older versions.
- Share the full client for a computer: routing between sessions unmounts and remounts the page, so one client per page closes and reopens it every time (also losing the `xterm` screen). Keep the shared feed briefly after the last page unmounts (`LINGER_MS` in `full-registry.ts`) for the next page to take over. Also delay releasing the client when yielding (`YIELD_MS`), or it is released and reconnects between "unmount old page → mount new page".
- To move xterm to another container, `appendChild` its `term.element` into the new container, then `fit` + `refresh`. Reattach size, drop, and paste listeners to the new container; do not call `term.open` twice. Hidden (`inert`) pages must not claim the feed: mount-time `unseen` has not been computed yet, so check `closest("[inert]")` directly.
- WebGL addon disposal removes its canvas, but Chromium can retain the context until collection. Explicitly release it
  when the terminal hibernates, moves or closes. When a retained tab loses `inert`, its computed visibility can stay
  hidden for two animation frames with no intersection change. Recheck the style after it settles. During DPR
  emulation, Chromium can also report CSS pixel dimensions
  for the device-pixel box. Xterm 0.19 can then shrink the canvas while retaining its larger viewport, leaving a
  blank screen even though atlas uploads continue. Compare actual terminal pixels at DPR above one and keep the
  canvas backing size aligned with the viewport when the reported device box is wrong.
- A renderer change can append a 2D overlay after the GPU canvas. Identify the new WebGL2 canvas before installing
  context-loss and size handlers. Partial activation must leave other add-ons' overlays available to the DOM renderer.
- Terminal streams (observe, the phone's control) outlive the `terminal.watch` reply, so they hang off the hub connection's ctx (`rpc.ConnContext`), never `context.Background()` (#5331, fixed in #5351).
  A resident node serves each connection with a new `Node`: on `Background` the old one kept observing forever, and its control kept the attach slot, so the reconnected node got `attach_busy` until the lease ran out.
  To test what one connection leaves behind, serve it under a pprof label and count the goroutines carrying it (`goroutinesOf` in `terminal_conn_test.go`), plus the fake herdr's pids and slot file.
- A branch's checkout folder is `herdr.WorktreeDirName`, never `WorktreeSlug` alone: the slug drops non-ASCII letters, so a Chinese branch is checked out in the checkouts directory itself and `fix/登录`, `fix/注册` collide. `agent_start` fixed this in #5775; the new-agent worktree (#6115) repeated it.

## A shared Codex daemon can keep another Orca terminal’s hook identity

A correct worktree creation result and a successful Agent reply do not prove that hooks belong to the same container. Check the provider session against Orca’s hook entry: a shared app-server daemon may keep the environment of its first terminal. For local Codex starts in Orca, probe the actual terminal executable and use `--no-daemon` when supported; retain explicit remote and already isolated launchers. Exercise the start helper as a process with old/new flag support, preserve the first prompt as one argument, and verify the live hook’s worktree ID before accepting automatic naming.

- Codex compact layouts can place the model/path status and shortcut hints immediately below the composer with no blank separator. Bound the draft at the paired bottom footer, rather than assuming every indented line belongs to the input. Regress both an empty placeholder and genuine multiline drafts, including draft text that resembles footer hints; a false `input_draft` blocks remote messages, while dropping genuine input risks sending unfinished text.
- A dialog read off the screen is read at whatever width the pane has, and the phone's terminal takeover narrows it to the phone's columns. Every row that is not part of what is asked (a countdown,
  a warning) has to be recognised across the rows a narrow pane wraps it onto, or it goes into `rev`: Claude Code's "⚠ … will automatically block this request in 1:53, …" wrapped at 57 columns, its seconds
  went into `rev`, and every answer was refused once the phone had opened the terminal (#5265). Claude Code also redraws its dialogs differently between builds (2.1.322 puts a `│` before each row of
  the command, as before the warning). Check a parser change against real captures at several widths (120, 100, 57, 40) and a few seconds apart. Capture them from a throwaway `claude` in a private pty
  with a VT emulator (pyte), with no Persona hooks and outside herdr: no card reaches anyone's phone, and the screen can be resized at will.
- A dialog can be taller than the 40 rows it is read from (a long command), and Claude Code clips one taller than the pane itself ("↑ 18 more
  lines"): the read starts inside the command's box, and its closing dashed rule is the first one in view. Taken for an opening rule, it made the
  command's rows the warning (not in `rev`) and the countdown a command row (in `rev`): every answer was refused for 3 weeks, and without a
  countdown another command with the same description passed for this one (#23309). Test a parser change on reads cut at the top too, and
  test both directions: what moves by itself keeps `rev`, and every row of what is asked (each command row in view, the question, the
  options) changes it. A test that only checks the first can pass on a parser that compares nothing. The hub keeps every card's screen
  (`interactions.payload`), and a chain of `prompt_changed` lines in its log with the same question is the sign to look for.
- Reading more rows than 40 is not free for every dialog: the parser walks up from the options to the first solid rule, and a dialog
  with no rule over it (a rewind list, a model picker, a Codex approval, the usage-limit question) takes in every row above it, so a
  whole-pane read would put the conversation into its `rev`. A plain divider in an answer (`──────`) also passes for a dialog's top
  rule. #23323 reads the whole pane only for a permission prompt cut at the top, and only when the rows from the rule above read as a
  whole command prompt asking the same thing. Sweep every fixture under a block of conversation (a numbered list, a drawn table, a
  divider) and compare against the bottom 40 rows before widening any read.

## Orca's screen read lifts the input box's text out of the rows (#17042)

Orca 1.4.277's `terminal.read {screen: true}` does not return the screen as drawn: it finds the Agent's input box,
leaves its prompt row as the bare glyph (`❯`, `›`), drops the rows the text wrapped onto, and returns the box's text
as a separate `draft`. A plain read of the rows alone takes every box for empty, so an effort change typed `/effort`
into a user's draft and submitted both together. `orcart.Screen.Text` puts the draft back in its row. The draft has no
colors: with Claude Code 2.1.331 a typed draft and Claude's grey suggested message come back the same, though Orca's
own emulator skips dim cells for its internal "typed text" checks; no method on the local socket returns that. Check
what an engine's read returns against a real Agent on an isolated runtime (its own HOME and profile, a throwaway repo,
a stand-in Messages API) before trusting a plain-text rule, and capture the empty box, a typed draft and the grey
suggestion separately.

When colors are out of reach, behaviour can still tell: Claude's suggestion gives way to a typed character and a draft
keeps its text, so one sentinel typed and erased tells them apart (the box probe, [orca.md](../integrations/orca.md),
"The box probe (#17042)"). A probe that types must check every step before the next and never erase on a guess: the
box read twice before typing, the sentinel erased only when the box shows exactly the expected change, the box read
again after. Claude Code shows its suggestion only from the second assistant reply on (`early_conversation`), so a
stand-in API needs two turns before one appears; its request's last message starts `[SUGGESTION MODE`.

Clearing a draft has the same trap one level down: ctrl+k and ctrl+u clear one row of Claude's box, not the draft, so
a wrapped line or pasted lines keep their other rows. Offer a clear only for a draft the read shows on one row (Orca's
draft gives each row, a wrapped one's too, a line of its own), and confirm the box empty or showing only the suggestion
before typing after it (#19340, [orca.md](../integrations/orca.md), "Clearing a draft (#19340)").

## Orca's schema is not its behavior: fences, folders and tab names (#17043)

On Orca 1.4.277's local socket, `terminal.split` and `terminal.closeTab` accept `expectedIncarnationId` but do not
hold it (a wrong one still split and closed the tab), the split's `cwd` is honoured only by the layout-addressed form
the socket refuses (`host_not_owned`), and on a runtime with no window `terminal.rename` changes the terminals' titles
and the phone tab model (`session.tabs.list`'s `customTitle`) but not the tab title in `terminal.list`'s layouts. Look
the terminal up yourself right before a call whose fence the runtime ignores, reach a folder through the new shell's
`command`, and read a tab's current name where renames land. Check each of these on an isolated runtime: the request
schema in Orca's bundle says what it accepts, not what it does.

## A visible Codex composer does not prove takeover readiness

Codex can draw an empty input box before its folder-trust dialog arrives. A takeover must wait for the original thread to be loaded and joined on the shared app-server, not merely for a running process, a visible composer, or an HTTP success. Test the late dialog after a transient composer, and send a real follow-up from the client. Keep the pending client action mounted when session discovery changes the history row into a live row, or a later failure and its continuation-only fallback can disappear before the request completes (#5739).

## A terminal with no session row, and a wait with no end (#6327)

- A gate keyed on the session row (`session(key)?.canTerminal == true`) silently drops a terminal addressed by its pane (`pane:<id>`, a plain shell), which has no row: iOS sent no `terminal_subscribe` for Open Terminal Here and the page sat on Taking over… for good. When a capability check guards a stream, decide what an address with no row means (`AppModel.terminalUsable`), and let the caller know when nothing went out (`terminalSubscribe` returns false) rather than letting it wait for an answer.
- A UI test against the mock proves the stream only with `MOCK_TERMINAL_STREAM=1` (and `MOCK_TERMINAL_CONTROL=1` to drive). Without it the feed polls `GET …/screen` over HTTP, which works for any address, so a broken subscribe never shows.
- Every subscription that is sure to be answered needs a bound on its wait: a reason and Retry when nothing came (docs/integrations/terminal.md section 30). A Retry that only sends the same subscribe again does nothing at the hub (same device, same size: no new watch); drop it first.

## tmux refuses a new session's command over 16 KB (#10058)

`tmux new-session -- <command>` sends the command to its server in one message of at most 16 KB (MAX_IMSGSIZE, tmux 3.3a); a longer one prints `command too long` on the client's terminal, exits 1 and starts nothing. An assistant's Claude Code start (system prompt, tool rules, `--disallowedTools`) is about 25 KB, so every interactive start fell back to `claude -p`, and the reason read only "exited before it was ready (status 1)": the client's terminal output was discarded. Put a long command in a script and run that (`tuiScript`), keep what a tmux client prints until it is known to have started, and test with a real start's length, not a short `claude --model haiku`.

## A daemonized tmux server cuts a process off from whoever started it (#10058)

`tmux new-session` forks a server that daemonizes: its panes descend from init, not from the process that ran tmux. The node tells the assistant's MCP server and hooks from an Agent's by their ancestry (`mcpAssistantOf`), so interactive Claude Code in such a pane got an Agent's four tools in the main conversation. Run the server in the foreground as a child (`tmux -D`, tmux 3.2 or later), create the session detached with `-N` (without it, a `new-session` that comes before the server listens starts a daemon of its own, and `tmux -D` then finds a server there, acts as a client and exits with "open terminal failed: not a terminal": 1 start in 4 in tests), and set `destroy-unattached` only once a client is attached (a detached session goes at once otherwise). tmux also sets the pane's `PWD` to the `-c` folder as written, and Claude Code takes its working directory from `PWD`: a symlinked home's other spelling became a second working directory. Give the pane the `PWD` the print-mode process gets; `exec.Cmd` with no `Env` adds `PWD=Dir` the same way.

## A stopped Agent's terminal can hold someone else's conversation (#22965)

The pane the node recorded for a stopped Agent is not proof of what runs there now. In one case Persona's restart for
Allow All resumed the same session id on a signed-out launcher; that Claude exited, and a new conversation was started
by hand in the same pane under another profile. The node correctly refused Stop and Close, but its refusal named
nothing, so the user could neither tell what was there nor close it from the phone. A refusal on a terminal should say
what it holds (another conversation, a program, an idle shell) and, where the node can fingerprint exactly that, offer a
confirmed close that rechecks the fingerprint (`node/close_occupant.go`). Treat a pane's conversation as "the same" only
by its own process's `sessions/<pid>.json`, never by the engine's report alone: herdr keeps the last reported session.
Every pane close stays in a function listed in `terminal_guard_test.go`'s `paneClosers`; a helper that decides
(refuse, quit first, already gone) and leaves the close to the listed caller needs no new entry.

## Never pick out a workspace the node made by a label herdr can give on its own (#24420)

The home space (My terminals) was first the classic herdr workspace labelled exactly `~`, on the reasoning that folder
names never produce `~`. herdr does: a workspace it opens without a name is labelled after its folder, and one opened in
the home folder is labelled `~` (`custom_name: null` in herdr's `session.json`). That is herdr's usual first workspace,
full of Agents, so the node took the user's main Agent workspace for My terminals: the listing marked it home, the
catalog dropped it, and `panes.home` reused its plain shell. The home space is now labelled `Persona ~/`, which no folder
name or git branch can hold; herdr keeps custom labels and workspace ids across its restarts, so no node state is needed.
When a label picks out a workspace the node made, choose one herdr can never generate (check herdr's own naming, not only
folder names), keep it off every workspace the node makes or renames with a caller's label at the host's one create and
rename call (`ordinarySpaceLabel`), refuse renaming the special one, and leave it out through one test
(`homeSpaceCandidate`) in every reader that places Agents or folders: the catalog, the launch spaces, the space holding a
directory and the folder spaces sessions join. Send the role to clients on the wire (`role`, `space_role`) so they never
match the label, and copy it wherever a session's space is copied from another's (a sub-Agent takes its root's space in
`resolveCodexHierarchy`): a row with the home space's id and name but no role shows the raw label and offers a rename.
