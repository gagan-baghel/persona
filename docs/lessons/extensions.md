# Lessons: extension settings lifecycle

- GitHub settings display a snapshot of Inbox mutes (#32388). Sending it back with an unrelated CI change
  can erase another device’s edits. Keep the writes separate. Applying a mute files open messages, so rolling
  back a connector preference cannot undo an early Inbox write.

- When a standard built-in keeps its module's connector address, count all catalog entries for that
  resource ID (#32188). Checking only entries with a module lifecycle misses a second extension card
  that can show the program as running while the account is signed out.

- When moving a connector into a standard built-in (#31852), replay the chosen account and preferences
  before its first poll. Drain the old watcher before starting the replacement. Restoring the legacy
  connector in that interval starts a second producer with access to the same sealed checkpoint.

- Test upgrades with the old market manifest (#32363). Giving the new manifest an old version number
  misses the case where the registry accepts an installation but the runtime refuses its connector.
  After a settings write, reopen the same store without the built-in and check the package and its grants.

- A Messages ROWID belongs to one Mac (#31852). Bind a legacy cursor to its original Mac before the
  first selection change, even if syncing has yet to start. Keep each Mac's position in the same
  checkpoint as the archived page. Test a switch with an outstanding read and an admitted commit.

- The connector host caches status (#31852). When a selected computer reconnects, a successful
  check inside the program can still leave the host showing it offline. Notify the host and wake
  the existing watcher, including when the newest conversation has stayed the same.

- A disabled alias in the saved modules row may fence a retired producer (#31852). Filter those entries
  before expanding parent switches. Filtering afterwards also drops a real disable inherited from the
  parent, such as turning off the knowledge pages and their history importer together.

- A signed package can supply a settings switch without inheriting a built-in installation (#31852).
  Verify its declared contributions and market before projecting or writing the switch. Keep archive access
  tied to the original installation, and check for a local rollback target even after a verified handoff.

- A single call to an HTTP client can send a POST twice on a 307 or 308 redirect (#31852).
  For an approved comment or review, count requests at the receiving server and reject redirects
  even on the same origin. Keep signed log downloads working through GET redirects.

- After a GitHub connector handback, the same slot can hold a different login at the same epoch (#31852).
  Compare the saved sign-in on reload, retire conflicting epochs, and check the selected computer and
  host again after a token request returns. Test a revoked login separately from restoring business data.

- A trimmed build can succeed while a manager import still brings in the GitHub extension (#31852).
  Check the command dependency graph with `go list -deps` under both `persona_without_github` and `persona_core_only`.

- A reserved skill name can outlive its built-in command (#31852). Keep the name reserved for verified
  packages even on trimmed nodes. Include the available built-ins in the Agent plugin version so a different
  build never reuses a directory that still contains a script it cannot run.

- An official package can leave a disabled built-in in its slot after uninstall (#31852). A retained space can
  also keep its ID through restore and a second retirement. Match the retirement generation in the deletion
  transaction and check the retained settings row before moving files. A compatible reinstall consumes that
  row and adopts the directories even while the old business space remains detached.

- A computer acknowledges a lease renewal even when the program has already stopped (#31852). Drop the
  expiry notification and the next status reply in tests. Check that a later round recovers the program
  and that a reply delayed across a withdrawal cannot restore the grant. Older computers report revision
  zero even after the owner removes a computer or deletes a required secret.

- During built-in migration, a disabled module ID can be a fence for an old producer (#31852). Capture prior
  manager settings with the first migration receipt, before another program writes a fence or removes an opt-in.
  Test each order and restart between commits. Sorting alone can make the wrong default reproducible.

- A module approval covers the settings row and every projected installation (#31852). A manager mutex cannot
  join separate commits. Check even unchanged installation revisions in the same transaction and notify runtimes
  only after the whole batch is visible. Fail the second database write in a test as well as the second enable
  check. Only the former proves that a successful first write rolls back.

- A module PUT returns the whole switch view after committing one choice (#31852). A broken installation
  elsewhere can make that successful write look like a failure. Test the HTTP receipt and the next startup
  with an enabled installation whose legacy producer is marked disabled. Keep the marker in storage and
  omit the installation from both choice lists while its identity is in doubt.

- A managed key can pass a write/read test and still fail after host key rotation (#31301). Preserve the same
  authenticated installation, name and space when checking backups and resealing both active and retained rows.
  Test an explicit restore after rotation, not just the live installation.

- A retired Web page grant does not tell you whether the owner disabled the page (#31301). Package replacement
  retires grants too. Keep the decision outside the activation row, test pruning before reopening, and check an
  old confirmation against the new grant even when the same bytes return.

- A usable marketplace is not proof of a signed installation (#31301). Test removing the last trusted key with
  both a staged preview and an installed package: the catalog can become unsigned, but neither package may
  inherit that status. Test stricter page confirmation through installation too: an exact digest comparison
  after download can accidentally block an upgrade the marketplace correctly classified as safe.

- A protected drawing must reach cache eviction even when a draft or a pushed page prevents saving (#31301).
  Check both page indexes and watch writes, not just the final storage contents. A later cacheable redraw must
  not inherit loaded diff lines from a protected drawing.

- A routine's installation and its delivery receipt have different lifetimes (#30994). Check the installation
  again before accepting a plan, not when delivering a snapshot it already produced. A switch between dispatch
  and completion must neither lose the card nor give a retry a second receipt for the same UTC occurrence.

- A provider's meeting switch is a view of Recording settings, not an extension preference (#30994). Keep it out of
  configuration, credential checks and program initialization. Test a stale settings save and a different provider
  selected elsewhere. Check consent again after reading sealed data: a key read can finish after a grant is revoked.

- A live program is not proof of a live tool call (#30994). Concurrent calls share a process. Bind the caller and
  selected source to a one-use ticket on that exact run, cancel it with the originating call, and check the grant
  again before releasing the result. Test the real transport: an ordinary byte slice encodes as base64, not a JSON object.

- A migration marker only stops readers that know about it (#30447). Test a writer handoff to the previous
  Manager after editing and after purge. Its archive and scheduler must not see old settings, even when the
  current installation is enabled. Test private reads again with the program disabled or absent: those requests
  do not pass through the program's caller checks.

- An RPC initialization reply does not prove that a program's HTTP listener has bound its socket (#30447).
  Call `ext.BindHTTP` before starting RPC, then run the returned serve function. Test a single dial on the
  first `initialize` reply, not a loop that eventually sees the socket.
  For an installation request, allow the first health interval for a missing or refusing Unix socket to appear.
  Retry only the dial, never a request that might already have reached the program.

- A successful POST does not prove that an older hub understood a new field (#30447). Negotiate before sending,
  not after a timeout. Test a lost reply followed by a hub upgrade: a stable key alone is insufficient when the
  two transports look in different receipt tables.

- Revoke appointment bindings on deletion of the exact installation, not on disable or a change of provider
  (#30447). The binding owns the call receipts, not the personal to-do or call history. A check that only tries
  to access an old binding from a fresh installation misses orphaned rows: count them immediately after uninstall.

- Test a cutover with an already booked meeting while a review is being regenerated (#30447). A `preparing`
  review can still own a live appointment. Adopt it before activation just like a ready review, or the resumed
  clock will miss the call. Run the real binary too: its build version must not override the manifest version.

- Exercise the first forwarded request immediately after enabling a program (#30447). `BeginHTTP` admits the
  request but waits only for on-demand programs. A startup program can still be initializing, with no socket yet.
  Wait for readiness inside the admitted request and keep the installation pinned through the response.

- A fresh built-in row is not a package reinstall (#30447). After a keep-data uninstall, restart the host and
  check both providers: the compiled program starts with its own defaults and fresh storage, and only a verified
  package handoff can claim retained preferences. Settings the owner saved on the replacement built-in take priority.

- Send the chosen `keep_data` value explicitly in both directions (#30447). An omitted flag used to delete files;
  now it keeps them. A late node state can also follow the stop sync, so check the live switch as well as identity
  before publishing it: older nodes send revision zero even after the switch changes.
  Distinguish storage retained before provenance was recorded from a new uninstall with an unverifiable provider.
  Only the former keeps the old explicit owner restore path.

- A new UI action result needs more than generated types. Both SDK dispatchers decide whether an empty action
  should render again before applying legacy navigation. Test an intent-only response there, and check the original
  JSON on both HTTP and native receipts before a typed decoder can discard forbidden fields (#30425).

- A module switch that removes a connector must join its workers even if the connector preference already canceled
  them (#28871). The registry keeps those workers joinable after cancellation. Apply the saved switch and token source
  before starting a new connector, and leave an extension holding the same id in place.

- Re-run module-switch bus tests with a real database when a manifest changes its hot-reload policy (#28871).
  `TestAssistantModulesOverBus` skips without `PERSONA_TEST_DATABASE_URL`, even with `PERSONA_SLOW_TESTS=1`. Assert the
  loaded module and restart receipt after the write through the selected manager.

- A built-in manager running as its own service or in a separate network namespace must not derive extension Hub access from a shared `hub.json` copy's `listen` (#27964). Only the Hub child is direct; every other deployment sets `extmgr.Options.HubRemote` and uses the manager-scoped relay, whose target is `Options.HubURL`. `hubURL()` is the single source for `PERSONA_HUB_URL`, initialize and the sandbox egress `HubAddr`; never add a `127.0.0.1:18660` fallback for a manager. The Hub's proof and `extensions.authorize` path treats `assistant` like any other manager, so test the real relay request and its proof for that id.

- Record the previous sealed page when producing Web bundle upgrade lineage (#24161). A privileged first install
  adds all its actions, and an upgrade that only adds files has no previous file digests. Test both cases through
  the installed package's sealed snapshot.

- Set up fake computers before connector startup, since the first connection check reads the computer map. For
  extension restart tests that need an official market, persist a signed fixture catalog through the market API.
  An in-memory market entry disappears on restart and can trigger a background fetch during test cleanup.

- Extension UI discovery and the hub's kept answers must use the same normalized platform (#22675). The desktop
  shell uses Web even when its render body says `desktop`. Keep that old render context for undeclared pages.
  Separate the platform-specific lists from the unfiltered list and use the same fallback resolution on a direct open.

- Installed extension ids can collide with connector or channel ids under one assistant (#17762). Use the live
  host registration when it exists and an unambiguous contribution of the matching resource type next. Check both
  before using an older producer's equal id, so a built-in connector or a second claimant keeps its own settings.

- A registry reload can recover basic display metadata from a manifest that failed strict parsing (#18424).
  Validate setup links as the guide itself is decoded so that the recovery path can only project validated guides.

- Installed page declarations outlive admission budgets (#31301). Keep their structure and permissions readable;
  reject an over-budget page before reading its files, not the extension or its other pages. Test a registry restart
  and re-enable using the same package that a fresh preview refuses.

- Copying a local package directory erases a file's hard-link count (#22675). Check the opened source file before staging and check page links again when a preview commits, even if its content fingerprint would match. Keep the verified bytes with the page snapshot so edits to the package cannot change what later review reads.

- A computer's extension sync must not prune other computers using an old configuration snapshot (#15433). A snapshot can pass the registry-current check, then be overtaken by a configuration change while another computer completes its sync. Read the current selected-computers list under the node-state lock before pruning: this preserves newly selected computers' `running` or `outdated` rows and still cleans unselected rows for computers removed from the fleet. A deterministic old-snapshot regression checks both contracts without sleeps; multi-CPU repeats exercise the original fan-out race.

- A partial Lark feature save through Settings PUT or `feishu.configure` must retain its supplied keys until the final locked commit (#12646). Expanding them into a full snapshot before credential validation lets a delayed save overwrite another client's successful switch change. Merge into current features after validation, and snapshot rollback state at that commit so a failed write preserves intervening saves. Test the real settings route with a paused fake BotInfo response and let a second single-switch request finish before releasing it.

- Device-code pairing belongs to one effective session across clients (#12620). Serialize binding separately from the settings mutex, including the finish that saves credentials and ownership; a canceled waiter must leave the active operation alone. Every settings entry point that changes credentials shares that lifecycle and retires the old registration in the same successful commit, while unrelated switches stay independent; failed validation or persistence keeps the previous session. Keep terminal errors until an explicit bind action rather than creating registrations from background polls. Pause fake Begin, Poll and credential-validation responses to verify concurrent clients, cancellation and late results without calling a real accounts service.

- Node package transfers share a framed RPC stream with heartbeats (#8609). A 1 MiB chunk becomes about 1.4 MiB after JSON/base64 encoding and blocks that stream for about 20 seconds at 70 KiB/s. Use 32 KiB chunks for plugin packages, including on existing nodes: their chunk handler checks offsets, not a fixed chunk size. Keep failed package attempts across connection replacements and delay them for ten minutes; the lease loop retries due packages on its next tick, so a stable reconnect does not leave them missing forever. Always check `plugin.node.have` first and clear the failure when it succeeds. The old wire protocol cannot query a partial upload's acknowledged offset; cooldown is not resumable transfer. A throttled RPC-pipe test proves heartbeat queuing and byte integrity, not WebSocket/control-frame behavior, which still needs a live check.

- Bundled-logo tests must include the production facade and connection, not only a stub that overrides the optional methods (#5461). A process-owned Android facade otherwise inherits the unsupported default even though direct HTTP and UI tests pass. Check download limits before a general-purpose client buffers the response; streaming bodies belong on `Dispatchers.IO`. Both clients' private image caches need the actual default-manager identity, not an empty selector or an unchanged singleton API.
- SDK manifest projection is also embedded in the trusted Deno adapter. After changing the TypeScript projection, regenerate `scripts/gen/deno_adapter.sh` with the CI-pinned Bun version, not only the schema/wire bundle; `TestTrustedAdapterMatchesOfficialSDK` compares the installed adapter's actual bytes. Until #6001 any `sdk/ts/src` edit counted, even type-only changes to `wire.ts`: when the bundle's symbols changed, Bun's identifier minifier handed out different short names, and the adapter's bytes changed with no change in behavior (#5862 after #5834, #5971 after #5934). The adapter is no longer identifier-minified, and `pre-push` refuses an `sdk/ts/src` change whose adapter is stale, or that it cannot check without Bun (`docs/operations/testing.md`, "Trusted Deno adapter"). Without Bun this test fails on every tree, so "fails the same on main" says nothing about your change: install the pinned Bun (`docs/lessons/testing.md`) and run it. Authenticated logo fetches must reuse the regular API's client and selected-manager headers as well as authorization.
- Bundled artwork (#5461) is signed source/catalog metadata, not a new required runtime field: package and runtime manifest responses strip `icon`, and the package keeps `assets/icon.png`. A client must authenticate only the manager-built relative icon path; an external HTTPS logo must never inherit that authorization. Check catalog trust and package identity before and after reading the shared image cache, and do not hold the market lock or install an extension to draw its preview.
- Category IDs (#28451) come from the installable package manifest and its matching marketplace release manifest. Older hosts reject new manifest fields. Ship host support first and keep an artifact packed with `--legacy-manifest` during the compatibility window. Use the stripped manifest in the matching market release so newer hosts infer the same categories from either install source.
- Test catalog artwork with real transparent PNGs in both appearances (#4780), not only colored mock tiles: a black GitHub mark can decode successfully and still disappear on a dark role fill. Loaded logos need a neutral light backing; a missing or failed logo keeps the earlier role-tinted glyph. PNG publication also avoids assuming every native image loader can decode SVG.
- Catalog display metadata belongs beside the signed entry, not inside its runtime manifest (#4780): an old strict manifest decoder can reject a whole package for an unfamiliar icon field. Keep signed payload bytes intact and sort the API projection, never the verified entries. `MarketView` also has a legacy mirror converted by a Go struct cast; additive fields must be added at the same position there or the old endpoint stops compiling. Preserve absent download counts separately from explicit zero.
- GitHub markets already support repository-relative installable archives through the contents API with the existing market credential (#3363). A branch-following catalog and its packages are separate reads, so publishers must retain immutable version paths; SHA256 detects changed bytes but cannot recover a deleted old archive. Direct private raw-host URLs do not receive the API-bound token. Nonofficial plain catalogs remain unsigned; repository publication does not relax official signature or owner-pin checks.
- A destructive endpoint is not a preflight. `DELETE .../{id}/-/` can return dependency blockers, but when nothing blocks it the extension is removed. Never call it to populate a confirmation dialog. If a client needs a dependency/removal-set preview and the manager does not expose one, keep the standard action visible and disabled with that specific reason; the API change is a separate task.
- `ExtensionView.kind` is a contribution category from `Manifest.Kind()`, not the installed execution runtime. Do not display UI/connectors/voice as a runtime simply because another client does. If the installed declaration's runtime is not in the response, show Not provided and document the missing read-only field.
- Attached extensions can carry installed-looking metadata. Decode the existing `attached` record before deriving market capabilities; source text or an origin alone must not turn an externally running process into a host-managed package. Keep sandbox failures and externally reported runtime versions separate from the saved Enabled preference.
- The paused automatic-upgrade switch still represents the saved preference. Do not render it off because the extension is disabled, and do not submit a dirty configuration draft when changing lifecycle preferences. Manager-bound market checks and permission previews must use the same manager as the settings page, including global automatic-upgrade reads.
- Mirror saves replace both fields, so retire the whole form on credential-generation or manager changes and bind each request to that captured context. A read waiting behind a dispatched write must check its own context again before sending; the original write may still commit. Name the selected manager in both header and query because the hub gives the header precedence over the query. Exercise shared synthetic server state through the real REST client, including late authentication and proxy responses.
- Extension-summary UI tests must count only the current assistant's share of the merged mock list (#9759). `MOCK_EXTENSIONS=1` stamps built-ins once per installed manager; the default Settings page owns `manager == "assistant"` and unstamped legacy items. The loaded usage card can also push later extension rows below the viewport: scroll until the lazy rows exist, then scroll back before opening Example Notes; waiting alone cannot create an off-screen row.
- A new `NavIcon` is a hub feature first, not just an extension change. The hub checks a manifest's `ui.icon` against the icon list compiled into it (`wire.NavIcons`, equal to `schema/extension/view.schema.json`'s enum: `TestNavIconsMatchViewSchema`), so an extension that names an icon the deployed hub does not know fails to load whole. Put the icon in the schema and in every client, ship a hub build that carries it, and only then release the extension that names it; until then the package keeps the old icon.
- A node-only extension's top-level `status` is not the hub process's. An on-call `runtime` parks as `stopped` when idle and a manifest with only a `node` section gets a declaration-only `running`, while the program that does the work runs on computers (#7457). In `extmgr.view`, aggregate from `nodes` (`nodeStatus`, `node_status` counts) whenever the hub runs no live process of its own, and keep `disabled` / `needs_setup` / `incompatible` as the hub says them. Clients read the one aggregate line with localized plural wording and must not re-derive the rule from per-machine rows.
- A polled bind response replaces the client's entire prompt (#12688). Keep actionable setup diagnostics in the manager's credential-bound state rather than a request-local string. Persist only the safe outcome needed for localization; regenerate the hint and console URL for every pair poll without retrying remote configuration. Clear the outcome on pairing or credential replacement, and discard results from older credentials saves, including a save of the same app and secret. Carry the actual commit receipt out of the locked save instead of looking up the current sealed value afterward: another save can finish during post-save hooks. Check the pairing lifecycle too, since owner can change from empty to paired and back while configuration is pending. Roll back rejected writes before acknowledging them; when clearing setup guidance as part of an owner commit, restore it if that write fails so the redemption transaction can restore its owner and code.

- Cua Driver (0.38) keeps one current snapshot per window, shared by every session (#7560). A `get_window_state` of a window, from any session label, replaces that window's snapshot, so element tokens another session read from it go stale. Never re-read a window an Agent or the assistant is acting in just to check something; `protectedapps` traces a token by reading only System Settings' windows. Older snapshot ids still answer `since`, from any session: a read of window W with `since: <id>` says `other_window` when the id is another window's, which is how a token is traced to its window without the call's pid (a token carries its own; Cua Driver ignores a `pid` given beside it).
- The hub's session list is a bounded view of a computer, not its inventory (#10941). A node lists a quiet Claude Code chat only for a week, among its 80 newest and once its transcript holds 2 KB, so a rule that lets an extension act only on listed rows takes away chats it legitimately owns, on a busy computer within two days; a stopped Agent takes no message, so for a resume nothing else brings it back. Decide such a rule where the evidence is: the hub refuses what its list says (a row in the health space) and hands an unlisted id, marked, to a node that announces the check, which knows the transcript, record and directories. Make the node's refusal byte-identical to the hub's own 404 so the extension cannot tell a health chat from no chat, set the mark after every fill so the caller cannot drop it, and keep the hub's refusal for nodes that do not announce the check: an older node starts a new conversation under any id it is given. The node's own evidence is bounded too: an engine runtime (Paseo) runs an Agent under the id Persona named it by, with no transcript under that id and nothing in the node's files once the engine stops listing it, so keep the node's record of every start the check must later recognize, and answer what does not depend on the id (the engine is away) before refusing the id. Trust only evidence no later write moves: a resume writes a terminal record anew with the folder it names, so a record says where a chat started only when nothing but the start writes it (an engine runtime's), and that mark must reach the hub's copy or a node restart loses it. Decide the id-dependent answer after every check that holds for any id, or a request those checks refuse tells the ids apart.

- A display profile can outlive its connection and inherit the built-in Assistant's defaults (#17699). Bind an
  extension's read authorization to the connection that validated its route and token. Legacy owner trust comes
  from that connection's own snapshot. A partial snapshot without a profile or a reconnect requires fresh evidence.

## Custom Web page authorization

- A successful action can outlive its page lease (#31301). Keep pending clipboard values under the same lock
  as revocation, erase them even when no request is active, and check the complete instance on consumption.
  Do not fall back to a temporary text area if a protected clipboard write fails. Ordinary page action
  decoders must reject process-only copy results rather than forward the original bytes.
- A sandboxed frame can still navigate itself. Its own `connect-src` does not cover that navigation. On Web,
  put the guest `srcdoc` inside a second opaque document with `frame-src 'none'` so the embedding policy blocks
  the request. Verified Electron already blocks the navigation and refuses nested sandbox launches. Bind the
  private bridge port to the actual guest window, not just the `null` origin shared by opaque frames.
- Check the size of a page before encoding and the size of its response after encoding. Go's JSON encoder can turn
  a single `<` into six bytes. Relative imports and `url()` belong to the file that refers to them; resolve them
  against the seal before the stylesheet loses its directory in the sandbox. Never copy an arbitrary URL into the frame.
- A package can return to an earlier digest after rollback or reinstall. Bind each grant to its activation and
  revision. A confirmation carries the grant that opened it, including across revocation and
  reauthorization of the same digest. Persist package lineage with the registry transaction so a disconnected manager
  can prove that a restored digest is a new activation. Keep the revision of each page whose sealed contents and
  backend binding are unchanged.
- Resolve the live owner credential at the Hub and carry a one-use proof bound to the exact page decision across
  the manager relay. A personal Hub uses the `hub:` subject namespace. Serialize its page transactions with the
  first subject insertion so admissions and leases captured before enrollment fail once enrollment commits.
- Send the Hub status's opaque revision and digest with every decision. Retiring a runtime grant on upgrade is
  different from disabling a page. Persist the owner's revocation separately so even a signed official page stays
  off until explicitly enabled. Revocations imported from old grants have no consent digest or provenance. Treat
  a missing match as false and read the revocation separately: a SQL `NULL` cannot scan into a Go `bool` (#31301).
- Keep a custom page's declarative alias on the declarative renderer and action route. Dispatch its privileged
  actions only with the running instance's exact grant. A browser-trusted click can authorize one call during
  event dispatch. Startup, hover and timers cannot borrow it.
- Use the manager's full discovery list to resolve a pushed Web bundle by extension and page ID. The sidebar
  projection only has `nav_page` places. Handle the push in both Web renderers so a custom subpage opens with the
  same authorization gate.
- A local surface directory can be a link even if every file under it is regular (#23336). Check the package root and
  the declared directory's components before discovery. Open files without following links when reading the payload
  because a development folder can change between discovery and opening.

## Draining a Messages reader

When changing Macs or providers, close admission and join outstanding node reads before stopping the
connector process. Stopping it first cancels its RPC contexts and can make the switch finish while a read
is still pending. `TestIMessageInFlightSwitchPostgres` holds a real request at the synthetic Mac and
checks the retired reply against the archive fence.

## Settings recovery and connector identity

- A failed initial settings read is unknown state, not a fresh install (#12676). Decode into a temporary defaulted value, publish only on success, and gate both mutations and status reports until then; reporting an empty owner can make a downstream manager clear valid pairing state. A later successful lookup must also restart the saved enabled transport, with one shared retry cooldown across readers and writers.

- Recovering the settings value is only half of identity recovery (#12676): a connector may have cached its runner and account-specific Inbox state during startup. Keep the connector registered so its disabled/feed/options settings restore before it can run, gate process execution while identity is unknown or stale, then synchronize and replace it outside the settings lock. Bound the storage read itself, release the settings mutex during I/O, and coalesce concurrent lookups instead of making them wait for that read.

- Dependency recovery must include every independently stored policy (#12676). A readable account record does not make unread connector switches safe: quarantine the connector, then read and apply its durable enabled/feed/options choices before starting it. Keep failed profile synchronization pending for coalesced, cooled-down retries from normal entry points, even after the account record is cached; a temporary runtime quarantine must never become the preference copied into the replacement.

- Registry publication and activation are separate boundaries (#12676). Keep a replacement quarantined until its instance disabled mark is applied, then release the gate and enable only when allowed. Fence every CLI invocation to the currently registered instance too: removing an old instance clears its disabled mark, and an unchanged profile name does not make that retired instance current.

## Manual bot pairing

- Manual Lark pairing has two settings writes: committing the owner/code, then enriching the contact name (#12703). Publish success audits, greetings and assistant notifications only after the owner/code write succeeds; on failure restore the pending code and allow a fresh message with the same text immediately. If only the name write fails, restore that name while retaining the durable owner. Use the real bot event path with independently failing writes to test both contracts.

## Message intake and recalls

- GitHub can return 304 for page one while a later notification page still needs a retry (#31852).
  After a failed page or unfinished detail reads, fetch the list unconditionally. Keep the stamps of
  committed threads so the retry only fetches missing details. Test with an unchanged Last-Modified value.

- Register pending owner messages before waiting on their inbound predecessor (#12644). A handed-message history cannot recognize a recall of a message still waiting in that queue. Bind both pending cancellation and handed recall evidence to the bot identity, owner, chat and message; serialize the cancellation-to-handoff transition under the same lock, and keep pending records until their handlers finish rather than evicting them with bounded history. Deduplicate pending references and reserve their queue position in one short lock even after the recent-id ring evicts them; release only the reservation owned by that handler and refresh the existing bounded recent history on completion. Bind the production connection callback to its source generation, and check that source and any supplied envelope App ID under the admission/recall lock; same-app credential refreshes retain stable pending references. After local cancellation, retain its exact source in bounded recent history with a canceled state, distinct from a handoff: the assistant recall wire carries only an id, so losing that source makes a wrong DM look unknown. Ownership evidence does not grant receive permission: reapply the current topic and mention policy after the wait. Reproduce the window with real inbound events and a fake assistant blocked inside the first handoff, then use a normal next message as the completion barrier.

## Message readback

- A successful Lark message readback can mark an item `deleted` (#12690). Check that flag before parsing a private reply's parent, resolving its sender, or collecting its media: success alone does not make the quote usable. Exercise the real reply handoff with synthetic old content and resource keys, and assert that the new message's own attachments still arrive.
- A sandboxed Node extension that reports its service "unreachable" with zero egress decisions never reached the proxy (#15707). Node's native `fetch` / `WebSocket` ignore `HTTP(S)_PROXY` unless `NODE_USE_ENV_PROXY=1` is set, so inside the Linux network namespace they fail with `ENETUNREACH`; the hub now sets it with the proxy variables. A process that stays `running` is not a healthy connector: compare `sandbox.egress` counts with the connector's error before blaming the service. A destination kept in an extension's own sign-in record cannot become a grant automatically; the owner allows that one host in the admin UI (`docs/extensions/extensions.md`, "Extension egress rules in short").

## Lark sender-name backfill

- A one-time repair that makes paced API calls needs a resumable position, not just a bigger budget. Backfill v3 could not finish very large groups within one time budget at the family request rate. Two large groups whose unnamed senders had left could never fit, and with no position saved every run started again at page 0. The `context.DeadlineExceeded` it returned was classified `other`, so the binding's health showed `failing`. Make a budget-limited step stop partial and save its cursor. Let only owner-fixable errors (scope, auth) change health. Reproduce with the standard family rate on the fake clock (`TestResolveNamesCompletesTwoLargeGroupsOfLeftSenders`), not with the test syncer's unlimited rate.

- Tightening who an event reaches must not silently cut off extensions already installed (#19435). Putting a scope on
  `agent.finished` would have stopped every older notifier at the next start. Record an implied grant of exactly the
  topics an older install subscribed to, outside the permissions its token is made of. Keep "already checked" per
  install revision (install time and version), never as one flag for the hub: a single "seeded" flag misses rows a
  failed load or a switched-off module hid at that start and rows an older manager wrote after a rollback, and lets a
  later install of the same id inherit the grant. Bind each grant to its revision, remember revocations per install,
  and audit only after the setting is saved, retrying the write.

## Guest traffic

- Guest traffic gets its own bounded list; never share a ring with the owner's entries (#16848). A teammate's question, its refusal and its rate-limit note live in the guest's own book and its own short memory, counted and capped on their own, so a busy group cannot push the owner's dedup, thread bindings or pending cards out of their ring. The guest's reply and its chain of thought are posted through their own calls, never through the owner's progress card.
- Call `pass()` before anything a stranger can slow down (#16848). The owner's messages and a guest's message share one intake, so the guest path releases the next message before it reads settings, parses content, checks the mention or starts a conversation. Anything that waits on the network or the store happens after that, or one slow stranger stalls the owner's chat.

## Delivery after an ambiguous reply

An alert replacement ID is not a receipt. Record installation-scoped acceptance before dispatch, and commit an
appointment call with its receipt after locking the current personal to-do and rechecking the runtime (#30447).
Replay the stored outcome, not the side effect. A lost reply cannot distinguish a disconnected phone from one that
already rang. Do not infer ownership of an old call without a receipt from a matching title or week alone.

## Answers on the owner's behalf

- An extension grant permits a booking request, not a time of the extension's choosing. Tie the owner's answer to the
  exact proposal and installation. Recheck the personal to-do under its database lock: even after approval, an owner
  edit can win the race with a move, finish or cancellation. Keep the old reference when deleting the to-do so a
  delayed retry cannot recreate it (`TestOwnedAppointments`, `TestConcurrentAppointmentCreationAndStaleWriters`).

- A route an extension's token shares with the apps inherits the apps' authority unless the decision is checked against the
  answerer (#19438). `POST /api/v1/interactions/{id}/resolve` cleared `answered_by` for every caller, so an extension's allow
  counted as the owner's own (`Resolution.UserAllowed`) on cards the assistant itself may not allow. When a card class is the
  owner's alone, refuse it where the card's class is known, in the manager, for every route that reaches the same answer
  (`resolve`, `/choose` forwarded as a resolve, `/reanswer`), and keep the "no" (decline, dismiss) open so the extension can still
  stop work. Check the answer's shape by what it would do, not by one flag: a deny that also carries field values, keys or an
  "Always" is not only a deny (`answerOnlyDeclines` in `server/internal/assistant/owner_only_cards.go`). Say it on the install
  page too: consent covers the scope's wording, so a scope that cannot do something must say so.
- Checking the card being answered is not enough: look for what the answer leaves behind and who else holds the scope. An
  "Always allow in this session" on an ordinary card becomes a standing grant that later allows the conversation's owner-only
  cards of the same tool with no owner involved, so a non-owner's `always` is taken as a one-time allow. And every principal
  that can hold the scope (an extension's token and a scoped device credential both hold `agents.control`) goes through the
  same rule; key it on "not the owner", not on one role.

## Machine sections that apply to a subset of computers

An extension can declare its place once and return `unsupported` for computers outside its configuration. The Web
machine section hides the whole entry when it receives this response. The section is keyed by computer ID as well
as extension and manager so switching computers starts a new render, including after an unsupported response.

## Guacamole certificate pins

The FreeRDP library in Guacamole 1.6.0 compares the SHA-256 fingerprint against colon-separated hex bytes.
Normalize the pin when reading the operator configuration. A successful WebSocket handshake precedes RDP
certificate validation. Verify that a wrong pin fails and that the correct pin delivers a desktop frame.

## GitHub program handoff

- Keep the Inbox cursor batch in the encrypted connector checkpoint. Publish only after a successful save.
  On restart, merge and prune obsolete cursors before comparing the result to the stored batch.
  A replay of the same messages should require no write.
- A GitHub secondary limit can arrive as HTTP 403 with only a message in the response body.
  Classify the response locally, keep the thread eligible for retry and pass the retry delay through
  the snapshot error. Never forward the upstream message, which may echo credentials.
