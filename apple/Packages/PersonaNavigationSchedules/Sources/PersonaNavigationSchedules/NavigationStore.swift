public struct NavigationViewState: Equatable, Sendable {
    public enum Access: Equatable, Sendable {
        case unloaded, editable, visibilityOnly, unavailable, readOnly
    }

    public let confirmedArrangement: NavigationArrangement
    public let arrangement: NavigationArrangement
    public let sidebarOmitted: Set<NavigationPageID>
    public let access: Access
    public let hasDraft: Bool
    public let isRefreshing: Bool
    public let isSaving: Bool
    public let refreshFailure: NavigationFailure?
    public let saveFailure: NavigationFailure?
}

/// Own one store per selected hub/link. Bind its transport for the lifetime of the store.
public actor NavigationStore {
    private let client: NavigationClient
    private var confirmed = NavigationArrangement()
    private var sidebarOmitted: Set<NavigationPageID> = []
    private var access: NavigationViewState.Access = .unloaded
    private var edits: [NavigationEdit] = []
    private var readSequence = 0
    private var isRefreshing = false
    private var isSaving = false
    private var refreshAfterSave = false
    private var writesUnsupported = false
    private var refreshFailure: NavigationFailure?
    private var saveFailure: NavigationFailure?

    public init(client: NavigationClient) {
        self.client = client
    }

    public var state: NavigationViewState {
        NavigationViewState(
            confirmedArrangement: confirmed,
            arrangement: edits.reduce(confirmed) { $0.applying($1) },
            sidebarOmitted: sidebarOmitted,
            access: access == .editable && writesUnsupported ? .readOnly : access,
            hasDraft: !edits.isEmpty,
            isRefreshing: isRefreshing,
            isSaving: isSaving,
            refreshFailure: refreshFailure,
            saveFailure: saveFailure
        )
    }

    public func apply(_ edit: NavigationEdit) {
        guard access == .editable, !writesUnsupported else { return }
        edits.append(edit)
    }

    public func discardDraft() {
        guard !isSaving else { return }
        edits.removeAll()
        saveFailure = nil
    }

    public func refresh() async {
        if isSaving {
            refreshAfterSave = true
            return
        }
        readSequence += 1
        let sequence = readSequence
        isRefreshing = true
        refreshFailure = nil
        do {
            let result = try await client.read()
            guard readSequence == sequence else { return }
            adopt(result)
        } catch {
            guard readSequence == sequence else { return }
            if error != .cancelled { refreshFailure = error }
        }
        isRefreshing = false
    }

    public func receive(_ event: NavigationEvent) async {
        if event.invalidatesPages { await refresh() }
    }

    /// Saves the edits present at entry, with at most one PUT in flight.
    /// Edits made during the PUT are applied over the response and remain ready for the next save.
    public func save() async {
        guard access == .editable, !writesUnsupported, !isSaving, !edits.isEmpty else { return }
        let count = edits.count
        let sent = state.arrangement
        beginWrite()
        saveFailure = nil
        do {
            // Older hubs can acknowledge just the pages field. Keep independent preferences on a partial reply.
            let saved = try await client.write(sent)
            switch saved {
            case .arrangement(.some, _):
                adopt(saved, fallback: sidebarOmitted)
                edits.removeFirst(count)
            case .visibilityOnly:
                adopt(saved, fallback: sidebarOmitted)
                writesUnsupported = true
            case .arrangement(nil, _), .unavailable:
                writesUnsupported = true
            }
        } catch {
            if error != .cancelled { saveFailure = error }
        }
        await finishWrite()
    }

    /// Serialize with arrangement writes and fence older reads. A PATCH never consumes a pending reorder.
    public func updateSidebar(_ edit: NavigationClient.SidebarUpdate) async -> NavigationFailure? {
        guard !isSaving, access == .editable || access == .visibilityOnly else { return .invalidResponse }
        beginWrite()
        let failure: NavigationFailure?
        do {
            sidebarOmitted = try await client.writeSidebar(edit)
            failure = nil
        } catch {
            failure = error
        }
        await finishWrite()
        return failure
    }

    private func beginWrite() {
        readSequence += 1
        refreshAfterSave = isRefreshing
        isRefreshing = false
        isSaving = true
    }

    private func finishWrite() async {
        isSaving = false
        if refreshAfterSave {
            refreshAfterSave = false
            await refresh()
        }
    }

    private func adopt(_ result: NavigationSnapshot, fallback: Set<NavigationPageID> = []) {
        switch result {
        case .arrangement(let value, let omitted):
            sidebarOmitted = omitted.map(Set.init) ?? fallback
            access = .editable
            confirmed = value ?? NavigationArrangement()
        case .visibilityOnly(let hidden, let omitted):
            sidebarOmitted = omitted.map(Set.init) ?? fallback
            access = .visibilityOnly
            confirmed = NavigationArrangement(hidden: hidden)
        case .unavailable:
            sidebarOmitted = []
            access = .unavailable
            confirmed = NavigationArrangement()
        }
    }
}
