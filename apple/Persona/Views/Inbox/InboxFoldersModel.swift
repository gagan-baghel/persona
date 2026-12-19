import Foundation
import Observation
import PersonaWire

/// Precomputed folder bar state derived outside SwiftUI `body` from `PersonaWire.InboxFolders`.
nonisolated struct InboxFolderBarSnapshot: Equatable, Sendable {
    let folder: String
    let crumbs: [FolderCrumb]
    let children: [FolderNode]
    let unfiled: UnfiledSummary

    var isUnfiled: Bool { folder == InboxFolders.unfiledFilter }
    var showsChildrenStrip: Bool { !children.isEmpty || (folder.isEmpty && unfiled.count > 0) }

    static func compute(fields: [InboxFolderItemFields], folder: String, locale: Locale = .current) -> Self {
        let unfiled = folder == InboxFolders.unfiledFilter
        return Self(
            folder: folder,
            crumbs: InboxFolders.folderCrumbs(folder),
            children: unfiled ? [] : InboxFolders.childFolders(items: fields, parent: folder, locale: locale),
            unfiled: InboxFolders.unfiledCount(items: fields)
        )
    }

    static func compute(items: [InboxItem], folder: String, locale: Locale = .current) -> Self {
        compute(fields: items.map(\.folderFields), folder: folder, locale: locale)
    }
}

/// Isolated Inbox Folders state and network coordinator (kept outside `AppModel.swift`).
/// Loads and updates folder settings on the active/default manager, routes item moves to each item's
/// owning manager, reconciles moved items directly from the hub response, and degrades cleanly on
/// older hubs that answer 404 or 405.
@MainActor @Observable
final class InboxFoldersStore {
    struct Deps {
        var api: () -> APIClient?
        /// Active assistant manager ID on multi-manager hubs; nil reaches the default manager.
        var manager: () -> String?
        /// Resolves the manager header for an item's own writes (`AppModel.itemManager`).
        var itemManager: (String?) -> String?
        /// Reconciles an updated `InboxItem` into the Inbox list store.
        var putItem: (InboxItem, String?) -> Void
        var toast: (Toast) -> Void
        var sources: InboxFolderRequest.Sources?
        /// Scope identity (hub + active manager) so switching hubs or assistants resets cached folder state.
        var currentScope: () -> String

        init(api: @escaping () -> APIClient?,
             manager: @escaping () -> String? = { nil },
             itemManager: @escaping (String?) -> String? = { $0 },
             putItem: @escaping (InboxItem, String?) -> Void = { _, _ in },
             toast: @escaping (Toast) -> Void = { _ in },
             sources: InboxFolderRequest.Sources? = .all,
             currentScope: @escaping () -> String = { "" }) {
            self.api = api
            self.manager = manager
            self.itemManager = itemManager
            self.putItem = putItem
            self.toast = toast
            self.sources = sources
            self.currentScope = currentScope
        }

        static var live: Deps {
            Deps(
                api: { AppModel.shared.api },
                manager: { AppModel.shared.namedAssistantManager?.id },
                itemManager: { AppModel.shared.itemManager($0) },
                putItem: { InboxStore.shared.put($0, manager: $1) },
                toast: { AppModel.shared.toast = $0 },
                sources: .all,
                currentScope: {
                    let hubID = AppModel.shared.hub?.id ?? ""
                    let managerID = AppModel.shared.namedAssistantManager?.id ?? ""
                    return hubID + "\u{0}" + managerID
                }
            )
        }
    }

    static let shared = InboxFoldersStore()

    private(set) var state: InboxFolderState? = nil
    /// False after an older hub answers 404 or 405: disables folder controls cleanly without error banners.
    private(set) var supported = true
    private(set) var loaded = false
    private(set) var loading = false
    /// Transient load failure text for the explicit Folders settings sheet; never shown as a banner on the Inbox list.
    private(set) var loadError: String? = nil

    @ObservationIgnored private let deps: Deps
    @ObservationIgnored private var activeScope: String? = nil
    @ObservationIgnored private var epoch: UInt64 = 0

    init(deps: Deps = .live) {
        self.deps = deps
    }

    var enabled: Bool { supported && state?.enabled == true }
    var rules: String { state?.rules ?? "" }
    var folders: [InboxFolder] { state?.folders ?? [] }

