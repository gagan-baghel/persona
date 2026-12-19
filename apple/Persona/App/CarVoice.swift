import Foundation
#if canImport(CarPlay) && os(iOS)
import CarPlay
#endif

/// Voice in the car, the voice module's (#13431; docs/apple/carplay.md): the CarPlay voice screen and what Siri's Talk to
/// Persona does in the car. The core keeps only what the signed app must name itself, the CarPlay scene delegate that
/// Info.plist instantiates by name (`CarPlaySceneDelegate`) and the App Intent its shortcuts list (`TalkToPersonaIntent`),
/// and asks the module for the rest through `Modules.registry`. Without the module (a core-only build, or a hub whose
/// hello has `modules` and no `module.voice`) the car's screen shows one line and Talk to Persona calls Persona on the
/// phone, as it does with no car.
@MainActor protocol CarVoice: AnyObject {
    /// What Talk to Persona does now. When it is the car's own start, the module has already scheduled it.
    func siriTalk() async -> CarVoiceSiri
    #if canImport(CarPlay) && os(iOS)
    /// The voice screen of a CarPlay scene that just connected.
    func sceneHandler() -> any CarPlaySceneHandler
    #endif
}

/// Talk to Persona's next step.
nonisolated enum CarVoiceSiri: Equatable, Sendable {
    /// No car: a call to Persona on the phone (#9290), placed by the intent the way Call Persona places it.
    case callOnThePhone
    /// What Siri says back: the car's voice chat starting, why it cannot, or the call already on the phone.
    case say(String)
}

#if canImport(CarPlay) && os(iOS)
/// What the core's CarPlay scene delegate hands on to the voice module: the scene's connection and lifecycle.
@MainActor protocol CarPlaySceneHandler: AnyObject {
    func didConnect(_ interfaceController: CPInterfaceController)
    func didDisconnect()
    func sceneWillEnterForeground()
    func sceneDidBecomeActive()
    func sceneDidEnterBackground()
}
#endif

/// The core's one way to the car's voice.
enum CarVoiceEntry {
    /// The voice module's car voice, when it is active.
    @MainActor static var current: (any CarVoice)? { Modules.registry.capability((any CarVoice).self) }

    /// Talk to Persona's next step: the module's answer, else the call to Persona on the phone.
    @MainActor static func siriTalk() async -> CarVoiceSiri {
        guard let car = current else { return .callOnThePhone }
        return await car.siriTalk()
    }

    /// What Siri says where the call on the phone cannot be placed from an intent (iOS 18, #6730) or there is no
    /// CarPlay at all (the Vision app).
    nonisolated static var notConnected: String { String(localized: "Connect to CarPlay and open Persona to keep talking.") }

    /// The car's screen without the voice module.
    nonisolated static var offLine: String {
        String(localized: "Voice chats with Persona aren't available in the car right now. They're turned off on the hub machine or not part of this app.")
    }
}
