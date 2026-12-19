import Foundation
import Observation

/// A prerequisite the sharing sheet can explain or offer to fix.
nonisolated struct AgentSharePrerequisite: Equatable, Sendable {
    enum Kind: Hashable, Sendable {
        case device, site, claim, ownership, assistant, offline, outdated, mesh, empty, notOwner, unsupported, unavailable
    }

    let kind: Kind
    var reason: String? = nil

    static func forCode(_ code: String?, canClaim: Bool = false) -> Self? {
        switch code {
        case "owner_enrollment_required": Self(kind: .device)
        case "public_origin_unavailable": Self(kind: .site)
        case "ownership_unbound": Self(kind: canClaim ? .claim : .ownership)
        case "manager_owner_unbound": Self(kind: .assistant)
        case "machine_offline": Self(kind: .offline)
        case "node_outdated": Self(kind: .outdated)
        case "mesh_machine_unsupported": Self(kind: .mesh)
        case "empty_after_filter": Self(kind: .empty)
        case "not_owner": Self(kind: .notOwner)
        case "source_unsupported", "source_incomplete", "source_limit", "conversation_cleared", "conversation_archived":
            Self(kind: .unsupported, reason: code)
        case "authority_unavailable", "manager_unsupported", "member_hub", "hub_outdated":
            Self(kind: .unavailable, reason: code)
        default: nil
        }
    }
}

/// Sheet-local, nonpersistent controller for Agent and Assistant conversation sharing.
@MainActor @Observable
final class AgentSharingModel {
    static let openAtStorageKey = "persona.share.open_at"

    enum Stage: Equatable, Sendable {
        case list
        case create
        case edit
        case created
    }

    enum PreparedPolicy: Equatable, Sendable {
        case create(AgentShareCreatePolicy)
        case update(AgentShareUpdatePolicy)
    }

    struct RecentMessageSummary: Identifiable, Equatable, Sendable {
        var id: String
        var role: String
        var snippet: String
    }

    enum SaveBlocker: String, Equatable, Sendable {
        case incomplete
        case stale
        case unselected
        case pickFrom = "pick_from"
        case unchanged
        case cannotWiden = "cannot_widen"
        case empty
    }

    var stage: Stage = .list
    var hasOpened = false
    var creating = false
    var createdShareID: String?
    var busy = false
    var siteBusy = false
    var errorCode: String?
    var siteErrorCode: String?
    var shares: [AgentShareMetadata] = []
    private(set) var site: AgentSharingSite?
    private(set) var suggestedPublicOrigin: String?
    var catalog: AgentShareCatalog?
    var catalogTimeRange: String?
    var recentMessageSummaries: [RecentMessageSummary] = []
    var target: AgentShareMetadata?
    var canWiden = false
    var widenReason: String?
    var selection: AgentShareSelection = .all
    var includeFuture = false
    var showTools = false
    var openAt: AgentShareOpenAt = .start
    var lifetime: AgentShareLifetime = .threeDays
    var editExpiry: AgentShareEditExpiry = .keep
    var expiresAt = ""
    var replacing = false
    var sealed: AgentShareMessagePage?
    var removedIDs: [String] = []
    var preview: AgentSharePreview?
    var loadingOlderPreview = false
    var loadingMoreCatalog = false
    var loadingMoreSealed = false
    var requiresInsecureTransportAck = false
    var transportWarning: String?
    var transportAcknowledged = false
    var publicURL: String?
    var copied = false
    var copiedShareID: String?
    var issuingLinkID: String?
    var issuedLinkIDs: Set<String> = []
    var linkRecoveryUnavailable = false
    var isAssistant = false
    private(set) var expiryTick = 0

    private var listFailureCode: String?
    private var catalogFailureCode: String?

    @ObservationIgnored private var transport: (any AgentSharingTransport)?
    @ObservationIgnored private var mainActorScopeCheck: (@MainActor () -> Bool)?
    @ObservationIgnored private var onInvalidateAuthority: (() -> Void)?
    @ObservationIgnored private var nowProvider: @Sendable () -> Date = Date.init
    @ObservationIgnored private var openAtDefaults: UserDefaults = .standard
    @ObservationIgnored private var disposed = false
    @ObservationIgnored private var epoch: UInt64 = 0
    @ObservationIgnored private var prepared: PreparedPolicy?
    @ObservationIgnored private var seenCatalogCursors: Set<String> = []
    @ObservationIgnored private var seenSealedCursors: Set<String> = []
    @ObservationIgnored private var seenPreviewCursors: Set<String> = []

    /// Trivial initializer for `@State` (P3).
    init() {}

    func configure(
        transport: any AgentSharingTransport,
        isAssistant: Bool = false,
        connectedHubURL: URL? = nil,
        mainActorScopeCheck: (@MainActor () -> Bool)? = nil,
        onInvalidateAuthority: (() -> Void)? = nil,
        now: @escaping @Sendable () -> Date = Date.init,
        openAtDefaults: UserDefaults = .standard
    ) {
        self.transport = transport
        self.isAssistant = isAssistant
        self.suggestedPublicOrigin = AgentSharingSiteOrigin.publicOrigin(from: connectedHubURL)
        self.mainActorScopeCheck = mainActorScopeCheck
        self.onInvalidateAuthority = onInvalidateAuthority
        self.nowProvider = now
        self.openAtDefaults = openAtDefaults
        self.openAt = loadRememberedOpenAt()
        self.disposed = false
    }

    #if DEBUG
    func setDebugSuggestedPublicOrigin(_ raw: String?) {
        suggestedPublicOrigin = AgentSharingSiteOrigin.publicOrigin(from: raw)
    }
    #endif

    var hasTransport: Bool { transport != nil }
    var targetKind: AgentShareTargetKind { isAssistant ? .assistant : .agent }

