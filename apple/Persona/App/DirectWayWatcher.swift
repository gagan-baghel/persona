import Foundation

/// Polls a paired hub's direct addresses while requests route through a tunnel or local proxy,
/// stopping and invoking `moveBack` once a direct address answers.
@MainActor
final class DirectWayWatcher {
    private var tasks: [String: Task<Void, Never>] = [:]

    func isWatching(_ id: String) -> Bool {
        tasks[id] != nil
    }

    func cancel(_ id: String) {
        tasks.removeValue(forKey: id)?.cancel()
    }

    func watch(
        _ id: String,
        every: Duration,
        isRouted: @escaping @MainActor () -> Bool,
        answers: @escaping @MainActor () async -> Bool,
        moveBack: @escaping @MainActor () -> Void
    ) {
        guard tasks[id] == nil else { return }
        tasks[id] = Task { @MainActor [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: every)
                guard let self, !Task.isCancelled, isRouted() else { break }
                if await answers() {
                    self.tasks[id] = nil
                    moveBack()
                    return
                }
            }
            self?.tasks[id] = nil
        }
    }
}
