import PersonaModuleAPI
import PersonaWire
import SwiftUI

/// The `voice` module (#13431, part of #13430; docs/apple/ios.md "Modules", docs/assistant/voice.md): full-duplex voice in a
/// conversation's page — the composer's phone icon and Voice Chat, the call's bar in the composer's place, the line a
/// call that ended by itself leaves, its captions as the thread's last rows, Asking by Voice on a card, the voice settings
/// on the voice extension's page, and the DEBUG switches `-showVoiceSample` / `-openVoice`. The core reaches it only
/// through `Modules.registry`: the `ConversationVoice` capability the chat, the meeting page, the cards and Settings ask
/// for. The composer's dictation is the core's and stays.
///
/// CarPlay's voice screen and Siri's Talk to Persona in the car are the module's too (apple/Modules/Voice/CarPlay, the
/// `CarVoice` capability); the core keeps the scene delegate Info.plist names and the intent its shortcuts list.
///
/// What a call runs on stays in the core for now, because system calls and recording share it: the voice engine
/// (`VoiceCalls`, `VoiceConversation`, the audio, the socket; apple/Persona/Voice), the starts and refusals
/// (`VoiceEntry`) and the call screens (apple/Persona/Calls). They follow as #13431 goes on.
struct VoiceModule: PersonaModule {
    typealias Host = PersonaHostApp

    let descriptor = ModuleDescriptor(id: "voice", hubGated: true, slots: [.capabilities, .audioLeases])

    /// Built into every build that compiles the module (apple/modules.yml).
    var isAvailable: Bool { true }

    func register(into registrar: inout ModuleRegistrar<PersonaHostApp>) {
        registrar.provide((any ConversationVoice).self, ConversationVoiceState.shared)
        // The car's voice screen and Siri's Talk to Persona in the car (apple/Modules/Voice/CarPlay).
        registrar.provide((any CarVoice).self, CarVoiceState.shared)
        // A voice conversation's hold on the shared audio session (`AudioSessionBroker`, #13849): the engine's audio
        // takes it under this id while a call runs.
        registrar.audioLease(id: Self.conversationLease, kind: .voiceConversation)
    }

    /// The lease id the voice engine's audio acquires (`PhoneVoiceAudio`).
    static let conversationLease = "voice.conversation"
}

/// What the module answers the pages with. Its one piece of state is why a start from a page could not go ahead (the
/// alert `composerSupport` shows); everything else reads the core's voice engine, so a page draws again only when what
/// it asked about changes.
@MainActor @Observable
final class ConversationVoiceState: ConversationVoice {
    static let shared = ConversationVoiceState()

    /// Why the start from a page did not go ahead, by conversation (the 「+」 menu's Voice Chat where the page offers no
    /// call, a refusal after the start's wait, docs/assistant/voice.md 1.3).
    var notes: [SessionKey: VoiceUnavailableNote] = [:]
    /// The hub's speech setup offer for calls a tap on the phone icon opened, by conversation (#23457).
    var setups: [SessionKey: SpeechSetupOffer] = [:]

    private var calls: VoiceCalls { .shared }

    func isBound(to key: SessionKey) -> Bool { calls.isBound(to: key) }
    func isLive(on key: SessionKey) -> Bool { calls.isLive(on: key) }

    func showsEnded(on key: SessionKey) -> Bool { endNote(on: key) != nil }

    func isReturning(to key: SessionKey) -> Bool { calls.returning == key }
    func leave(_ key: SessionKey) { calls.leave(key) }
    func returned(_ key: SessionKey) { calls.returned(key) }

    func offersCall(in key: SessionKey) -> Bool {
        let model = AppModel.shared
        let availability = VoiceSupport.shared.availability(for: model.session(key), group: key.group)
        return availability.isAvailable || setupOffer(availability, group: key.group) != nil
    }

    /// The hub's offer of a speech service for calls (#23457), where only the hub's side is missing: the icon shows and
    /// opens its steps, so a call works once they are done. The steps sheet is iPhone-only: visionOS keeps today's page.
    private func setupOffer(_ availability: VoiceAvailability, group: String) -> SpeechSetupOffer? {
        #if os(iOS)
        VoiceSupport.shared.callsSetupOffer(availability, group: group)
        #else
        nil
        #endif
    }

    func iconLabel(_ key: SessionKey) -> String { VoiceEntry.iconLabel(key) }

    func start(_ key: SessionKey, inApp: Bool) {
        let model = AppModel.shared
        if let offer = setupOffer(VoiceSupport.shared.availability(for: model.session(key), group: key.group), group: key.group) {
            Haptics.tap()
            setups[key] = offer
            return
        }
        let note = VoiceEntry.start(key, model: model, inApp: inApp) { [weak self] in self?.notes[key] = $0 }
        notes[key] = note
    }

