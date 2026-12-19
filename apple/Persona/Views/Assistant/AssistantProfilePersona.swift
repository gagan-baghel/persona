#if os(iOS)
import CryptoKit
import SwiftUI

struct AssistantProfilePersona: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var memory: AssistantProfileCoverMetadata?
    @State private var aboutMe: AssistantProfileCoverMetadata?
    let inSettingsV2: Bool
    let refresh: Int

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            heading
            covers
            shortcuts
            if inSettingsV2 {
                if !model.isDemo { ChecklistSettingsRow(inSection: false) }
                AssistantProfileSettingsLinks()
            }
        }
        .task(id: refresh) { await loadMemory() }
        .task(id: model.assistantConfig.map { $0.notes ?? "" }) { await loadAboutMe() }
    }

    private var heading: some View {
        HStack(spacing: Theme.Space.s) {
            AssistantProfileHeading("Persona & Memory")
            NavigationLink(value: AssistantProfileRoute.notes) {
                Label {
                    Text("Edit").lineLimit(1)
                } icon: {
                    ThemedIcon(Theme.Icon.edit)
                }
                .font(Theme.Font.labelStrong)
                .scaledFrame(minHeight: Theme.Size.tapTarget)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .foregroundStyle(Theme.accent)
            .accessibilityLabel(Text("Edit About Me"))
        }
    }

    private var covers: some View {
        let layout = typeSize >= Theme.interfaceLargestTypeSize
            ? AnyLayout(VStackLayout(spacing: Theme.Space.m))
            : AnyLayout(HStackLayout(alignment: .top, spacing: Theme.Space.m))
        return layout {
            AssistantProfileCover(route: .notes, title: "Persona", subtitle: "About Me", metadata: aboutMe,
                                  symbol: Theme.Icon.person, tint: Theme.persona, localDate: true)
                .accessibilityIdentifier("assistant-profile-about-me")
            AssistantProfileCover(route: .memory, title: "Memory [Assistant Profile View 7a6335]", subtitle: "What Persona remembers",
                                  metadata: memory, symbol: Theme.Icon.memory, tint: Theme.Hue.purple, localDate: false)
                .accessibilityIdentifier("assistant-profile-memory")
        }
    }

    private var shortcuts: some View {
        VStack(spacing: Theme.Space.xs) {
            AssistantProfileLink(route: .places, title: "Saved Places", symbol: Theme.Icon.place)
            Divider()
            AssistantProfileLink(route: .prompts, title: "Saved Prompts", symbol: Theme.Icon.quickCommands)
                .accessibilityIdentifier("assistant-saved-prompts")
                .id("assistant-saved-prompts")
            Divider()
            AssistantProfileLink(route: .preferences, title: "Chat Settings", symbol: Theme.Icon.settings)
                .accessibilityIdentifier("assistant-profile-preferences")
            if !inSettingsV2 {
                Divider()
                AssistantProfileLink(route: .skills, title: "Skills", symbol: Theme.Icon.skills)
            }
        }
        .card(padding: Theme.Space.m)
    }

    private func loadMemory() async {
        guard let api = model.api?.currentAssistantSettings(),
              let files = try? await api.assistantMemory(cards: true),
              !Task.isCancelled, api.sameSettingsScope(as: model.api) else { return }
        memory = .memory(files)
    }

    private func loadAboutMe() async {
        guard let api = model.api?.currentAssistantSettings() else { return }
        let notes = model.assistantConfig?.notes
        let stamp = await AssistantAboutMeRevision.date(for: notes ?? "", group: api.group, assistant: api.managerID)
        guard !Task.isCancelled, api.sameSettingsScope(as: model.api), notes == model.assistantConfig?.notes else { return }
        guard model.assistantConfig != nil else { return }
        let hasNotes = !(notes ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        aboutMe = AssistantProfileCoverMetadata(count: hasNotes ? 1 : 0, updated: stamp)
    }
}

struct AssistantProfileSettingsLinks: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let pages: Set<SettingsPage> = model.assistantManagerOffline == nil ? [.managers, .knowledgeSelection, .skills] : [.managers]
        let links = SettingsV2Registry.links(to: pages, for: model)
        if !links.isEmpty {
            VStack(spacing: Theme.Space.xs) {
                ForEach(links) { SettingsEntryRow(entry: $0) }
            }
            .card(padding: Theme.Space.m)
            .task(id: model.hubFeatures.contains(AssistantReadiness.feature)) {
                if model.assistantManagerOffline == nil, !model.isDemo, model.hubFeatures.contains(AssistantReadiness.feature) {
                    await model.refreshReadiness(force: false)
                }
            }
        }
    }
}