    /// Whether the folder bar and row badges show: hub supports folders, and either automatic filing is on or an item is filed.
    func isVisible(hasFiledItems: Bool) -> Bool {
        supported && (enabled || hasFiledItems)
    }

    /// When folder browsing is hidden, an older stored folder filter does not hide items the user cannot navigate out of.
    func effectiveFolder(_ stored: String, hasFiledItems: Bool) -> String {
        isVisible(hasFiledItems: hasFiledItems) ? stored : ""
    }

    nonisolated static func isUnsupportedHub(_ error: Error) -> Bool {
        guard let apiError = error as? APIError else { return false }
        return apiError.status == 404 || apiError.status == 405
    }

    func syncScope() {
        let next = deps.currentScope()
        if activeScope == nil {
            activeScope = next
            return
        }
        guard next != activeScope else { return }
        activeScope = next
        resetState()
    }

    func reset() {
        activeScope = deps.currentScope()
        resetState()
    }

    private func resetState() {
        epoch &+= 1
        state = nil
        supported = true
        loaded = false
        loading = false
        loadError = nil
    }

    /// Loads folder settings from the hub. 404/405 disables folder controls without error; transient errors retry later.
    func load(force: Bool = false) async {
        syncScope()
        if !force && (loaded || loading) { return }
        guard let api = deps.api() else { return }
        let requestEpoch = epoch
        let target = api.manager(deps.manager())
        loading = true
        loadError = nil
        defer { if requestEpoch == epoch { loading = false } }
        do {
            let fresh = try await target.inboxFolders(sources: deps.sources)
            guard requestEpoch == epoch else { return }
            state = fresh
            supported = true
            loaded = true
            loadError = nil
        } catch {
            guard requestEpoch == epoch, !error.isCancellation else { return }
            if Self.isUnsupportedHub(error) {
                supported = false
                loaded = true
                state = InboxFolderState(enabled: false, rules: "", folders: [])
                loadError = nil
            } else {
                loaded = false
                loadError = String(localized: "Couldn't load folder settings: \(InboxPolicy.said(error))")
            }
        }
    }

    /// Saves automatic filing and/or folder rules on the active/default manager.
    @discardableResult
    func updateSettings(enabled: Bool, rules: String) async -> Bool {
        syncScope()
        guard let api = deps.api() else { return false }
        let requestEpoch = epoch
        let target = api.manager(deps.manager())
        do {
            let fresh = try await target.updateInboxFolders(
                InboxFolderSettingsPatch(enabled: enabled, rules: rules),
                sources: deps.sources
            )
            guard requestEpoch == epoch else { return false }
            state = fresh
            supported = true
            loaded = true
            loadError = nil
            deps.toast(Toast(String(localized: "Folder settings saved"), style: .success))
            return true
        } catch {
            guard requestEpoch == epoch, !error.isCancellation else { return false }
            if Self.isUnsupportedHub(error) {
                supported = false
                loaded = true
                state = InboxFolderState(enabled: false, rules: "", folders: [])
            }
            deps.toast(Toast(String(localized: "Couldn't save folder settings: \(InboxPolicy.said(error))"), style: .error))
            return false
        }
    }

    /// Moves an item to a folder path, manual Unfiled (`.unfiled`), or hands it back to AI (`.letAIDecide`).
    /// Routes the write to the item's manager and reconciles the row directly from the hub's response.
    @discardableResult
    func move(_ item: InboxItem, to target: InboxFolderMove) async -> InboxItem? {
        syncScope()
        guard let api = deps.api() else { return nil }
        let requestEpoch = epoch
        let routed = api.manager(deps.itemManager(item.manager))
        do {
            var fresh = try await routed.moveInboxItem(item.id, to: target)
            guard requestEpoch == epoch else { return nil }
            if fresh.manager == nil { fresh.manager = item.manager }
            deps.putItem(fresh, item.manager)
            deps.toast(Toast(Self.moveMessage(target: target, updated: fresh), style: .success))
            return fresh
        } catch {
            guard requestEpoch == epoch, !error.isCancellation else { return nil }
            if Self.isUnsupportedHub(error) {
                supported = false
                loaded = true
                state = InboxFolderState(enabled: false, rules: "", folders: [])
            }
            deps.toast(Toast(String(localized: "Couldn't move item: \(InboxPolicy.said(error))"), style: .error))
            return nil
        }
    }

