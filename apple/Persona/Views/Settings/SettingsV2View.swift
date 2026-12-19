#if os(iOS)
import BeautifulUI
import SwiftUI

/// Settings v2's home inside the shared Settings navigation, with search across its native destinations.
struct SettingsV2Home: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Binding var search: String
    @Binding var showPair: Bool

    @StoredValue(LanguageStore.choiceKey) private var language: AppLanguage = .system
    @StoredValue(TranslationPrefs.enabledKey) private var translationEnabled = false

    @State private var modifiedOnly = false
    @State private var searchResults = SettingsV2Registry.SearchResults(categories: [], entries: [])
    @State private var quota: (request: LauncherQuotaSummary.Request, value: LauncherQuotaSummary)?

    private var trimmedSearch: String {
        search.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var devicePreferences: SettingsV2Registry.DevicePreferences {
        SettingsV2Registry.DevicePreferences(
            language: language,
            style: model.style,
            color: model.themeColor,
            colorScheme: model.colorScheme,
            textSize: model.textSize,
            translationEnabled: translationEnabled
        )
    }

    var body: some View {
        #if DEBUG || PERF_SIGNPOST
        let _ = PerfTrace.body("SettingsV2Home")
        #endif
        let modified = SettingsV2Registry.modifiedCategories(state: model.assistantConfig, device: devicePreferences)
        let sections = SettingsV2Registry.sections(modifiedOnly: modifiedOnly, modified: modified)
        let currentAssistant = model.managerRoster?.isMulti == true ? model.currentAssistant : nil
        let quotaRequest = trimmedSearch.isEmpty && !modifiedOnly ? LauncherQuotaSummary.Request(model) : nil

        List {
            if trimmedSearch.isEmpty {
                if let currentAssistant {
                    assistantScopeSection(manager: currentAssistant)
                }
                if let quota, quota.request == quotaRequest {
                    Section {
                        LauncherQuotaSettingsCard(summary: quota.value, launcher: quota.request.launcher)
                    }
                }

                // The web sign-in QR scanner one tap from the Settings root (#26595); shared with the legacy home.
                ScanWebSignInSection()

                if modifiedOnly {
                    modifiedFilterSection(isEmpty: sections.isEmpty)
                }

                if model.isDemo {
                    demoSection
                }

                ForEach(sections) { section in
                    Section {
                        Group {
                            ForEach(section.categories) { category in
                                categoryRow(category, modified: modified.contains(category))
                            }
                        }
                        .bareListRow()
                    } header: {
                        SettingsHeading(section.group.title)
                            .accessibilityIdentifier("settings-v2-group-" + section.group.id)
                    }
                }
            } else {
                searchResultsSections(modified: modified)
            }
        }
        .accessibilityIdentifier("settings-v2-list")
        .themedPage()
        .modifier(SettingsSearchable(text: $search, prompt: String(localized: "Search Settings")))
        .task(id: quotaRequest) {
            guard let quotaRequest else { return }
            let value = await quotaRequest.load(in: model)
            guard !Task.isCancelled, quotaRequest == LauncherQuotaSummary.Request(model) else { return }
            quota = value.map { (quotaRequest, $0) }
        }
        .onChange(of: search, initial: true) {
            searchResults = SettingsV2Registry.search(search, for: model)
        }
        .onChange(of: model.hubFeatures) {
            if !trimmedSearch.isEmpty {
                searchResults = SettingsV2Registry.search(search, for: model)
            }
        }
        .pageToolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    withAnimation(reduceMotion ? nil : Theme.Motion.state) {
                        modifiedOnly.toggle()
                    }
                    Haptics.tap()
                } label: {
                    ThemedIcon(modifiedOnly ? Theme.Icon.filterActive : Theme.Icon.filter)
                        .foregroundStyle(modifiedOnly ? AnyShapeStyle(Theme.accent) : AnyShapeStyle(Color.primary))
                }
                .accessibilityLabel(String(localized: "Modified only [Settings V2]"))
                .accessibilityAddTraits(modifiedOnly ? .isSelected : [])
                .accessibilityIdentifier("settings-v2-modified-filter")
            }
        }
    }

    @ViewBuilder private func modifiedFilterSection(isEmpty: Bool) -> some View {
        Section {
            if isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Label {
                        Text("No modified settings [Settings V2]")
                            .font(Theme.Font.body)
                    } icon: {
                        ThemedIcon(Theme.Icon.filter)
                            .foregroundStyle(.secondary)
                    }
                    Button {
                        withAnimation(reduceMotion ? nil : Theme.Motion.state) {
                            modifiedOnly = false
                        }
                        Haptics.tap()
                    } label: {
                        Text("Show All [Settings V2]")
                            .lineLimit(1)
                    }
                    .themedButton()
                    .accessibilityIdentifier("settings-v2-modified-show-all")
                }
                .padding(.vertical, Theme.Space.xs)
            } else {
                HStack(spacing: Theme.Space.s) {
                    Chip(
                        text: String(localized: "Modified only [Settings V2]"),
                        symbol: Theme.Icon.filterActive,
                        look: .tint(Theme.accent),
                        compact: true
                    )
                    Spacer(minLength: Theme.Space.s)
                    Button {
                        withAnimation(reduceMotion ? nil : Theme.Motion.state) {
                            modifiedOnly = false
                        }
                        Haptics.tap()
                    } label: {
                        Text("Show All [Settings V2]")
                            .font(Theme.Font.captionStrong)
                            .lineLimit(1)
                    }
                    .accessibilityIdentifier("settings-v2-modified-show-all")
                }
            }
        }
    }

    private var demoSection: some View {
        Section {
            Group {
                Button { showPair = true } label: {
                    SettingsRow(title: String(localized: "Connect My Hub"), symbol: Theme.Icon.scanCode, tint: Theme.accent)
                }
                .modifier(SettingsButtonLook())
                Button(role: .destructive) { model.unpair() } label: {
                    SettingsRow(title: String(localized: "Exit Demo Mode"), symbol: Theme.Icon.end, tint: Theme.danger)
                }
                .modifier(SettingsButtonLook())
                .accessibilityIdentifier("settings.leaveDemo")
            }
            .bareListRow()
        }
    }

    private func assistantScopeSection(manager: HubManager) -> some View {
        Section {
            AssistantSwitcherHeader(
                manager: manager,
                nameFont: Theme.Font.labelStrong,
                showsSwitchLabel: true,
                identityStyle: .settings(
                    title: String(localized: "\(manager.name)'s Settings"),
                    defaultID: model.managerRoster?.defaultID ?? manager.id
                ),
                openSettings: {}
            )
            .accessibilityIdentifier("settings-v2-assistant-scope")
        }
    }

    @ViewBuilder private func categoryRow(_ category: SettingsV2Registry.Category, modified: Bool) -> some View {
        let target = SettingsV2Registry.destination(for: category, model: model)
        SettingsListLink(value: target) {
            if category == .devices, !model.isDemo {
                SettingsV2HubRow(category: category, modified: modified)
            } else {
                SettingsV2CategoryRowLabel(
                    title: category.title(in: model),
                    symbol: category.symbol,
                    tint: Theme.accent,
                    modified: modified
                ) {
                    EmptyView()
                }
                .accessibilityValue(modified ? String(localized: "Modified [Settings V2]") : "")
            }
        }
        .settingsListRow(target)
        .accessibilityIdentifier("settings-v2-category-" + category.id)
    }

    @ViewBuilder private func searchResultsSections(modified: Set<SettingsV2Registry.Category>) -> some View {
        if !searchResults.categories.isEmpty {
            Section {
                Group {
                    ForEach(searchResults.categories) { category in
                        let target = SettingsV2Registry.destination(for: category, model: model)
                        SettingsListLink(value: target) {
                            if category == .devices, !model.isDemo {
                                SettingsV2HubRow(category: category, modified: modified.contains(category))
                            } else {
                                SettingsV2CategoryRowLabel(
                                    title: category.title(in: model),
                                    symbol: category.symbol,
                                    tint: Theme.accent,
                                    modified: modified.contains(category)
                                ) {
                                    Text(category.group.title)
                                        .font(Theme.Font.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                            }
                        }
                        .settingsListRow(target)
                        .accessibilityIdentifier("settings-v2-search-category-" + category.id)
                    }
                }
                .bareListRow()
            } header: {
                SettingsHeading(String(localized: "Categories [Settings V2]"))
            }
        }

        if !searchResults.entries.isEmpty {
            Section {
                Group {
                    ForEach(searchResults.entries) { result in
                        SettingsListLink(value: result.entry.page) {
                            SettingsRow(
                                title: result.entry.title,
                                symbol: result.entry.symbol,
                                tint: Theme.accent,
                                value: result.category.title(in: model),
                                look: .oneLine
                            )
                        }
                        .settingsListRow(result.entry.page)
                        .accessibilityIdentifier("settings-v2-search-" + result.id)
                    }
                }
                .bareListRow()
            } header: {
                SettingsHeading(String(localized: "Settings"))
            }
        }

        if searchResults.categories.isEmpty && searchResults.entries.isEmpty {
            Section {
                Text("No settings found")
                    .foregroundStyle(.secondary)
            } header: {
                SettingsHeading(String(localized: "Search Results"))
            }
        }
    }
}

/// Focused native destination for a multi-entry Settings v2 category, reusing existing `SettingsEntryRow` widgets.
struct SettingsV2CategoryView: View {
    @Environment(AppModel.self) private var model
    let category: SettingsV2Registry.Category

    var body: some View {
        let entries = SettingsV2Registry.entries(in: category, for: model)
        let currentAssistant = category.assistantScoped && model.managerRoster?.isMulti == true ? model.currentAssistant : nil

        List {
            if let manager = currentAssistant {
                Section {
                    AssistantSwitcherHeader(
                        manager: manager,
                        nameFont: Theme.Font.labelStrong,
                        showsSwitchLabel: true,
                        identityStyle: .settings(
                            title: String(localized: "\(manager.name)'s Settings"),
                            defaultID: model.managerRoster?.defaultID ?? manager.id
                        ),
                        openSettings: {}
                    )
                    .accessibilityIdentifier("settings-v2-category-assistant-scope")
                }
            }

            if category.assistantScoped, let offline = model.assistantManagerOffline {
                Section {
                    ManagerOfflineNote(manager: offline)
                }
            }

            Section {
                Group {
                    ForEach(entries) { entry in
                        SettingsEntryRow(entry: entry)
                    }
                }
                .bareListRow()
            }
        }
        .accessibilityIdentifier("settings-v2-category-list-" + category.id)
        .themedPage()
        .detailTitle(category.title(in: model))
        // Devices & Persona Server, the longest category name, was cut short as a large title in English and Japanese on
        // an iPhone; the standard title fits it whole.
        .navigationBarTitleDisplayMode(category == .devices ? .inline : .automatic)
    }
}

/// Settings and the assistant's avatar use the same profile and its existing navigation stack.
struct SettingsV2AssistantPage: View {
    var body: some View { AssistantProfileView(inSettingsV2: true) }
}

/// Hub category row reading hub update & connection status narrowly (P5) so hub state updates redraw only this row.
private struct SettingsV2HubRow: View {
    @Environment(AppModel.self) private var model
    let category: SettingsV2Registry.Category
    let modified: Bool

    var body: some View {
        let badge = SettingsV2Registry.HubBadge.status(for: model)
        SettingsV2CategoryRowLabel(
            title: category.title(in: model),
            symbol: category.symbol,
            tint: Theme.accent,
            modified: modified
        ) {
            badgeView(badge)
        }
        .accessibilityValue(accessibilityValue(for: badge))
    }

    @ViewBuilder private func badgeView(_ badge: SettingsV2Registry.HubBadge) -> some View {
        switch badge {
        case .update(let text):
            Chip(text: text, look: .tint(Theme.accent), compact: true)
                .accessibilityIdentifier("settings-v2-hub-badge")
        case .disconnected(let text):
            Chip(text: text, look: .tint(Theme.softTint(Theme.caution), text: Theme.cautionText), compact: true)
                .accessibilityIdentifier("settings-v2-hub-badge")
        case .connected(let text):
            HStack(spacing: Theme.Space.xs) {
                Circle()
                    .fill(Theme.positive)
                    .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                    .accessibilityHidden(true)
                Text(text)
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            .accessibilityIdentifier("settings-v2-hub-badge")
        }
    }

    private func accessibilityValue(for badge: SettingsV2Registry.HubBadge) -> String {
        if modified {
            return badge.text + ", " + String(localized: "Modified [Settings V2]")
        }
        return badge.text
    }
}

/// Native Settings v2 category row label adapting cleanly between standard styles and BeautifulUI via `StyleSpec.current`.
private struct SettingsV2CategoryRowLabel<Trailing: View>: View {
    let title: String
    let symbol: String
    let tint: Color
    var modified: Bool = false
    @ViewBuilder var trailing: Trailing

    var body: some View {
        if StyleSpec.current.components == .beautiful {
            BUIListRow(title) {
                IconTile(symbol, tint: tint)
            } trailing: {
                trailingContent
            }
        } else {
            HStack(spacing: Theme.Space.s) {
                Label {
                    Text(title)
                } icon: {
                    ThemedIcon(symbol)
                }
                Spacer(minLength: Theme.Space.s)
                trailingContent
            }
        }
    }

    private var trailingContent: some View {
        HStack(spacing: Theme.Space.sm) {
            trailing
            if modified {
                Circle()
                    .fill(Theme.accent)
                    .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                    .accessibilityHidden(true)
            }
        }
    }
}
#endif
