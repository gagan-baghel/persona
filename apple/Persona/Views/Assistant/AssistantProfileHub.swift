#if os(iOS)
import SwiftUI

/// A single scrolling profile shared by the avatar shortcut and Settings › Assistant.
struct AssistantProfileView: View {
    var inSettingsV2 = false
    @Environment(AppModel.self) private var model

    var body: some View {
        AssistantProfileHub(inSettingsV2: inSettingsV2)
            .id(AssistantProfileScope(model))
            .stackSegment()
            .pageTitle(inSettingsV2 ? String(localized: "Persona, Memory & Knowledge") : "Persona")
            .navigationBarTitleDisplayMode(.inline)
    }

    static let recentHeading = String(localized: "Sidebar's Recent")
    static let recentTitle = String(localized: "Show Scheduled Task Chats")
}

struct AssistantProfileScope: Hashable {
    let hub: String?
    let assistant: String?
    let offline: Bool

    init(_ model: AppModel) {
        hub = model.hub?.group
        assistant = model.assistantManagerID
        offline = model.assistantManagerOffline != nil
    }
}

private struct AssistantProfileHub: View {
    @Environment(AppModel.self) private var model
    @State private var selection: AssistantProfileSection
    @State private var refresh = 0
    #if DEBUG
    @State private var appliedDebugSection = false
    #endif
    let inSettingsV2: Bool

    init(inSettingsV2: Bool) {
        self.inSettingsV2 = inSettingsV2
        _selection = State(initialValue: inSettingsV2 ? .persona : .activity)
    }

    private var offersChannels: Bool { model.hubFeatures.contains("channels") }
    private var offersMail: Bool { model.hub != nil && MailModule.access.offersMail }
    private var sections: [AssistantProfileSection] {
        offersChannels || offersMail ? AssistantProfileSection.allCases : [.activity, .trust, .computers, .persona]
    }

    var body: some View {
        ScrollViewReader { scroll in
            ScrollView {
                VStack(spacing: Theme.Space.l) {
                    AssistantProfileHeader()
                    if let offline = model.assistantManagerOffline {
                        ManagerOfflineNote(manager: offline)
                        if inSettingsV2 { AssistantProfileSettingsLinks() }
                    } else {
                        AssistantProfileSegments(sections: sections, selection: $selection)
                        selectedSection
                    }
                }
                .frame(maxWidth: Theme.Size.readable)
                .padding(.horizontal, Theme.Space.page)
                .padding(.top, Theme.Space.m)
                .padding(.bottom, Theme.Space.xxl)
                .frame(maxWidth: .infinity)
            }
            .themedGroupedPage()
            .refreshable {
                refresh += 1
                await model.refreshAssistant()
            }
            .onChange(of: sections, initial: true) { _, options in
                if !options.contains(selection) { selection = .activity }
            }
            #if DEBUG
            .task {
                guard !appliedDebugSection else { return }
                appliedDebugSection = true
                let defaults = UserDefaults.standard
                if let name = defaults.string(forKey: "assistantProfileSection"),
                   let section = AssistantProfileSection(rawValue: name), sections.contains(section) {
                    selection = section
                } else if defaults.string(forKey: "openAssistantPage") == "promptsEntry" {
                    selection = .persona
                    await Task.yield()
                    scroll.scrollTo("assistant-saved-prompts", anchor: .center)
                }
            }
            #endif
        }
    }

    @ViewBuilder private var selectedSection: some View {
        switch selection {
        case .activity: AssistantProfileActivity(refresh: refresh)
        case .trust: AssistantProfileTrust(refresh: refresh)
        case .computers: AssistantProfileComputers()
        case .persona: AssistantProfilePersona(inSettingsV2: inSettingsV2, refresh: refresh)
        case .channels: AssistantProfileChannels(offersChannels: offersChannels, offersMail: offersMail, refresh: refresh)
        }
    }
}

private enum AssistantProfileSection: String, CaseIterable, Identifiable {
    case activity, trust, computers, persona, channels

    var id: Self { self }

    var symbol: String {
        switch self {
        case .activity: Theme.Icon.recent
        case .trust: Theme.Icon.permissions
        case .computers: Theme.Icon.screen
        case .persona: Theme.Icon.person
        case .channels: Theme.Icon.channels
        }
    }

    var title: LocalizedStringResource {
        switch self {
        case .activity: "Activity & Routines"
        case .trust: "Permissions & Trust"
        case .computers: "Computers & Live Screen"
        case .persona: "Persona & Memory"
        case .channels: "Channels & Mail"
        }
    }

    var shortTitle: LocalizedStringResource {
        switch self {
        case .activity: "Activity [Assistant Profile]"
        case .trust: "Trust [Assistant Profile]"
        case .computers: "Computers"
        case .persona: "Persona"
        case .channels: "Channels"
        }
    }
}

private struct AssistantProfileSegments: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    let sections: [AssistantProfileSection]
    @Binding var selection: AssistantProfileSection

    var body: some View {
        HStack(spacing: Theme.Space.xxs) {
            ForEach(sections) { section in
                AssistantProfileSegment(section: section, selected: selection == section,
                                        compact: typeSize >= Theme.interfaceLargestTypeSize) {
                    guard selection != section else { return }
                    Haptics.tap()
                    selection = section
                }
            }
        }
        .padding(Theme.Space.xs)
        .background(Theme.Fill.well, in: .capsule)
        .accessibilityElement(children: .contain)
    }
}

private struct AssistantProfileSegment: View {
    let section: AssistantProfileSection
    let selected: Bool
    let compact: Bool
    let select: () -> Void

