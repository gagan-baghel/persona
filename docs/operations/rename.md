# Persona naming cutover

Code and the interface use **Persona**. The 2026-11-07 compatibility agreement replaces the one-time hard-cutover plan of the previous tracker's #277. Existing installs keep their actual service and state directories by following the [in-place upgrade guide](upgrade.md#in-place-upgrade-for-existing-installs), and each platform's versions are checked against the [rolling-upgrade compatibility matrix](../protocol/rolling-upgrade-compatibility.md). The matrix and the upgrade guide do not by themselves authorize production operations; the production authorization boundary is still set by [#1102](https://github.com/nwverse/persona/issues/1102), and the ban in the historical [cutover operations](persona-cutover.md) remains in force.

## Registered application identities remain unchanged

Keep the actual values in private configuration for `app.bundle_id`, `app.app_group`, `android.application_id`, iCloud containers, keychain access groups, and App Store / Google registration. Only the variables that carry them change. Examples in the repository are placeholders, not registration values. Do not register a new app, regenerate keys, or discard pairing credentials.

Provisioning profile display names and service labels are operational configuration. Make sure the configured signing profiles exist before archiving on a Mac. Check pending notifications, queued workers and saved Shortcuts against the native upgrade and downgrade evidence below before deploying a new client build.

### Reversible native-client compatibility (the previous tracker's #6152)

The 2026-11-07 agreement requires new and old versions to stay compatible and to support reinstalling the old build; there is no destructive conversion. Historical literals are concentrated in `apple/Shared/NativeStateMigration.swift`; the separate targets compile the same physical file through the storage-only conditional compilation (`NATIVE_MIGRATION_STORAGE_ONLY`) instead of keeping a second copy of the constants. Reads first use the valid new preferences, choices and Keychain data, then fall back to the old data. Startup only fills in missing new values; an explicit save writes both the new and the old values, and the old store is never deleted. The compatibility logic does not recursively rewrite directories, images, drafts, the outbox, recordings or opaque archives. Conflicting push keys keep both identities: the new key is read first, while the old key can still decrypt authenticated old pushes.

The Swift names and titles of public App Intents may be updated and the system `persistentIdentifier` stays stable; the hidden adapters accept the new identities saved by intermediate versions. Identifiers in concrete-type extensions must be written directly as literals and remain in the compatibility file only. Verification checks the compiled metadata, the Shortcuts the old version actually saved, and the result of reinstalling the old version after a save, separately. The action blob must not be modified to make tests pass.

The old Control Center kinds stay registered and share the same drawing and action recipes. For Live Activities, both the old real attributes type and the intermediate versions' new type are registered; newly created and push-to-start activities use the stable types the old hub knows. A Swift alias or a successful compile is not system acceptance: the actual IDs of old activities after an in-place upgrade and their update results must be checked. Session snapshots keep the old started-by fields so the old App and the watch can read them. Merging code does not authorize deployment, a production restart, running a maintenance apply, or publishing to TestFlight.

## Canonical source and build entry points

| Category | Canonical name |
| --- | --- |
| Go module | `github.com/nwverse/persona/server` |
| Hub / node / hook / MCP binary | `personad`, source `server/cmd/personad` |
| Connector program | `persona-link` |
| Hub / manager programs | `persona-hub`, `persona-manager` |
| Linux services | `personad.service`, `personad.socket`, `personad-node.service`, `persona-link.service` |
| macOS LaunchAgents | `com.persona.hub`, `com.persona.node` (custom connector jobs are inventoried separately) |
| Runtime root / build config | `~/.persona`, `~/.config/persona/config.json` |
| Config override / runtime variables | `PERSONA_CONFIG`, `PERSONA_*` |
| Config / simulator command tools | `scripts/persona_config.py`, `scripts/app/personactl.py`, `PERSONACTL_*` |
| Apple project / modules | `apple/Persona.xcodeproj`, `Persona`, `PersonaWidgets`, `PersonaNotify`, `PersonaLink` |
| Android source / build conventions | `persona.*`, `personaApplicationId`, `persona.android.application` |
| MCP server / tool prefix | `persona`, `mcp__persona__*`, `persona_settings`, `ask_persona` |
| URL scheme / assistant route | `persona://`, `/persona`, `/persona/<id>`, `/persona/new` |
| Message context / file tags | `persona-context`, `persona-file` |
| Header / runtime subprotocol | `X-Persona-*`, `persona-runtime.v1` |
| Default database / container names for new installs | `persona`, `persona_test`, `persona-postgres` |

The `/` front door opens the main conversation. Previously sent assistant links are covered by the route aliases in the [compatibility matrix](../protocol/rolling-upgrade-compatibility.md). Mochi's built-in ID is `persona` and the bundled frog pack is `nwverse`. The five retired bundled choices now display Mochi through the look API's effective-ID fallback, and their old IDs remain reserved. See [Avatars](../apple/persona.md).

## Runtime root: one directory, no automatic migration

The runtime uses the explicit `PERSONA_HOME` or its supported former-name equivalent first. It resolves an absolute path, `~/…`, or a path relative to HOME. With no override it reuses an existing default root under the former name and uses `~/.persona` for a fresh install. Initialization can add `~/.persona` as an alias for the former default root. A custom root may use an existing valid symlink. A dangling or cyclic symlink requires restoring its target before initialization.

**Two independent stores** (#744). A machine that has not been through the cutover can still have its older default directory (`~/.<previous-name>`) next to `~/.persona` as a store of its own, not an alias. In that case:

- Set `PERSONA_HOME` or its supported former-name equivalent to the intended store. Initialization then uses only that store.
- Without an effective runtime-root override, initialization stops with the error "independent state directories exist" before writing to either store.
- Set the same root for clients such as `personad mcp`, `hook`, `launch` and `notify` so they reach the socket opened by the running service.

Agents never run with the node's environment, so the node writes its root into everything it hands them: `PERSONA_HOME` in the `env` of `mcp.json`'s server, in front of the hook command, and in front of the commands it types into a pane (`docs/integrations/engines.md`, "What a start types").

`PERSONA_CONFIG` selects the build/deploy config. The build tools use the current default config path when it exists and fall back to the former default path. They also accept the former environment override as described in the [compatibility matrix](../protocol/rolling-upgrade-compatibility.md).

## Recover the runtime directory per service

`scripts/persona_identity.py --service hub|node|link` looks for installed systemd units under the current and former names. For node and Link it also looks for installed LaunchAgents. Use the macOS hub's actual LaunchAgent to identify its root. The selected role's unit takes precedence when present. An explicit runtime-root override already in the environment, including an empty value, takes precedence over the service definition.

The resolver supports systemd unit resets, sorted drop-ins, `XDG_CONFIG_HOME`, `%h` / `%%`, external `EnvironmentFile` overrides and `UnsetEnvironment`. It parses root overrides as data. Missing required environment files fail closed. Auto mode rejects independent roots, so select the service role explicitly. `--prepare` initializes the selected root as described above. `--prefix` resolves the root on the remote machine and exports it for the remote service under both supported names.

## Verification boundaries

Use the [compatibility matrix and verification record](../protocol/rolling-upgrade-compatibility.md) for the isolated protocol and deployment checks. The native-client checks above cover preferences, Keychain, Shortcuts and Live Activities. Rehearse the actual version combination before the approved production update.
