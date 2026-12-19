#if os(iOS)
import AVFoundation
import Foundation

/// Why CarPlay will not open the microphone prompt on the phone (in a pocket while driving).
nonisolated enum CarPlayMicGate {
    static let undecided = String(localized: "First dictate or record once in Persona on the phone and allow the microphone")
    static let denied = String(localized: "No microphone access. Turn it on in Settings › Persona")
    static let noHub = String(localized: "Not paired with a hub yet. Open Persona on the phone first")
    static let noMain = String(localized: "Open Persona on the phone first and wait for the main chat to be set up")
    static let noExtension = String(localized: "No voice extension is running on the hub yet. Set up the duplex voice entry on the hub first")

    /// Why a call cannot start, or nil when it can. Undetermined ends it too: nobody can answer the phone's prompt from the car.
    static func blockReason() -> String? {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: nil
        case .denied: denied
        case .undetermined: undecided
        @unknown default: undecided
        }
    }
}

/// Mic permission that never prompts: CarPlay must not hang on the phone's dialog (docs/apple/carplay.md).
struct CarPlayMicPermission: MicPermission {
    func request() async -> Bool {
        AVAudioApplication.shared.recordPermission == .granted
    }
}

/// CarPlay's thin shell over `VoiceCalls` / `VoiceConversation(surface: .carPlay)` (docs/assistant/voice.md 6.4, #3789).
@MainActor enum CarPlayVoiceSession {
    /// Starts (or restarts) the car's call on the assistant's main conversation. Returns a localized sentence when it
    /// cannot start; nil once `VoiceCalls` owns the call (it may still end itself with `VoiceEnd`) or when cancelled.
    static func start(
        model: AppModel = .shared,
        calls: VoiceCalls = .shared,
        routeTimeout: Duration = AppModel.outsideWayLimit,
        onPhoneCall: @MainActor () -> String? = Self.onPhoneCall,
        micBlockReason: @MainActor () -> String? = CarPlayMicGate.blockReason,
        makeDeps: @MainActor (String) -> VoiceDeps = Self.deps(group:),
        about: String? = nil
    ) async -> String? {
        // A call to Persona on the phone goes on (#9290 follow-up: nothing ends it by itself); the car says it is there,
        // and plays it when the car is its audio.
        if let onPhone = onPhoneCall() { return onPhone }
        if let reason = micBlockReason() { return reason }
        model.retryRegistry()
        guard let group = targetGroup(in: model) else { return CarPlayVoiceStartError.noHub.sentence }
        do {
            return try await model.keepingTunnels(for: group) {
                let (key, extensionID, manager) = try await resolve(model: model, group: group, routeTimeout: routeTimeout)
                try Task.checkCancellation()
                // Not under Persona's urgent call (#9290): its audio is the system's.
                // Ask Persona on the Overview (docs/apple/carplay.md, "Overview"): the row goes in as the call's context, and
                // a new call, so an ended one is not just picked up again without it.
                let recent = Self.recent(about: about)
                if let refused = await calls.start(key, extensionID: extensionID, manager: manager, surface: .carPlay,
                                                   recent: recent, deps: makeDeps(key.group), fresh: !recent.isEmpty) {
                    return refused.title
                }
                if Task.isCancelled {
                    calls.end(.left, from: .carPlay)
                    return nil
                }
                if let call = calls.current, call.surface == .carPlay, case .ended(let end) = call.phase {
                    return CarPlayVoiceScreen.endedHeadline(for: end)
                }
                return nil
            }
        } catch is CancellationError {
            return nil
        } catch let error as CarPlayVoiceStartError {
            return error.sentence
        } catch {
            return IntentFailure.sentence(for: error, host: model.hubHost(for: group))
        }
    }

