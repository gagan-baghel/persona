#if os(iOS)
import AVFoundation
import Foundation
import Intents
import PersonaWire
import UIKit

// Placing a call (#9290; any conversation since #9887 one button): the call page in "Calling…" at once, then what can
// refuse it (an urgent call, a recording, no hub, no voice extension, the microphone), the conversation (the phone icon's,
// or the main conversation as CarPlay finds it but on the selected hub) and its voice extension, the system's Start, and
// the voice once the system started the call. A redial from the Phone app's Recents comes here as an `INStartCallIntent`
// (or `INStartAudioCallIntent`) user activity, and always calls the main conversation. Refused for want of a voice
// service the hub offers (#23926), it opens the hub's speech setup steps instead of the alert.

extension PersonaCalls {
    /// Calls Persona on the main conversation of `group`'s hub (nil: the selected hub): Recents' redial, Siri and
    /// Shortcuts, CarPlay's Talk to Persona without a car, the DEBUG switch. A call already on is shown instead.
    func callPersona(group: String? = nil, origin: CallOrigin = .app) async {
        await call(nil, group: group, origin: origin)
    }

    /// Calls the conversation `key` (#9887 one button: the composer's phone icon on the iPhone): the main conversation,
    /// another assistant conversation or an Agent session; its voice starts bound to it, as a voice chat there would. A
    /// call already on with it is shown instead; one with another conversation too, unless `endingCall` (the owner said
    /// End and Call to the question): it ends first, and its audio goes, before this one is placed.
    func callConversation(_ key: SessionKey, endingCall: Bool = false) async {
        await call(key, group: key.group, origin: .app, endingCall: endingCall)
    }

    /// Calls a conversation the call opens itself (docs/assistant/voice.md 6.14, #31254): the new-conversation page's phone
    /// icon on the iPhone, where there is no conversation yet (a new one, or the main page before there is a main
    /// conversation). "Calling…" at once; the hub's voice extension, the microphone, an urgent call and a recording are
    /// asked before anything is opened, so a call that cannot be placed leaves no empty conversation behind; then the
    /// page opens the conversation (`StarterCall.open`: its picks, an empty first message, the main flag, one start at a
    /// time) and moves to it (`show`), and it is called as any conversation is. A call already on is shown instead, as
    /// for a call to Persona; a voice chat in the app that is on is refused at the tap (`liveCallFirst`).
    func callOpening(_ starter: StarterCall) async {
        await call(nil, group: starter.group, origin: .app, opening: starter)
    }

    /// What resolving the hub route before placing an owner call came to.
    enum OwnerCallRoute {
        case ready(group: String, api: APIClient)
        case noHub
        case unreachable(String)
    }

