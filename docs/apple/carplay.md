# Long voice conversations on CarPlay

Talk with Persona in the car (full duplex, interrupt at any time). Siri is only the entry point; the call uses the shared `VoiceConversation(surface: .carPlay)` / `VoiceCalls` engine (`docs/assistant/voice.md` section 6, #3789), bound to the assistant's main chat.

## Using it

- Tap Persona's icon in CarPlay, or tell Siri **Open Persona**: the app starts listening directly, without a button press first.
- Tell Siri **Talk to Persona** (`TalkToPersonaIntent`): it starts the conversation if Persona is on the car's screen. If CarPlay is connected but another app (such as Maps) is on screen, it only says to open Persona on the car's screen first, without opening the microphone; without CarPlay, it calls Persona on the phone instead (#9290, `CarPlayTalk.callsOnThePhone`; `docs/apple/siri.md`, "Calling Persona"). While a call to Persona is already on the phone, the car's voice chat does not start (its screen, its Start, Siri's Talk to Persona): the car says "You're on a call with <name> on the phone", and the call goes on, through the car when the car is its audio (`docs/apple/calls.md`, "Nothing in the app ends a call"). Persona's own CarPlay scene exists only once Persona was opened on the car's screen since it launched, so without one the phone's audio route says whether a car is connected (`CarPlayVoicePresence.talkNow`, an output of type `carAudio`): a car is never taken for no car.
- Screen buttons: **End / Interrupt / Continue**, and **Overview** once the conversation ended (see "Overview").
- Leaving Persona's screen (for example switching to Maps) stops it: Apple requires the voice-control interface on screen during a voice conversation. Returning to Persona resumes the conversation.
- It auto-starts once after connecting to CarPlay, and once each time it returns to the foreground (`CarPlayAutoStart`). Notification banners, Siri and the end of a phone call only deactivate / reactivate the interface, without reopening the microphone. After **End**, an idle stop, or ending because permission / a voice extension is missing, only **Continue** or Siri can start it again.
- If microphone permission is undecided, no prompt is shown (it would appear on the phone in your pocket, leaving the car stuck at **Connecting**). Instead, end and explain that you must first use dictation or recording on the phone to allow the microphone (`CarPlayMicPermission`).
- Stops automatically after 10 minutes without anyone speaking (the engine's idle rule).

## Overview

A read-only, driving-safe version of the web Overview (#22022), under the voice screen:

- **Structure.** The root is a `CPTabBarTemplate` with three `CPListTemplate` tabs: **Overview** (the Inbox and to-do counts, then follow-ups due today or overdue, overdue first; what was done since yesterday, what did not go through first), **Computers** (online first, CPU / memory / disk) and **Usage** (tokens today and yesterday against the days before; the subscription windows with the least headroom). On connect the voice screen is pushed over the tab bar and starts listening as before, so voice stays the launch modality. The ended state's **Overview** button (or Back) pops to the tab bar.
- **Details and Ask Persona.** A row opens a `CPInformationTemplate` with its facts and **Ask Persona**, which starts a new car call (`VoiceCalls.start(..., fresh: true)`) with the row as one `recent` user line, and pushes the voice screen over the detail: tab bar → detail → voice is the third and deepest level the category allows. **Talk** in each tab's navigation bar starts a call about nothing in particular.
- **Rules kept.** Only list, tab bar, information and voice control templates (`CarPlayOverviewWiringTests`); at most two sections a tab (`CarPlayOverview.sectionsShown`: CarPlay drops further sections without a word, so the counts row leads the first section instead of having a third) and five rows a section, within `CPListTemplate.maximumItemCount`; nothing is drawn by the app. A call that becomes active while the Overview is showing (Siri's Talk to Persona) pushes the voice screen, and leaving the voice screen by Back ends the call: the voice-control interface is on screen whenever voice is active. Coming back to Persona while the Overview is showing does not open the microphone.
- **Data.** Nothing new on the hub. `CarPlayOverviewLoader` reads what the app already reads: `TodoStore`, the main chat's Today card (`today(conversation:)`), the Machines page's `MachineMetricsLoader`, `usageDays(8)`, `UsageWindowsStore` and `InboxStore`'s counts. The rules (order, limits, wording, what Ask Persona says) are the pure `CarPlayOverview` (`CarPlayOverviewTests`). It is read when a tab appears, at most once a minute.
- **Screenshots.** A Debug build launched with `-carPlayOverviewDemo` shows made-up data without a hub.
- **App Review.** The guide's voice-based conversational rules ask not to show text or imagery *in response to queries*; the Overview shows status the user opens, not answers, and answers stay audio-only. If review reads it otherwise, the Overview is the part to drop.

## Full-duplex entry

CarPlay is a thin shell around the shared engine (`CarPlayVoiceSession`). It is the voice module's
(`apple/Modules/Voice/CarPlay`, #13431, `docs/apple/ios.md` "Modules"): the core's `CarPlaySceneDelegate`, the class
Info.plist names, hands its scene to the module's `CarPlayVoiceScene` through `CarVoice`, and `TalkToPersonaIntent` asks
`CarVoiceEntry.siriTalk`. Without the module (a core-only build, or a hub whose hello has `modules` and no
`module.voice`) the car's screen is a list with one line saying voice chats are not available, and Talk to Persona calls
Persona on the phone.



1. Ensure the paired hub route (including configured SSH tunnels, local proxies, in-app tunnels, and fallback addresses) is ready through `AppModel.ensureRoute` / `keepingTunnels`, then resolve the assistant's main chat (`AppModel.assistantMain` or `assistant()` on that routed client) and the first `running` voice extension (`VoiceAvailability.pick`).
2. `VoiceCalls.start(..., surface: .carPlay, deps: VoiceDeps.live`, with `mic` replaced by the non-prompting `CarPlayMicPermission`).
3. The engine connects to `/api/v1/extensions/<id>/ws` through `extensionPath` (old hubs still use `/api/v1/plugins`), sends protocol 2's `start`, receives `ready`, then `PhoneVoiceAudio` handles the microphone and playback.

The hub's config selects the real-time service. When work is needed, the extension sends it to the bound main chat; the fast layer relays the result aloud (`docs/assistant/voice.md`).

## Audio

- Shares `PhoneVoiceAudio` with phone voice calls: `.playAndRecord` + `.voiceChat`, echo cancellation, dropping audio from before `clear` by generation.
- Activates the audio session only during a conversation; ending uses `notifyOthersOnDeactivation` so music resumes.
- Shares microphone ownership with recording and dictation (`RecordingMicrophone`); either ends the call.
- System interruptions such as incoming calls end the conversation; it never quietly continues recording in the background.
- "End on backgrounding" applies only to `surface == .phone`; CarPlay stops when it leaves its own voice screen (`VoiceCalls.end(.left, from: .carPlay)`).

## Apple's restrictions

Requirements from the CarPlay Developer Guide checked in 2026-11:

- The entitlement is `com.apple.developer.carplay-voice-based-conversation`, requires iOS 26.4 or later, and needs Apple's approval.
- Voice-conversation templates have at most 3 levels.
- Voice on launch: start listening when entering the app.
- The voice-control interface (`CPVoiceControlTemplate`) must be visible while voice is active.
- Hold the audio session only while using voice.
- Do not display answer text or images; answers in the car are audio-only.
- Recording is allowed only with the voice-control template.

## Enabling it

Do not enable before approval, or signing fails.

1. Apply for the CarPlay voice-conversation entitlement on Apple's developer site (the CarPlay application page). After approval, enable it for Persona's App ID.
2. Regenerate the release provisioning profile (`docs/operations/release.md`).
3. Set `"app": {"carplay_voice": true}` in config.json, then run `python3 scripts/persona_config.py xcconfig`. It generates `apple/PersonaOptIn.entitlements` (git-ignored, shared with the other opt-in entitlements). `persona_config.py env` enables `apple/carplay-voice-entitlements.yml`, whose concrete path and entitlement property XcodeGen merges into the generated project; `release.sh` runs both configuration steps before generating the project.

When disabled, Persona does not appear in CarPlay; everything else is unchanged.

## Compile guards

- `CPVoiceControlState.actionButtons` is a Swift property introduced in the iOS 26.4 SDK. **Do not wrap it in `#if compiler(>=6.4)`**: Swift 6.4 appears only in Xcode with the iOS 27 SDK, while Xcode 26.x (Swift 6.3) with iOS 26.4 or newer SDKs also has the property. That guard would remove the buttons from every Xcode 26 build.
  It is set through the Objective-C runtime (`CarPlayVoiceButtons`: `responds(to: setActionButtons:)` + KVC), compiling with any SDK and showing buttons from iOS 26.4 onward (the systems supporting voice templates). `CarPlayVoiceButtonsTests` scans the source to prevent regression.
- If the property is missing at runtime, there are no buttons; the second line of **Ended** tells you to use Siri's **Talk to Persona** to resume.
- Only Xcode 27.2 (iOS 27.2 SDK) has been verified by an actual build; Xcode 26.x has not.

## Verification

- Simulator: Xcode › Open Developer Tool › Simulator, then I/O › External Displays › CarPlay (or the CarPlay Simulator app).
- Without the entitlement, Persona does not appear in CarPlay.
- Unit tests: `CarPlayVoiceScreenTests`, `CarPlayVoiceSessionTests`, `CarPlayWiringSourceTests`, `CarPlayVoiceButtonsTests`, `CarPlayOverviewTests`; engine tests: `VoiceConversationTests` / `VoiceCallsTests`.

## Not implemented / deferred

- The phone's voice-call interface (#3508).
- Model and voice selection: use the extension defaults first (`docs/assistant/voice.md`).
- Continuing while another app (such as Maps) is in front: Apple requires the voice interface on screen.
- Dashboard and steering-wheel-button controls.
