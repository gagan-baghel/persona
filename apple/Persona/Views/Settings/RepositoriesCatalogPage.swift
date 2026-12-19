#if os(iOS)
import SwiftUI

/// Pure presentation and draft-mapping helpers for `RepositoriesCatalogPage`.
nonisolated enum RepositoriesPresentation {
    enum VerificationBadge: Equatable, Sendable {
        case verified
        case unverified
        case reference

        var title: String {
            switch self {
            case .verified: String(localized: "Verified [Settings Repositories]")
            case .unverified: String(localized: "Unverified [Settings Repositories]")
            case .reference: String(localized: "Reference [Settings Repositories]")
            }
        }

        var symbol: String {
            switch self {
            case .verified: Theme.Icon.success
            case .unverified: Theme.Icon.info
            case .reference: Theme.Icon.link
            }
        }
    }

    enum WorkflowChoice: String, CaseIterable, Identifiable, Equatable, Sendable {
        case isolated
        case sharedBranch = "shared_branch"

        var id: String { rawValue }

        var title: String {
            switch self {
            case .isolated: String(localized: "Separate isolated tasks [Settings Repositories]")
            case .sharedBranch: String(localized: "Shared feature branch [Settings Repositories]")
            }
        }

        var detail: String {
            switch self {
            case .isolated:
                String(localized: "Each new task runs independently in its own space, keeping changes separate. [Settings Repositories]")
            case .sharedBranch:
                String(localized: "Follow-up tasks reuse the same space and wait in line when it is busy. [Settings Repositories]")
            }
        }

        var saveValue: RepositorySaveInput.TaskWorkflow {
            switch self {
            case .isolated: .isolated
            case .sharedBranch: .sharedBranch
            }
        }
    }

    struct ProviderOption: Identifiable, Equatable, Hashable, Sendable {
        let id: String
        let title: String
        let available: Bool
    }

    struct RemovedRepositoryBanner: Equatable, Sendable {
        let id: String
        let title: String
        let receipt: RepositoryRemovalReceipt

        var message: String {
            String(localized: "Removed \(title). You can restore it now. [Settings Repositories]")
        }
    }

    struct RepositoryDraft: Equatable, Sendable {
        var id: String?
        var url: String
        var provider: String
        var name: String
        var aliases: String
        var purpose: String
        var workflow: WorkflowChoice
        var saveAsReference: Bool

        static var empty: RepositoryDraft {
            RepositoryDraft(
                id: nil,
                url: "",
                provider: "",
                name: "",
                aliases: "",
                purpose: "",
                workflow: .isolated,
                saveAsReference: false
            )
        }

        init(
            id: String?,
            url: String,
            provider: String,
            name: String,
            aliases: String,
            purpose: String,
            workflow: WorkflowChoice,
            saveAsReference: Bool
        ) {
            self.id = id
            self.url = url
            self.provider = provider
            self.name = name
            self.aliases = aliases
            self.purpose = purpose
            self.workflow = workflow
            self.saveAsReference = saveAsReference
        }

        init(entry: RepositoryCatalogEntry) {
            self.id = entry.id
            self.url = entry.canonicalURL.isEmpty ? entry.path : entry.canonicalURL
            self.provider = entry.provider
            self.name = entry.name ?? ""
            self.aliases = entry.aliases?.joined(separator: ", ") ?? ""
            self.purpose = entry.purpose ?? ""
            self.workflow = entry.taskWorkflow == RepositorySaveInput.TaskWorkflow.sharedBranch.rawValue ? .sharedBranch : .isolated
            self.saveAsReference = entry.provider == "reference" || entry.verificationStatus?.lowercased() == "unverified"
        }

        var isEditing: Bool { id != nil }

        var trimmedURL: String { url.trimmingCharacters(in: .whitespacesAndNewlines) }

        var canSubmit: Bool { !trimmedURL.isEmpty }

        func makePreviewInput() -> RepositorySaveInput {
            makeSaveInput(resolvedIdentity: nil)
        }

        func makeSaveInput(resolvedIdentity: RepositoryIdentity? = nil) -> RepositorySaveInput {
            let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedPurpose = purpose.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedProvider = provider.trimmingCharacters(in: .whitespacesAndNewlines)
            let targetURL = resolvedIdentity?.canonicalURL.isEmpty == false ? resolvedIdentity!.canonicalURL : trimmedURL
            let targetProvider: String? = if saveAsReference {
                nil
            } else if let resolved = resolvedIdentity?.provider, !resolved.isEmpty {
                resolved
            } else if !trimmedProvider.isEmpty && trimmedProvider != "reference" {
                trimmedProvider
            } else {
                nil
            }
            let targetWorkflow: RepositorySaveInput.TaskWorkflow? = if workflow == .sharedBranch {
                .sharedBranch
            } else if isEditing {
                .isolated
            } else {
                nil
            }
            return RepositorySaveInput(
                url: targetURL,
                provider: targetProvider,
                name: trimmedName.isEmpty ? nil : trimmedName,
                aliases: RepositoriesPresentation.parseAliases(aliases),
                purpose: trimmedPurpose.isEmpty ? nil : trimmedPurpose,
                taskWorkflow: targetWorkflow,
                saveMode: saveAsReference ? .reference : nil
            )
        }
    }

    static func verificationBadge(for entry: RepositoryCatalogEntry) -> VerificationBadge? {
        let status = entry.verificationStatus?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch status {
        case "verified":
            return .verified
        case "unverified":
            return .unverified
        case "reference":
            return .reference
        default:
            if entry.provider == "reference" {
                return .reference
            }
            if entry.verifiedAt != nil {
                return .verified
            }
            return nil
        }
    }

    static func providerLabel(for entry: RepositoryCatalogEntry, providers: [RepositoryProvider] = []) -> String {
        if let matched = providers.first(where: { $0.id == entry.provider }), !matched.name.isEmpty {
            return matched.name
        }
        if let providerName = entry.providerName?.trimmingCharacters(in: .whitespacesAndNewlines), !providerName.isEmpty {
            return providerName
        }
        return builtinProviderLabel(entry.provider)
    }

    static func builtinProviderLabel(_ provider: String) -> String {
        switch provider.lowercased() {
        case "github": "GitHub"
        case "gitlab": "GitLab"
        case "reference": String(localized: "Reference [Settings Repositories]")
        default: provider.isEmpty ? String(localized: "Repository [Settings Repositories]") : provider
        }
    }

    static func subtitleAddress(for entry: RepositoryCatalogEntry) -> String {
        let canonical = entry.canonicalURL.trimmingCharacters(in: .whitespacesAndNewlines)
        return canonical.isEmpty ? entry.path : canonical
    }

    static func aliasesSummary(for entry: RepositoryCatalogEntry) -> String? {
        guard let aliases = entry.aliases else { return nil }
        let cleaned = aliases
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !cleaned.isEmpty else { return nil }
        return cleaned.joined(separator: ", ")
    }

    static func parseAliases(_ raw: String) -> [String]? {
        let separators = CharacterSet(charactersIn: ",\u{FF0C}\n")
        var seen: Set<String> = []
        var result: [String] = []
        for token in raw.components(separatedBy: separators) {
            let trimmed = token.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, seen.insert(trimmed).inserted else { continue }
            result.append(trimmed)
        }
        return result.isEmpty ? nil : result
    }

    static func workflowSummary(for entry: RepositoryCatalogEntry) -> String? {
        guard let raw = entry.taskWorkflow?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else {
            return nil
        }
        if raw == RepositorySaveInput.TaskWorkflow.sharedBranch.rawValue {
            return WorkflowChoice.sharedBranch.title
        }
        return nil
    }

    static func providerOptions(
        providers: [RepositoryProvider],
        editingEntry: RepositoryCatalogEntry?
    ) -> [ProviderOption] {
        var options: [ProviderOption] = [
            ProviderOption(id: "", title: String(localized: "Detect Automatically [Settings Repositories]"), available: true),
            ProviderOption(id: "github", title: "GitHub", available: true),
            ProviderOption(id: "gitlab", title: "GitLab", available: true),
        ]
        var seen: Set<String> = ["", "github", "gitlab"]
        for provider in providers where !provider.builtin {
            guard seen.insert(provider.id).inserted else { continue }
            let available = provider.state == "available"
            let title = available
                ? provider.name
                : String(localized: "\(provider.name) (Unavailable) [Settings Repositories]")
            options.append(ProviderOption(id: provider.id, title: title, available: available))
        }
        if let entry = editingEntry, entry.provider != "reference", !entry.provider.isEmpty, seen.insert(entry.provider).inserted {
            let title = providerLabel(for: entry, providers: providers)
            options.append(ProviderOption(id: entry.provider, title: title, available: true))
        }
        return options
    }

    static func customProviders(from providers: [RepositoryProvider]) -> [RepositoryProvider] {
        providers.filter { !$0.builtin }
    }
}

