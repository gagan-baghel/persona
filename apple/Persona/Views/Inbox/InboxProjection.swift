import Foundation
import PersonaWire

/// One filtered inbox snapshot. Its rows retain the hub's order; only Done has a separate display order.
@MainActor
final class InboxProjection {
    nonisolated struct Filter: Equatable {
        var source = ""
        var kind = ""
        var query = ""
        /// Active folder filter: "" for All folders, `InboxFolders.unfiledFilter` for Unfiled, or a folder path.
        var folder = ""
        /// The current assistant, on a hub with several (`AppModel.assistantScope`): only its items are in the snapshot,
        /// its source chips included.
        var scope: AssistantScope?
        // Searching and the Moments @Me alias use the current localization, not a cached language's result.
        var localeIdentifier = Locale.current.identifier
        var mentionLabel = String(localized: "@Me")

        static let sourceLabelPrefix = "label:"

        var sourceLabel: String? {
            source.hasPrefix(Self.sourceLabelPrefix) ? String(source.dropFirst(Self.sourceLabelPrefix.count)) : nil
        }

        func matchesWithoutFolder(_ item: InboxItem) -> Bool {
            if let sourceLabel {
                if item.sourceLabel != sourceLabel { return false }
            } else if !source.isEmpty && item.account != source && item.source != source {
                return false
            }
            if !kind.isEmpty && !(item.kind == kind || kind == "group" && item.kind == "bot" || kind == "mention" && (item.kind == "doc" || item.kind == "moment" && item.kindLabel == mentionLabel)) { return false }
            if query.isEmpty { return true }
            return item.title.localizedCaseInsensitiveContains(query)
                || (item.where ?? "").localizedCaseInsensitiveContains(query)
                || (item.sender ?? "").localizedCaseInsensitiveContains(query)
                || item.preview.localizedCaseInsensitiveContains(query)
                || (item.summary ?? "").localizedCaseInsensitiveContains(query)
        }

        func matches(_ item: InboxItem) -> Bool {
            matchesWithoutFolder(item) && InboxFolders.inFolderFilter(folder: item.folder, filter: folder)
        }
    }

    nonisolated struct Source: Identifiable, Equatable, Sendable {
        let id: String
        let name: String
    }

    let openItems: [InboxItem]
    let byTier: [InboxItem.Tier: [InboxItem]]
    let doneItems: [InboxItem]
    let connectorSources: [Source]
    let hasAnyFiledItem: Bool
    /// Precomputed folder navigation bar state (over rows matching the non-folder filters).
    let folderBar: InboxFolderBarSnapshot
    private let scopedFolderFields: [InboxFolderItemFields]
    private let localeIdentifier: String
    /// Known folder paths across all scoped items, computed lazily for the Move-to-Folder picker.
    private(set) lazy var knownFolders: [String] = InboxFolders.knownFolders(
        items: scopedFolderFields,
        locale: Locale(identifier: localeIdentifier)
    )
    let labelSources: [Source]
    // Closed Done sections never sort. Expanding, closing and expanding again reuse this snapshot's order.
    private(set) lazy var sortedDoneItems = doneItems.sorted {
        ($0.doneAt ?? .distantPast) > ($1.doneAt ?? .distantPast)
    }