    /// Places a call to `target` (nil: the main conversation of `group`'s hub, found here; or with `opening`, the
    /// conversation the new-conversation page opens for it, `callOpening`). Refused with the page's note (and the page
    /// goes); when the system will not place the call, a voice chat in the app on the same conversation instead, with a
    /// line that says why.
    func call(_ target: SessionKey?, group: String?, origin: CallOrigin, endingCall: Bool = false, opening: StarterCall? = nil,
              model: AppModel = .shared, routeTimeout: Duration = VoiceConversation.routeTimeout,
              micPermission: (@MainActor () async -> Bool)? = nil) async {
        // Whatever page or sheet the app was left on stays: the call screen comes over it in its own window
        // (`CallWindow`), and Minimize goes back to it.
        if let live = ownerCall, live.phase.isLive {
            guard endingCall, let target, !isOwnerCallConversation(target) else {
                presented = true
                return
            }
            Self.log.notice("call \(live.id.uuidString, privacy: .public): ends for a call to another conversation")
            await endForVoiceChat()
            if let still = ownerCall, still.phase.isLive {
                presented = true
                return
            }
        }
        // Feedback first, before anything slow.
        let call = add(kind: .owner(group: target?.group ?? group ?? model.hub?.group ?? "", key: target), direction: .outgoing)
        if let target { call.conversation = CallConversation.make(target, model: model) }
        presented = true
        Self.log.notice("call \(call.id.uuidString, privacy: .public): calling \(target == nil ? opening == nil ? "Persona" : "a conversation it opens" : call.conversation == nil ? "the main conversation" : "another conversation", privacy: .public) (\(origin.rawValue, privacy: .public))")
        // Load the hub registry if needed and await route selection (bounded by `routeTimeout`) before issuing any hub
        // HTTP calls or opening the voice WebSocket, so a cold launch from Recents/Siri or an in-flight member failover
        // dials the selected member hub rather than an unreachable primary hub.
        let resolved: (group: String, api: APIClient)
        switch await Self.resolveRoute(group: target?.group ?? group, model: model, timeout: routeTimeout) {
        case .ready(let group, let api):
            resolved = (group, api)
        case .noHub:
            guard call.phase.isLive else { return }
            return refuse(call, note: Self.noHubNote)
        case .unreachable(let reason):
            guard call.phase.isLive else { return }
            Self.log.notice("call \(call.id.uuidString, privacy: .public): hub route: \(reason, privacy: .public)")
            return refuse(call, note: Self.unreachableNote)
        }
        guard call.phase.isLive else { return }
        if let note = admission() { return refuse(call, note: note) }
        let (group, api) = resolved

        // Who the call is with is decided with its conversation (#9887 review): the look, the name the main conversation's
        // top bar says and whose main conversation it is (the hub and the assistant picked there), read before the main
        // conversation is asked for. The call is bound to that assistant: another one picked while it waits for the hub,
        // the extension or the microphone renames nothing (`place` takes the name again only for this one).
        let who = (look: assistant(), name: assistantName(), owner: assistantOwner())
        let key: SessionKey
        // A conversation the call opened was checked before it was opened (`openForCall`): its voice extension stands.
        var checked: VoiceAvailability?
        if let target {
            key = target
        } else if let opening {
            guard let opened = await openForCall(opening, for: call, group: group, api: api, micPermission: micPermission) else { return }
            key = opened.key
            checked = opened.availability
        } else if let main = model.assistantMain, main.group == group {
            key = main
        } else {
            do {
                guard let confirmed = try await api.assistant().mainKey(group: api.group) else { return refuse(call, note: Self.noMainNote) }
                key = confirmed
            } catch {
                Self.log.notice("call \(call.id.uuidString, privacy: .public): the main conversation: \(error.localizedDescription, privacy: .public)")
                return refuse(call, note: Self.unreachableNote)
            }
        }
        guard call.phase.isLive else { return }
        call.assistant.retake(who.look, name: who.name, owner: who.owner)
        // The same checks as the voice chat's, so the reasons and Open Settings match (`VoiceEntry`): read-only, a
        // meeting's room, no voice extension or one not set up. It waits for the group's probe even when the chat's page
        // asked first (a cold launch from Recents).
        await VoiceSupport.shared.refresh(group: group, api: api)
        guard call.phase.isLive else { return }
        let availability = checked ?? model.session(key).map { VoiceSupport.shared.availability(for: $0, group: group) }
            ?? VoiceSupport.shared.extensionAvailability(group: group)
        guard case .available(let extensionID, let manager) = availability else {
            return refuseUnavailable(call, availability, group: group)
        }
        // The microphone asked for here, in the app: a locked phone mid-call cannot show the prompt.
        guard await microphoneAllowed(micPermission) else { return refuse(call, note: Self.microphoneNote) }
        guard call.phase.isLive else { return }
        // An urgent call or a recording may have come while the hub, the extension or the microphone prompt were asked.
        if let note = admission() { return refuse(call, note: note) }

        // An in-app voice chat ends first: its audio would end the call's.
        endVoiceChat(for: .replaced)
        // The call's category before Start (the system activates the session; the app never does).
        await prepareAudio(call)
        let recent = VoiceLine.recent(model.chat(key).items)
        let ownerDeps = ownerDeps
        let engine = OwnerCallEngine(key: key, extensionID: extensionID, manager: manager, recent: recent, audio: ownerAudio(),
                                     calls: voiceCalls, deps: { audio, events in ownerDeps(key.group, audio, events) })
        attach(engine, to: call)
        await place(call, origin: origin) { [weak self] why in
            self?.chatInstead(key, extensionID: extensionID, manager: manager, recent: recent, why: why)
        }
    }

