# Persona Spatial Cockpit (PICO OS 6 prototype)

[简体中文](README.zh-CN.md)

A PICO Spatial SDK 6.3.4 prototype for people who run several coding Agents at once. When an Agent stops to ask for a
confirmation (a database migration, deleting a cache), its 3D orb pulses blue and an alert plays **from the direction
the orb sits in**. Turn toward the sound, look at the orb, and pinch with your right hand to allow, or with your left
hand (or a two-hand twist) to decline; you can also say what to do.

Audience: the **Agents** side of Persona (people who work with Claude Code and other Agents). It is a standalone
prototype next to the PICO Space Pro client in `android/spacepro` (`docs/android/pico-space-pro.md`), not a replacement
for it, and it does not change any other build in this repository.

## What is in it

| Container | Form | Size | Role |
| --- | --- | --- | --- |
| `Default` | `DefaultWindowContainer`, planar, glass | 1280 × 860 dp, ahead | Overview grouped by project, the Needs You queue (`Subwindow`), toolbar |
| `agent_window` | `WindowContainer`, planar, one per Agent (`tag = agentId`) | 680 × 900 dp | One Agent: conversation, steps, its confirmation card, voice and quick commands |
| `orb_radar_volume` | `WindowContainer`, volumetric | 1180 × 540 × 920 dp | 3D status orbs driven by ECS (`OrbPulseSystem`) |
| `mr_command_stage` | `Stage`, mixed reality | 1.4 m arc, −52° to +52° | Orbs around your real desk with a compact HUD |

- **Status colours**: orange running, blue pulsing = needs you, green done, coral failed.
- **Directional alerts**: each orb carries an `ObjectAudioComponent` (inverse-square falloff, directivity). Without a
  3D container open, a stereo fallback pans the tone by `sin(azimuth)`.
- **Gaze and gestures**: `EyeTrackingProvider` (falls back to `HMDTrackingProvider`) picks the orb within 17.5° of your
  gaze. A right pinch (≥ 0.80) allows, a left pinch or a twist of ≥ 18° declines; a pinch must be released before it
  fires again, and decisions are at least 700 ms apart.
- **Movable volume**: tap the actual orb to select it, then use Approve or Reject. The volume moves independently of
  the stage, so a head turn alone cannot select or approve a request there.
- **Safety**: on the MR stage, tapping an orb approves only low and medium risk requests. A **high-risk** request only gets focus from a
  tap and needs a deliberate action (the Allow button, a voice command, or look + right pinch). Negated commands such as
  "don't allow", 「不允许」 or 「許可しない」 always decline (`VoiceIntent`).
- **Emulator friendly**: a head-turn slider (−60° to +60°), pinch buttons and sample voice commands make every flow work
  on the PICO emulator without eye or hand tracking.
- **Languages**: all text is in `res/values*/` in English, Simplified Chinese and Japanese. The domain and data layers
  never build display strings; they return `UiText` keys (`domain/text/UiText.kt`) that the UI resolves.

## Architecture

```mermaid
flowchart TB
    subgraph UI["Spatial UI (Compose + PICO Spatial UI + ECS)"]
        W1["Default window: overview, Needs You subwindow, toolbar"]
        W2["agent_window: one per Agent"]
        W3["orb_radar_volume: 3D orbs"]
        ST["mr_command_stage: mixed reality"]
    end
    subgraph Spatial["Spatial input and feedback"]
        ECS["OrbPulseSystem + orb entities"]
        AUD["SpatialAlertAudioEngine"]
        TRK["SpatialGazeHandTracker + GazeGestureArbiter"]
        VOC["VoiceCommandController + VoiceIntent"]
    end
    subgraph Data["Data (AgentGateway)"]
        MOCK["MockAgentGateway: offline demo, default"]
        HTTP["HttpAgentGateway: Persona hub contract"]
    end
    CO["CockpitCoordinator"]
    W1 & W2 & W3 & ST --> CO
    CO --> TRK & VOC & AUD
    W3 & ST --> ECS
    CO -->|active gateway| MOCK
    CO -.->|switch| HTTP
```

`CockpitCoordinator` follows the active gateway for every list, count and alert, so switching to the hub contract
never shows demo data while decisions go elsewhere.

## Build and run

