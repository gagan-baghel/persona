# Persona for HarmonyOS

Native ArkTS / ArkUI client for HarmonyOS 7 phones and foldables (API 26). Persona and Agents are the two peer conversation views; Inbox and the other workspaces open from native Spaces. See the [product, interaction, architecture and verification guide](../docs/harmony/harmony.md).

Settings › Appearance & Display › Conversation layout lets people choose whether Topics appears in a conversation's More menu. It uses the same window class as the More menu, so compact and wide HarmonyOS windows keep separate preferences. Restore default clears the current layout's visibility choice and resumes inheritance. Older Hubs and unavailable layouts remain viewable while editing is disabled.

Open this directory in DevEco Studio with the HarmonyOS 7 SDK installed, resolve the pinned OHPM dependencies, and select a phone, foldable or wide-foldable emulator. Build the pinned ARM64 SSH core first using [the native build instructions](native/ssh/README.md). With that library and DevEco CLI available:

```sh
devecocli build
devecocli device list
devecocli run --skip-build --device '<device serial>'
```

The checked-in bundle identity is a development example. Production signing and the registered application identity come from the maintainer's private configuration; no credentials or signing material belong in this directory. Local toolchain configuration, signing files, OHPM installations and build outputs are ignored.

Run the host tests from `harmony/` with Node.js 24+, Python 3 and the pinned Rust toolchain. The CI command builds the replay helper and runs the host, core replay and domain suites. The domain suite can also run on its own.

```sh
../scripts/ci/harmony-host.sh
node tests/run-domain.mjs
```

Native SDK tests use the `entry@ohosTest` target and `OpenHarmonyTestRunner`; they exercise actual platform storage, credentials, URL handling, TLS/WebSocket transport and image preview. The transport fixture is separate from a real Hub; see [verification](../docs/harmony/harmony.md#verification) for the three-category UI matrix and the evidence each environment can establish. The [native extension fixture](tests/native-extension-fixture/README.md) reproduces legacy and streamed component updates, focus retention and the Hub confirmation gate on a disposable Hub. These commands are reusable checks, not a claim that production regression, a real Hub or Agent runtime, physical hinge behavior, or device system materials have been verified.

The shared Rust core uses one ohos-rs NAPI library, not a C++ shim. With the API 26 native SDK and Rust 1.98.0 installed:

```sh
OHOS_SDK_NATIVE=/path/to/api26/native ../native/app-core/scripts/build-ohos.sh
devecocli build --modules entry@ohosTest
hdc -t '<device serial>' install entry/build/default/outputs/ohosTest/entry-ohosTest-unsigned.hap
hdc -t '<device serial>' shell aa test -b '<development bundle>' -m entry_test -s unittest OpenHarmonyTestRunner -s coreReplay 1 -w 60 > core-replay.log
python3 tests/check-hypium-result.py core-replay.log --suite NativePersonaCore --count 2
```

The test HAP packages the original `spec/fixtures/continuity` corpus as rawfiles of the `entry_test` module.
The log check requires a passing Hypium summary and a successful completion for every expected test. `coreReplay`
replays all 39 cases / 95 steps through the real NAPI handle, callbacks and generated
ArkTS codec, and separately asserts one `Update` for a repeated full item. Host tests use a fake NAPI only for adapter
behavior; they do not prove a HAP or device run. Native core notices are packaged with the core test resources.

One host replay does check the generated ArkTS codec against the real core without a device: `scripts/ci/core.sh`
builds `native/app-core`'s `host_replay` example and runs `tests/core-host/replay.test.mjs`, which replays the same
39 cases / 95 steps through `persona-core-ohos`'s registry with ArkTS encoding and decoding, and compares ArkTS and
Rust bytes for independently built values. It found the `u32` width defect (#7485). It exercises neither the NAPI glue
(argument conversion, thread-safe callbacks) nor a HAP, so `coreReplay` above remains the only device test of those.

The Agents list's production adapter calls `coreProjectSort` directly. The temporary ArkTS sorter and DEBUG shadow
have been removed. By Status is the default, with By Machine and By Project available from the existing grouping
control; the core owns pinned/quiet/folded groups, quick filters, search and ordering. Localized group labels and
fold controls use the existing native tokens and components. The core lane's `tests/core-host/agent-sort-adapter.test.mjs`
verifies **67/67** unchanged `agents_list` fixtures through the production adapter and real core. The portable
`agent-workspace` suite also uses a synchronous real-core host fake, checking row identity, folds, preferences and
offline-history membership. These are host checks, not HAP/NAPI or physical-device qualification. Build the actual HAP and collect the three-category native evidence in the verification guide; record unavailable real-device capabilities separately.

The application icon reuses Persona's approved artwork. Run `python3 scripts/export-icons.py` from this directory to regenerate its layers, startup image and provenance manifest. The system applies its own launcher mask.
