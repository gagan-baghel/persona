#if os(iOS)
import Foundation
import Observation
import SwiftUI
import UniformTypeIdentifiers

/// Pure presentation helpers for the unified native iOS Settings › Skills screen.
nonisolated enum SkillsPresentation {
    static let maxArchiveBytes = 4 * 1024 * 1024

    enum SourceBucket: String, CaseIterable, Identifiable, Equatable, Hashable, Sendable {
        case workspace
        case user
        case builtin
        case other

        var id: String { rawValue }

        var title: String {
            switch self {
            case .workspace: String(localized: "Workspace [Settings Skills]")
            case .user: String(localized: "User Directory [Settings Skills]")
            case .builtin: String(localized: "Engine Built-in [Settings Skills]")
            case .other: String(localized: "Other [Settings Skills]")
            }
        }
    }

    struct ParsedSource: Equatable, Sendable {
        let bucket: SourceBucket
        let location: String?
    }

    struct CLISkillItem: Identifiable, Equatable, Sendable {
        let skill: CLISkill
        let parsedSource: ParsedSource
        var id: String { skill.id }
    }

    struct CLISkillGroup: Identifiable, Equatable, Sendable {
        let bucket: SourceBucket
        let items: [CLISkillItem]
        var id: SourceBucket { bucket }
    }

    enum CatalogCompleteness: Equatable, Sendable {
        case complete(count: Int)
        case incomplete(count: Int)

        var count: Int {
            switch self {
            case .complete(let count), .incomplete(let count): count
            }
        }

        var isIncomplete: Bool {
            if case .incomplete = self { return true }
            return false
        }

        var noticeText: String? {
            switch self {
            case .complete:
                nil
            case .incomplete:
                String(localized: "Showing local skill directories discovered by this CLI. Runtime-only or remote commands may not appear here. [Settings Skills]")
            }
        }
    }

    struct LauncherChoice: Identifiable, Equatable, Hashable, Sendable {
        let name: String
        let title: String
        let isDefault: Bool
        var id: String { name }

        var pickerTitle: String {
            isDefault
                ? String(localized: "\(title) (Default) [Settings Skills]")
                : title
        }
    }

    static func classifySource(_ raw: String) -> ParsedSource {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let parts = trimmed.components(separatedBy: " · ")
        let head = (parts.first ?? trimmed).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let location: String? = parts.count > 1
            ? parts.dropFirst().joined(separator: " · ").trimmingCharacters(in: .whitespacesAndNewlines)
            : nil
        let nonEmptyLocation = location?.isEmpty == false ? location : nil

        if head == "project" || head == "repo" || head == "workspace" || head.hasPrefix("project") {
            return ParsedSource(bucket: .workspace, location: nonEmptyLocation)
        }
        if head == "user" || head == "mine" || head == "home" {
            return ParsedSource(bucket: .user, location: nonEmptyLocation)
        }
        if head == "builtin" || head == "built-in" || head == "system" || head == "admin" {
            return ParsedSource(bucket: .builtin, location: nonEmptyLocation)
        }
        return ParsedSource(bucket: .other, location: nonEmptyLocation)
    }

    static func groupCLISkills(_ skills: [CLISkill]) -> [CLISkillGroup] {
        var buckets: [SourceBucket: [CLISkillItem]] = [:]
        for skill in skills {
            let parsed = classifySource(skill.source)
            buckets[parsed.bucket, default: []].append(CLISkillItem(skill: skill, parsedSource: parsed))
        }
        return SourceBucket.allCases.compactMap { bucket in
            guard let items = buckets[bucket], !items.isEmpty else { return nil }
            return CLISkillGroup(bucket: bucket, items: items)
        }
    }

    static func completeness(for catalog: CLISkillCatalog) -> CatalogCompleteness {
        catalog.complete
            ? .complete(count: catalog.skills.count)
            : .incomplete(count: catalog.skills.count)
    }

    static func isSkillCapableLauncher(_ launcher: Launcher) -> Bool {
        if launcher.startsInDesktopApp { return false }
        if launcher.assistant == true { return true }
        let kind = (launcher.runtimeAgent ?? launcher.name).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return kind == "claude" || kind == "codex" || kind == "agy" || kind == "omp" || kind == "gemini"
    }

    static func canonicalLauncherName(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if trimmed.hasPrefix("launcher.") {
            let stripped = String(trimmed.dropFirst("launcher.".count)).trimmingCharacters(in: .whitespacesAndNewlines)
            return stripped.isEmpty ? nil : stripped
        }
        return trimmed
    }

    static func launcherChoices(
        launchers: [Launcher],
        defaultLauncher: String?,
        fallbackLauncher: String?
    ) -> [LauncherChoice] {
        let resolvedDefault = canonicalLauncherName(defaultLauncher) ?? canonicalLauncherName(fallbackLauncher)
        var seen: Set<String> = []
        var items: [(name: String, title: String)] = []

        for launcher in launchers {
            let name = launcher.name.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty, isSkillCapableLauncher(launcher), seen.insert(name).inserted else { continue }
            items.append((name: name, title: launcher.title))
        }

        if let resolvedDefault, seen.insert(resolvedDefault).inserted {
            items.insert((name: resolvedDefault, title: Launcher.builtinTitle(name: resolvedDefault)), at: 0)
        }

        if items.isEmpty, let fallback = canonicalLauncherName(fallbackLauncher) {
            items.append((name: fallback, title: Launcher.builtinTitle(name: fallback)))
        }

        let effectiveDefault = resolvedDefault ?? items.first?.name
        return items.map { item in
            LauncherChoice(name: item.name, title: item.title, isDefault: item.name == effectiveDefault)
        }
    }

    static func sharedSourceLabel(_ source: String) -> String {
        switch source.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "builtin", "built-in":
            String(localized: "Built-in")
        case "plugin", "extension":
            String(localized: "Extension [Settings Skills]")
        default:
            String(localized: "Mine")
        }
    }

    static func sharedFooterText(machine: String?) -> String {
        if let machine = machine?.trimmingCharacters(in: .whitespacesAndNewlines), !machine.isEmpty {
            return String(localized: "Stored in ~/.persona/skills/ on \(machine) and shared across assistants using the same computer. Changes apply from the next new chat. [Settings Skills]")
        }
        return String(localized: "Stored in ~/.persona/skills/ on the assistant's computer and shared across assistants using the same computer. Changes apply from the next new chat. [Settings Skills]")
    }

    static func packageSummary(files: Int?, bytes: Int?) -> String? {
        var parts: [String] = []
        if let files {
            if files == 1 {
                parts.append(String(localized: "1 file [Settings Skills]"))
            } else {
                parts.append(String(localized: "\(files) files [Settings Skills]"))
            }
        }
        if let bytes, bytes >= 0 {
            let formattedBytes = Int64(bytes).formatted(.byteCount(style: .file))
            parts.append(String(localized: "\(formattedBytes) expanded [Settings Skills]"))
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    static func sectionSummary(cliCount: Int?, sharedCount: Int?) -> String {
        let cliText = cliCount.map(String.init) ?? "—"
        let sharedText = sharedCount.map(String.init) ?? "—"
        return String(localized: "CLI: \(cliText) · Shared: \(sharedText) [Settings Skills]")
    }
}

nonisolated enum SharedSkillImportValidationError: LocalizedError, Equatable, Sendable {
    case archiveTooLarge

    var errorDescription: String? {
        switch self {
        case .archiveTooLarge:
            String(localized: "Skill ZIP exceeds the 4 MB safety limit. [Settings Skills]")
        }
    }
}

/// Manages Persona Shared Skills inventory and bounded ZIP preview/install/undo for `SkillsSettingsView`.
@Observable @MainActor final class SharedSkillsImportModel {
    struct Deps {
        var api: () -> APIClient?

        static var live: Deps { Deps(api: { AppModel.shared.api }) }
    }

    enum ImportPhase: Equatable {
        case idle
        case checking(fileName: String)
        case preview(archive: Data, result: SharedSkillImportResult)
        case installing(result: SharedSkillImportResult)
        case installed(result: SharedSkillImportResult)
        case undoing(result: SharedSkillImportResult)
        case undone(result: SharedSkillImportResult)

        static func == (lhs: ImportPhase, rhs: ImportPhase) -> Bool {
            switch (lhs, rhs) {
            case (.idle, .idle): true
            case (.checking(let a), .checking(let b)): a == b
            case (.preview(let d1, let r1), .preview(let d2, let r2)):
                d1 == d2 && r1.reference == r2.reference && r1.environment == r2.environment
            case (.installing(let r1), .installing(let r2)):
                r1.reference == r2.reference && r1.environment == r2.environment
            case (.installed(let r1), .installed(let r2)):
                r1.reference == r2.reference && r1.environment == r2.environment
            case (.undoing(let r1), .undoing(let r2)):
                r1.reference == r2.reference && r1.environment == r2.environment
            case (.undone(let r1), .undone(let r2)):
                r1.reference == r2.reference && r1.environment == r2.environment
            default: false
            }
        }
    }

    private(set) var inventory: SharedSkillsInventory?
    private(set) var isLoading = false
    private(set) var loadError: String?
    private(set) var importPhase: ImportPhase = .idle
    private(set) var importError: String?
    private(set) var lastInstalled: SharedSkillImportResult?

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var client: APIClient?

    init(deps: Deps = .live) { self.deps = deps }

    var isImportBusy: Bool {
        switch importPhase {
        case .checking, .installing, .undoing: true
        case .idle, .preview, .installed, .undone: false
        }
    }

    func load() async {
        guard !isLoading else { return }
        isLoading = true
        loadError = nil
        defer { isLoading = false }
        do {
            let api = try pageClient()
            let loaded = try await api.sharedSkillsInventory()
            guard !Task.isCancelled else { return }
            inventory = loaded
        } catch {
            if !error.isCancellation, !Task.isCancelled {
                loadError = error.shown ?? String(localized: "Couldn't Load Skills")
            }
        }
    }

    func previewArchive(url: URL) async {
        guard !isImportBusy else { return }
        importError = nil
        importPhase = .checking(fileName: url.lastPathComponent)
        do {
            let archive = try await Self.readArchiveData(from: url)
            await previewArchiveData(archive, fileName: url.lastPathComponent)
        } catch {
            guard !error.isCancellation, !Task.isCancelled else { return }
            importPhase = .idle
            importError = error.shown ?? error.localizedDescription
        }
    }

    func previewArchiveData(_ archive: Data, fileName: String) async {
        importError = nil
        importPhase = .checking(fileName: fileName)
        do {
            if archive.count > SkillsPresentation.maxArchiveBytes {
                throw SharedSkillImportValidationError.archiveTooLarge
            }
            let api = try pageClient()
            let result = try await api.importSharedSkill(.init(op: .preview, archive: archive))
            guard !Task.isCancelled else { return }
            importPhase = .preview(archive: archive, result: result)
        } catch {
            guard !error.isCancellation, !Task.isCancelled else { return }
            importPhase = .idle
            importError = error.shown ?? error.localizedDescription
        }
    }

    func installPreviewed() async {
        guard case .preview(let archive, let preview) = importPhase else { return }
        importError = nil
        importPhase = .installing(result: preview)
        do {
            let api = try pageClient()
            let installed = try await api.importSharedSkill(
                .init(op: .install, archive: archive, reference: preview.reference, environment: preview.environment)
            )
            lastInstalled = installed
            importPhase = .installed(result: installed)
            await load()
        } catch {
            importPhase = .preview(archive: archive, result: preview)
            importError = error.shown ?? error.localizedDescription
            await load()
        }
    }

    func undoInstallation(_ target: SharedSkillImportResult) async {
        guard !isImportBusy else { return }
        importError = nil
        importPhase = .undoing(result: target)
        do {
            let api = try pageClient()
            let undone = try await api.importSharedSkill(
                .init(op: .undo, reference: target.reference, environment: target.environment)
            )
            if lastInstalled?.reference == target.reference {
                lastInstalled = nil
            }
            importPhase = .undone(result: undone)
            await load()
        } catch {
            importPhase = .idle
            importError = error.shown ?? error.localizedDescription
            await load()
        }
    }

    func cancelAndResetImport() async {
        if case .preview(_, let preview) = importPhase, let api = try? pageClient() {
            _ = try? await api.importSharedSkill(
                .init(op: .cancel, reference: preview.reference, environment: preview.environment)
            )
        }
        importPhase = .idle
        importError = nil
    }

    func dismissLastInstalledBanner() {
        lastInstalled = nil
    }

    private func pageClient() throws -> APIClient {
        if client == nil { client = deps.api()?.currentAssistantSettings() }
        guard let client else { throw RepositoryCatalogError.notConnected }
        return client
    }

    @concurrent nonisolated static func readArchiveData(from url: URL) async throws -> Data {
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        let data = try Data(contentsOf: url, options: .mappedIfSafe)
        if data.count > SkillsPresentation.maxArchiveBytes {
            throw SharedSkillImportValidationError.archiveTooLarge
        }
        return data
    }
}

/// Native iOS/iPadOS Settings › Skills screen combining Active CLI Skills, Persona Shared Skills, and Saved Prompts.
struct SkillsSettingsView: View {
    @Environment(AppModel.self) private var appModel
    @State private var cliModel = CLISkillsModel()
    @State private var sharedModel = SharedSkillsImportModel()
    @State private var launchers: [SkillsPresentation.LauncherChoice] = []
    @State private var selectedLauncher = ""
    @State private var machineID = ""
    @State private var machineName = ""
    @State private var machineOffline = false
    @State private var assistantCWD: String?
    @State private var discoveryLoaded = false
    @State private var discoveryError: String?
    @State private var groupedCLISkills: [SkillsPresentation.CLISkillGroup] = []
    @State private var expandedSkillID: String?
    @State private var showImportSheet = false

    var body: some View {
        SettingsForm {
            cliSkillsSection
            sharedSkillsSection
            savedPromptsSection
        }
        .accessibilityIdentifier("settings-skills")
        .themedPage()
        .detailTitle(String(localized: "Skills"))
        .pageToolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    Haptics.tap()
                    showImportSheet = true
                } label: {
                    ToolbarIcon(Theme.Icon.upload)
                }
                .tint(.primary)
                .accessibilityLabel(String(localized: "Import Skill ZIP [Settings Skills]"))
                .accessibilityIdentifier("settings-skills-import")
            }
        }
        .task { await reloadAll() }
        .onChange(of: appModel.assistantSettingsRevision) {
            Task { await reloadAll() }
        }
        .onChange(of: selectedLauncher) { _, next in
            guard discoveryLoaded, !machineID.isEmpty, !next.isEmpty, !machineOffline else { return }
            expandedSkillID = nil
            Task { await loadSelectedCLISkills(launcher: next) }
        }
        .refreshable { await reloadAll() }
        .sheet(isPresented: $showImportSheet, onDismiss: {
            Task { await sharedModel.cancelAndResetImport() }
        }) {
            SharedSkillImportSheet(model: sharedModel)
        }
    }

    @ViewBuilder private var cliSkillsSection: some View {
        let completeness = cliModel.catalog.map(SkillsPresentation.completeness(for:))
        Section {
            if launchers.count > 1 {
                if launchers.count <= 3 {
                    Picker(String(localized: "CLI Engine [Settings Skills]"), selection: $selectedLauncher) {
                        ForEach(launchers) { choice in
                            Text(choice.title).tag(choice.name)
                        }
                    }
                    .pickerStyle(.segmented)
                    .accessibilityIdentifier("settings-skills-launcher-picker")
                } else {
                    Picker(String(localized: "CLI Engine [Settings Skills]"), selection: $selectedLauncher) {
                        ForEach(launchers) { choice in
                            Text(choice.pickerTitle).tag(choice.name)
                        }
                    }
                    .pickerStyle(.menu)
                    .accessibilityIdentifier("settings-skills-launcher-picker")
                }
            } else if let only = launchers.first {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.commandLine)
                        .foregroundStyle(.secondary)
                    Text(only.title)
                        .font(Theme.Font.body)
                    Spacer(minLength: Theme.Space.s)
                    if !machineName.isEmpty {
                        Text(machineName)
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
                .accessibilityIdentifier("settings-skills-launcher-single")
            }

            if let notice = completeness?.noticeText {
                NoticeBanner(text: notice, tone: .neutral, symbol: Theme.Icon.info)
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("settings-skills-incomplete-notice")
            }

            if !discoveryLoaded {
                HStack(spacing: Theme.Space.s) {
                    RowProgress()
                    Text("Loading…")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            } else if let discoveryError, machineID.isEmpty {
                LoadProblem(text: discoveryError)
                Button {
                    Haptics.tap()
                    Task { await reloadAll() }
                } label: {
                    Label {
                        Text("Retry").buttonLabelLine()
                    } icon: {
                        ThemedIcon(Theme.Icon.retry)
                    }
                }
            } else if machineID.isEmpty {
                Text("No computer is assigned to this assistant yet. [Settings Skills]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
            } else if machineOffline {
                LoadProblem(text: String(localized: "\(machineName) is offline. Reconnect it to inspect live CLI skills. [Settings Skills]"))
                Button {
                    Haptics.tap()
                    Task { await reloadAll() }
                } label: {
                    Label {
                        Text("Retry").buttonLabelLine()
                    } icon: {
                        ThemedIcon(Theme.Icon.retry)
                    }
                }
            } else if cliModel.isLoading {
                HStack(spacing: Theme.Space.s) {
                    RowProgress()
                    Text("Loading…")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            } else if let error = cliModel.error {
                LoadProblem(text: error)
                Button {
                    Haptics.tap()
                    Task { await loadSelectedCLISkills(launcher: selectedLauncher) }
                } label: {
                    Label {
                        Text("Retry").buttonLabelLine()
                    } icon: {
                        ThemedIcon(Theme.Icon.retry)
                    }
                }
            } else if groupedCLISkills.isEmpty {
                Text("No local skills discovered for this CLI yet. [Settings Skills]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(groupedCLISkills) { group in
                    ForEach(group.items) { item in
                        CLISkillRowView(
                            item: item,
                            engineLabel: activeLauncherTitle,
                            workspaceCWD: assistantCWD,
                            isExpanded: expandedSkillID == item.id,
                            onToggle: {
                                Haptics.selection()
                                expandedSkillID = expandedSkillID == item.id ? nil : item.id
                            }
                        )
                    }
                }
            }
        } header: {
            HStack(spacing: Theme.Space.s) {
                SettingsHeading(String(localized: "Active CLI Skills [Settings Skills]"))
                if let count = completeness?.count, count > 0 {
                    Spacer(minLength: Theme.Space.s)
                    Text("\(count)")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
        } footer: {
            Text("Live skills discovered from the selected CLI on the assistant's computer, matching @skill in chat. [Settings Skills]")
        }
    }

    @ViewBuilder private var sharedSkillsSection: some View {
        let sharedSkills = sharedModel.inventory?.skills ?? []
        let sharedMachine = sharedModel.inventory?.machine ?? (machineName.isEmpty ? nil : machineName)
        Section {
            if let installed = sharedModel.lastInstalled {
                let installedName = installed.name ?? String(localized: "skill [Settings Skills]")
                NoticeBanner(
                    text: String(localized: "Installed \(installedName). Start a new chat to use it. [Settings Skills]"),
                    tone: .neutral,
                    symbol: Theme.Icon.success,
                    dismiss: sharedModel.isImportBusy ? nil : {
                        sharedModel.dismissLastInstalledBanner()
                    }
                ) {
                    Button {
                        Haptics.tap()
                        Task { await sharedModel.undoInstallation(installed) }
                    } label: {
                        Text("Undo").buttonLabelLine()
                    }
                    .disabled(sharedModel.isImportBusy)
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
                .accessibilityIdentifier("settings-skills-shared-undo-banner")
            }

            if sharedModel.isLoading && sharedModel.inventory == nil {
                HStack(spacing: Theme.Space.s) {
                    RowProgress()
                    Text("Loading…")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            } else if let error = sharedModel.loadError, sharedModel.inventory == nil {
                EmptyStateView(
                    symbol: Theme.Icon.skills,
                    title: String(localized: "Couldn't Load Skills"),
                    message: error,
                    action: (String(localized: "Try Again"), { Task { await sharedModel.load() } })
                )
            } else if sharedSkills.isEmpty {
                EmptyStateView(
                    symbol: Theme.Icon.skills,
                    title: String(localized: "No Skills Yet"),
                    message: String(localized: "Import a skill ZIP package or place skills in ~/.persona/skills/ on the assistant's computer. [Settings Skills]"),
                    action: (String(localized: "Import Skill ZIP [Settings Skills]"), {
                        Haptics.tap()
                        showImportSheet = true
                    })
                )
            } else {
                ForEach(sharedSkills) { skill in
                    SharedSkillRowView(skill: skill)
                }

                Button {
                    Haptics.tap()
                    showImportSheet = true
                } label: {
                    Label {
                        Text(String(localized: "Import Skill ZIP [Settings Skills]")).buttonLabelLine()
                    } icon: {
                        ThemedIcon(Theme.Icon.upload)
                    }
                }
                .accessibilityIdentifier("settings-skills-shared-import-button")
            }
        } header: {
            HStack(spacing: Theme.Space.s) {
                SettingsHeading(String(localized: "Persona Shared Skills [Settings Skills]"))
                if !sharedSkills.isEmpty {
                    Spacer(minLength: Theme.Space.s)
                    Text("\(sharedSkills.count)")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
        } footer: {
            Text(SkillsPresentation.sharedFooterText(machine: sharedMachine))
        }
    }

    private var savedPromptsSection: some View {
        Section {
            Group {
                SettingsListLink(value: SettingsPage.assistantProfile(.prompts)) {
                    SettingsRow(
                        title: String(localized: "Saved Prompts"),
                        symbol: Theme.Icon.quickCommands,
                        tint: Theme.accent
                    )
                }
                .settingsListRow(SettingsPage.assistantProfile(.prompts))
                .accessibilityIdentifier("settings-skills-saved-prompts")
            }
            .bareListRow()
        } header: {
            SettingsHeading(String(localized: "Prompts [Settings Skills]"))
        } footer: {
            Text("Reusable slash prompt templates shared across your devices. [Settings Skills]")
        }
    }

    private var activeLauncherTitle: String {
        launchers.first(where: { $0.name == selectedLauncher })?.title ?? selectedLauncher
    }

    private func reloadAll() async {
        async let sharedTask: Void = sharedModel.load()
        await loadCLIDiscovery()
        await sharedTask
    }

    private func loadCLIDiscovery() async {
        discoveryError = nil
        guard let api = appModel.api?.currentAssistantSettings() else {
            discoveryLoaded = true
            discoveryError = String(localized: "Not connected to the hub yet")
            groupedCLISkills = []
            return
        }

        do {
            let state = try await api.assistant()
            guard !Task.isCancelled else { return }
            let targetMachine = (state.mainMachineID?.isEmpty == false ? state.mainMachineID : nil) ?? state.machineID
            machineID = targetMachine
            assistantCWD = state.cwd.isEmpty ? nil : state.cwd

            let knownMachine = appModel.machines.first(where: { $0.id == targetMachine })
            machineName = knownMachine?.name ?? targetMachine
            machineOffline = knownMachine.map { !$0.online } ?? false

            var availableLaunchers: [Launcher] = []
            var defaultProvider: String?
            if !targetMachine.isEmpty {
                if let response = try? await api.launcherList(machine: targetMachine, purpose: "assistant") {
                    availableLaunchers = response.launchers
                    defaultProvider = response.default?.launcher ?? response.default?.provider
                }
            }

            let choices = SkillsPresentation.launcherChoices(
                launchers: availableLaunchers,
                defaultLauncher: defaultProvider,
                fallbackLauncher: state.launcher
            )
            launchers = choices
            if !choices.contains(where: { $0.name == selectedLauncher }) {
                selectedLauncher = choices.first(where: \.isDefault)?.name ?? choices.first?.name ?? ""
            }
            discoveryLoaded = true

            if !machineID.isEmpty, !selectedLauncher.isEmpty, !machineOffline {
                await loadSelectedCLISkills(launcher: selectedLauncher)
            } else {
                groupedCLISkills = []
            }
        } catch {
            guard !error.isCancellation, !Task.isCancelled else { return }
            discoveryLoaded = true
            discoveryError = error.shown ?? String(localized: "Couldn't Load Skills")
            groupedCLISkills = []
        }
    }

    private func loadSelectedCLISkills(launcher: String) async {
        guard !machineID.isEmpty, !launcher.isEmpty else {
            groupedCLISkills = []
            return
        }
        await cliModel.load(machineID: machineID, launcher: launcher)
        groupedCLISkills = SkillsPresentation.groupCLISkills(cliModel.catalog?.skills ?? [])
    }
}

private struct CLISkillRowView: View {
    let item: SkillsPresentation.CLISkillItem
    let engineLabel: String
    let workspaceCWD: String?
    let isExpanded: Bool
    let onToggle: () -> Void

    var body: some View {
        let bucket = item.parsedSource.bucket
        let resolvedLocation = item.parsedSource.location ?? (bucket == .workspace ? workspaceCWD : nil)

        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Button(action: onToggle) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                        Text(item.skill.name)
                            .font(Theme.Font.bodyStrong)
                            .foregroundStyle(.primary)
                            .lineLimit(2)
                        Spacer(minLength: Theme.Space.s)
                        Chip(
                            text: bucket.title,
                            look: bucket == .builtin ? .outline : .tint(Theme.accent),
                            compact: true
                        )
                        DisclosureChevron(open: isExpanded)
                            .font(Theme.Font.label)
                            .foregroundStyle(Theme.accent)
                    }

                    if let description = item.skill.description?.trimmingCharacters(in: .whitespacesAndNewlines),
                       !description.isEmpty {
                        Text(description)
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                            .lineLimit(isExpanded ? nil : 2)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("settings-skills-cli-row-\(item.skill.id)")

            if isExpanded {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    skillMetaRow(
                        label: String(localized: "Source [Settings Skills]"),
                        value: item.skill.source.isEmpty ? bucket.title : item.skill.source,
                        monospaced: false
                    )
                    skillMetaRow(
                        label: String(localized: "CLI Engine [Settings Skills]"),
                        value: engineLabel,
                        monospaced: false
                    )
                    if let resolvedLocation, !resolvedLocation.isEmpty {
                        skillMetaRow(
                            label: String(localized: "Location [Settings Skills]"),
                            value: resolvedLocation,
                            monospaced: true
                        )
                    }
                    skillMetaRow(
                        label: String(localized: "Chat Mention [Settings Skills]"),
                        value: "@\(item.skill.name)",
                        monospaced: true
                    )
                }
                .padding(.top, Theme.Space.xs)
            }
        }
        .padding(.vertical, Theme.Space.xxs)
    }

    private func skillMetaRow(label: String, value: String, monospaced: Bool) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Text(label)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
            Text(value)
                .font(monospaced ? Theme.Font.code : Theme.Font.caption)
                .foregroundStyle(.secondary)
                .textSelection(.enabled)
        }
    }
}

private struct SharedSkillRowView: View {
    let skill: AgentSkill

    var body: some View {
        let isBuiltin = skill.source.lowercased() == "builtin"
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                Text(skill.name)
                    .font(Theme.Font.bodyStrong)
                    .lineLimit(2)
                Spacer(minLength: Theme.Space.s)
                Chip(
                    text: SkillsPresentation.sharedSourceLabel(skill.source),
                    look: isBuiltin ? .outline : .neutral,
                    compact: true
                )
            }
            if let description = skill.description?.trimmingCharacters(in: .whitespacesAndNewlines),
               !description.isEmpty {
                Text(description)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
            }
        }
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityIdentifier("settings-skills-shared-row-\(skill.name)")
    }
}

private struct SharedSkillImportSheet: View {
    @Environment(\.dismiss) private var dismiss
    let model: SharedSkillsImportModel
    @State private var pickingFile = false

    var body: some View {
        NavigationStack {
            SettingsForm {
                if let error = model.importError, !error.isEmpty {
                    Section {
                        LoadProblem(text: error)
                    }
                    .accessibilityIdentifier("skill-import-error")
                }

                switch model.importPhase {
                case .idle:
                    selectSection
                case .checking(let fileName):
                    Section {
                        HStack(spacing: Theme.Space.s) {
                            RowProgress()
                            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                                Text("Checking skill package… [Settings Skills]")
                                    .font(Theme.Font.body)
                                Text(fileName)
                                    .font(Theme.Font.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                    }
                case .preview(_, let result):
                    previewSections(result: result, installing: false)
                case .installing(let result):
                    previewSections(result: result, installing: true)
                case .installed(let result):
                    installedSection(result: result, undoing: false)
                case .undoing(let result):
                    installedSection(result: result, undoing: true)
                case .undone(let result):
                    undoneSection(result: result)
                }
            }
            .themedGroupedPage()
            .navigationTitle(String(localized: "Import Skill ZIP [Settings Skills]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(id: "skill-import-close", disabled: model.isImportBusy) {
                    dismiss()
                }
            }
            .fileImporter(
                isPresented: $pickingFile,
                allowedContentTypes: [.zip],
                allowsMultipleSelection: false
            ) { result in
                switch result {
                case .success(let urls):
                    guard let file = urls.first else { return }
                    Task { await model.previewArchive(url: file) }
                case .failure(let error):
                    if !error.isCancellation {
                        Task { await model.cancelAndResetImport() }
                    }
                }
            }
        }
        .accessibilityIdentifier("skill-import-sheet")
    }

    private var selectSection: some View {
        Section {
            Button {
                Haptics.tap()
                pickingFile = true
            } label: {
                HStack(spacing: Theme.Space.m) {
                    ThemedIcon(Theme.Icon.upload)
                        .foregroundStyle(Theme.accent)
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        Text("Choose ZIP File [Settings Skills]")
                            .font(Theme.Font.bodyStrong)
                            .foregroundStyle(.primary)
                        Text("Select a ZIP archive up to 4 MB containing a SKILL.md file. [Settings Skills]")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .accessibilityIdentifier("skill-import-choose-file")
        } header: {
            SettingsHeading(String(localized: "Skill Package [Settings Skills]"))
        } footer: {
            Text("Checking reads metadata and files only. Install packages only from sources you trust. [Settings Skills]")
        }
    }

    @ViewBuilder private func previewSections(result: SharedSkillImportResult, installing: Bool) -> some View {
        Section {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.success)
                        .foregroundStyle(Theme.positive)
                    Text("Package checks passed [Settings Skills]")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(Theme.positive)
                }
                Text(result.name ?? String(localized: "Unnamed Skill [Settings Skills]"))
                    .font(Theme.Font.bodyStrong)
                if let description = result.description, !description.isEmpty {
                    Text(description)
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            }
            .padding(.vertical, Theme.Space.xxs)

            LabeledContent(String(localized: "Computer [Settings Skills]"), value: result.machine)
            if let destination = result.destination, !destination.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text("Install Location [Settings Skills]")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                    Text(destination)
                        .font(Theme.Font.code)
                        .foregroundStyle(.secondary)
                }
            }
            if let summary = SkillsPresentation.packageSummary(files: result.files, bytes: result.bytes) {
                LabeledContent(String(localized: "Contents [Settings Skills]"), value: summary)
            }
        } header: {
            SettingsHeading(String(localized: "Preview [Settings Skills]"))
        } footer: {
            Text("Skills are shared by assistants using the same computer and user account. [Settings Skills]")
        }

        Section {
            FormAction {
                Button {
                    Haptics.tap()
                    Task { await model.installPreviewed() }
                } label: {
                    HStack(spacing: Theme.Space.s) {
                        if installing {
                            RowProgress()
                        }
                        Text("Install Skill [Settings Skills]")
                            .buttonLabelLine()
                    }
                    .formActionWidth()
                }
                .themedButton(prominent: true)
                .disabled(installing)
                .accessibilityIdentifier("skill-import-install")
            }
        }
    }

    @ViewBuilder private func installedSection(result: SharedSkillImportResult, undoing: Bool) -> some View {
        let installedName = result.name ?? String(localized: "skill [Settings Skills]")
        Section {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.successFilled)
                        .foregroundStyle(Theme.positive)
                    Text("Installed \(installedName) [Settings Skills]")
                        .font(Theme.Font.bodyStrong)
                }
                Text("Start a new chat to use this skill. Existing chats may keep their previous skills. [Settings Skills]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
            }
            .padding(.vertical, Theme.Space.xxs)

            Button {
                Haptics.tap()
                Task { await model.undoInstallation(result) }
            } label: {
                HStack(spacing: Theme.Space.s) {
                    if undoing {
                        RowProgress()
                    } else {
                        ThemedIcon(Theme.Icon.undo)
                    }
                    Text("Undo Installation [Settings Skills]")
                        .buttonLabelLine()
                }
            }
            .disabled(undoing)
            .accessibilityIdentifier("skill-import-undo")
        }
    }

    private func undoneSection(result: SharedSkillImportResult) -> some View {
        Section {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(spacing: Theme.Space.s) {
                    ThemedIcon(Theme.Icon.undo)
                        .foregroundStyle(.secondary)
                    Text("Installation undone [Settings Skills]")
                        .font(Theme.Font.bodyStrong)
                }
                Text("The imported files were moved out of ~/.persona/skills/. Start a new chat for changes to apply. [Settings Skills]")
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                if let recovery = result.recovery, !recovery.isEmpty {
                    Text(recovery)
                        .font(Theme.Font.code)
                        .foregroundStyle(.secondary)
                        .textSelection(.enabled)
                }
            }
            .padding(.vertical, Theme.Space.xxs)
        }
    }
}
#endif