    /// The speaker word before a message in this sheet (`AgentSharingCopy.role`): `label` is the frozen assistant name
    /// of the response the message came from (the catalog's, the preview's or the sealed messages').
    func speaker(_ role: String, label: String?) -> String {
        AgentSharingCopy.role(role, kind: targetKind, assistantName: label)
    }

    func setConfigurationError(_ code: String) {
        errorCode = code
    }

    func dispose() {
        disposed = true
        epoch &+= 1
        onInvalidateAuthority?()
        publicURL = nil
        preview = nil
        loadingOlderPreview = false
        loadingMoreCatalog = false
        loadingMoreSealed = false
        catalog = nil
        catalogTimeRange = nil
        recentMessageSummaries = []
        sealed = nil
        shares = []
        site = nil
        hasOpened = false
        creating = false
        createdShareID = nil
        siteBusy = false
        siteErrorCode = nil
        suggestedPublicOrigin = nil
        editExpiry = .keep
        listFailureCode = nil
        catalogFailureCode = nil
        target = nil
        prepared = nil
        copied = false
        copiedShareID = nil
        issuingLinkID = nil
        issuedLinkIDs.removeAll()
        linkRecoveryUnavailable = false
        requiresInsecureTransportAck = false
        transportWarning = nil
        transportAcknowledged = false
        removedIDs = []
        seenCatalogCursors.removeAll()
        seenSealedCursors.removeAll()
        seenPreviewCursors.removeAll()
    }

    // MARK: - Local Open-At Memory (P2: read on session setup / create, write only on user choice)

    private func loadRememberedOpenAt() -> AgentShareOpenAt {
        guard let raw = openAtDefaults.string(forKey: Self.openAtStorageKey) else { return .start }
        return AgentShareOpenAt(rawValue: raw) ?? .start
    }

    private func saveRememberedOpenAt(_ value: AgentShareOpenAt) {
        openAtDefaults.set(value.rawValue, forKey: Self.openAtStorageKey)
    }

    // MARK: - Derived State

    var isPrivateNetwork: Bool { site?.privateNetwork == true }

    var siteError: AgentSharingSiteErrorCode? {
        (siteErrorCode ?? errorCode).flatMap(AgentSharingSiteErrorCode.init(rawValue:))
    }

    var activeShares: [AgentShareMetadata] {
        shares.filter { $0.status == .active }
    }

    var pastShares: [AgentShareMetadata] {
        shares.filter { $0.status != .active }
    }

    /// True when the unified open view shows the create form directly (fresh hub with no active links, or "+ New link").
    var showsCreateFormOnHome: Bool {
        hasOpened && stage == .list && canCreate && (activeShares.isEmpty || creating)
    }

    private var isCreatingFormActive: Bool {
        stage == .create || showsCreateFormOnHome
    }

    /// Errors not already explained by the prerequisite list or the inline site address error.
    var nonPrerequisiteErrorCode: String? {
        guard let code = errorCode, !code.isEmpty else { return nil }
        if AgentSharingSiteErrorCode(rawValue: code) != nil { return nil }
        if !missingPrerequisites.isEmpty, AgentSharePrerequisite.forCode(code) != nil { return nil }
        return code
    }

    var missingPrerequisites: [AgentSharePrerequisite] {
        var missing = [AgentSharePrerequisite.forCode(listFailureCode)].compactMap { $0 }
        if site?.ready == false || errorCode == "public_origin_unavailable" {
            missing.append(AgentSharePrerequisite(kind: .site))
        }
        if let catalog, !catalog.canShare {
            let reason = catalog.reason
            missing.append(AgentSharePrerequisite.forCode(reason, canClaim: !isAssistant && catalog.canClaim)
                ?? AgentSharePrerequisite(kind: .unavailable, reason: reason))
        } else if let blocked = AgentSharePrerequisite.forCode(catalogFailureCode) {
            missing.append(blocked)
        }
        var seen: Set<AgentSharePrerequisite.Kind> = []
        let unique = missing.filter { seen.insert($0.kind).inserted }
        return unique.filter { $0.kind == .device } + unique.filter { $0.kind != .device }
    }

    var canCreate: Bool {
        !busy && catalog?.canShare == true && missingPrerequisites.isEmpty
    }

    var isActiveTarget: Bool {
        guard let target else { return true }
        return target.status == .active
    }

    var maxExpiryDate: Date? {
        guard let target, let created = AgentShareDates.parseISO(target.createdAt) else { return nil }
        return created.addingTimeInterval(30 * 86_400)
    }

    var minExpiryDate: Date {
        nowProvider().addingTimeInterval(60)
    }

    var selectedExpiryDate: Date {
        if let parsed = AgentShareDates.parseISO(expiresAt) { return parsed }
        if let target, let parsed = AgentShareDates.parseISO(target.expiresAt) { return parsed }
        return nowProvider().addingTimeInterval(3 * 86_400)
    }

    var catalogTotalCount: Int {
        guard let catalog else { return 0 }
        return catalog.totalMessages > 0 ? catalog.totalMessages : catalog.messages.count
    }

    /// Up to the latest 3 messages for the compact summary card, falling back to `catalog.messages` on older hubs.
    var recentMessages: [AgentSharePublicMessage] {
        guard let catalog else { return [] }
        if let recent = catalog.recentMessages, !recent.isEmpty {
            return Array(recent.suffix(3))
        }
        return catalog.messages.suffix(3).map {
            AgentSharePublicMessage(messageID: $0.messageID, role: $0.role, text: $0.text, execution: nil)
        }
    }

    var selectedCount: Int? {
        guard let catalog else { return nil }
        switch selection {
        case .all:
            return catalogTotalCount
        case .individual(let ids):
            return ids.count
        case .from(let id):
            guard !id.isEmpty,
                  let index = catalog.messages.firstIndex(where: { $0.messageID == id }) else {
                return nil
            }
            return max(0, catalogTotalCount - index)
        }
    }