    /// The conversation a call opens (`callOpening`): the hub's voice extension, the microphone, an urgent call and a
    /// recording first, so nothing is opened for a call that cannot be placed; then the page opens it on the route the
    /// call resolved (`api`), within the call's time limit (`StarterCall.limit`) and trying again through a gap only while
    /// the call is live, and moves to it. Meanwhile the call screen says "Opening the conversation…" under the name, then
    /// "Still opening the conversation…" (`StarterCall.slowAfter`). Nil once refused, or hung up meanwhile: a conversation
    /// the hub opened as the owner hung up stays (empty, untitled, listed), the page where it was, and nothing calls it.
    private func openForCall(_ opening: StarterCall, for call: PersonaCall, group: String, api: APIClient,
                             micPermission: (@MainActor () async -> Bool)?) async -> (key: SessionKey, availability: VoiceAvailability)? {
        await VoiceSupport.shared.refresh(group: group, api: api)
        guard call.phase.isLive else { return nil }
        let availability = VoiceSupport.shared.extensionAvailability(group: group)
        guard availability.isAvailable else {
            refuseUnavailable(call, availability, group: group)
            return nil
        }
        guard await microphoneAllowed(micPermission) else {
            refuse(call, note: Self.microphoneNote)
            return nil
        }
        guard call.phase.isLive else { return nil }
        // Asked again after the microphone prompt, before anything is opened: an urgent call or a recording since.
        if let note = admission() {
            refuse(call, note: note)
            return nil
        }
        call.conversation = Self.opening(call, slow: false)
        let slow = Task { [clock, weak call] in
            guard (try? await clock.sleep(for: StarterCall.slowAfter)) != nil, let call, call.phase.isLive, call.conversation != nil else { return }
            call.conversation = Self.opening(call, slow: true)
        }
        defer { slow.cancel() }
        let key: SessionKey
        do {
            key = try await StarterCall.bounded(opening.limit, clock: clock) { [weak call] in
                try await opening.open(api, { call?.phase.isLive == true })
            }
        } catch {
            call.conversation = nil
            guard call.phase.isLive else {
                Self.log.notice("call \(call.id.uuidString, privacy: .public): hung up while its conversation opened")
                return nil
            }
            Self.log.notice("call \(call.id.uuidString, privacy: .public): its conversation did not open: \(error.localizedDescription, privacy: .public)")
            refuse(call, note: StarterCall.note(error))
            return nil
        }
        // The assistant's look and name from here: a conversation just opened has no title of its own (its first turn
        // names it), and a new main conversation is not known as the main one until the assistant is read again.
        call.conversation = nil
        guard call.phase.isLive else {
            Self.log.notice("call \(call.id.uuidString, privacy: .public): hung up while its conversation opened")
            return nil
        }
        // The call screen covers the app, and its bar leads back to the call wherever the page is: placed even when the
        // page was left meanwhile and did not move.
        _ = opening.show(key, api)
        return (key, availability)
    }

    /// The call's line under the assistant's name while its conversation opens (`openForCall`).
    private static func opening(_ call: PersonaCall, slow: Bool) -> CallConversation {
        CallConversation(title: call.name, detail: slow ? String(localized: "Still opening the conversation…") : String(localized: "Opening the conversation…"),
                         agent: nil)
    }

    /// Refused for what the hub's voice probe says (`availability` not available): the same note as the composer's
    /// phone icon, or the hub's speech setup steps when it offers a voice service (#23926).
    private func refuseUnavailable(_ call: PersonaCall, _ availability: VoiceAvailability, group: String) {
        let note = VoiceSupport.shared.unavailableNote(availability, group: group) ?? Self.unreachableNote
        // No voice service, and the hub offers one (#23926): its steps, as the composer's phone icon opens them, then
        // the owner calls again. Without an offer (an older hub), the alert as before.
        let setup = VoiceSupport.shared.callsSetupOffer(availability, group: group).map { CallSpeechSetup(group: group, offer: $0) }
        refuse(call, note: note, setup: setup)
    }

    /// Whether the call may use the microphone: `micPermission` in tests, else the system's answer, asked here in the
    /// app the first time (a locked phone mid-call cannot show the prompt).
    private func microphoneAllowed(_ micPermission: (@MainActor () async -> Bool)?) async -> Bool {
        if let micPermission { return await micPermission() }
        return await VoiceEntry.microphoneAllowed()
    }