/// Full native iOS/iPadOS Settings › Repositories management screen backed by `RepositoriesModel`.
struct RepositoriesCatalogPage: View {
    @Environment(AppModel.self) private var appModel
    @State private var model = RepositoriesModel()
    @State private var providers: [RepositoryProvider] = []
    @State private var customProviders: [RepositoryProvider] = []
    @State private var showAddSheet = false
    @State private var editingEntry: RepositoryCatalogEntry?
    @State private var removedBanner: RepositoriesPresentation.RemovedRepositoryBanner?
    @State private var isRestoring = false
    @State private var bannerError: String?

    var body: some View {
        SettingsForm {
            if let banner = removedBanner {
                Section {
                    NoticeBanner(
                        text: banner.message,
                        tone: .neutral,
                        symbol: Theme.Icon.undo,
                        dismiss: isRestoring ? nil : {
                            removedBanner = nil
                            bannerError = nil
                        }
                    ) {
                        Button {
                            Haptics.tap()
                            Task { await restoreRemoved(banner) }
                        } label: {
                            if isRestoring {
                                RowProgress()
                            } else {
                                Text("Undo")
                                    .buttonLabelLine()
                            }
                        }
                        .disabled(isRestoring || model.isSaving)
                        .accessibilityIdentifier("settings-repositories-restore-undo")
                    }
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .accessibilityIdentifier("settings-repositories-restore-banner")
                }
            }

            if let bannerError {
                Section {
                    LoadProblem(text: bannerError)
                }
            }

            if let error = model.loadError {
                if model.repositories == nil {
                    Section {
                        EmptyStateView(
                            symbol: Theme.Icon.gitRepository,
                            title: String(localized: "Couldn't Load Repositories"),
                            message: error,
                            action: (String(localized: "Try Again"), { Task { await reloadAll() } })
                        )
                    }
                } else {
                    Section {
                        NoticeBanner(text: error, tone: .danger) {
                            Button {
                                Haptics.tap()
                                Task { await reloadAll() }
                            } label: {
                                Text("Try Again").buttonLabelLine()
                            }
                        }
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                    }
                }
            }

            if let repositories = model.repositories {
                if repositories.isEmpty && model.loadError == nil {
                    Section {
                        EmptyStateView(
                            symbol: Theme.Icon.gitRepository,
                            title: String(localized: "No Repositories Yet"),
                            message: String(localized: "Save repository addresses and aliases so this assistant and your Agents can reference them on demand. [Settings Repositories]"),
                            action: (String(localized: "Add Repository [Settings Repositories]"), {
                                Haptics.tap()
                                showAddSheet = true
                            })
                        )
                    }
                } else if !repositories.isEmpty {
                    Section {
                        ForEach(repositories) { repository in
                            Button {
                                Haptics.tap()
                                editingEntry = repository
                            } label: {
                                RepositoryCatalogRow(repository: repository, providers: providers)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("settings-repository-row-\(repository.id)")
                        }
                    } header: {
                        SettingsHeading(String(localized: "Saved Repositories [Settings Repositories]"))
                    } footer: {
                        Text("References for this assistant only. Saving a repository does not grant access or identify a checkout. [Settings Repositories]")
                    }
                }
            } else if model.isLoading {
                Section {
                    HStack(spacing: Theme.Space.s) {
                        RowProgress()
                        Text("Loading…")
                            .font(Theme.Font.secondary)
                            .foregroundStyle(.secondary)
                    }
                }
            }

            if !customProviders.isEmpty {
                Section {
                    ForEach(customProviders) { source in
                        RepositorySourceRow(source: source)
                    }
                } header: {
                    SettingsHeading(String(localized: "Additional Sources [Settings Repositories]"))
                } footer: {
                    Text("Custom code-host sources connected through your extensions or computers. [Settings Repositories]")
                }
            }
        }
        .accessibilityIdentifier("settings-repositories")
        .themedPage()
        .detailTitle(String(localized: "Repositories"))
        .pageToolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    Haptics.tap()
                    showAddSheet = true
                } label: {
                    ToolbarIcon(Theme.Icon.add)
                }
                .tint(.primary)
                .disabled(model.isSaving)
                .accessibilityLabel(String(localized: "Add Repository [Settings Repositories]"))
                .accessibilityIdentifier("settings-repositories-add")
            }
        }
        .task { await reloadAll() }
        .onChange(of: appModel.assistantSettingsRevision) {
            Task { await reloadAll() }
        }
        .refreshable { await reloadAll() }
        .sheet(isPresented: $showAddSheet) {
            RepositoryEditorSheet(
                model: model,
                providers: providers,
                editingEntry: nil,
                onSaved: { _ in
                    removedBanner = nil
                    bannerError = nil
                    Haptics.success()
                },
                onRemoved: { _, _ in }
            )
        }
        .sheet(item: $editingEntry) { entry in
            RepositoryEditorSheet(
                model: model,
                providers: providers,
                editingEntry: entry,
                onSaved: { _ in
                    removedBanner = nil
                    bannerError = nil
                    Haptics.success()
                },
                onRemoved: { removedEntry, receipt in
                    bannerError = nil
                    removedBanner = RepositoriesPresentation.RemovedRepositoryBanner(
                        id: removedEntry.id,
                        title: removedEntry.title,
                        receipt: receipt
                    )
                    Haptics.success()
                }
            )
        }
    }

    private func reloadAll() async {
        await model.load()
        if let loadedProviders = try? await model.loadProviders() {
            providers = loadedProviders
            customProviders = RepositoriesPresentation.customProviders(from: loadedProviders)
        }
    }

    private func restoreRemoved(_ banner: RepositoriesPresentation.RemovedRepositoryBanner) async {
        guard !isRestoring else { return }
        isRestoring = true
        bannerError = nil
        defer { isRestoring = false }
        do {
            _ = try await model.restore(id: banner.id, removal: banner.receipt)
            removedBanner = nil
            Haptics.success()
            appModel.toast = Toast(String(localized: "Repository restored [Settings Repositories]"), style: .success)
        } catch {
            bannerError = error.shown ?? error.localizedDescription
            Haptics.error()
        }
    }
}