    init(items: [InboxItem], filter: Filter) {
        var open: [InboxItem] = []
        var tiers: [InboxItem.Tier: [InboxItem]] = [:]
        var done: [InboxItem] = []
        var sources: [Source] = []
        var labels: [Source] = []
        var seen = Set<String>()
        var anyFiled = false
        var allFields: [InboxFolderItemFields] = []
        var barFields: [InboxFolderItemFields] = []
        var seenLabels = Set<String>()
        for item in items where filter.scope.has(item.manager) {
            // Source chips include archived and currently filtered-out items, first occurrence wins.
            if item.connector != nil && seen.insert(item.account).inserted {
                sources.append(Source(id: item.account, name: item.accountName))
            }
            if let label = item.sourceLabel, let name = item.displaySourceLabel, seenLabels.insert(label).inserted {
                labels.append(Source(id: Filter.sourceLabelPrefix + label, name: name))
            }
            let fields = item.folderFields
            allFields.append(fields)
            if !anyFiled, let path = fields.folder, !path.isEmpty {
                anyFiled = true
            }
            guard filter.matchesWithoutFolder(item) else { continue }
            barFields.append(fields)
            guard InboxFolders.inFolderFilter(folder: item.folder, filter: filter.folder) else { continue }
            if item.isDone {
                done.append(item)
            } else {
                open.append(item)
                tiers[item.triage, default: []].append(item)
            }
        }
        openItems = open
        byTier = tiers
        doneItems = done
        connectorSources = sources
        hasAnyFiledItem = anyFiled
        scopedFolderFields = allFields
        localeIdentifier = filter.localeIdentifier
        folderBar = InboxFolderBarSnapshot.compute(
            fields: barFields,
            folder: filter.folder,
            locale: Locale(identifier: filter.localeIdentifier)
        )
        labelSources = labels
    }
}

/// Page-local, unobserved derived data: lookup is synchronous so edits, optimistic filing and rollback paint immediately.
@MainActor
final class InboxProjectionMemo {
    private var items: [InboxItem] = []
    private var filter: InboxProjection.Filter?
    private var projection: InboxProjection?
    private var revision: UInt64?
    private var filedStamp: (revision: UInt64?, scope: AssistantScope?, hasFiled: Bool)?

    func hasFiledItem(_ items: [InboxItem], scope: AssistantScope?, revision: UInt64? = nil) -> Bool {
        if let revision, let stamp = filedStamp, stamp.revision == revision, stamp.scope == scope {
            return stamp.hasFiled
        }
        let hasFiled = items.contains { scope.has($0.manager) && !($0.folder ?? "").isEmpty }
        filedStamp = (revision, scope, hasFiled)
        return hasFiled
    }

    func callAsFunction(_ items: [InboxItem], filter: InboxProjection.Filter, revision: UInt64? = nil) -> InboxProjection {
        if let projection, self.filter == filter {
            if let revision, self.revision == revision { return projection }
            if revision == nil, self.revision == nil, self.items == items {
                self.items = items
                return projection
            }
        }
        let fresh = InboxProjection(items: items, filter: filter)
        // The store's revision avoids retaining its COW storage or scanning unchanged payloads on redraw.
        // Standalone callers without a complete mutation stamp retain the full-value comparison fallback.
        self.items = revision == nil ? items : []
        self.revision = revision
        self.filter = filter
        projection = fresh
        return fresh
    }
}

/// The inbox's sections as the list draws them (the current assistant's items, `InboxProjection.Filter.scope`): Needs
/// You with its waiting agents first, In Progress, FYI, Collapsed, and Done.
nonisolated struct InboxShare {
    var byTier: [InboxItem.Tier: [InboxItem]]
    var agents: [Interaction]
    /// Its done items in the list's order (a page sorts them only while the section is open).
    var done: [InboxItem]
}

/// Which inbox sections are open: Needs You, In Progress and FYI start open, Collapsed and Done closed. Only what the
/// user flipped is kept.
nonisolated struct InboxFolds: Equatable {
    private static let startOpen: Set<String> = ["action", "working", "fyi"]
    private var flipped: Set<String> = []

    /// `section`: a tier or "done".
    func isOpen(_ section: String) -> Bool {
        guard InboxItem.Tier(rawValue: section)?.folds != false else { return true } // In Progress stays open
        return Self.startOpen.contains(section) != flipped.contains(section)
    }

    mutating func toggle(_ section: String) {
        guard InboxItem.Tier(rawValue: section)?.folds != false else { return }
        if flipped.contains(section) { flipped.remove(section) } else { flipped.insert(section) }
    }
}
