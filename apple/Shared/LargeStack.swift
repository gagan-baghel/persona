import Foundation

/// Work on a thread of its own with a 4 MB stack. MetricKit's `jsonRepresentation()` walks a call-stack tree
/// recursively, and a deep one (a stack overflow's crash: thousands of nested `subFrames`) overflows the 512 KB stack of
/// the thread MetricKit calls back on (#18817). Developing Persona's recorder and the error reports' MetricKit
/// subscriber both serialize payloads here.
nonisolated enum LargeStack {
    static let bytes = 4 << 20

    /// A value handed to the thread as it is: MetricKit's payloads are not `Sendable`, and only that thread reads them.
    struct Box<Value>: @unchecked Sendable {
        let value: Value
        init(_ value: Value) { self.value = value }
    }

    /// Runs `work` on a new thread named `name`; `wait` returns only when it is done.
    static func run(name: String, wait: Bool, _ work: @escaping @Sendable () -> Void) {
        let done = wait ? DispatchSemaphore(value: 0) : nil
        let thread = Worker(work: work, done: done)
        thread.name = name
        thread.qualityOfService = .utility
        thread.stackSize = bytes
        thread.start()
        done?.wait()
    }

    private final class Worker: Thread, @unchecked Sendable {
        private let work: @Sendable () -> Void
        private let done: DispatchSemaphore?
        init(work: @escaping @Sendable () -> Void, done: DispatchSemaphore?) {
            self.work = work
            self.done = done
        }
        override func main() {
            defer { done?.signal() }
            work()
        }
    }
}