    var currentPolicy: PreparedPolicy? {
        _ = expiryTick
        let now = nowProvider()
        let selectionValid: Bool
        switch selection {
        case .all:
            selectionValid = true
        case .from(let id):
            selectionValid = !id.isEmpty
        case .individual(let ids):
            selectionValid = !ids.isEmpty && ids.count <= 1000
        }

        if isCreatingFormActive || replacing {
            guard let catalog,
                  catalog.canShare,
                  catalog.complete,
                  let snapshotID = catalog.snapshotID, !snapshotID.isEmpty,
                  let snapshotVersion = catalog.snapshotVersion, !snapshotVersion.isEmpty,
                  let expiresRaw = catalog.expiresAt,
                  let catalogExpiry = AgentShareDates.parseISO(expiresRaw),
                  catalogExpiry > now,
                  selectionValid,
                  !includeFuture || catalog.canIncludeFuture else {
                return nil
            }
            if isCreatingFormActive {
                guard missingPrerequisites.isEmpty else { return nil }
                return .create(AgentShareCreatePolicy(
                    snapshotID: snapshotID,
                    snapshotVersion: snapshotVersion,
                    selection: selection,
                    includeFuture: includeFuture,
                    showTools: showTools,
                    openAt: openAt,
                    expiresInDays: lifetime
                ))
            }
        }

        guard let target, target.status == .active,
              let createdAt = AgentShareDates.parseISO(target.createdAt),
              let oldExpiry = AgentShareDates.parseISO(target.expiresAt),
              let parsedExpiry = AgentShareDates.parseISO(expiresAt),
              parsedExpiry > now,
              parsedExpiry <= createdAt.addingTimeInterval(30 * 86_400) else {
            return nil
        }

        var update = AgentShareUpdatePolicy(expectedRevision: target.revision)
        var hasChange = false

        if includeFuture != target.includeFuture || (includeFuture && target.publicationStatus == .paused) {
            update.includeFuture = includeFuture
            hasChange = true
        }
        if showTools != target.showTools {
            update.showTools = showTools
            hasChange = true
        }
        if openAt != target.effectiveOpenAt {
            update.openAt = openAt
            hasChange = true
        }
        if abs(parsedExpiry.timeIntervalSince(oldExpiry)) >= 1 {
            update.expiresAt = AgentShareDates.formatISO(parsedExpiry)
            hasChange = true
        }
        if replacing, let catalog, let snapshotID = catalog.snapshotID, let snapshotVersion = catalog.snapshotVersion {
            update.snapshotID = snapshotID
            update.snapshotVersion = snapshotVersion
            update.selection = selection
            hasChange = true
        } else if !removedIDs.isEmpty {
            update.removeMessageIDs = removedIDs
            hasChange = true
        }

        guard hasChange else { return nil }
        if isWidening(for: update, target: target) {
            guard canWiden, removedIDs.isEmpty else { return nil }
            update.expectedContentVersion = target.contentVersion
        }
        return .update(update)
    }

    private func isWidening(for update: AgentShareUpdatePolicy, target: AgentShareMetadata) -> Bool {
        if update.selection != nil || update.showTools == true || update.includeFuture == true {
            return true
        }
        if let nextISO = update.expiresAt,
           let nextDate = AgentShareDates.parseISO(nextISO),
           let oldDate = AgentShareDates.parseISO(target.expiresAt),
           nextDate > oldDate {
            return true
        }
        return false
    }

    var isWidening: Bool {
        if isCreatingFormActive { return true }
        guard case .update(let update)? = currentPolicy, let target else { return false }
        return isWidening(for: update, target: target)
    }

    var requiresTransportAck: Bool {
        let insecure = site?.http == true || requiresInsecureTransportAck || preview?.requiresInsecureTransportAck == true
        guard insecure else { return false }
        return isCreatingFormActive || isWidening
    }

    var effectiveTransportWarning: String? {
        preview?.transportWarning ?? transportWarning
    }

    var canRequestPreview: Bool {
        !busy && currentPolicy != nil && removedIDs.isEmpty
    }

    private func isCurrentlyValid() -> Bool {
        guard !disposed, let transport, transport.isScopeValid() else { return false }
        if let check = mainActorScopeCheck, !check() {
            onInvalidateAuthority?()
            return false
        }
        return true
    }

    var isCatalogEmptyAfterFilter: Bool {
        guard let catalog else { return false }
        return !catalog.canShare && catalog.reason == "empty_after_filter"
    }

    var isPreviewEmptyAfterFilter: Bool {
        guard let preview else { return false }
        return !preview.canCreate || preview.reason == "empty_after_filter"
    }

    var canSave: Bool {
        guard !busy, currentPolicy != nil else { return false }
        if isPreviewEmptyAfterFilter { return false }
        if requiresTransportAck && !transportAcknowledged { return false }
        return true
    }

    /// True when the primary Create link / Save changes button can submit (pressing the button confirms an HTTP address).
    var canSubmit: Bool {
        guard !busy, currentPolicy != nil else { return false }
        if isPreviewEmptyAfterFilter { return false }
        return true
    }

    /// Plain-language reason why the primary Create link / Save changes button is disabled, or nil when ready/busy.
    var saveBlocker: SaveBlocker? {
        _ = expiryTick
        guard !busy else { return nil }
        if isPreviewEmptyAfterFilter { return .empty }
        if isCreatingFormActive || replacing {
            guard let catalog else { return nil }
            if !catalog.complete { return .incomplete }
            if let expiresRaw = catalog.expiresAt,
               let expiry = AgentShareDates.parseISO(expiresRaw),
               expiry <= nowProvider() {
                return .stale
            }
            switch selection {
            case .all: break
            case .from(let id):
                if id.isEmpty { return .pickFrom }
            case .individual(let ids):
                if ids.isEmpty { return .unselected }
            }
        }
        if stage == .edit {
            guard let target, target.status == .active else { return nil }
            if currentPolicy == nil {
                let wantsWiden = (showTools && !target.showTools)
                    || (includeFuture && (!target.includeFuture || target.publicationStatus == .paused))
                return wantsWiden && !canWiden ? .cannotWiden : .unchanged
            }
        }
        return nil
    }

