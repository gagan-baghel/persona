/// Loading and recoverable failure can carry the last value for the same query or detail.
public enum TaskLoadState<Value: Sendable>: Sendable {
    case idle
    case loading(previous: Value?)
    case loaded(Value)
    case failed(any Error, previous: Value?)

    public var value: Value? {
        switch self {
        case .idle: nil
        case .loading(let previous), .failed(_, let previous): previous
        case .loaded(let value): value
        }
    }

    public var isLoading: Bool {
        if case .loading = self { return true }
        return false
    }
}