    nonisolated static func moveMessage(target: InboxFolderMove, updated: InboxItem) -> String {
        switch target {
        case .path(let raw):
            let resolved = (updated.folder?.isEmpty == false ? updated.folder : nil) ?? InboxFolders.normalizeFolder(raw)
            return String(localized: "Moved to \(resolved)")
        case .unfiled:
            return String(localized: "Taken out of its folder")
        case .letAIDecide:
            return String(localized: "AI will file it")
        }
    }
}

/// Load -> edit -> save model for the Move-to-Folder picker sheet.
@MainActor @Observable
final class InboxMoveFolderModel {
    let item: InboxItem
    var pathInput: String
    private(set) var busy = false
    private(set) var filteredSuggestions: [String] = []
    @ObservationIgnored private let knownSuggestions: [String]
    @ObservationIgnored private let store: InboxFoldersStore

    init(item: InboxItem, knownFolders: [String], store: InboxFoldersStore = .shared) {
        self.item = item
        self.pathInput = item.folder ?? ""
        self.knownSuggestions = knownFolders
        self.store = store
    }

    var normalizedPath: String { InboxFolders.normalizeFolder(pathInput) }

    var hasRawInput: Bool { !pathInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    var canMoveToPath: Bool { !busy && !normalizedPath.isEmpty }

    /// Matches Web: disabled when the item is already untouched by user/model with no folder.
    var canLetAIDecide: Bool { !busy && (item.folderBy != nil || !(item.folder ?? "").isEmpty) }

    /// Matches Web: disabled when the item is already explicitly filed as manual Unfiled.
    var canMarkUnfiled: Bool { !busy && !(item.folderBy == .user && (item.folder ?? "").isEmpty) }

    func refreshSuggestions(locale: Locale = .current) {
        let normalized = normalizedPath
        let merged = Self.mergedSuggestions(known: knownSuggestions, hubFolders: store.folders, locale: locale)
        filteredSuggestions = Array(
            merged.filter { folder in
                folder != normalized && (normalized.isEmpty || folder.localizedCaseInsensitiveContains(normalized))
            }.prefix(8)
        )
    }

    nonisolated static func mergedSuggestions(known: [String], hubFolders: [InboxFolder], locale: Locale = .current) -> [String] {
        var seen: Set<[UInt8]> = []
        var paths: [String] = []
        for path in known {
            if !path.isEmpty, seen.insert(Array(path.utf8)).inserted {
                paths.append(path)
            }
        }
        for folder in hubFolders {
            for crumb in InboxFolders.folderCrumbs(folder.path) where seen.insert(Array(crumb.path.utf8)).inserted {
                paths.append(crumb.path)
            }
        }
        return paths.sorted { $0.compare($1, locale: locale) == .orderedAscending }
    }

    @discardableResult
    func moveToTypedPath() async -> Bool {
        let path = normalizedPath
        guard !busy, !path.isEmpty else { return false }
        return await performMove(.path(path))
    }

    @discardableResult
    func moveToUnfiled() async -> Bool {
        guard canMarkUnfiled else { return false }
        return await performMove(.unfiled)
    }

    @discardableResult
    func letAIDecide() async -> Bool {
        guard canLetAIDecide else { return false }
        return await performMove(.letAIDecide)
    }

    private func performMove(_ target: InboxFolderMove) async -> Bool {
        busy = true
        defer { busy = false }
        return await store.move(item, to: target) != nil
    }
}

/// Load -> edit -> save model for the Inbox Folders settings sheet.
@MainActor @Observable
final class InboxFolderSettingsModel {
    var enabled = false
    var rules = ""
    private(set) var loaded = false
    private(set) var busy = false
    private(set) var error: String? = nil
    @ObservationIgnored private let store: InboxFoldersStore

    init(store: InboxFoldersStore = .shared) {
        self.store = store
    }

    var canSave: Bool { loaded && !busy && store.supported }

    func load(force: Bool = false) async {
        error = nil
        if force || !store.loaded {
            await store.load(force: force)
        }
        if let current = store.state {
            enabled = current.enabled
            rules = current.rules
            loaded = true
            error = nil
        } else {
            loaded = false
            error = store.loadError
        }
    }

    @discardableResult
    func save() async -> Bool {
        guard canSave else { return false }
        busy = true
        defer { busy = false }
        return await store.updateSettings(enabled: enabled, rules: rules)
    }
}