    var nextExpiryDeadline: Date? {
        let dates = [preview?.expiresAt, catalog?.expiresAt]
            .compactMap { $0.flatMap(AgentShareDates.parseISO) }
        return dates.min()
    }

    var ownershipExtensionSlot: AgentSharingOwnershipExtensionSlot {
        guard !isAssistant,
              stage == .create || stage == .list,
              let catalog,
              !catalog.canShare,
              catalog.reason == AgentSharingGuidance.Code.ownershipUnbound.rawValue,
              catalog.canClaim else {
            return .none
        }
        return .candidateClaim
    }

    var isClaimingCandidate: Bool {
        ownershipExtensionSlot == .candidateClaim
    }

    var canConfirmClaim: Bool {
        !busy && isClaimingCandidate
    }

    func markExpiryTick() {
        expiryTick &+= 1
    }

    // MARK: - Ownership Claim (Multi-Member Candidate One-Button Confirm)

    func confirmClaim() async {
        guard !disposed else { return }
        if isAssistant {
            errorCode = "source_unsupported"
            return
        }
        guard isClaimingCandidate, !busy else { return }
        guard isCurrentlyValid() else {
            invalidatePreview()
            publicURL = nil
            errorCode = "scope_changed"
            return
        }
        await run {
            let api = try requireTransport()
            _ = try await api.claimConfirm()
            _ = try requireTransport()
            invalidatePreview()
            setCatalog(nil)
            selection = .all
            requiresInsecureTransportAck = false
            transportWarning = nil
            seenCatalogCursors.removeAll()
            try await reloadCatalog(using: api)
        }
    }

    // MARK: - Local Mutations

    private func invalidatePreview() {
        preview = nil
        loadingOlderPreview = false
        prepared = nil
        transportAcknowledged = false
        seenPreviewCursors.removeAll()
    }

    private func setCatalog(_ next: AgentShareCatalog?) {
        catalog = next
        catalogTimeRange = AgentShareDates.displayTimeRange(first: next?.firstMessageAt, last: next?.lastMessageAt)
        let source: [AgentSharePublicMessage]
        if let recent = next?.recentMessages, !recent.isEmpty {
            source = Array(recent.suffix(3))
        } else {
            source = (next?.messages ?? []).suffix(3).map {
                AgentSharePublicMessage(messageID: $0.messageID, role: $0.role, text: $0.text, execution: nil)
            }
        }
        recentMessageSummaries = source.map {
            RecentMessageSummary(
                id: $0.messageID,
                role: $0.role,
                snippet: AgentSharingMarkdown.compactSnippet($0.text)
            )
        }
    }

    private func applyTransportMeta(requiresInsecureTransportAck: Bool, transportWarning: String?) {
        if requiresInsecureTransportAck {
            self.requiresInsecureTransportAck = true
        }
        if let transportWarning, !transportWarning.isEmpty {
            self.transportWarning = transportWarning
        }
    }

    private func sanitizeShare(_ share: AgentShareMetadata) -> AgentShareMetadata {
        var copy = share
        if copy.status == .active,
           let raw = copy.publicURL,
           AgentSharePublicURLValidator.isValid(raw, insecureTransportAcknowledged: true) {
            copy.publicURL = raw
        } else {
            copy.publicURL = nil
        }
        return copy
    }

    private static func dedupeMessages<T: Identifiable>(_ items: [T]) -> [T] where T.ID == String {
        var seen: Set<String> = []
        var out: [T] = []
        out.reserveCapacity(items.count)
        for item in items where seen.insert(item.id).inserted {
            out.append(item)
        }
        return out
    }

    func setSelection(_ next: AgentShareSelection) {
        guard !busy, !disposed else { return }
        selection = next
        invalidatePreview()
    }

    func setSelectionMode(_ mode: AgentShareSelection.Mode) {
        guard !busy, !disposed else { return }
        switch mode {
        case .all:
            selection = .all
        case .from:
            let first = catalog?.messages.first(where: \.selectable)?.messageID ?? ""
            selection = .from(first)
        case .individual:
            selection = .individual([])
        }
        invalidatePreview()
    }

    func toggleIndividualMessage(_ id: String) {
        guard !busy, !disposed,
              catalog?.messages.contains(where: { $0.messageID == id && $0.selectable }) == true else { return }
        switch selection {
        case .all:
            return
        case .from:
            selection = .from(id)
        case .individual(var ids):
            if let existing = ids.firstIndex(of: id) {
                ids.remove(at: existing)
            } else {
                guard ids.count < 1000 else { return }
                ids.append(id)
            }
            selection = .individual(ids)
        }
        invalidatePreview()
    }

    func toggleRemovedMessage(_ id: String) {
        guard !busy, !disposed, !replacing, isActiveTarget,
              sealed?.messages.contains(where: { $0.messageID == id }) == true else { return }
        if let index = removedIDs.firstIndex(of: id) {
            removedIDs.remove(at: index)
        } else {
            guard removedIDs.count < 1000 else { return }
            removedIDs.append(id)
        }
        invalidatePreview()
    }

    func clearRemoved() {
        guard !busy, !disposed else { return }
        removedIDs = []
        invalidatePreview()
    }

    func setIncludeFuture(_ value: Bool) {
        guard !busy, !disposed else { return }
        includeFuture = value
        invalidatePreview()
    }

    func setShowTools(_ value: Bool) {
        guard !busy, !disposed else { return }
        showTools = value
        invalidatePreview()
    }

    func setOpenAt(_ value: AgentShareOpenAt) {
        guard !busy, !disposed else { return }
        openAt = value
        saveRememberedOpenAt(value)
        invalidatePreview()
    }

