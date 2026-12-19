import Foundation
import Testing
@testable import Persona

/// Developing Persona's hang recorder (#28858): off it runs nothing; on, a main thread that does not answer is sampled
/// while it hangs, each sample written at once with where its frames are, and the hang's end with how long it took.
@Suite(.serialized) @MainActor struct DevHangRecorderTests {
    /// What the recorder wrote, in order.
    private final class Sink: @unchecked Sendable {
        private let lock = NSLock()
        private var written: [(kind: String, fields: [String: Any])] = []

        func add(_ kind: String, _ fields: [String: Any]) { lock.withLock { written.append((kind, fields)) } }
        var kinds: [String] { lock.withLock { written.map(\.kind) } }
        var samples: [[String: Any]] { lock.withLock { written.filter { $0.kind == "hang" }.map(\.fields) } }
        var end: [String: Any]? { lock.withLock { written.first { $0.kind == "hang_end" }?.fields } }
    }

    private static let quick = DevHangRecorder.Tuning(threshold: 0.3, ping: 0.05, every: 0.2, samples: 3, frames: 64)

    /// The main thread busy for `seconds`, as a layout loop keeps it.
    @inline(never) private static func hang(for seconds: TimeInterval) {
        Thread.sleep(forTimeInterval: seconds)
    }

    private func waitUntil(_ done: () -> Bool) async throws {
        let deadline = Date.now.addingTimeInterval(5)
        while !done(), Date.now < deadline { try await Task.sleep(for: .milliseconds(20)) }
    }

    @Test func nothingRunsUntilStartedOrOnceStopped() {
        let recorder = DevHangRecorder()
        #expect(!recorder.isRunning, "a recorder never started runs a thread")
        recorder.start(tuning: Self.quick) { _, _ in }
        #expect(recorder.isRunning)
        recorder.stop()
        #expect(!recorder.isRunning, "stop leaves the thread running")
    }

    @Test func aHangIsSampledWhileItLastsAndItsEndWritten() async throws {
        let recorder = DevHangRecorder()
        let sink = Sink()
        recorder.start(tuning: Self.quick) { sink.add($0, $1) }
        defer { recorder.stop() }
        try await Task.sleep(for: .milliseconds(200))

        Self.hang(for: 1.2)
        try await waitUntil { sink.end != nil }

        let samples = sink.samples
        #expect(samples.count >= 2, "one hang of 1.2 s sampled \(samples.count) times")
        #expect(sink.kinds.last == "hang_end", "\(sink.kinds)")
        #expect((sink.end?["blocked_ms"] as? Int ?? 0) >= 1000, "\(String(describing: sink.end))")
        #expect((samples.first?["blocked_ms"] as? Int ?? 0) >= 300)
        let frames = samples.first?["frames"] as? [[String: Any]] ?? []
        let images = frames.compactMap { $0["image"] as? String }
        #expect(images.contains("PersonaTests"), "the test's own frame is not in the sample: \(images)")
        #expect(frames.allSatisfy { $0["offset"] is UInt64 }, "a frame without its offset")
        #expect(frames.contains { $0["uuid"] is String }, "no frame names its binary's UUID")
    }

    @Test func aHangIsWrittenAtOnceOnTheScreenInFront() throws {
        let dir = FileManager.default.temporaryDirectory.appending(path: "dev-hangs-\(UUID().uuidString)", directoryHint: .isDirectory)
        defer { try? FileManager.default.removeItem(at: dir) }
        let store = DevStore(directory: dir)
        let recorder = DevRecorder(store: store)
        recorder.start(active: true, page: "assistant-chat", device: DevRecorder.Device())
        recorder.hang("hang", ["blocked_ms": 1200, "sample": 1, "frames": [["image": "UIKitCore", "offset": UInt64(31576)]]])

        // No flush: the app may be killed before the hang ends. Only the writer's queue is waited for.
        let written = DispatchSemaphore(value: 0)
        recorder.afterWrites { written.signal() }
        written.wait()
        let lines = store.eventFiles().flatMap { url in
            ((try? String(contentsOf: url, encoding: .utf8)) ?? "").split(separator: "\n").compactMap {
                (try? JSONSerialization.jsonObject(with: Data($0.utf8))) as? [String: Any]
            }
        }
        let hang = lines.first { $0["kind"] as? String == "hang" }
        #expect(hang?["page"] as? String == "assistant-chat")
        #expect(hang?["blocked_ms"] as? Int == 1200)
        let frame = (hang?["frames"] as? [[String: Any]])?.first
        #expect(frame?["image"] as? String == "UIKitCore")
        #expect((frame?["offset"] as? NSNumber)?.uint64Value == 31576)
        recorder.stop()
    }
}
