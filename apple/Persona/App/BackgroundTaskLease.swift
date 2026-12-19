import UIKit

/// Single-end UIKit background-task guard on the main actor. Both normal completion and the system expiration
/// handler clear the identifier before calling `endBackgroundTask`, avoiding double-end, `.invalid` calls, and
/// Swift 6 captured-`var` races.
@MainActor final class BackgroundTaskLease {
    private var id = UIBackgroundTaskIdentifier.invalid

    private init() {}

    /// Starts a named background task and returns a lease whose `end()` is idempotent.
    /// If UIKit returns `.invalid` or expires the task early, `end()` becomes a no-op; `onExpire` runs synchronously
    /// on the main actor after ending the system task.
    static func begin(named name: String, onExpire: @escaping @MainActor () -> Void = {}) -> BackgroundTaskLease {
        let lease = BackgroundTaskLease()
        lease.id = UIApplication.shared.beginBackgroundTask(withName: name) { @Sendable in
            MainActor.assumeIsolated {
                lease.end()
                onExpire()
            }
        }
        return lease
    }

    var isActive: Bool { id != .invalid }

    /// Ends the underlying background task at most once.
    func end() {
        let current = id
        guard current != .invalid else { return }
        id = .invalid
        UIApplication.shared.endBackgroundTask(current)
    }
}