    func setLifetime(_ value: AgentShareLifetime) {
        guard !busy, !disposed else { return }
        lifetime = value
        invalidatePreview()
    }

    func setExpiresAt(_ iso: String) {
        guard !busy, !disposed else { return }
        expiresAt = iso
        if let target, iso == target.expiresAt {
            editExpiry = .keep
        }
        invalidatePreview()
    }

    func setExpiryDate(_ date: Date) {
        setExpiresAt(AgentShareDates.formatISO(date))
    }

    func isEditExpiryAllowed(_ choice: AgentShareEditExpiry) -> Bool {
        guard let days = choice.days, let maxExpiry = maxExpiryDate else { return true }
        return nowProvider().addingTimeInterval(TimeInterval(days) * 86_400) <= maxExpiry
    }

    func setEditExpiry(_ choice: AgentShareEditExpiry) {
        guard !busy, !disposed, isEditExpiryAllowed(choice) else { return }
        editExpiry = choice
        if let days = choice.days {
            expiresAt = AgentShareDates.formatISO(nowProvider().addingTimeInterval(TimeInterval(days) * 86_400))
        } else if let target {
            expiresAt = target.expiresAt
        }
        invalidatePreview()
    }

    func openNewLinkForm() {
        guard !busy, !disposed, canCreate else { return }
        stage = .list
        creating = true
        createdShareID = nil
        target = nil
        sealed = nil
        replacing = false
        removedIDs = []
        selection = .all
        includeFuture = false
        showTools = false
        openAt = loadRememberedOpenAt()
        lifetime = .threeDays
        invalidatePreview()
    }

    func cancelNewLinkForm() {
        guard !busy, !disposed else { return }
        creating = false
        invalidatePreview()
    }

    func closeEdit() {
        guard !busy, !disposed else { return }
        stage = .list
        creating = false
        target = nil
        sealed = nil
        removedIDs = []
        replacing = false
        editExpiry = .keep
        selection = .all
        includeFuture = false
        showTools = false
        invalidatePreview()
    }

    func setTransportAcknowledged(_ value: Bool) {
        guard !busy, !disposed else { return }
        transportAcknowledged = value && requiresTransportAck
    }

    func keepSealedSelection() {
        guard !busy, !disposed else { return }
        replacing = false
        setCatalog(nil)
        invalidatePreview()
    }

    func copyPublicURL(_ write: (String) -> Void) -> Bool {
        guard let url = publicURL else { return false }
        let ok = copyShareURL(url, shareID: target?.shareID ?? "created", write)
        if ok { copied = true }
        return ok
    }

    func copyShareURL(_ url: String, shareID: String, _ write: (String) -> Void) -> Bool {
        guard !disposed, !url.isEmpty, isCurrentlyValid() else {
            if transport != nil && !isCurrentlyValid() {
                publicURL = nil
                copiedShareID = nil
                errorCode = "scope_changed"
            }
            return false
        }
        write(url)
        copiedShareID = shareID
        if shareID == target?.shareID { copied = true }
        return true
    }

    // MARK: - Network Actions

    private func requireTransport() throws -> any AgentSharingTransport {
        guard !disposed, let transport else {
            throw AgentShareError(code: "authority_unavailable")
        }
        guard isCurrentlyValid() else {
            throw AgentShareError(code: "scope_changed")
        }
        return transport
    }

    private func run(_ operation: () async throws -> Void) async {
        guard !disposed, !busy else { return }
        busy = true
        errorCode = nil
        let captured = epoch
        defer {
            if !disposed, captured == epoch { busy = false }
        }
        do {
            _ = try requireTransport()
            try await operation()
            _ = try requireTransport()
        } catch is CancellationError {
            return
        } catch let error as AgentShareError {
            if !disposed, captured == epoch {
                errorCode = error.code
                if error.code == "scope_changed" {
                    publicURL = nil
                    copiedShareID = nil
                    invalidatePreview()
                }
            }
        } catch {
            if !disposed, captured == epoch {
                errorCode = "failure"
            }
        }
    }

    private nonisolated static func read<T: Sendable>(
        _ request: @Sendable () async throws -> T
    ) async -> Result<T, any Error> {
        do { return .success(try await request()) }
        catch { return .failure(error) }
    }

    /// Loads the sharing sheet's initial state and checks all prerequisites together.
    func list() async {
        await run {
            let api = try requireTransport()
            async let links = Self.read { try await api.list() }
            async let conversation = Self.read { try await api.catalog(snapshotID: nil, cursor: nil) }
            // Hubs predating the site route still check the address when creating a link.
            async let sharingSite = try? api.site()
            let (listResult, catalogResult, loadedSite) = await (links, conversation, sharingSite)
            try Task.checkCancellation()
            _ = try requireTransport()

            stage = .list
            hasOpened = true
            creating = false
            copied = false
            copiedShareID = nil
            issuingLinkID = nil
            issuedLinkIDs.removeAll()
            site = loadedSite
            siteErrorCode = nil
            requiresInsecureTransportAck = false
            transportWarning = nil
            seenCatalogCursors.removeAll()
            invalidatePreview()

            switch listResult {
            case .success(let response):
                shares = response.shares.map(sanitizeShare)
                listFailureCode = nil
            case .failure(let error):
                shares = []
                listFailureCode = (error as? AgentShareError)?.code ?? "failure"
            }
            switch catalogResult {
            case .success(let loaded):
                applyCatalog(loaded)
            case .failure(let error):
                setCatalog(nil)
                catalogFailureCode = (error as? AgentShareError)?.code ?? "failure"
            }
            errorCode = listFailureCode ?? catalogFailureCode ?? siteUnavailableCode
        }
    }