    /// Asks the system to start the call. Too early (the app still coming to the front): once more half a second later.
    /// Refused otherwise: `instead` (the in-app voice chat), and the call ends. Who the call is with is taken once more
    /// just before the Start, after every wait (a cold launch's roster and look may have come meanwhile): the look and the
    /// name the main conversation's top bar says, together, fixed from then on as the system's handle is; only while the
    /// same assistant is picked on the same hub as when its conversation was decided (`CallAssistant.Owner`): another one
    /// picked meanwhile keeps the call's own name and look (#9887 review).
    func place(_ call: PersonaCall, origin: CallOrigin, instead: (@MainActor (CallSystemError) -> Void)? = nil) async {
        if origin != .app { await Self.waitUntilActive() }
        await readySystem()
        let system = system
        var again = true
        while call.phase.isLive {
            // Asked again just before each Start: an urgent call that rang meanwhile goes first.
            if let note = admission() { return refuse(call, note: note) }
            if !call.assistant.retake(assistant(), name: assistantName(), owner: assistantOwner()) {
                Self.log.notice("call \(call.id.uuidString, privacy: .public): another assistant was picked meanwhile; the call keeps its own")
            }
            // From here the system may hold a conversation for the call (#28350): a hang-up tells it, and the ledger
            // keeps the id until the system says it left, so nothing of it outlives the call, nor the app.
            dispatch(call, .startRequested)
            ledger.insert(call.id)
            do {
                try await system.start(call.id, handle: .outgoing(name: call.name, kind: handleKind(), conversation: call.conversation?.title))
                // Hung up while the system took it: its call ends too.
                if call.phase.isEnded { try? await system.perform(.end, for: call.id) }
                return
            } catch {
                // Refused: the system has no conversation for it.
                ledger.remove(call.id)
                let why = CallSystemError(error)
                Self.log.notice("call \(call.id.uuidString, privacy: .public): the system did not start it: \(why.description, privacy: .public)")
                if why.isTooEarly, again {
                    again = false
                    try? await clock.sleep(for: .milliseconds(500))
                    continue
                }
                guard call.phase.isLive else { return }
                call.note = Self.insteadLine(why)
                dispatch(call, .settled(.failed))
                instead?(why)
                return
            }
        }
    }

    /// What refuses a call to Persona now: an urgent call ringing or on (its audio is the system's), a recording or
    /// dictation on the microphone. Asked first and again after every wait before the system's Start.
    func admission() -> VoiceUnavailableNote? {
        if urgentInProgress { return Self.urgentNote }
        if voiceCalls.isRecording(RecordingMicrophone.shared) { return Self.recordingNote }
        return nil
    }

    /// The system would not place the call: the voice chat in the app on the same conversation, its page open. It goes
    /// on away from its page, in the background and locked, as the call would have (`VoiceCalls`).
    private func chatInstead(_ key: SessionKey, extensionID: String, manager: String?, recent: [VoiceLine], why: CallSystemError) {
        let model = AppModel.shared
        model.toast = Toast(Self.insteadLine(why))
        presented = false
        model.open(key)
        let calls = voiceCalls
        var deps = VoiceDeps.live(group: key.group)
        #if DEBUG
        if SilentVoiceAudio.isRequested { deps.audio = { SilentVoiceAudio() } }
        #endif
        Task { await calls.start(key, extensionID: extensionID, manager: manager, surface: .phone, recent: recent, deps: deps) }
    }

    nonisolated static func insteadLine(_ why: CallSystemError) -> String {
        why.isAtCapacity ? String(localized: "Another call is on, so this is a voice chat in the app instead")
            : String(localized: "This device didn't place the call, so this is a voice chat in the app instead")
    }

    // MARK: Recents

    /// The user activities a redial comes as (Recents may hand either).
    nonisolated static let activityTypes = ["INStartCallIntent", "INStartAudioCallIntent"]

    nonisolated static func isCall(_ activity: NSUserActivity) -> Bool {
        activityTypes.contains(activity.activityType) || activity.interaction?.intent is INStartCallIntent
    }