private struct RepositoryCatalogRow: View {
    let repository: RepositoryCatalogEntry
    let providers: [RepositoryProvider]

    var body: some View {
        let badge = RepositoriesPresentation.verificationBadge(for: repository)
        let providerTitle = RepositoriesPresentation.providerLabel(for: repository, providers: providers)
        let address = RepositoriesPresentation.subtitleAddress(for: repository)
        let aliases = RepositoriesPresentation.aliasesSummary(for: repository)
        let workflow = RepositoriesPresentation.workflowSummary(for: repository)

        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                Text(repository.title)
                    .font(Theme.Font.bodyStrong)
                    .foregroundStyle(.primary)
                    .lineLimit(2)
                Spacer(minLength: Theme.Space.s)
                if let badge {
                    verificationChip(badge)
                }
            }

            Text(address)
                .font(Theme.Font.code)
                .foregroundStyle(.secondary)
                .lineLimit(2)

            HStack(spacing: Theme.Space.xs) {
                Chip(text: providerTitle, look: .outline, compact: true)
                if let workflow {
                    Chip(text: workflow, look: .neutral, compact: true)
                }
            }

            if let aliases {
                Text("Aliases: \(aliases) [Settings Repositories]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }

            if let purpose = repository.purpose?.trimmingCharacters(in: .whitespacesAndNewlines), !purpose.isEmpty {
                Text(purpose)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .lineLimit(3)
            }
        }
        .padding(.vertical, Theme.Space.xxs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(.rect)
    }

    @ViewBuilder private func verificationChip(_ badge: RepositoriesPresentation.VerificationBadge) -> some View {
        switch badge {
        case .verified:
            Chip(
                text: badge.title,
                symbol: badge.symbol,
                look: .tint(Theme.positive),
                compact: true
            )
        case .unverified:
            Chip(
                text: badge.title,
                symbol: badge.symbol,
                look: .tint(Theme.softTint(Theme.caution), text: Theme.cautionText),
                compact: true
            )
        case .reference:
            Chip(
                text: badge.title,
                symbol: badge.symbol,
                look: .neutral,
                compact: true
            )
        }
    }
}

private struct RepositorySourceRow: View {
    let source: RepositoryProvider