    /// Continue on an ended car call, or a fresh start when there is none.
    static func resume(
        model: AppModel = .shared,
        calls: VoiceCalls = .shared,
        routeTimeout: Duration = AppModel.outsideWayLimit,
        onPhoneCall: @MainActor () -> String? = Self.onPhoneCall,
        micBlockReason: @MainActor () -> String? = CarPlayMicGate.blockReason,
        makeDeps: @MainActor (String) -> VoiceDeps = Self.deps(group:)
    ) async -> String? {
        if let onPhone = onPhoneCall() { return onPhone }
        if let call = calls.current, call.surface == .carPlay, call.phase.isEnded {
            if let reason = micBlockReason() { return reason }
            let group = call.key.group
            model.retryRegistry()
            do {
                return try await model.keepingTunnels(for: group) {
                    guard try await model.ensureRoute(for: group, timeout: routeTimeout) != nil else {
                        throw CarPlayVoiceStartError.noHub
                    }
                    try Task.checkCancellation()
                    if let refused = await calls.resume(call.key) { return refused.title }
                    if Task.isCancelled {
                        calls.end(.left, from: .carPlay)
                        return nil
                    }
                    if let call = calls.current, call.surface == .carPlay, case .ended(let end) = call.phase {
                        return CarPlayVoiceScreen.endedHeadline(for: end)
                    }
                    return nil
                }
            } catch is CancellationError {
                return nil
            } catch let error as CarPlayVoiceStartError {
                return error.sentence
            } catch {
                return IntentFailure.sentence(for: error, host: model.hubHost(for: group))
            }
        }
        return await start(model: model, calls: calls, routeTimeout: routeTimeout, onPhoneCall: onPhoneCall,
                           micBlockReason: micBlockReason, makeDeps: makeDeps)
    }

    /// What the car says while a call to Persona is on the phone, or nil when there is none: the car's voice chat would
    /// end that call, so it does not start.
    static func onPhoneCall() -> String? {
        PersonaCalls.shared.liveOwnerCallName.map { String(localized: "You're on a call with \($0) on the phone") }
    }

    /// The context of a call asked from the Overview: the row, as what the user said just before.
    nonisolated static func recent(about: String?) -> [VoiceLine] {
        let text = about?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !text.isEmpty else { return [] }
        return [VoiceLine(role: VoiceLine.user, text: String(text.prefix(VoiceLine.recentLength)))]
    }

    static func endFromUser() {
        VoiceCalls.shared.end(.user, from: .carPlay)
    }

    /// Leaving the CarPlay voice screen (Apple: voice only while the template is on screen).
    static func endFromBackground() {
        VoiceCalls.shared.end(.left, from: .carPlay)
    }

    static func interrupt() {
        guard let call = VoiceCalls.shared.current, call.surface == .carPlay else { return }
        call.interruptSpeech()
    }

    /// A live car call (not ended). Used so auto-start does not reopen after End.
    static var isRunning: Bool {
        guard let call = VoiceCalls.shared.current, call.surface == .carPlay else { return false }
        return !call.phase.isEnded
    }

    /// The car call to mirror on the template, if any (live or ended).
    static var call: VoiceConversation? {
        guard let call = VoiceCalls.shared.current, call.surface == .carPlay else { return nil }
        return call
    }

    static func deps(group: String) -> VoiceDeps {
        var d = VoiceDeps.live(group: group)
        d.mic = CarPlayMicPermission()
        return d
    }

    private static func targetGroup(in model: AppModel) -> String? {
        if let main = model.assistantMain, model.link(main.group) != nil { return main.group }
        if let hub = model.hub { return hub.group }
        #if DEBUG
        if let api = model.apiForTests { return api.group }
        #endif
        return nil
    }

    static func resolve(
        model: AppModel = .shared,
        group: String? = nil,
        routeTimeout: Duration = AppModel.outsideWayLimit
    ) async throws -> (SessionKey, String, String?) {
        model.retryRegistry()
        guard let targetGroup = group ?? targetGroup(in: model),
              let api = try await model.ensureRoute(for: targetGroup, timeout: routeTimeout) else {
            throw CarPlayVoiceStartError.noHub
        }
        try Task.checkCancellation()
        let key: SessionKey
        if let main = model.assistantMain, main.group == targetGroup {
            key = main
        } else {
            let st = try await api.assistant()
            try Task.checkCancellation()
            guard let confirmed = st.mainKey(group: api.group) else { throw CarPlayVoiceStartError.noMain }
            key = confirmed
        }
        let list = try await api.pluginList()
        try Task.checkCancellation()
        guard let voice = VoiceAvailability.pick(list.plugins) else { throw CarPlayVoiceStartError.noExtension }
        // The manager it runs on, which the call's requests name (none for the default's).
        return (key, voice.id, VoiceAvailability.manager(of: voice, defaultID: model.managerRosters[targetGroup]?.defaultID))
    }
}

nonisolated enum CarPlayVoiceStartError: Error {
    case noHub, noMain, noExtension

    var sentence: String {
        switch self {
        case .noHub: CarPlayMicGate.noHub
        case .noMain: CarPlayMicGate.noMain
        case .noExtension: CarPlayMicGate.noExtension
        }
    }
}
#endif
