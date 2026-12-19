import Darwin
import Foundation
import QuartzCore

/// Developing Persona's hang recorder (#28858), in every build: while the switch is on, a background thread asks the main
/// run loop for an answer every `ping`; one that takes `threshold` or longer is a hang. The thread then suspends the main
/// thread, copies its stack (`MainThreadStack`), resumes it, and writes where each frame is (binary, UUID, offset, the
/// system's symbol when it gives one) as a `hang` line, then samples again every `every` while the hang lasts, up to
/// `samples`, and writes `hang_end` with how long it took once the main thread answers.
///
/// Why: a watchdog kill names one moment of the main thread (MetricKit's single sample). A layout loop that ran in UIKit
/// for five seconds showed no frame of the app's in it, so which of the app's views drove it stayed unknown. Several
/// samples of the same hang show what the loop goes through. Each line is written at once, not batched: the system may
/// kill the app before the hang ends.
///
/// Off, nothing of it runs: no thread, no timer (`DevMode` starts it with the recording and stops it with it).
nonisolated final class DevHangRecorder: @unchecked Sendable {
    /// What a hang writes: the line's kind (`hang` or `hang_end`) and its fields.
    typealias Write = @Sendable (_ kind: String, _ fields: [String: Any]) -> Void

    struct Tuning: Sendable {
        /// How long the main thread may take to answer before it is sampled. Above the 250 ms where Apple's tools call it
        /// a hang: this is for the ones that freeze the app.
        var threshold: TimeInterval = 1
        /// The wait between two questions while the main thread answers.
        var ping: TimeInterval = 0.5
        /// The wait between two samples of one hang.
        var every: TimeInterval = 0.5
        /// The most samples one hang writes.
        var samples = 8
        /// The most frames one sample keeps, innermost first.
        var frames = 64
    }

    static let shared = DevHangRecorder()

    private let lock = NSLock()
    private var worker: Thread?
    private var generation = 0

    init() {}

    /// Whether its thread runs.
    var isRunning: Bool { lock.withLock { worker != nil } }

    /// Starts watching the main thread (on it). Again while running: nothing.
    func start(tuning: Tuning = Tuning(), write: @escaping Write) {
        precondition(Thread.isMainThread)
        let main = pthread_mach_thread_np(pthread_self())
        lock.lock()
        defer { lock.unlock() }
        guard worker == nil else { return }
        generation += 1
        let generation = generation
        // A typed value, not a literal: a literal can take `Thread(block:)`'s main-actor isolation (#4703).
        let body: @Sendable () -> Void = { [self] in run(main: main, tuning: tuning, write: write, generation: generation) }
        let thread = Thread(block: body)
        thread.name = "persona.dev-mode.hangs"
        thread.qualityOfService = .userInitiated
        worker = thread
        thread.start()
    }

    /// Stops watching; a sample under way finishes first and writes nothing more.
    func stop() {
        lock.withLock {
            generation += 1
            worker?.cancel()
            worker = nil
        }
    }

    private func running(_ generation: Int) -> Bool {
        lock.withLock { worker != nil && self.generation == generation }
    }

    private func run(main: thread_act_t, tuning: Tuning, write: Write, generation: Int) {
        let answered = DispatchSemaphore(value: 0)
        let buffer = UnsafeMutablePointer<UInt64>.allocate(capacity: tuning.frames)
        defer { buffer.deallocate() }
        while running(generation) {
            let asked = CACurrentMediaTime()
            DispatchQueue.main.async { answered.signal() }
            if answered.wait(timeout: .now() + tuning.threshold) == .success {
                Thread.sleep(forTimeInterval: tuning.ping)
                continue
            }
            var taken = 0
            var over = false
            while running(generation), taken < tuning.samples {
                let addresses = sample(main, buffer: buffer, capacity: tuning.frames)
                // Answered while the stack was read: that stack is not the hang's.
                if answered.wait(timeout: .now()) == .success { over = true; break }
                let blocked = Int(((CACurrentMediaTime() - asked) * 1000).rounded())
                let frames = MainThreadStack.locate(addresses)
                guard running(generation) else { return }
                write("hang", ["blocked_ms": blocked, "sample": taken + 1, "frames": frames.map(\.json)])
                taken += 1
                if answered.wait(timeout: .now() + tuning.every) == .success { over = true; break }
            }
            if !over {
                // Out of samples (or stopped): wait for the answer, so the next question is not asked while this one waits.
                while answered.wait(timeout: .now() + 0.25) == .timedOut {
                    guard running(generation) else { return }
                }
            }
            guard running(generation) else { return }
            if taken > 0 {
                write("hang_end", ["blocked_ms": Int(((CACurrentMediaTime() - asked) * 1000).rounded()), "samples": taken])
            }
            Thread.sleep(forTimeInterval: tuning.ping)
        }
    }

    /// The main thread's return addresses at one moment: it is suspended only while they are copied.
    private func sample(_ main: thread_act_t, buffer: UnsafeMutablePointer<UInt64>, capacity: Int) -> [UInt64] {
        guard thread_suspend(main) == KERN_SUCCESS else { return [] }
        let captured = MainThreadStack.capture(main, buffer: buffer, capacity: capacity)
        _ = thread_resume(main)
        guard captured.result == KERN_SUCCESS else { return [] }
        return Array(UnsafeBufferPointer(start: buffer, count: captured.count))
    }
}