    /// Sends the address as entered. An empty address restores the hub's default.
    func saveSite(origin: String) async {
        guard !disposed, !siteBusy else { return }
        siteBusy = true
        siteErrorCode = nil
        let captured = epoch
        var shouldReload = false
        defer {
            if !disposed, captured == epoch { siteBusy = false }
        }
        await run {
            let api = try requireTransport()
            do {
                let updated = try await api.setSite(origin: origin)
                _ = try requireTransport()
                site = updated
                siteErrorCode = nil
                requiresInsecureTransportAck = false
                transportWarning = nil
                invalidatePreview()
                if stage == .list && updated.ready && (catalog == nil || listFailureCode == "public_origin_unavailable") {
                    shouldReload = true
                }
            } catch let error as AgentShareError {
                siteErrorCode = error.code
                throw error
            } catch {
                siteErrorCode = "failure"
                throw error
            }
        }
        if shouldReload, !disposed, captured == epoch {
            await list()
        }
    }

    private var siteUnavailableCode: String? {
        site?.ready == false ? "public_origin_unavailable" : nil
    }

    private func applyCatalog(_ loaded: AgentShareCatalog) {
        setCatalog(loaded)
        catalogFailureCode = nil
        applyTransportMeta(
            requiresInsecureTransportAck: loaded.requiresInsecureTransportAck,
            transportWarning: loaded.transportWarning
        )
    }

    private func reloadCatalog(using api: any AgentSharingTransport) async throws {
        let loaded = try await api.catalog(snapshotID: nil, cursor: nil)
        _ = try requireTransport()
        applyCatalog(loaded)
    }

    func issueLink(shareID: String) async {
        guard !disposed, !busy, issuingLinkID == nil else { return }
        await run {
            let api = try requireTransport()
            issuingLinkID = shareID
            if copiedShareID == shareID { copiedShareID = nil }
            defer {
                if issuingLinkID == shareID { issuingLinkID = nil }
            }
            let result: AgentShareIssueLinkResponse
            do {
                result = try await api.issueLink(shareID: shareID)
                _ = try requireTransport()
            } catch let error as AgentShareError where Self.isMissingOptionalEndpoint(error.code) {
                linkRecoveryUnavailable = true
                return
            }
            guard AgentSharePublicURLValidator.isValid(
                result.publicURL,
                insecureTransportAcknowledged: true
            ) else {
                throw AgentShareError(code: "invalid_response")
            }
            var rawShare = result.share
            rawShare.publicURL = result.publicURL
            let updated = sanitizeShare(rawShare)
            shares = shares.map { $0.shareID == shareID ? updated : $0 }
            if target?.shareID == shareID {
                target = updated
                if let url = updated.publicURL { publicURL = url }
            }
            issuedLinkIDs.insert(shareID)
        }
    }

    private static func isMissingOptionalEndpoint(_ code: String) -> Bool {
        code == "route_not_found" || code == "method_not_allowed" || code == "not_implemented" || code == "hub_outdated"
    }

    func beginCreate() async {
        await run {
            let api = try requireTransport()
            let cached = stage == .list ? catalog : nil
            stage = .create
            target = nil
            publicURL = nil
            copied = false
            copiedShareID = nil
            sealed = nil
            replacing = false
            removedIDs = []
            selection = .all
            includeFuture = false
            showTools = false
            openAt = loadRememberedOpenAt()
            lifetime = .threeDays
            seenCatalogCursors.removeAll()
            invalidatePreview()
            let cachedExpiry = cached?.expiresAt.flatMap(AgentShareDates.parseISO)
            if cached == nil || (cachedExpiry ?? .distantFuture) <= nowProvider() {
                requiresInsecureTransportAck = false
                transportWarning = nil
                setCatalog(nil)
                try await reloadCatalog(using: api)
            }
            errorCode = listFailureCode ?? siteUnavailableCode
        }
    }

    func refreshCatalog() async {
        await run {
            let api = try requireTransport()
            invalidatePreview()
            selection = .all
            requiresInsecureTransportAck = false
            transportWarning = nil
            seenCatalogCursors.removeAll()
            async let sharingSite = try? api.site()
            try await reloadCatalog(using: api)
            let loadedSite = await sharingSite
            _ = try requireTransport()
            if let loadedSite { site = loadedSite }
            errorCode = listFailureCode ?? siteUnavailableCode
        }
    }

    func moreCatalog() async {
        guard !disposed, !busy, !loadingMoreCatalog,
              let base = catalog,
              let snapshotID = base.snapshotID,
              let cursor = base.nextCursor else { return }
        loadingMoreCatalog = true
        errorCode = nil
        let captured = epoch
        defer {
            if !disposed, captured == epoch { loadingMoreCatalog = false }
        }
        do {
            let api = try requireTransport()
            guard seenCatalogCursors.insert(cursor).inserted, base.messages.count < 10_000 else {
                throw AgentShareError(code: "source_limit")
            }
            let page = try await api.catalog(snapshotID: snapshotID, cursor: cursor)
            _ = try requireTransport()
            guard captured == epoch, catalog == base else { return }
            guard page.snapshotID == base.snapshotID,
                  page.snapshotVersion == base.snapshotVersion else {
                throw AgentShareError(code: "revision_conflict")
            }
            var merged = page
            merged.messages = Self.dedupeMessages(base.messages + page.messages)
            if merged.omissions.isEmpty { merged.omissions = base.omissions }
            if merged.omissionCounts.isEmpty { merged.omissionCounts = base.omissionCounts }
            if merged.firstMessageAt == nil { merged.firstMessageAt = base.firstMessageAt }
            if merged.lastMessageAt == nil { merged.lastMessageAt = base.lastMessageAt }
            if base.recentMessages?.isEmpty == false { merged.recentMessages = base.recentMessages }
            if merged.agentLabel == nil { merged.agentLabel = base.agentLabel }
            merged.automatedSummaryWarning = merged.automatedSummaryWarning || base.automatedSummaryWarning
            merged.requiresInsecureTransportAck = merged.requiresInsecureTransportAck || base.requiresInsecureTransportAck
            if merged.transportWarning == nil { merged.transportWarning = base.transportWarning }
            if merged.messages.count > 10_000 { throw AgentShareError(code: "source_limit") }
            setCatalog(merged)
        } catch is CancellationError {
            return
        } catch let error as AgentShareError {
            if !disposed, captured == epoch {
                errorCode = error.code
                if error.code == "scope_changed" {
                    publicURL = nil
                    copiedShareID = nil
                    invalidatePreview()
                }
            }
        } catch {
            if !disposed, captured == epoch { errorCode = "failure" }
        }
    }