    var listsVoiceChat: Bool { VoicePlatform.current == .phone }

    func bar(key: SessionKey, label: String?) -> AnyView {
        guard let call = calls.call(on: key) else { return AnyView(EmptyView()) }
        return AnyView(VoiceBar(call: call, key: key, label: label ?? VoiceEntry.label(key, model: AppModel.shared)))
    }

    func endedLine(key: SessionKey) -> AnyView {
        guard let call = calls.call(on: key), let note = endNote(on: key) else { return AnyView(EmptyView()) }
        return AnyView(VoiceEndedStrip(call: call, note: note))
    }

    func threadTail(key: SessionKey, held: Bool) -> AnyView { AnyView(VoiceThreadTail(key: key, held: held)) }

    func avatarColumn(key: SessionKey, top: CGFloat) -> AnyView {
        #if os(iOS)
        AnyView(VoiceAvatarColumn(key: key, top: top))
        #else
        AnyView(EmptyView())
        #endif
    }

    func tailFollower(key: SessionKey, follow: @escaping () -> Void) -> AnyView {
        AnyView(Color.clear.allowsHitTesting(false).accessibilityHidden(true).modifier(VoiceTailFollow(key: key, follow: follow)))
    }

    func composerSupport(key: SessionKey, active: Bool, offered: @escaping () -> Bool, start: @escaping () -> Void) -> AnyView {
        AnyView(VoiceComposerSupport(key: key, active: active, offered: offered, start: start))
    }

    func askMark(_ interaction: Interaction) -> AnyView { AnyView(VoiceAskMark(interaction: interaction)) }

    var barHeight: CGFloat { VoiceBarRoom.shared.height }

    func sampleCards(_ key: SessionKey) -> [Interaction] {
        #if DEBUG
        VoiceSample.cards(key)
        #else
        []
        #endif
    }

    func showsExtensionSettings(_ plugin: HubExtension) -> Bool {
        VoiceTimbreSection.shows(plugin)
    }

    func extensionSettings(extensionID: String, group: String, manager: String?) -> AnyView {
        AnyView(VoiceTimbreSection(extensionID: extensionID, group: group, manager: manager))
    }

    /// The note a call bound to `key` left when it ended by itself.
    private func endNote(on key: SessionKey) -> VoiceEndNote? {
        guard let call = calls.call(on: key), call.isOver, case .ended(let end) = call.phase else { return nil }
        return VoiceEndNote.make(end, extensionID: call.extensionID, manager: call.manager)
    }
}

/// `ComposerVoice` with the page's note kept in the module's state: drawn clear behind the composer, it takes no touch.
private struct VoiceComposerSupport: View {
    let key: SessionKey
    let active: Bool
    let offered: () -> Bool
    let start: () -> Void

    var body: some View {
        let state = ConversationVoiceState.shared
        Color.clear
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .modifier(ComposerVoice(key: key, note: Binding(get: { state.notes[key] }, set: { state.notes[key] = $0 }),
                                    active: active, offered: offered, start: start))
            #if DEBUG
            // `-openSpeechSetup calls|calls-key`: the phone icon tapped once the hub's calls offer is in, for screenshots.
            .task {
                guard let asked = UserDefaults.standard.string(forKey: "openSpeechSetup"), asked.hasPrefix("calls"), !Self.setupShown else { return }
                for _ in 0..<30 where !Task.isCancelled {
                    if VoiceSupport.shared.callsOffer(group: key.group) != nil, offered() {
                        Self.setupShown = true
                        state.start(key, inApp: true)
                        return
                    }
                    try? await Task.sleep(for: .seconds(1))
                }
            }
            #endif
            #if os(iOS)
            .sheet(item: Binding(get: { state.setups[key].map { SetupShown(key: key, offer: $0) } },
                                 set: { if $0 == nil { state.setups[key] = nil } })) { shown in
                SpeechSetupSheet(offer: shown.offer, setUp: { typed in
                    // The hub turns the voice extension on with the key and is asked again, so the icon starts calls now.
                    guard let api = AppModel.shared.api(key.group) else { return }
                    try await VoiceSupport.shared.setUpCalls(key: typed, api: api)
                }) {}
            }
            #endif
    }

    #if DEBUG
    private static var setupShown = false
    #endif

    #if os(iOS)
    private struct SetupShown: Identifiable {
        let key: SessionKey
        let offer: SpeechSetupOffer
        var id: SessionKey { key }
    }
    #endif
}
