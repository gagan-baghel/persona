import Foundation

/// The voice module's answer to the core's `CarVoice` (#13431): the CarPlay voice screen for the core's scene delegate,
/// and what Siri's Talk to Persona does in the car.
@MainActor
final class CarVoiceState: CarVoice {
    static let shared = CarVoiceState()

    /// Connected is not enough: the voice screen must be the one in the car while the microphone is on. And no scene of
    /// Persona's is not no car: the audio route says whether the phone is in one (`talkNow`).
    func siriTalk() async -> CarVoiceSiri {
        #if os(iOS)
        let talk = await CarPlayVoicePresence.talkNow()
        // A call to Persona already on the phone goes on: in the car, the car's voice chat would end it, so the car is
        // told where it is (#9290 follow-up); without a car, the call screen shows it (`callPersona` shows a live call).
        if !talk.callsOnThePhone, let onPhone = CarPlayVoiceSession.onPhoneCall() {
            return .say(onPhone)
        }
        if talk.callsOnThePhone { return .callOnThePhone }
        guard talk == .start else { return .say(talk.sentence) }
        // Give Siri a moment to finish its own sentence before the microphone opens; the user may leave meanwhile.
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(1.5))
            guard CarPlayVoicePresence.talk == .start else { return }
            _ = await CarPlayVoiceSession.start()
        }
        return .say(talk.sentence)
        #else
        return .say(CarPlayTalk.notConnected.sentence)
        #endif
    }

    #if canImport(CarPlay) && os(iOS)
    func sceneHandler() -> any CarPlaySceneHandler { CarPlayVoiceScene() }
    #endif
}