    func edit(shareID: String) async {
        await run {
            let api = try requireTransport()
            let detail = try await api.get(shareID: shareID)
            _ = try requireTransport()
            let previousTargetID = target?.shareID
            let share = sanitizeShare(detail.share)
            stage = .edit
            creating = false
            target = share
            canWiden = detail.canWiden
            widenReason = detail.reason
            includeFuture = share.includeFuture
            showTools = share.showTools
            openAt = share.effectiveOpenAt
            editExpiry = .keep
            expiresAt = share.expiresAt
            replacing = false
            removedIDs = []
            setCatalog(nil)
            sealed = nil
            if let activeURL = share.publicURL {
                publicURL = activeURL
            } else if previousTargetID != share.shareID {
                publicURL = nil
            }
            copied = false
            copiedShareID = nil
            requiresInsecureTransportAck = false
            transportWarning = nil
            applyTransportMeta(
                requiresInsecureTransportAck: detail.requiresInsecureTransportAck,
                transportWarning: detail.transportWarning
            )
            seenSealedCursors.removeAll()
            invalidatePreview()

            let page = try await api.messages(shareID: shareID, cursor: nil)
            _ = try requireTransport()
            guard page.revision == share.revision,
                  page.contentVersion == share.contentVersion else {
                throw AgentShareError(code: "revision_conflict")
            }
            sealed = page
        }
    }

    func moreSealed() async {
        guard !disposed, !busy, !loadingMoreSealed,
              let base = sealed, let target, let cursor = base.nextCursor else { return }
        loadingMoreSealed = true
        errorCode = nil
        let captured = epoch
        defer {
            if !disposed, captured == epoch { loadingMoreSealed = false }
        }
        do {
            let api = try requireTransport()
            guard seenSealedCursors.insert(cursor).inserted, base.messages.count < 10_000 else {
                throw AgentShareError(code: "source_limit")
            }
            let page = try await api.messages(shareID: target.shareID, cursor: cursor)
            _ = try requireTransport()
            guard captured == epoch, sealed == base else { return }
            guard page.revision == base.revision, page.contentVersion == base.contentVersion else {
                sealed = nil
                removedIDs = []
                throw AgentShareError(code: "revision_conflict")
            }
            var merged = page
            merged.messages = Self.dedupeMessages(base.messages + page.messages)
            if merged.agentLabel == nil { merged.agentLabel = base.agentLabel }
            if merged.messages.count > 10_000 { throw AgentShareError(code: "source_limit") }
            sealed = merged
        } catch is CancellationError {
            return
        } catch let error as AgentShareError {
            if !disposed, captured == epoch {
                errorCode = error.code
                if error.code == "scope_changed" {
                    publicURL = nil
                    copiedShareID = nil
                    invalidatePreview()
                }
            }
        } catch {
            if !disposed, captured == epoch { errorCode = "failure" }
        }
    }

    func replaceSelection() async {
        guard canWiden else { return }
        await run {
            let api = try requireTransport()
            replacing = true
            removedIDs = []
            selection = .all
            seenCatalogCursors.removeAll()
            invalidatePreview()
            let loaded = try await api.catalog(snapshotID: nil, cursor: nil)
            _ = try requireTransport()
            setCatalog(loaded)
            applyTransportMeta(
                requiresInsecureTransportAck: loaded.requiresInsecureTransportAck,
                transportWarning: loaded.transportWarning
            )
        }
    }

    func loadPreview() async {
        guard let policy = currentPolicy else { return }
        if case .update(let update) = policy, let removed = update.removeMessageIDs, !removed.isEmpty { return }
        await run {
            let api = try requireTransport()
            invalidatePreview()
            let loaded: AgentSharePreview
            switch policy {
            case .create(let createPolicy):
                loaded = try await api.previewCreate(createPolicy)
            case .update(let updatePolicy):
                guard let shareID = target?.shareID else { throw AgentShareError(code: "failure") }
                loaded = try await api.previewUpdate(updatePolicy, shareID: shareID)
            }
            _ = try requireTransport()
            prepared = policy
            preview = loaded
            applyTransportMeta(
                requiresInsecureTransportAck: loaded.requiresInsecureTransportAck,
                transportWarning: loaded.transportWarning
            )
        }
    }

