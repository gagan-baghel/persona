import Foundation
import Observation
import PersonaWire

@MainActor
@Observable
public final class CoreTasksStore {
    public enum Action: Sendable {
        case refresh
        case setFilter(CoreTaskFilter)
        /// The manager's search (#24893): the list read again with these words, "" for none. Send it only where
        /// `TasksDiscovery.searches` says the scope takes it.
        case setSearch(String)
        case loadNextPage
        case openDetail(TaskAddress)
        case closeDetail
        case reset
    }

    public struct List: Sendable {
        public let rows: [TaskSummary]
        public let counts: TaskListCounts
        public let nextCursor: TaskPageCursor?
        public let revision: TaskRevision?
        public let requiresRefresh: Bool

        public var canLoadMore: Bool { nextCursor != nil && !requiresRefresh }
    }

    public let scope: TaskScope
    public private(set) var filter: CoreTaskFilter
    /// The words the list was read with, trimmed; "" is no search.
    public private(set) var search = ""
    /// The hub refused the search (`TaskRequestError.isSearchUnavailable`): the list was read whole again, and the page
    /// searches the rows it has loaded until the words are cleared.
    public private(set) var searchRefused = false
    public private(set) var list: TaskLoadState<List> = .idle
    public private(set) var selectedTask: TaskAddress?
    public private(set) var detail: TaskLoadState<CoreTaskDetail> = .idle

    private let client: CoreTasksClient
    @ObservationIgnored private var firstPage: TaskList?
    @ObservationIgnored private var firstETag: String?
    @ObservationIgnored private var listRequest = UUID()
    @ObservationIgnored private var detailRequest = UUID()
    private static let pageSize = 50
    private static let maximumRows = 500

    public init(client: CoreTasksClient, scope: TaskScope, filter: CoreTaskFilter = .all) {
        self.client = client
        self.scope = scope
        self.filter = filter
    }

    public func send(_ action: Action) async {
        switch action {
        case .refresh: await refresh()
        case .setFilter(let filter):
            guard filter != self.filter else { return }
            self.filter = filter
            clearList()
            await refresh()
        case .setSearch(let words):
            let words = words.trimmingCharacters(in: .whitespacesAndNewlines)
            if words.isEmpty { searchRefused = false }
            guard words != search else { return }
            search = words
            // Another search's first page and its validator are not this one's; the rows shown stay until it answers.
            listRequest = UUID()
            firstPage = nil
            firstETag = nil
            await refresh()
        case .loadNextPage: await loadNextPage()
        case .openDetail(let address): await openDetail(address)
        case .closeDetail: clearDetail()
        case .reset:
            clearList()
            clearDetail()
        }
    }

    private func refresh() async {
        let previous = list.value
        let request = UUID()
        listRequest = request
        list = .loading(previous: previous)
        do {
            let result = try await client.list(
                scope: scope, filter: filter, limit: Self.pageSize, search: search, ifNoneMatch: firstETag
            )
            guard listRequest == request else { return }
            switch result {
            case .updated(let page, let validators):
                firstPage = page
                firstETag = validators.etag
                list = .loaded(firstWindow(page, revision: validators.revision))
            case .notModified(let validators):
                guard let firstPage else { throw TaskRequestError.invalidResponse }
                firstETag = validators.etag
                if let previous, !previous.requiresRefresh, previous.revision == validators.revision {
                    list = .loaded(previous)
                } else {
                    // The first page bytes can stay identical while later pages change.
                    list = .loaded(firstWindow(firstPage, revision: validators.revision))
                }
            }
        } catch {
            guard listRequest == request else { return }
            if await searchWasRefused(error) { return }
            list = Task.isCancelled || error is CancellationError ? restored(previous) : .failed(error, previous: previous)
        }
    }

    /// A search the hub refused: read the list whole again, once, for the page to search what it loads.
    private func searchWasRefused(_ error: any Error) async -> Bool {
        guard !search.isEmpty, (error as? TaskRequestError)?.isSearchUnavailable == true else { return false }
        searchRefused = true
        search = ""
        firstPage = nil
        firstETag = nil
        await refresh()
        return true
    }

    private func loadNextPage() async {
        guard !list.isLoading, let previous = list.value, previous.canLoadMore, let cursor = previous.nextCursor else {
            return
        }
        guard let expected = previous.revision else {
            invalidatePagination(previous, error: TaskRequestError.revisionUnavailable)
            return
        }
        let request = UUID()
        listRequest = request
        list = .loading(previous: previous)
        do {
            let result = try await client.list(scope: scope, filter: filter, limit: Self.pageSize, cursor: cursor, search: search)
            guard listRequest == request else { return }
            guard case .updated(let page, let validators) = result, page.nextCursor != cursor else {
                throw TaskRequestError.invalidResponse
            }
            guard let current = validators.revision else {
                invalidatePagination(previous, error: TaskRequestError.revisionUnavailable)
                return
            }
            do {
                try expected.requireSame(as: current)
            } catch {
                invalidatePagination(previous, error: error)
                return
            }
            var seen = Set(previous.rows.map(TaskAddress.init))
            let newRows = page.tasks.filter { seen.insert(TaskAddress($0)).inserted }
            let retained = Array((previous.rows + newRows).suffix(Self.maximumRows))
            list = .loaded(List(
                rows: retained, counts: previous.counts, nextCursor: page.nextCursor, revision: current,
                requiresRefresh: false
            ))
        } catch {
            guard listRequest == request else { return }
            if await searchWasRefused(error) { return }
            list = Task.isCancelled || error is CancellationError ? restored(previous) : .failed(error, previous: previous)
        }
    }

    private func firstWindow(_ page: TaskList, revision: TaskRevision?) -> List {
        List(rows: page.tasks, counts: page.counts, nextCursor: page.nextCursor, revision: revision, requiresRefresh: false)
    }

    private func invalidatePagination(_ previous: List, error: any Error) {
        list = .failed(error, previous: List(
            rows: previous.rows, counts: previous.counts, nextCursor: previous.nextCursor,
            revision: previous.revision, requiresRefresh: true
        ))
        // A read without a consistent revision needs a fresh first page before paging can resume.
        firstETag = nil
    }

    private func openDetail(_ address: TaskAddress) async {
        if case .manager(let manager) = scope, address.manager != manager { return }
        let previous = address == selectedTask ? detail.value : nil
        let request = UUID()
        detailRequest = request
        selectedTask = address
        detail = .loading(previous: previous)
        do {
            let value = try await client.detail(address)
            guard detailRequest == request else { return }
            detail = .loaded(value)
        } catch {
            guard detailRequest == request else { return }
            if Task.isCancelled || error is CancellationError {
                detail = restored(previous)
            } else if (error as? TaskRequestError)?.isTaskNotFound == true {
                detail = .failed(error, previous: nil)
            } else {
                detail = .failed(error, previous: previous)
            }
        }
    }

    private func clearList() {
        listRequest = UUID()
        firstPage = nil
        firstETag = nil
        list = .idle
    }

    private func clearDetail() {
        detailRequest = UUID()
        selectedTask = nil
        detail = .idle
    }

    private func restored<T>(_ value: T?) -> TaskLoadState<T> {
        value.map(TaskLoadState.loaded) ?? .idle
    }
}
