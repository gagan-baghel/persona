import SwiftUI

/// The voice a voice chat speaks with, outside a call (docs/assistant/voice.md 5.7, 6.7, #2411): a section on the voice
/// extension's page in Settings › Extensions. Lists the voices of the model the use `plugin.<id>` picks, with the
/// current one (picked on this device, else the model's default); a pick is kept per group of hubs and per manager the
/// extension runs on (`VoiceTimbre`, #21994), where every call to that copy reads it, and a call going on with this copy
/// takes it up at once. In a call the same choice is under ⋯ › Voice. Under it, for an extension that takes it, Only Send
/// What I Just Said (`VoiceSpeechGateSection`).
struct VoiceTimbreSection: View {
    let extensionID: String
    let group: String
    /// The manager this copy runs on, which its requests name and its preferences are kept for; nil for the default's.
    let manager: String?
    @State private var voices: VoiceVoicesLoader
    @State private var chosen: String?
    /// The extension takes Only Send What I Just Said (its /info; at first what the group's hub said last of this copy).
    @State private var speechGate: Bool

    init(extensionID: String, group: String, manager: String? = nil) {
        self.extensionID = extensionID
        self.group = group
        self.manager = manager
        _voices = State(initialValue: VoiceVoicesLoader(extensionID: extensionID, manager: manager, api: { AppModel.shared.api(group) }))
        _chosen = State(initialValue: VoiceTimbre.chosen(group: group, extensionID: extensionID, manager: manager))
        let probe = VoiceSupport.shared.probes[group]
        let probed = probe.flatMap { VoiceAvailability.pick($0.extensions)?.id == extensionID && $0.manager == manager ? $0.info : nil }
        _speechGate = State(initialValue: VoiceSpeechGateSection.supported(probed))
    }

    /// Whether an extension's page has it: the voice extension, on and running, on a device with calls. Every manager's
    /// copy has its own (#21994): calls to that copy read what is picked on its page.
    static func shows(_ plugin: HubExtension, platform: VoicePlatform = .current) -> Bool {
        platform == .phone && plugin.kind == "voice" && plugin.status == "running" && plugin.enabled != false
    }

    var body: some View {
        Section {
            row
        } header: {
            SettingsHeading(String(localized: "Voice Chat"))
        } footer: {
            Text("Voice chats on this device speak with this voice. You can also change it during a chat, under ⋯.")
        }
        .task {
            // The voices of the model calls start with (the use plugin.<id>; its default when that cannot be used).
            var model: String?
            if let api = AppModel.shared.api(group)?.voiceManager(manager),
               case .ready(let picked) = await VoiceConversation.resolveModel(api, extensionID) {
                model = picked
            }
            voices.show(model: model)
        }
        .task {
            guard let api = AppModel.shared.api(group)?.voiceManager(manager) else { return }
            let info = await api.voiceInfo(extensionID)
            if case .failed = info { return } // not reached: what the hub said last stands
            let takes = VoiceSpeechGateSection.supported(info)
            if takes != speechGate { speechGate = takes }
        }
        .onDisappear { voices.stop() }
        if speechGate {
            VoiceSpeechGateSection(extensionID: extensionID, group: group, manager: manager)
        }
    }

    @ViewBuilder private var row: some View {
        switch voices.state {
        case .loaded(let list) where !list.voices.isEmpty:
            let current = chosen ?? list.default ?? ""
            Picker(selection: Binding(get: { current }, set: { pick($0) })) {
                ForEach(list.voices, id: \.id) { v in Text(v.name ?? v.id).tag(v.id) }
                // A voice kept from another model still shows as the current one.
                if !current.isEmpty, !list.voices.contains(where: { $0.id == current }) { Text(current).tag(current) }
            } label: {
                label
            }
            .pickerStyle(.menu)
            .accessibilityIdentifier("voice-timbre-setting")
        case .loaded:
            LabeledContent {
                Text("None for this model").foregroundStyle(.secondary).lineLimit(1)
            } label: {
                label
            }
            .accessibilityIdentifier("voice-timbre-setting")
        case .idle, .loading:
            LabeledContent {
                HStack(spacing: Theme.Space.s) {
                    ProgressView()
                    Text("Loading voices…").foregroundStyle(.secondary).lineLimit(1)
                }
            } label: {
                label
            }
            .accessibilityIdentifier("voice-timbre-setting")
        case .failed:
            LabeledContent {
                Button {
                    Haptics.tap()
                    voices.retry()
                } label: {
                    Text("Retry [Components b8784c]").lineLimit(1)
                }
                .accessibilityIdentifier("voice-timbre-retry")
            } label: {
                Label {
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Voice").lineLimit(1)
                        Text("Couldn't load voices").font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                    }
                } icon: {
                    ThemedIcon(Theme.Icon.voiceTimbre)
                }
                // On the words, not the row: the row's would be Retry's too.
                .accessibilityIdentifier("voice-timbre-setting")
            }
        }
    }

    private var label: some View {
        Label { Text("Voice").lineLimit(1) } icon: { ThemedIcon(Theme.Icon.voiceTimbre) }
    }

    private func pick(_ voice: String) {
        chosen = voice
        VoiceTimbre.choose(voice, group: group, extensionID: extensionID, manager: manager)
        // A call going on with this copy speaks with it from now on.
        if let call = VoiceCalls.shared.current, call.talks(to: extensionID, manager: manager, group: group), !call.phase.isEnded {
            call.change(voice: voice)
        }
    }
}
