import AppIntents
import Foundation

/// "Talk to Persona": the hands-free voice conversation on the CarPlay screen when Persona's voice screen is in the car
/// (the voice module's `CarVoice.siriTalk`, #13431, in the background as before). With no car connected it is a
/// call to Persona on the phone (#9290), as Call Persona (`CallPersonaIntent`) places it: the app comes to the front for
/// it. CarPlay connected but Persona not on the car's screen (another app there, or Persona not opened there since it
/// launched) still says to open it there: a call that needs the phone unlocked is the wrong answer while driving.
/// The intent stays in the app's core because its shortcuts (`PersonaShortcuts`) list it.
struct TalkToPersonaIntent: AppIntent {
    nonisolated static let title: LocalizedStringResource = "Talk to Persona"
    #if os(iOS)
    // App Intent metadata says "this device", never "iPhone": App Store Connect rejects it (90626, #6471).
    nonisolated static let description = IntentDescription(
        "Talk with Persona hands-free: on CarPlay, a continuous voice chat on the car's screen; elsewhere, a call to Persona on this device. You talk, it answers, and you can cut in anytime.",
        categoryName: "Chat",
        searchKeywords: ["Persona", "voice", "talk", "chat", "CarPlay", "call"]
    )
    #else
    // No call to Persona here (`PersonaCalls` is the phone's): only what CarPlay does, as before #9290.
    nonisolated static let description = IntentDescription(
        "Start a continuous, hands-free voice chat with Persona on CarPlay: you talk, it answers, and you can cut in anytime.",
        categoryName: "Chat",
        searchKeywords: ["Persona", "voice", "talk", "chat", "CarPlay"]
    )
    #endif
    #if os(iOS)
    // In the background for CarPlay (the phone may stay locked in the car); in front only for the call on the phone.
    @available(iOS 26.0, *)
    nonisolated static var supportedModes: IntentModes { [.background, .foreground(.dynamic)] }
    #else
    @available(iOS 26.0, *)
    nonisolated static var supportedModes: IntentModes { .background }
    #endif

    nonisolated init() {}

    #if os(iOS)
    nonisolated func perform() async throws -> some IntentResult & ProvidesDialog {
        // The car's voice chat is the voice module's (`CarVoice.siriTalk`, #13431): whether a car is there, and starting
        // its chat. Without the module, or with no car, it is a call to Persona on the phone.
        switch await CarVoiceEntry.siriTalk() {
        case .say(let sentence):
            return .result(dialog: IntentSupport.dialog(sentence))
        case .callOnThePhone:
            // iOS 18 cannot bring the app forward from here (#6730): what it said before the call (#9290); Call Persona
            // opens the app and calls.
            guard #available(iOS 26.0, *) else { return .result(dialog: IntentSupport.dialog(CarVoiceEntry.notConnected)) }
            // The system takes a call's Start only from an app in front; the call's page shows there.
            try await continueInForeground(alwaysConfirm: false)
            await MainActor.run { CallPersonaIntent.place() }
            return .result(dialog: IntentSupport.dialog(CallPersonaIntent.calling))
        }
    }
    #else
    // macOS has no CarPlay: the same sentence as the unconnected case.
    nonisolated func perform() async throws -> some IntentResult & ProvidesDialog {
        .result(dialog: IntentSupport.dialog(CarVoiceEntry.notConnected))
    }
    #endif
}