The project is its own Gradle build (Gradle 9.8.2, AGP 9.5.0, Kotlin 2.4.21, JDK 17; the same versions `android/`
uses for `:spacepro` with PICO Spatial BOM 6.3.4). `android/settings.gradle.kts` does not include it.

```bash
cd pico/spatial-cockpit
# Android SDK with platform 35; keep local.properties out of git.
echo "sdk.dir=<path to your Android SDK>" > local.properties

./gradlew testDebugUnitTest assembleDebug

# PICO emulator or headset (the application id defaults to com.example.persona.spatialcockpit)
npx @picoxr/pico-cli emulator start
npx @picoxr/pico-cli emulator input mode eye_hand
npx @picoxr/pico-cli app install app/build/outputs/apk/debug/app-debug.apk
npx @picoxr/pico-cli app launch com.example.persona.spatialcockpit
```

Build properties (put them in `~/.gradle/gradle.properties` or pass `-P…`; never commit them):

| Property | Default | Meaning |
| --- | --- | --- |
| `personaSpatialCockpitApplicationId` | `com.example.persona.spatialcockpit` | Your registered application id |
| `personaSpatialCockpitHubUrl` | empty | Persona hub address (see below) |

`python3 scripts/generate_assets.py` regenerates the alert sounds and the layered launcher icon with the Python
standard library only.

### Launch theme

PICO OS 6.3 starts a spatial app through `LaunchActivity` (`SpatialLaunchActivity`). The application and every
activity must use `Theme.SpatialApp` (parent `android:Theme.Translucent.NoTitleBar.Fullscreen`); an opaque or AppCompat
theme crashes the app at launch. `ManifestThemeTest` keeps it that way.

## Connecting to a Persona hub

The prototype runs on the built-in demo (`MockAgentGateway`). `HttpAgentGateway` is the contract for a live hub and
**does not send anything yet**: it refuses every call until there is a valid address, a hub token and a transport.

- **Address**: `personaSpatialCockpitHubUrl`, e.g. `https://<hub address>`. Plain `http://` is accepted only for a hub
  on your own network (loopback, `10.x`, `172.16–31.x`, `192.168.x`, link-local, IPv6 ULA, `.local`). Addresses with
  user info (`https://user:pass@…`), a query or a fragment are refused (`HubEndpointConfig`).
- **Token**: never built into the APK and never logged. `HubCredentials` hands it over per request; only
  `scheme://host:port` appears in logs and on screen (`HubEndpointConfig.redacted()`).
- **Still to do** (a follow-up, not this prototype): a transport over the hub protocol (`docs/protocol/protocol.md`),
  pairing to obtain and store the token in Android Keystore, and a network security config for LAN `http://`.
  `android/spacepro` already implements pairing and the hub client and is the reference.

## Tests

On the PICO 6.3 emulator, use the right controller for precise volume picking if simulated eye/hand taps
land on the previous control. Select a blue orb: its task and risk should appear without changing the queue.
Reject the request, check that its buttons disable, then close the volume. On the MR stage, focus a different
waiting Agent for 300 ms. Confirm that its name, task and risk match before approving. Repeat in a night scene.

`./gradlew testDebugUnitTest` runs plain JVM tests:

- `SpatialCockpitClosedLoopTest`: demo scenario, approve / decline from every input, stale and unknown confirmations,
  negated voice commands, blocked state kept for plain instructions, clock-based waiting time, speed clamping, reset,
  gaze cone, request identity, static orbit poses, pinch latch and cooldown, the orb-tap risk rule, the hub gateway refusing to send.
- `HubEndpointConfigTest`: accepted and refused hub addresses, token redaction.
- `VoiceIntentTest`: approve / decline / other in English, Chinese and Japanese.
- `UiTextTest`: nested text rendering, directions, orb positions.
- `CockpitStringsTest`: every key in all three languages with matching placeholders, no Chinese or Japanese in the
  English fallback or in Kotlin sources.
- `ManifestThemeTest`: the launch theme and the default window.

## Design notes

See [docs/design.md](docs/design.md) for the one-page design and [docs/pitch.md](docs/pitch.md) for the 3-minute
demo script.

## License

Same as the rest of this repository: see [LICENSE](../../LICENSE).
