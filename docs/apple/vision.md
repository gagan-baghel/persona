# visionOS App

The native visionOS version of Persona (the `PersonaVision` target in `apple/`, #1687): it shares the logic layer (`Shared/`, `Persona/App`) and content views with the iOS App,
wrapped in a visionOS shell of its own (`apple/Vision/`). The approach follows the retired native Mac version ([mac.md](../archive/apple/mac.md), "Approach"): iOS and Mac do not change how they look for visionOS.

## Approach

- Compiled sources: `Vision/` + `Shared/` + `Persona/` (minus the iOS Info.plist and entitlements), plus the avatar images that AppModel reads from the Live Activity code
  (`LiveActivity/FleetPersona.swift`, `FleetIslandViews.swift`). The bundle id is the same as the iOS version; `TARGETED_DEVICE_FAMILY` is 7.
- iOS-only branches: where visionOS has the same API (UIKit views, WebKit, AVFoundation, PhotosUI…), widen `#if os(iOS)` to `#if os(iOS) || os(visionOS)`
  and use the iOS code as is. When new code adds `#if os(iOS)`, ask whether visionOS can take that branch too; if not, give visionOS a stand-in with the same name so PersonaVision still compiles.
- SwiftUI modifiers marked unavailable on visionOS (`scrollDismissesKeyboard`, `navigationSubtitle`, `scrollEdgeEffectHidden`, `GlassEffectContainer`,
  `sharedBackgroundVisibility`) get visionOS versions with the same names in `Vision/Compat/SwiftUICompat.swift`; pages are written as usual.
- `UIGestureRecognizerRepresentable` exists only on iOS: the message long-press gesture is rewritten as a same-named type using SwiftUI gestures (look plus long pinch) in `Vision/Media/MessageGestures.swift`.

## Mapping from iOS

| iOS | visionOS |
| --- | --- |
| Live Activities, Dynamic Island, Dynamic Island settings | None. `LiveActivityController` is replaced by a stand-in that only stores the state the hub pushes (`Vision/App/VisionStandIns.swift`), used by the "Needs You" ornament; settings do not show the Dynamic Island |
| Taking photos, scanning a QR code to pair | Vision Pro does not give Apps the camera: `CameraPicker.isAvailable` is false and the menu has no "Take Photo"; pairing uses a pasted link |
| Haptics | No-op |
| Drawers, swipe to switch | Pinch-and-drag scrolls on visionOS: the remote-screen drawer cannot be pulled down to close (tap the handle to close), and the chat's left/right paging switches only with buttons |
| VNC picture in picture | None (visionOS does not support sample-buffer picture in picture): `VNCPiP.supported` is false; only the full page opens |
| Liquid Glass | The window itself is glass: glass containers only do layout, surfaces use system materials |
| Share › Persona (`PersonaShare`) | The same code and Info.plist, compiled as the visionOS extension target `PersonaVisionShare` and embedded in the Vision App; same bundle id as iPhone (`<bundle id>.share`) |
| Opening relayed pushes (`PersonaNotify`, docs/operations/push-relay.md) | The same code and Info.plist, compiled as the visionOS extension target `PersonaVisionNotify` and embedded in the Vision App (#1981); same bundle id as iPhone (`<bundle id>.notify`), the `.push` keychain group shared with the app |
| Read-only extension widgets (`PersonaWidgets`, `PersonaWatchWidgets`) | `PersonaVisionWidgets` embeds only `ExtensionSystemWidget` (#2024), sharing the App Group, credentials, cached content, configuration reports and invalidation paths with the Vision App. Supports system small, medium and large families on visionOS 26; no accessory families, Live Activities or Control Center controls. Placement and rendered content still need verification on visionOS |
| Inline paste prompt in the composer (`ComposerPastePlaceholder`) | Same: visionOS checks clipboard metadata and shows the inline placeholder paste prompt in focused empty composers |
| Voice Chat's call audio (`PhoneVoiceAudio`, docs/assistant/voice.md) | Same: `AVAudioSession` play-and-record / voice-chat, voice processing, the microphone permission and keeping the screen awake during a call are shared with iPhone; `VoicePlatform.current` is `.phone`. Not on the Mac yet |
| App icon | `AppIcon-Vision.solidimagestack` (written by `scripts/assets/make_icon.py vision`): the flat art split into two layers, the paper behind (a smooth fit of the border, opaque) and the drawing in front (the pixels that differ from the paper, with a feathered edge), the middle layer empty; visionOS wants at least two layers with content and masks the icon round |

## Shell

- The main window's tabs use the system `TabView`, which visionOS draws as a vertical ornament on the left of the window: this is the old iOS layout / iPad `RootTabs` (same pages, titles, `Theme.Icon` icons and badges),
  with the selection bound to `AppModel.selectedTab`. On visionOS, `RootView` does not build the iPhone's new shell (`ShellView`, `ShellState`), so there is no second source of truth:
  notifications, the Inbox and other places that write `selectedTab` switch tabs directly (the single source of truth described in `docs/apple/shell.md` is `selectedTab` here). The shell is `.visionShell()` in `Vision/App/VisionShell.swift`.
- A chat can open in its own window (`Vision/App/VisionScenes.swift`: `WindowGroup("对话", id: "chat", for: SessionKey.self)`, the same approach as the Mac's `MacChatWindow`);
  the session key is the window's restorable value, so the system restores these windows. Entry point: "Open in New Window" in the long-press menu of an Agents list row. The chat in the window is the first page (no back arrow); pages pushed from the chat live in the window's own navigation stack, as on iPad.
  DEBUG: `-openChatWindow <machine>/<session>` opens the window for that chat at launch (for screenshots).
- The "Needs You" ornament at the bottom of the main window (`.ornament(attachmentAnchor: .scene(.bottom))`): the count is the sum of the two tab badges (`AppModel.badges`: Persona's and Agents', muted Agents excluded);
  "Go" opens the one that has waited longest, or the next one if one of them is already open; hidden when the count is 0. The glass background is the system `glassBackgroundEffect`, wrapped in the design system's `.visionOrnamentPanel()` (`Vision/Design/VisionTokens.swift`, which also holds the visionOS-only size tokens).

## Build, run, screenshot

Both lanes run `scripts/ci/apple.sh vision` on a fresh Vision Pro simulator.

| Lane | Toolchain and runtime | Run and find evidence |
| --- | --- | --- |
| Local smoke | Selected Xcode and an installed visionOS runtime; defaults to 26.0.x. | Run `scripts/ci/apple.sh vision`. For another installed version, use `PERSONA_VISION_RUNTIME_VERSION=27.2 scripts/ci/apple.sh vision`, replacing 27.2 with that version. The script prints the evidence directory. |
| Hosted compatibility | Pinned Xcode 26.0.1 and visionOS 26.0.x. | Dispatch the `vision` lane in [Apple CI](../../.github/workflows/apple-test.yml). It runs the demo smoke, then the pairing and reconnection UI tests. The run publishes the demo screenshot and a separate pairing artifact containing four screenshots per appearance. |

Put the rustup-managed `cargo` on `PATH` for local runs (with Homebrew rustup, prepend `$(brew --prefix rustup)/bin`).
A local pass does not replace the pinned hosted check.

Both lanes build `PersonaVision` and its embedded extensions, install and launch with synthetic demo data, capture a
nonempty `vision-demo.png`, and check that the app is still running after capture. Inspect the screenshot for the demo
window; the script does not compare it to a reference. The lane removes only its own simulator. It uses ad hoc simulator
signing and does not verify a real Hub connection, developer or distribution signing, or physical Vision Pro behavior.

### Pairing and reconnection

On Vision Pro, choose **Paste Pairing Link** on the welcome screen, paste the link from your Hub,
then select **Continue** and confirm the Hub address. **Other ways** accepts the address and code separately.

Run `PERSONA_TEST_VISION_PAIRING=1 scripts/ci/apple.sh vision` to reproduce both the hosted smoke and pairing UI tests. For a locally
installed 27.2 runtime, add `PERSONA_VISION_RUNTIME_VERSION=27.2`. Each appearance gets its own simulator
and loopback test Hub. The test accepts the link, waits for a new authenticated connection after a Hub
restart, and cold-launches the app to verify it reuses its saved pairing. The output directory holds
the light and dark result bundles and exported screenshots in `pairing-Light/` and `pairing-Dark/`.
On a failed pairing case, look under `pairing-failure/Light/` or `pairing-failure/Dark/` in the
Vision Pro diagnostics artifact. It retains the available test result bundle, fixture and capture logs,
and completed framebuffers. Before deleting the simulator the lane also collects matching Persona
crash reports and the last five minutes of its Persona unified log. `collection.json` records the
test exit code and any missing or partial evidence.

### Assistant and Agents navigation

In Apple CI, dispatch the `vision` lane with `vision_journey=navigation`. Download the
`persona-vision-navigation` artifact from that run for four screenshots in each appearance.

From the repository root, run the navigation journey with a locally installed 27.2 runtime and Homebrew rustup:

```bash
PATH="$(brew --prefix rustup)/bin:$PATH" PERSONA_VISION_RUNTIME_VERSION=27.2 \
  PERSONA_VISION_JOURNEY=navigation scripts/ci/apple.sh vision
```

Each appearance starts with a fresh simulator and loopback Hub. The Debug app cold-launches with the
fixture pairing link and Recently Used grouping. The test opens Main Chat, selects the Agents tab,
opens the photo-sync session from its list row, and returns through the Persona tab. It checks
the main transcript and the photo Agent's pending permission card. In the printed evidence directory, `navigation-Light/` and
`navigation-Dark/` each contain four full simulator framebuffers, the result bundle and its exported
attachments. The PNGs are named `assistant-main`, `agents-list`, `agent-chat` and `assistant-returned`.

### Manual demo launch

```bash
eval "$(python3 scripts/persona_config.py env)"
python3 scripts/persona_config.py xcconfig
(cd apple && xcodegen generate)
xcodebuild -project apple/Persona.xcodeproj -scheme PersonaVision \
  -destination 'generic/platform=visionOS Simulator' -derivedDataPath build/DD-vision \
  CODE_SIGN_IDENTITY=- CODE_SIGNING_ALLOWED=YES DEVELOPMENT_TEAM= build
xcrun simctl install <udid> build/DD-vision/Build/Products/Debug-xrsimulator/Persona.app
xcrun simctl launch <udid> <bundle id> -openWelcome YES -demo.on YES   # demo data from the demo mode
xcrun simctl io <udid> screenshot vision.png
```

- On the simulator, sign ad hoc locally (`CODE_SIGN_IDENTITY=-`): a build with `CODE_SIGNING_ALLOWED=NO` cannot read or write the keychain, so it cannot enter demo mode.
  Why: when the keychain read fails (missing entitlement), the registry counts as "unreadable" (`registryUnreadable`), and demo mode only opens when the registry is known to be empty.
  In DEBUG visionOS builds, `-openWelcome YES` treats the just-cleared registry as known empty; the simulator smoke uses ad hoc signing and no developer account.
- When you change code shared with iOS (`Persona/`, `Shared/`), build both `Persona` and `PersonaVision` (the native Mac target is gone, #7228).
  The iOS lane does not build `PersonaVision`. Run the `vision` lane as well: an iOS-only member or import
  (`#if os(iOS)`, a package only the iPhone app links, such as `PersonaCore`) used from shared code breaks it (#10294).
- On the visionOS simulator, `launch` after `simctl terminate` often shows no window (the process is there, the scene is not created): `simctl shutdown` and then `boot` first.
