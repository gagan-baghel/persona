# Meta smart glasses

Let Persona use Meta smart glasses (Ray-Ban Meta Gen 1 / Gen 2, Meta Ray-Ban Display, Oakley Meta HSTN / Vanguard):
use the glasses' microphone as a recording input, and take a camera photo as chat context. No second recording product and no interface on the glasses. Issue #6.

## In brief

- **Glasses microphone**: phone recording on the Recordings page (`RecordingCaptureControls`, called "Recording context" before #3911) gains a "Microphone" option (phone microphone / glasses or Bluetooth headset). It uses standard Bluetooth HFP, requires no Meta SDK, and does not affect anything disabled by default.
- **Glasses photo**: enable Meta's Wearables Device Access Toolkit (DAT) through configuration. "Glasses Photo" in the input bar's attachment menu lets you take a photo while viewing a live preview and attach it to a message. Not compiled into the App by default.

## Meta's third-party integration options (verified 2026-11)

| Capability | Access method | Status |
| --- | --- | --- |
| Microphone (for the wearer's speech) | Standard Bluetooth HFP: `AVAudioSession` with `.playAndRecord` + `.allowBluetoothHFP`, select the `.bluetoothHFP` input | System capability, like a regular Bluetooth headset; 16 kHz or 8 kHz mono, beamformed to emphasize only the wearer's own voice |
| Camera video stream | DAT `MWDATCamera`: `DeviceSession` → `addCamera(config:)` → `camera.stream`, 360×640 / 504×896 / 720×1280, 2–30 fps | Stable API |
| Photo capture | With the stream running, `stream.capturePhoto(format: .jpeg)` returns results through `photoDataPublisher`; higher-resolution standalone capture uses `camera.photo` | The former is stable; the latter experimental |
| Audio alongside the video stream (not beamformed) | `StreamConfiguration.audioCodec` + `audioFramePublisher` | Experimental, cannot be released, and requires the camera stream to stay on |
| Glasses buttons, IMU, on-glasses speech transcription, "Hey Meta" invocation | `MWDATInputs`, `MWDATMotion`, `MWDATSpeech`, `VoiceInvocationsStream` | All experimental, with separate approval from the developer center |

Requirements and limitations:

- The SDK is `https://github.com/facebook/meta-wearables-dat-ios` (SPM). From 1.0 onward it requires **Xcode 26.4+ / Swift 6.3+**, iOS 17.2+. Persona pins **1.1.0** (`apple/meta-wearables.yml` and the resolved pin in `apple/Packages/PersonaSSH/Package.resolved` change together). 1.1.0's binary interfaces were produced by Swift 6.4 (1.0.1's by 6.3.3); that Xcode 26.4 builds against it has not been verified, so build the opt-in app once on the Xcode you release with after taking a new SDK.
- Pair the glasses in the **Meta AI app** first. During development, enable Developer Mode in Meta AI; no Meta application needs to be created (`MetaAppID` of 0 skips validation).
  For distribution to others, create an app in Wearables Developer Center, obtain an App ID and Client Token, and deliver it to testers through its release channel.
- The App first "registers" in Meta AI (switching to Meta AI and then back to Persona). Camera permission is also granted in Meta AI; both steps switch apps.
- The SDK uses ExternalAccessory. Meta's documentation warns that App Store submission may be blocked by MFi review; external TestFlight Beta review carries the same risk.
- The documentation does not specify background behavior; the official sample ends the preview session when the App goes into the background.

References: [iOS integration](https://wearables.developer.meta.com/docs/develop/dat/build-integration-ios/),
[microphones and speakers](https://wearables.developer.meta.com/docs/develop/dat/microphones-and-speakers/),
[FAQ](https://developers.meta.com/wearables/faq/), [SDK repository and CHANGELOG](https://github.com/facebook/meta-wearables-dat-ios).

## Why not build on rolling recording

Rolling recording (#5, PR #2) continuously records on the Watch, retains only 6 hours, and adds heart-rate bookmarks. The glasses are not a good audio source for it:

- Third parties can access the glasses' microphone only through HFP. Beamforming makes other people nearby very quiet, so it is worse than the phone or Watch for meetings and ambient recording.
  Keeping HFP on continuously drains the glasses' battery (which already lasts only a few hours), and Bluetooth output drops from A2DP to call quality, degrading music playback.
- Non-beamformed audio is available only in DAT's camera stream. It is experimental (cannot be released), requires the camera stream to stay on, and consumes power / generates heat.
- Rolling recording's value comes from a Watch that is always worn and provides heart-rate data. The glasses have no health data, so the bookmarking half is not useful.
- PR #2 has not merged yet. Building on top of it would require its branch and make the two efforts block each other.

This round therefore starts from master: recording changes only "which microphone to use," with that choice in `RecordingCapture`. After #2 merges, if the phone also needs rolling recording,
the glasses microphone is simply the same input option, with no separate implementation needed.

## 1. Glasses microphone

- `RecordingInput` (`apple/Shared/Recording/RecordingInput.swift`): `.phone` / `.bluetooth`, with the selection stored in `recording.input`.
- The recording page shows the "Microphone" option only when the current audio route includes a Bluetooth device (HFP / A2DP / LE). With no Bluetooth connection, the UI is unchanged.
- With glasses selected, the session uses `.playAndRecord` + `.allowBluetoothHFP`. After activation it waits up to 2 seconds for an HFP input to appear (Meta's documentation says to wait for the route to stabilize),
  then selects it as the preferred input. If none appears, it falls back to the phone microphone and shows a notice, rather than failing the recording. The microphone currently in use is named during recording.
- Writing is unchanged: the segment engine converts the input format to 16 kHz mono before encoding, accepting both 8 / 16 kHz HFP. If the glasses are removed or folded mid-recording, route changes use the existing
  `AVAudioEngineConfigurationChange` handling (restart the engine; pause if that fails).
- No Meta SDK is involved. Any Bluetooth headset can work this way (AirPods use HFP, too).

## 2. Glasses photo (optional build)

### How to enable it

1. Set `app.meta_wearables.enabled = true` (`docs/operations/config.md`). For distribution to others, also provide `app_id` and `client_token`.
2. Use Xcode 26.4 or newer (`xcode` in the configuration). `persona_config.py env` exports `PERSONA_META_WEARABLES=YES`,
   so `xcodegen` merges `apple/meta-wearables.yml` into the project: SPM packages `MWDATCore`, `MWDATCamera`, and a post-build script that adds the Info.plist keys required by the SDK
   (`MWDAT`, `UISupportedExternalAccessoryProtocols`, Bluetooth / accessory background modes, Bluetooth and local-network usage descriptions, `NSBonjourServices`) to the built plist.
   The app also signs `com.apple.developer.networking.HotspotConfiguration` and `com.apple.developer.networking.wifi-info` (see "Entitlements and callback URL").
3. When disabled: neither the package nor these keys is present, `MetaGlasses.isBuiltIn` is false, so the `glasses` module is off: "Glasses Photo" is absent from the menu, no URL is claimed and nothing runs at launch, and Xcode 26.0 can still build it.
4. The post-build script merges these keys into the built Info.plist on every build, appending array entries only when absent. The tracked `apple/Persona/Resources/Info.plist` stays unchanged. `Package.resolved` carries the pinned Meta SDK even when the overlay is off, and `release.sh` disables automatic package-resolution rewrites, so enabling the overlay does not dirty the release worktree.

### Entitlements and callback URL

- **Wi-Fi hotspot**: the SDK streams the camera over the glasses' Wi-Fi hotspot. Meta's iOS integration guide requires
  `com.apple.developer.networking.HotspotConfiguration`, and its CameraAccess sample also signs `com.apple.developer.networking.wifi-info`.
  With the switch on, `persona_config.py` writes both into the generated `apple/PersonaOptIn.entitlements` and `meta-wearables.yml`
  selects that file with the same properties, so the tracked `Persona.entitlements` never changes. The App ID needs HOT_SPOT and
  ACCESS_WIFI_INFORMATION first: `scripts/release/asc_signing.py` adds them with the switch on, and `scripts/release/entitlements.py`
  fails a build whose signature lacks a key its entitlements ask for. With the switch off, neither key is signed.
- **Callback URL**: `app.meta_wearables.callback_url` becomes `MWDAT.AppLinkURLScheme` in the built Info.plist. The default `persona://`
  (the scheme `CFBundleURLSchemes` registers) is what Developer Mode uses. For a Wearables Developer Center release channel Meta asks
  for an https Universal Link: set `callback_url` to it, and `meta-wearables-applinks.yml` signs Associated Domains for its host
  (`applinks:<host>`, ASSOCIATED_DOMAINS on the App ID). Serving the apple-app-site-association file on that host is the operator's own
  setup. Any other value stops `persona_config.py`; the value is read only while the glasses are enabled.
- **Background modes**: `bluetooth-central` (Meta's guide) and `bluetooth-peripheral` (Meta's CameraAccess sample) stay.
  `external-accessory` and `UISupportedExternalAccessoryProtocols` / `com.meta.ar.wearable` are in neither current Meta source; they are
  kept until a device build shows the link works without them, since removing them cannot be tested here.

### Code

- `apple/Persona/Glasses/MetaGlasses.swift`: the iOS implementation requires the `PERSONA_META_WEARABLES` Swift condition from `meta-wearables.yml`. The same opt-in adds the SDK and changes the compiler flags so an incremental build cannot reuse the previous stub or discover stale frameworks when switched off. Other builds use the stub.
  At launch, call `Wearables.configure()`; in `onOpenURL`, hand it the URL first (it recognizes only callbacks containing `metaWearablesAction`)
  through `handleUrl(_:onRegistrationRequest:)`: a registration the user started in Meta AI itself continues, where the plain `handleUrl(_:)` throws.
  Each handled callback bumps `callbacksHandled`, which the sheet re-reads the camera permission on. Sessions use `AutoDeviceSelector`
  (`createSession` throws `notRegistered` from SDK 1.1.0 on).
- **Session state**: the session's `stateStream()` is subscribed before `start()` and raced against a 15-second deadline (no polling);
  `.started` opens the camera, `.stopped` or the stream ending means the glasses are not there. Afterwards `statePublisher` drives
  `paused` (the SDK pauses when the glasses are taken off or folded and resumes by itself; Persona never restarts a paused session) and
  `.stopped` releases everything.
- **Battery and heat**: the session's `device` reports `DeviceState`. A battery at or below 15 % and the thermal level `.severe` show a line
  under the preview; `.critical` and above stop the session with "too hot". The camera stream's `StreamError` refusals (`thermalHot`,
  `batteryLow` / `peakPowerLimit`, `hingesClosed`, `photoCaptureFailed`) are shown in plain words. Wearing (`donState`) and hinge state are
  not read: their Swift spellings are not in a public reference yet.
- **Preview backpressure**: preview is `.raw` / 504×896 / 24 fps. A frame is decoded (`makeUIImage()`) only after the previous one reached
  the main actor, and not at all while a photo is being taken, so a busy main thread drops frames instead of queueing decodes.
- **Photo**: the stable `stream.capturePhoto(format: .jpeg)`. When the glasses refuse the shutter the sheet says the photo didn't work;
  it never silently attaches a low-resolution preview frame. The wait for the photo ends on the photo, the SDK's `photoCaptureFailed`
  (after its own 10 seconds), Persona's 12-second deadline, a disconnect, or cancellation (`withTaskCancellationHandler`), so it never leaks.
  Closing the page stops the session.
- `apple/Persona/Glasses/GlassesCaptureSheet.swift`: not registered → "Connect Meta Glasses" (switches to Meta AI); no camera permission → "Allow" (also explains the app switch first);
  ready → live preview + "Take Photo" (disabled while paused) → "Use This Photo" / "Retake". Coming back from Meta AI, the
  `.active` scene phase and each callback re-read the permission, but while a step is still running only a grant is taken, so a stale read cannot reset it. Using a photo adds it to the input bar just like a camera photo; it reaches the Agent only when Send is tapped.
- The entry point is the composer's +, through the module registry: the chat page's input bars and the assistant main chat
  (`AssistantView` lists `Modules.registry.composerActions`). The module is `hubGated` like every other module; the hub announces
  `glasses` by default (`ClientModules` in `server/internal/modapi/modapi.go`).
- `apple/Persona/Glasses/GlassesModule.swift`: glasses are the pilot module (#13432; `docs/apple/ios.md`, "Modules"). The module
  registers the launch set-up, the callback URL and the composer's Glasses Photo with its sheet; the core reaches them only
  through `Modules.registry` and never names `MetaGlasses` or `GlassesCaptureSheet`. The module is on when the SDK is built in
  (`MetaGlasses.isBuiltIn`); DEBUG builds can force it with `-showModules glasses` or `-showModules none`.

## Out of scope

- No display on the glasses (Display glasses' display, Web Apps), button integration, or "Hey Meta": all are experimental and cannot be released.
- No recording glasses video or keeping the camera stream on for long periods: it consumes power / generates heat, and no user has requested it.
- Raw audio and photos are not uploaded automatically. As in `docs/apple/recording.md`, they reach the Agent only when the user taps Send.

## Verification required on Mac and physical devices

- With the option disabled, Xcode 26.0 builds iOS, Mac, visionOS, and Watch (visionOS does not use the Bluetooth microphone). With it enabled, Xcode 26.4+ builds successfully, and the post-build script in `meta-wearables.yml`
  appends to `UIBackgroundModes` in the built Info.plist rather than overwriting it (inspect that built plist).
- Unit tests: `RecordingInputTests`; dark / light screenshots of the recording page, both with and without Bluetooth connected.
- Physical device: record for 5 minutes using the glasses microphone; check transcription quality, other people's speech volume, and removal of the glasses during recording. Test the full registration → camera permission → photo capture → send to Agent flow,
  and the preview after backgrounding and returning to the App.
- Check whether an enabled build passes Beta review for external TestFlight (ExternalAccessory). If it does not, distribute only to the internal group or keep it as a local build.