nonisolated struct AssistantProfileCoverMetadata: Equatable {
    let count: Int
    let updated: Date?

    static func memory(_ files: [APIClient.MemoryFile]) -> Self {
        let entries = files.filter { $0.name != AssistantMemoryEntry.index }
        return Self(count: entries.count, updated: entries.compactMap(\.updatedAt).max())
    }
}

private struct AssistantProfileCover: View {
    let route: AssistantProfileRoute
    let title: LocalizedStringResource
    let subtitle: LocalizedStringResource
    let metadata: AssistantProfileCoverMetadata?
    let symbol: String
    let tint: Color
    let localDate: Bool

    var body: some View {
        NavigationLink(value: route) {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                art
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(String(localized: title)).font(Theme.Font.heading)
                    Text(String(localized: subtitle)).font(Theme.Font.label).foregroundStyle(.secondary)
                    details
                }
                .padding(.horizontal, Theme.Space.xs)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .foregroundStyle(.primary)
            .card(padding: Theme.Space.s, radius: Theme.Radius.bubble)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
    }

    private var art: some View {
        ThemedIcon(symbol)
            .font(Theme.Font.display)
            .foregroundStyle(tint)
            .frame(maxWidth: .infinity)
            .scaledFrame(minHeight: Theme.Size.box64)
            .background(Theme.softTint(tint), in: .rect(cornerRadius: Theme.Radius.card))
            .overlay(alignment: .topTrailing) {
                ThemedIcon(Theme.Icon.open)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.secondary)
                    .padding(Theme.Space.s)
            }
            .accessibilityHidden(true)
    }

    private var details: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            if let metadata {
                Text("\(metadata.count) entries [Assistant Profile]")
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(.primary)
                if let updated = metadata.updated {
                    if localDate {
                        Text("Edited here \(updated, format: .dateTime.month().day().year())")
                    } else {
                        Text("Updated \(updated, format: .dateTime.month().day().year())")
                    }
                } else if metadata.count > 0 {
                    Text("Update date unavailable")
                }
            } else {
                Text("Open to view")
            }
        }
        .font(Theme.Font.caption)
        .foregroundStyle(.secondary)
    }
}

/// The hub returns About Me as a single text field without an edit date. Keep the date of a successful edit
/// from this device only, and show it only for the exact saved contents. No copy of the notes is stored here.
nonisolated enum AssistantAboutMeRevision {
    @concurrent static func record(_ notes: String, group: String, assistant: String?) async {
        let entry: [String: Any] = ["contents": fingerprint(notes), "date": Date.now]
        UserDefaults.standard.set(entry, forKey: key(group, assistant))
    }

    @concurrent static func date(for notes: String, group: String, assistant: String?) async -> Date? {
        guard let stamp = UserDefaults.standard.dictionary(forKey: key(group, assistant)),
              stamp["contents"] as? String == fingerprint(notes) else { return nil }
        return stamp["date"] as? Date
    }

    private static func key(_ group: String, _ assistant: String?) -> String {
        "assistant.profile.notes.\(group.utf8.count).\(group).\(assistant ?? "")"
    }

    private static func fingerprint(_ notes: String) -> String {
        Data(SHA256.hash(data: Data(notes.utf8))).base64EncodedString()
    }
}
#endif