    var body: some View {
        let available = source.state == "available"
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            HStack(spacing: Theme.Space.s) {
                Text(source.name)
                    .font(Theme.Font.body)
                    .lineLimit(1)
                Spacer(minLength: Theme.Space.s)
                Chip(
                    text: available
                        ? String(localized: "Available [Settings Repositories]")
                        : String(localized: "Unavailable [Settings Repositories]"),
                    look: available
                        ? .tint(Theme.positive)
                        : .tint(Theme.softTint(Theme.caution), text: Theme.cautionText),
                    compact: true
                )
            }
            if let hosts = source.hosts, !hosts.isEmpty {
                Text(hosts.joined(separator: ", "))
                    .font(Theme.Font.code)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, Theme.Space.xxs)
    }
}

private struct RepositoryEditorSheet: View {
    @Environment(\.dismiss) private var dismiss

    let model: RepositoriesModel
    let providerOptions: [RepositoriesPresentation.ProviderOption]
    let editingEntry: RepositoryCatalogEntry?
    let onSaved: (RepositoryCatalogEntry) -> Void
    let onRemoved: (RepositoryCatalogEntry, RepositoryRemovalReceipt) -> Void

    @State private var draft: RepositoriesPresentation.RepositoryDraft
    @State private var preview: RepositoryPreview?
    @State private var isPreviewing = false
    @State private var isSaving = false
    @State private var isRemoving = false
    @State private var confirmRemove = false
    @State private var errorMessage: String?