    func morePreview() async {
        guard !disposed, !busy, !loadingOlderPreview,
              let base = preview, let cursor = base.nextCursor else { return }
        loadingOlderPreview = true
        errorCode = nil
        let captured = epoch
        defer {
            if !disposed, captured == epoch { loadingOlderPreview = false }
        }
        do {
            let api = try requireTransport()
            guard seenPreviewCursors.insert(cursor).inserted, base.messages.count < 10_000 else {
                invalidatePreview()
                throw AgentShareError(code: "source_limit")
            }
            let page = try await api.previewPage(previewID: base.previewID, cursor: cursor)
            _ = try requireTransport()
            guard captured == epoch, preview == base else { return }
            guard page.previewID == base.previewID,
                  page.policyVersion == base.policyVersion,
                  page.expiresAt == base.expiresAt,
                  page.requiresInsecureTransportAck == base.requiresInsecureTransportAck else {
                invalidatePreview()
                throw AgentShareError(code: "revision_conflict")
            }
            var merged = page
            // Preview pages arrive newest-batch-first (order=desc), so older batches prepend above current messages.
            merged.messages = Self.dedupeMessages(page.messages + base.messages)
            if merged.omissions.isEmpty { merged.omissions = base.omissions }
            if merged.omissionCounts.isEmpty { merged.omissionCounts = base.omissionCounts }
            merged.automatedSummaryWarning = merged.automatedSummaryWarning || base.automatedSummaryWarning
            if merged.agentLabel == nil { merged.agentLabel = base.agentLabel }
            if merged.messages.count > 10_000 {
                invalidatePreview()
                throw AgentShareError(code: "source_limit")
            }
            preview = merged
        } catch is CancellationError {
            return
        } catch let error as AgentShareError {
            if !disposed, captured == epoch {
                errorCode = error.code
                if error.code == "scope_changed" {
                    publicURL = nil
                    copiedShareID = nil
                    invalidatePreview()
                }
            }
        } catch {
            if !disposed, captured == epoch { errorCode = "failure" }
        }
    }

    /// Submits the current form, implicitly acknowledging an HTTP sharing address when the user taps the primary button.
    func submitWithImplicitHTTPAck() async {
        guard canSubmit else { return }
        if requiresTransportAck {
            setTransportAcknowledged(true)
        }
        await save()
    }

    func save() async {
        guard canSave, let policy = currentPolicy else { return }
        let ack: AgentShareAcknowledgement? = (requiresTransportAck && transportAcknowledged)
            ? AgentShareAcknowledgement(insecureTransport: true)
            : nil

        await run {
            let api = try requireTransport()
            switch policy {
            case .create(let createPolicy):
                do {
                    let result = try await api.create(createPolicy, acknowledgement: ack, clientRequestID: UUID().uuidString.lowercased())
                    _ = try requireTransport()
                    guard AgentSharePublicURLValidator.isValid(
                        result.publicURL,
                        insecureTransportAcknowledged: ack?.insecureTransport == true
                    ) else {
                        throw AgentShareError(code: "invalid_response")
                    }
                    var rawShare = result.share
                    rawShare.publicURL = result.publicURL
                    let savedShare = sanitizeShare(rawShare)
                    publicURL = result.publicURL
                    copied = false
                    copiedShareID = nil
                    createdShareID = savedShare.shareID
                    creating = false
                    target = savedShare
                    shares = [savedShare] + shares.filter { $0.shareID != savedShare.shareID }
                    stage = .created
                    invalidatePreview()
                } catch let error as AgentShareError {
                    invalidatePreview()
                    if error.code == "public_origin_unavailable" {
                        let refreshed = try? await api.site()
                        _ = try requireTransport()
                        if let refreshed { site = refreshed }
                    }
                    let preserve: Set<String> = [
                        "public_origin_unavailable", "revision_conflict",
                        "owner_enrollment_required", "ownership_unbound", "manager_owner_unbound",
                        "empty_after_filter", "conversation_cleared", "conversation_archived",
                        "hub_outdated", "not_owner", "scope_changed",
                        "source_unsupported", "source_incomplete", "source_limit",
                        "node_outdated", "machine_offline", "mesh_machine_unsupported",
                        "manager_unsupported", "insecure_transport_ack_required",
                    ]
                    if preserve.contains(error.code) { throw error }
                    throw AgentShareError(code: "lost")
                } catch is CancellationError {
                    invalidatePreview()
                    throw CancellationError()
                } catch {
                    invalidatePreview()
                    throw AgentShareError(code: "lost")
                }

            case .update(let updatePolicy):
                guard let currentTarget = target else { throw AgentShareError(code: "failure") }
                let result = try await api.update(shareID: currentTarget.shareID, policy: updatePolicy, acknowledgement: ack)
                _ = try requireTransport()
                var rawShare = result.share
                if rawShare.publicURL == nil, rawShare.status == .active {
                    rawShare.publicURL = currentTarget.publicURL
                }
                let updated = sanitizeShare(rawShare)
                self.target = updated
                if let activeURL = updated.publicURL {
                    publicURL = activeURL
                }
                shares = shares.map { $0.shareID == updated.shareID ? updated : $0 }
                invalidatePreview()
                sealed = nil
                removedIDs = []
                replacing = false
                includeFuture = updated.includeFuture
                showTools = updated.showTools
                openAt = updated.effectiveOpenAt
                editExpiry = .keep
                expiresAt = updated.expiresAt
                seenSealedCursors.removeAll()
                let page = try await api.messages(shareID: updated.shareID, cursor: nil)
                _ = try requireTransport()
                guard page.revision == updated.revision,
                      page.contentVersion == updated.contentVersion else {
                    throw AgentShareError(code: "revision_conflict")
                }
                sealed = page
            }
        }
    }

    func revoke() async {
        guard let target else { return }
        await revoke(target)
    }

    /// Stops sharing the given active link immediately after user confirmation.
    func revoke(_ share: AgentShareMetadata) async {
        guard share.status == .active else { return }
        await run {
            let api = try requireTransport()
            let result = try await api.revoke(shareID: share.shareID, expectedRevision: share.revision)
            _ = try requireTransport()
            guard result.shareID == share.shareID,
                  result.status == .revoked,
                  result.revision == share.revision + 1 else {
                throw AgentShareError(code: "invalid_response")
            }
            var updated = share
            updated.status = .revoked
            updated.revision = result.revision
            updated.publicURL = nil
            if target?.shareID == updated.shareID {
                target = updated
                sealed = nil
                publicURL = nil
                copied = false
                if stage == .created { stage = .list }
            }
            if createdShareID == updated.shareID { createdShareID = nil }
            if copiedShareID == updated.shareID { copiedShareID = nil }
            shares = shares.map { $0.shareID == updated.shareID ? updated : $0 }
            invalidatePreview()
        }
    }
}