    /// The handle the redial names (the name the main conversation's top bar said when it was called, `CallHandle.name`, Developing Persona's
    /// placeholder address, or whatever an older entry had): any calls the current hub's main conversation.
    nonisolated static func handle(_ activity: NSUserActivity) -> String? {
        (activity.interaction?.intent as? INStartCallIntent)?.contacts?.first?.personHandle?.value
    }

    /// A redial from Recents: calls Persona once the app is in front. True when the activity was one. The same tap can
    /// come twice (the scene's delegate and SwiftUI's `onContinueUserActivity`): once is taken.
    @discardableResult func continueActivity(_ activity: NSUserActivity) -> Bool {
        guard Self.isCall(activity) else { return false }
        let now = clock.now
        if let last = lastRedial, now.timeIntervalSince(last) < 2 { return true }
        lastRedial = now
        let handle = Self.handle(activity)
        let named = handle == CallHandle.name(assistantName()) ? "the assistant's name"
            : handle == CallHandle.placeholderAddress ? "the placeholder address" : "another value"
        Self.log.notice("call: a redial (\(activity.activityType, privacy: .public), \(named, privacy: .public))")
        Task { await callPersona(origin: .recents) }
        return true
    }

    // MARK: Waiting

    /// Loads the hub registry if unreadable at launch and waits for the group's route selection (`ensureRoute`) within
    /// `timeout` (no fixed polling sleep).
    static func resolveRoute(group: String?, model: AppModel = .shared,
                             timeout: Duration = VoiceConversation.routeTimeout) async -> OwnerCallRoute {
        model.retryRegistry()
        let resolvedGroup: String?
        if let group {
            resolvedGroup = group
        } else if let hubGroup = model.hub?.group {
            resolvedGroup = hubGroup
        } else {
            #if DEBUG
            resolvedGroup = model.apiForTests?.group
            #else
            resolvedGroup = nil
            #endif
        }
        guard let targetGroup = resolvedGroup else { return .noHub }
        do {
            guard let api = try await model.ensureRoute(for: targetGroup, timeout: timeout) else { return .noHub }
            return .ready(group: targetGroup, api: api)
        } catch {
            return .unreachable(error.localizedDescription)
        }
    }

    /// The system refuses a Start while the app is still coming to the front (at most 5 s).
    private static func waitUntilActive() async {
        for _ in 0..<50 where UIApplication.shared.applicationState != .active {
            try? await Task.sleep(for: .milliseconds(100))
        }
    }

    // MARK: Notes

    static var urgentNote: VoiceUnavailableNote { .urgentCall }

    static var recordingNote: VoiceUnavailableNote {
        VoiceUnavailableNote(title: String(localized: "Finish the recording or dictation first"),
                             message: String(localized: "A recording or dictation is using the microphone."), settings: nil)
    }

    static var noHubNote: VoiceUnavailableNote {
        VoiceUnavailableNote(title: String(localized: "Not paired with a hub yet"),
                             message: String(localized: "Pair this device with a hub to call Persona."), settings: nil)
    }

    static var noMainNote: VoiceUnavailableNote {
        VoiceUnavailableNote(title: String(localized: "Persona's main chat isn't set up yet"),
                             message: String(localized: "Open Persona's chat once, then call again."), settings: nil)
    }

    static var unreachableNote: VoiceUnavailableNote {
        VoiceUnavailableNote(title: String(localized: "Can't reach the hub"),
                             message: String(localized: "Try again once connected to the hub."), settings: nil)
    }

    static var microphoneNote: VoiceUnavailableNote {
        VoiceUnavailableNote(title: String(localized: "Microphone access is needed"),
                             message: String(localized: "Allow Persona to use the microphone in Settings, then call again."), settings: .system)
    }
}

/// The hub's speech setup steps for calls (#23926): what a call to Persona refused for want of a voice service opens in
/// the call's window, with the offer as the voice probe read it on that hub (`VoiceSupport.callsSetupOffer`).
struct CallSpeechSetup: Identifiable, Equatable {
    let group: String
    let offer: SpeechSetupOffer
    let id = UUID()
}

extension VoiceCalls {
    /// A recording or dictation has the microphone (not a voice chat, which gives it way to a call).
    func isRecording(_ microphone: RecordingMicrophone) -> Bool {
        guard !microphone.isFree else { return false }
        guard let call = current, !call.phase.isEnded, call.surface != .call else { return true }
        return false
    }
}
#endif