    init(
        model: RepositoriesModel,
        providers: [RepositoryProvider],
        editingEntry: RepositoryCatalogEntry?,
        onSaved: @escaping (RepositoryCatalogEntry) -> Void,
        onRemoved: @escaping (RepositoryCatalogEntry, RepositoryRemovalReceipt) -> Void
    ) {
        self.model = model
        self.providerOptions = RepositoriesPresentation.providerOptions(providers: providers, editingEntry: editingEntry)
        self.editingEntry = editingEntry
        self.onSaved = onSaved
        self.onRemoved = onRemoved
        _draft = State(initialValue: editingEntry.map(RepositoriesPresentation.RepositoryDraft.init) ?? .empty)
    }

    private var isBusy: Bool { isPreviewing || isSaving || isRemoving || model.isSaving }

    var body: some View {
        NavigationStack {
            SettingsForm {
                Section {
                    TextField(
                        String(localized: "Repository URL or path [Settings Repositories]"),
                        text: $draft.url
                    )
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
                    .disabled(isBusy)
                    .accessibilityIdentifier("repository-editor-url")
                    .onChange(of: draft.url) {
                        preview = nil
                        errorMessage = nil
                    }

                    if !draft.saveAsReference {
                        Picker(String(localized: "Provider [Settings Repositories]"), selection: $draft.provider) {
                            ForEach(providerOptions) { option in
                                Text(option.title).tag(option.id)
                            }
                        }
                        .disabled(isBusy)
                        .accessibilityIdentifier("repository-editor-provider")
                        .onChange(of: draft.provider) {
                            preview = nil
                            errorMessage = nil
                        }
                    }

                    if model.supportsReferences {
                        Toggle(
                            String(localized: "Save as unverified reference [Settings Repositories]"),
                            isOn: $draft.saveAsReference
                        )
                        .disabled(isBusy)
                        .accessibilityIdentifier("repository-editor-reference-toggle")
                        .onChange(of: draft.saveAsReference) {
                            preview = nil
                            errorMessage = nil
                        }
                    }

                    Button {
                        Haptics.tap()
                        Task { await runPreview() }
                    } label: {
                        HStack(spacing: Theme.Space.s) {
                            if isPreviewing {
                                RowProgress()
                            } else {
                                ThemedIcon(Theme.Icon.view)
                            }
                            Text("Preview Identity [Settings Repositories]")
                                .buttonLabelLine()
                        }
                    }
                    .disabled(!draft.canSubmit || isBusy)
                    .accessibilityIdentifier("repository-editor-preview-button")
                } header: {
                    SettingsHeading(String(localized: "Repository Address [Settings Repositories]"))
                } footer: {
                    Text("Use an HTTPS or Git SSH repository address without credentials. Preview resolves the canonical identity before saving. [Settings Repositories]")
                }

                if let preview {
                    Section {
                        RepositoryPreviewCard(preview: preview)
                    } header: {
                        SettingsHeading(String(localized: "Resolved Identity [Settings Repositories]"))
                    }
                }

                Section {
                    TextField(
                        String(localized: "Display name (optional) [Settings Repositories]"),
                        text: $draft.name
                    )
                    .disabled(isBusy)
                    .accessibilityIdentifier("repository-editor-name")

                    TextField(
                        String(localized: "Aliases, comma-separated (optional) [Settings Repositories]"),
                        text: $draft.aliases
                    )
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .disabled(isBusy)
                    .accessibilityIdentifier("repository-editor-aliases")

                    TextField(
                        String(localized: "Purpose (optional) [Settings Repositories]"),
                        text: $draft.purpose,
                        axis: .vertical
                    )
                    .lineLimit(2...4)
                    .disabled(isBusy)
                    .accessibilityIdentifier("repository-editor-purpose")
                } header: {
                    SettingsHeading(String(localized: "Details [Settings Repositories]"))
                }

                Section {
                    Picker(String(localized: "Task Follow-Up [Settings Repositories]"), selection: $draft.workflow) {
                        ForEach(RepositoriesPresentation.WorkflowChoice.allCases) { choice in
                            Text(choice.title).tag(choice)
                        }
                    }
                    .disabled(isBusy)
                    .accessibilityIdentifier("repository-editor-workflow")
                } header: {
                    SettingsHeading(String(localized: "Task Workflow [Settings Repositories]"))
                } footer: {
                    Text(draft.workflow.detail)
                }

                if let errorMessage, !errorMessage.isEmpty {
                    Section {
                        LoadProblem(text: errorMessage)
                    }
                    .accessibilityIdentifier("repository-editor-error")
                }

                if let entry = editingEntry {
                    Section {
                        Button(role: .destructive) {
                            Haptics.tap()
                            confirmRemove = true
                        } label: {
                            HStack(spacing: Theme.Space.s) {
                                if isRemoving {
                                    RowProgress()
                                } else {
                                    ThemedIcon(Theme.Icon.delete)
                                }
                                Text("Remove Repository [Settings Repositories]")
                                    .buttonLabelLine()
                            }
                        }
                        .disabled(isBusy)
                        .accessibilityIdentifier("repository-editor-remove")
                    } footer: {
                        Text("Removes the saved reference from this assistant only. The remote repository is untouched. [Settings Repositories]")
                    }
                    .accessibleConfirmationDialog(
                        String(localized: "Remove Repository? [Settings Repositories]"),
                        isPresented: $confirmRemove,
                        titleVisibility: .visible,
                        hasCancel: true
                    ) {
                        Button(String(localized: "Remove [Settings Repositories]"), role: .destructive) {
                            Task { await remove(entry) }
                        }
                    } message: {
                        Text("This removes \(entry.title) from saved repositories. You can undo immediately afterward. [Settings Repositories]")
                    }
                }
            }
            .themedGroupedPage()
            .navigationTitle(
                draft.isEditing
                    ? String(localized: "Edit Repository [Settings Repositories]")
                    : String(localized: "Add Repository [Settings Repositories]")
            )
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                SheetClose(id: "repository-editor-close", disabled: isBusy) { dismiss() }
                SheetConfirm(
                    id: "repository-editor-save",
                    name: String(localized: "Save"),
                    disabled: !draft.canSubmit || isBusy,
                    busy: isSaving
                ) {
                    Task { await save() }
                }
            }
        }
        .accessibilityIdentifier("repository-editor-sheet")
    }