    var body: some View {
        Button(action: select) {
            VStack(spacing: Theme.Space.xxs) {
                ThemedIcon(section.symbol)
                    .font(Theme.Font.heading)
                if !compact {
                    Text(String(localized: section.shortTitle))
                        .font(Theme.Font.captionStrong)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
            }
            .foregroundStyle(selected ? Theme.accent : Color.primary)
            .frame(maxWidth: .infinity)
            .scaledFrame(minHeight: Theme.Size.tapTarget)
            .background(selected ? Theme.card : .clear, in: .capsule)
            .contentShape(.capsule)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(String(localized: section.title)))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityShowsLargeContentViewer()
        .accessibilityIdentifier("assistant-profile-tab-\(section.rawValue)")
    }
}

private struct AssistantProfileHeader: View {
    @Environment(AppModel.self) private var model
    @State private var renaming = false
    @State private var name = ""
    @State private var renameError: String?
    @State private var saving = false

    private var displayName: String { model.assistantShownName }
    private var machine: Machine? { model.machine(model.hubRef(model.assistantConfig?.machineID ?? model.hubMachineID)) }
    private var online: Bool { model.assistantManagerOffline == nil && model.live.looksConnected && machine?.online == true }
    private var working: Bool {
        guard online, let ref = machine?.ref else { return false }
        return (model.sessionsByMachine[ref] ?? []).contains { $0.assistant && $0.state == .working }
    }
    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        VStack(spacing: Theme.Space.s) {
            avatar
            HStack(spacing: Theme.Space.xs) {
                Text(displayName)
                    .font(Theme.Font.display)
                    .fontDesign(.rounded)
                    .multilineTextAlignment(.center)
                    .accessibilityAddTraits(.isHeader)
                if model.currentAssistant != nil { renameButton }
            }
            HStack(spacing: Theme.Space.s) {
                AssistantProfileOnlineBadge(online: online)
                if working { Chip(text: StateName.working.text, symbol: Theme.Icon.more, look: .tint(Theme.accent)) }
            }
        }
        .frame(maxWidth: .infinity)
        .alert(String(localized: "Change the assistant's name"), isPresented: $renaming) {
            TextField(String(localized: "Name your assistant"), text: $name)
                .onChange(of: name) { renameError = nil }
            Button("Cancel", role: .cancel) {}
            Button("Save") { Task { await saveName() } }
                .disabled(saving || !ManagersText.validName(name) || trimmedName == displayName)
        } message: {
            if let renameError { Text(renameError) }
        }
    }

    private var avatar: some View {
        NavigationLink(value: AssistantProfileRoute.avatar) {
            PersonaAvatar(size: Theme.Size.box80, working: working)
                .accessibilityHidden(true)
                .overlay(alignment: .bottomTrailing) {
                    ThemedIcon(Theme.Icon.edit)
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.accent)
                        .scaledFrame(width: Theme.Size.wellXS, height: Theme.Size.wellXS)
                        .background(Theme.card, in: .circle)
                        .overlay(Circle().strokeBorder(Theme.cardStroke, lineWidth: Theme.Size.hairline))
                }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text("Edit Avatar"))
        .accessibilityIdentifier("assistant-profile-avatar")
    }

    private var renameButton: some View {
        Button {
            name = displayName
            renameError = nil
            renaming = true
        } label: {
            ThemedIcon(Theme.Icon.edit)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
                .scaledFrame(width: Theme.Size.tapTarget, height: Theme.Size.tapTarget)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(String(localized: "Edit name"))
        .accessibilityIdentifier("assistant-rename")
    }

    private func saveName() async {
        let value = trimmedName
        guard !saving, ManagersText.validName(value), value != displayName,
              let manager = model.currentAssistant, let api = model.api else { return }
        saving = true
        defer { saving = false }
        do {
            try await api.renameManager(manager.id, to: value)
            await model.refreshManagerRoster(api.group)
            guard model.showsPage(of: api) else { return }
            Haptics.success()
            model.toast = Toast(String(localized: "Name saved"), style: .success)
        } catch {
            guard model.showsPage(of: api) else { return }
            renameError = error.shown ?? String(localized: "Can't reach the hub")
            renaming = true
        }
    }
}

struct AssistantProfileOnlineBadge: View {
    let online: Bool

    var body: some View {
        let text = online ? String(localized: "Online") : String(localized: "Offline [Machine Entity be1b4f]")
        Chip(text: text, symbol: Theme.Icon.dot,
             look: online ? .tint(Theme.positive) : .neutral)
    }
}

struct AssistantProfileHeading: View {
    let title: LocalizedStringResource

    init(_ title: LocalizedStringResource) { self.title = title }

    var body: some View {
        Text(String(localized: title))
            .font(Theme.Font.title)
            .accessibilityAddTraits(.isHeader)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct AssistantProfileLink: View {
    let route: AssistantProfileRoute
    let title: LocalizedStringResource
    let symbol: String
    var detail: String? = nil

    var body: some View {
        NavigationLink(value: route) {
            HStack(spacing: Theme.Space.m) {
                IconTile(symbol, tint: Theme.accent)
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(String(localized: title)).font(Theme.Font.bodyStrong)
                    if let detail, !detail.isEmpty {
                        Text(detail).font(Theme.Font.label).foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: Theme.Space.xs)
                ThemedIcon(Theme.Icon.disclosure).font(Theme.Font.captionStrong).foregroundStyle(.secondary)
            }
            .foregroundStyle(.primary)
            .scaledFrame(minHeight: Theme.Size.tapTarget)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }
}
#endif
