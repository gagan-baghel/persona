import Foundation
import Observation
import PersonaWire
import TasksKernel

@MainActor
@Observable
public final class PersonalTodosStore {
    public enum Action: Sendable {
        case refresh
        case openDetail(PersonalTodoID)
        case closeDetail
        case reset
    }

    public var manager: TaskManagerID { client.manager }
    public private(set) var list: TaskLoadState<[PersonalTodoItem]> = .idle
    /// The active items by when they are due, from the read that gave `list` (nil from a module without it, #24893).
    public private(set) var due: TodoBoardDue?
    public private(set) var selectedItem: PersonalTodoID?
    public private(set) var detail: TaskLoadState<PersonalTodoItem> = .idle

    private let client: PersonalTodosClient
    @ObservationIgnored private var listRequest = UUID()
    @ObservationIgnored private var detailRequest = UUID()

    public init(client: PersonalTodosClient) {
        self.client = client
    }

    public func send(_ action: Action) async {
        switch action {
        case .refresh: await refresh()
        case .openDetail(let id): await openDetail(id)
        case .closeDetail: clearDetail()
        case .reset:
            listRequest = UUID()
            list = .idle
            due = nil
            clearDetail()
        }
    }

    private func refresh() async {
        let previous = list.value
        let request = UUID()
        listRequest = request
        list = .loading(previous: previous)
        do {
            let page = try await client.page()
            guard listRequest == request else { return }
            list = .loaded(page.items)
            due = page.due
        } catch {
            guard listRequest == request else { return }
            list = Task.isCancelled || error is CancellationError ? restored(previous) : .failed(error, previous: previous)
        }
    }

    private func openDetail(_ id: PersonalTodoID) async {
        let previous = id == selectedItem ? detail.value : nil
        let request = UUID()
        detailRequest = request
        selectedItem = id
        detail = .loading(previous: previous)
        do {
            let item = try await client.detail(id)
            guard detailRequest == request else { return }
            detail = .loaded(item)
        } catch {
            guard detailRequest == request else { return }
            detail = Task.isCancelled || error is CancellationError ? restored(previous) : .failed(error, previous: previous)
        }
    }

    private func clearDetail() {
        detailRequest = UUID()
        selectedItem = nil
        detail = .idle
    }

    private func restored<T>(_ value: T?) -> TaskLoadState<T> {
        value.map(TaskLoadState.loaded) ?? .idle
    }
}