    private func runPreview() async {
        guard draft.canSubmit, !isBusy else { return }
        isPreviewing = true
        errorMessage = nil
        defer { isPreviewing = false }
        do {
            let result = try await model.preview(draft.makePreviewInput())
            preview = result
            if draft.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
               let suggestedName = result.name?.trimmingCharacters(in: .whitespacesAndNewlines),
               !suggestedName.isEmpty {
                draft.name = suggestedName
            }
            Haptics.selection()
        } catch {
            preview = nil
            errorMessage = error.shown ?? error.localizedDescription
            Haptics.error()
        }
    }

    private func save() async {
        guard draft.canSubmit, !isBusy else { return }
        isSaving = true
        errorMessage = nil
        defer { isSaving = false }
        do {
            let input = draft.makeSaveInput(resolvedIdentity: preview?.identity)
            let saved: RepositoryCatalogEntry
            if let id = editingEntry?.id {
                saved = try await model.update(id: id, input: input)
            } else {
                saved = try await model.create(input)
            }
            onSaved(saved)
            dismiss()
        } catch {
            errorMessage = error.shown ?? error.localizedDescription
            Haptics.error()
        }
    }

    private func remove(_ entry: RepositoryCatalogEntry) async {
        guard !isBusy else { return }
        isRemoving = true
        errorMessage = nil
        defer { isRemoving = false }
        do {
            let receipt = try await model.remove(id: entry.id)
            onRemoved(entry, receipt)
            dismiss()
        } catch {
            errorMessage = error.shown ?? error.localizedDescription
            Haptics.error()
        }
    }
}

private struct RepositoryPreviewCard: View {
    let preview: RepositoryPreview

    var body: some View {
        let providerTitle = preview.providerName?.isEmpty == false
            ? preview.providerName!
            : RepositoriesPresentation.builtinProviderLabel(preview.identity.provider)

        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.success)
                    .foregroundStyle(Theme.positive)
                Text(preview.name?.isEmpty == false ? preview.name! : preview.identity.path)
                    .font(Theme.Font.bodyStrong)
                Spacer(minLength: Theme.Space.s)
                Chip(text: providerTitle, look: .outline, compact: true)
            }

            if !preview.identity.path.isEmpty {
                Text(preview.identity.path)
                    .font(Theme.Font.code)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }

            Text(preview.identity.canonicalURL)
                .font(Theme.Font.code)
                .foregroundStyle(.secondary)
                .lineLimit(3)
        }
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityIdentifier("repository-editor-preview-card")
    }
}
#endif
