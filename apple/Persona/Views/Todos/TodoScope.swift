import Foundation

nonisolated enum TodoScope: String, CaseIterable, Sendable {
    case all, work, personal

    var title: String {
        switch self {
        case .all: String(localized: "All")
        case .work: String(localized: "Work [To-dos Scope]")
        case .personal: String(localized: "Personal [To-dos Scope]")
        }
    }

    func matches(_ todo: TodoItem) -> Bool {
        switch self {
        case .all: true
        case .work: todo.isAgentTask
        case .personal: !todo.isAgentTask
        }
    }
}
