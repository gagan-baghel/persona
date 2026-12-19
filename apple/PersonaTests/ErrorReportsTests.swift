import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Errors and crashes for the hub's error reports (#5621, docs/protocol/protocol.md "Error reports"): the queue on disk, the
/// feature gate, batching and what each answer does to the batch.
struct ErrorReportsTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func queue(_ now: Date? = nil) -> (ErrorReportQueue, URL) {
        let dir = URL.temporaryDirectory.appending(path: "error-reports-" + UUID().uuidString)
        let at = now ?? self.now
        return (ErrorReportQueue(directory: dir, now: { at }), dir)
    }

    private func report(_ id: String = UUID().uuidString.lowercased(), at: Date? = nil, message: String = "boom") -> ExtensionErrorReport {
        ExtensionErrorReport(id: id, source: "ios", kind: "exception", level: "error",
                             time: ErrorReports.timestamp(at ?? now), message: message)
    }

    private func ids(_ req: LocalRequest) -> [String] {
        guard let body = req.body, let batch = try? JSON.decoder.decode(ErrorReportBatch.self, from: body) else { return [] }
        return batch.reports.map(\.id)
    }

    private let on: Set<String> = ["extensions", ErrorReports.feature]

    // MARK: Queue

    @Test func theQueueKeepsTheNewestFiftyForSevenDays() {
        let (q, _) = queue()
        q.write(report("old", at: now.addingTimeInterval(-ErrorReportQueue.maxAge - 60)))
        for i in 0..<(ErrorReportQueue.maxReports + 5) {
            q.write(report(String(format: "r%02d", i), at: now.addingTimeInterval(Double(i - 100))))
        }
        let kept = q.pending().map(\.report.id)
        #expect(kept.count == ErrorReportQueue.maxReports)
        #expect(!kept.contains("old"))
        #expect(kept.first == "r05" && kept.last == String(format: "r%02d", ErrorReportQueue.maxReports + 4)) // oldest first
    }

    @Test func aReportSurvivesInANewQueueOnTheSameDirectory() {
        let (q, dir) = queue()
        q.write(report("kept"))
        let again = ErrorReportQueue(directory: dir, now: { now })
        #expect(again.pending().map(\.report.id) == ["kept"])
    }

    // MARK: Gate

    @Test func withoutTheFeatureNothingIsSentAndTheQueueIsCleared() async {
        let (q, _) = queue()
        q.write(report())
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path, json: #"{"enabled":true,"accepted":1,"dropped":0}"#)
        let result = await ErrorReportSender(queue: q).flush(features: ["extensions"], api: hub.client)
        #expect(result.cleared)
        #expect(hub.sent("POST", ErrorReports.path).isEmpty)
        #expect(q.pending().isEmpty)
    }

    @Test func anAcceptedBatchIsDeletedAndWhatTheHubDroppedIsNotSentAgain() async {
        let (q, _) = queue()
        q.write(report("a"))
        q.write(report("b"))
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path, json: #"{"enabled":true,"accepted":1,"dropped":1}"#)
        let sender = ErrorReportSender(queue: q)
        #expect(await sender.flush(features: on, api: hub.client).sent == 2)
        #expect(q.pending().isEmpty)
        _ = await sender.flush(features: on, api: hub.client)
        #expect(hub.sent("POST", ErrorReports.path).count == 1)
    }

    @Test func aHubThatSaysDisabledClearsTheQueue() async {
        let (q, _) = queue()
        for i in 0..<25 { q.write(report("r\(i)", at: now.addingTimeInterval(Double(i)))) }
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path, json: #"{"enabled":false,"accepted":0}"#)
        let result = await ErrorReportSender(queue: q).flush(features: on, api: hub.client)
        #expect(result.cleared)
        #expect(hub.sent("POST", ErrorReports.path).count == 1) // the second batch is not tried
        #expect(q.pending().isEmpty)
    }

    // MARK: Batches

    @Test func batchesHoldAtMostTwentyReports() async {
        let (q, _) = queue()
        for i in 0..<45 { q.write(report(String(format: "r%02d", i), at: now.addingTimeInterval(Double(i)))) }
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path, json: #"{"enabled":true,"accepted":20,"dropped":0}"#)
        _ = await ErrorReportSender(queue: q).flush(features: on, api: hub.client)
        let sizes = hub.sent("POST", ErrorReports.path).map { ids($0).count }
        #expect(sizes == [20, 20, 5])
    }

    @Test func batchesStayUnderTheHubsSizeLimit() async {
        let (q, _) = queue()
        let big = String(repeating: "x", count: 60 * 1024) // the hub cuts the message; the queue keeps what it was given
        for i in 0..<6 { q.write(report("r\(i)", at: now.addingTimeInterval(Double(i)), message: big)) }
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path, json: #"{"enabled":true,"accepted":1,"dropped":0}"#)
        _ = await ErrorReportSender(queue: q).flush(features: on, api: hub.client)
        let posts = hub.sent("POST", ErrorReports.path)
        #expect(posts.count == 2)
        #expect(posts.allSatisfy { ($0.body?.count ?? .max) <= ErrorReportSender.maxBatchBytes })
        #expect(posts.flatMap(ids).count == 6)
    }

    @Test func aSingleReportOverTheLimitIsDroppedNotSent() async {
        let (q, _) = queue()
        q.write(report("huge", message: String(repeating: "x", count: ErrorReportSender.maxBatchBytes)))
        q.write(report("small", at: now.addingTimeInterval(1)))
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path, json: #"{"enabled":true,"accepted":1,"dropped":0}"#)
        let result = await ErrorReportSender(queue: q).flush(features: on, api: hub.client)
        #expect(result.dropped == 1 && result.sent == 1)
        #expect(hub.sent("POST", ErrorReports.path).flatMap(ids) == ["small"])
    }

    // MARK: Answers

    @Test func aRefusedBatchIsDroppedButATimeoutOrATooManyIsKept() async {
        for (status, kept) in [(400, false), (403, false), (404, false), (408, true), (429, true), (500, true), (503, true)] {
            let (q, _) = queue()
            q.write(report("r"))
            let hub = FakeHub()
            hub.on("POST", ErrorReports.path) { _ in throw APIError(status: status, message: "no") }
            _ = await ErrorReportSender(queue: q).flush(features: on, api: hub.client)
            #expect(q.pending().isEmpty == !kept, "status \(status)")
        }
    }

    @Test func noAnswerKeepsTheBatch() async {
        let (q, _) = queue()
        q.write(report("r"))
        let hub = FakeHub()
        hub.on("POST", ErrorReports.path) { _ in throw URLError(.notConnectedToInternet) }
        let result = await ErrorReportSender(queue: q).flush(features: on, api: hub.client)
        #expect(result.kept == 1)
        #expect(q.pending().map(\.report.id) == ["r"])
    }

    @Test func aRetrySendsTheSameID() async {
        let (q, _) = queue()
        let r = ErrorReports.report(kind: "exception", level: "error", message: "boom", at: now)
        q.write(r)
        let hub = FakeHub()
        var fail = true
        hub.on("POST", ErrorReports.path) { _ in
            if fail { fail = false; throw APIError(status: 503, message: "later") }
            return Data(#"{"enabled":true,"accepted":1,"dropped":0}"#.utf8)
        }
        let sender = ErrorReportSender(queue: q)
        _ = await sender.flush(features: on, api: hub.client)
        _ = await sender.flush(features: on, api: hub.client)
        let sent = hub.sent("POST", ErrorReports.path).map(ids)
        #expect(sent == [[r.id], [r.id]])
        #expect(UUID(uuidString: r.id) != nil)
        #expect(q.pending().isEmpty)
    }

    @Test func aFlushWhileAnotherIsGoingSendsNothing() async {
        let (q, _) = queue()
        q.write(report("r"))
        let held = HeldPosts()
        let api = { () -> APIClient in
            var c = FakeHub().client
            c.transport = { _ in
                await held.arrive()
                return Data(#"{"enabled":true,"accepted":1,"dropped":0}"#.utf8)
            }
            return c
        }()
        let features = on
        let sender = ErrorReportSender(queue: q)
        let first = Task { await sender.flush(features: features, api: api) }
        let deadline = Date().addingTimeInterval(5)
        while await held.count == 0, Date() < deadline { await Task.yield() }
        #expect(await sender.flush(features: features, api: api) == ErrorReportSender.Result())
        await held.release()
        #expect(await first.value.sent == 1)
        #expect(await held.count == 1) // the report went once
        #expect(q.pending().isEmpty)
    }

    // MARK: Reports

    @Test func aReportCarriesTheAppAndTheSystemButNothingOfTheDevice() {
        let r = ErrorReports.report(kind: "crash", level: "fatal", message: "m", at: now, previousLaunch: true)
        #expect(r.source == ErrorReports.source && ["ios", "mac", "watch", "vision"].contains(r.source))
        #expect(r.time == "2027-01-15T08:00:00Z")
        #expect(r.release == Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String)
        #expect(r.build == Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String)
        #expect(["ios", "macos", "watchos", "visionos"].contains(r.os ?? ""))
        #expect(!(r.osVersion ?? "").isEmpty && !(r.deviceModel ?? "").isEmpty)
        #expect(r.deviceModel != ProcessInfo.processInfo.hostName)
        #expect(r.previousLaunch == true)
        let raw = String(decoding: (try? JSON.encoder.encode(r)) ?? Data(), as: UTF8.self)
        #expect(raw.contains("\"os_version\"") && raw.contains("\"device_model\"") && raw.contains("\"previous_launch\":true"))
    }

    @Test func callStackFramesGoInnermostLastAndMarkPersonasOwn() {
        let symbols = [
            "0   CoreFoundation                      0x00000001804b4f20 __exceptionPreprocess + 164",
            "1   libobjc.A.dylib                     0x0000000180087c3c objc_exception_throw + 56",
            "2   Persona.debug.dylib                 0x0000000104f1c2a8 $s7Persona8AppModelC5startyyF + 120",
            "3   PersonaKit                          0x0000000105000010 0x105000000 + 16",
        ]
        let frames = ErrorReports.frames(callStackSymbols: symbols, appImages: ["Persona", "PersonaKit"])
        #expect(frames.map(\.function) == ["0x105000000 + 16", "$s7Persona8AppModelC5startyyF", "objc_exception_throw", "__exceptionPreprocess"])
        #expect(frames.map(\.module) == ["PersonaKit", "Persona.debug.dylib", "libobjc.A.dylib", "CoreFoundation"])
        #expect(frames.map(\.inApp) == [true, true, false, false])
        #expect(frames.allSatisfy { $0.file == nil })
        #expect(frames.map(\.address) == ["0x105000010", "0x104f1c2a8", "0x180087c3c", "0x1804b4f20"])
    }

    @Test func anExceptionListsTheLoadedImagesItsAddressesFallIn() throws {
        let addresses = Thread.callStackReturnAddresses.map(\.uintValue)
        let images = ErrorReports.images(addresses: addresses + addresses + [1])
        #expect(!images.isEmpty)
        #expect(Set(images.map(\.uuid)).count == images.count) // each once, the unmapped address none
        #expect(images.allSatisfy { ErrorReports.uuid($0.uuid) == $0.uuid && $0.address.hasPrefix("0x") && ($0.size ?? 0) > 0 })
        #expect(images.allSatisfy { !($0.name ?? "/").contains("/") && ["arm64", "arm64e", "x86_64"].contains($0.arch ?? "") })
        let e = NSException(name: .rangeException, reason: "r", userInfo: nil)
        let r = ErrorReports.report(exception: e, callStack: [], addresses: addresses)
        #expect(r.images?.count == ErrorReports.images(addresses: Array(addresses.prefix(ErrorReports.maxFrames))).count)
        #expect(ErrorReports.report(exception: e, callStack: []).images == nil)
    }

    @Test func aLongCallStackKeepsItsTopItsBottomAndPersonasFrames() {
        let symbols = (0..<100).map { "\($0)   \($0 == 70 ? "Persona" : "Lib")   0x00000001000000\(String(format: "%02x", $0)) f\($0) + 1" }
        let frames = ErrorReports.frames(callStackSymbols: symbols, appImages: ["Persona"])
        #expect(frames.count == ErrorReports.maxFrames)
        #expect(frames.last?.function == "f0" && frames.first?.function == "f99") // the throw, and how the thread got there
        #expect(frames.contains { $0.function == "f70" && $0.inApp == true })
        let left = frames.filter { $0.address == nil }
        #expect(!left.isEmpty && left.allSatisfy { $0.inApp == false && $0.module == nil && $0.function?.hasSuffix(" frames left out>") == true })
        #expect(frames.count - left.count + left.compactMap { leftOut($0.function) }.reduce(0, +) == 100)
    }

    @Test func anExceptionsImagesAreThoseOfTheFramesSent() {
        let addresses = Thread.callStackReturnAddresses.map(\.uintValue)
        let symbols = addresses.enumerated().map { "\($0.offset)   Lib   0x\(String($0.element, radix: 16)) f + 1" }
        let e = NSException(name: .rangeException, reason: "r", userInfo: nil)
        let r = ErrorReports.report(exception: e, callStack: symbols, addresses: [])
        let sent = r.exceptions?.first?.frames?.compactMap { $0.address.flatMap { UInt($0.dropFirst(2), radix: 16) } } ?? []
        #expect(!sent.isEmpty && r.images?.map(\.uuid) == ErrorReports.images(addresses: sent).map(\.uuid))
    }

    // MARK: Long stacks

    /// How many frames a left-out frame's function says it stands for.
    private func leftOut(_ function: String?) -> Int? {
        guard let f = function, f.hasPrefix("<") else { return nil }
        return Int(f.dropFirst().prefix { $0.isNumber })
    }

    /// Lines as text: a frame's name, or "-N" for N frames left out (with ": note" when there is one).
    private func text(_ lines: [ErrorReports.StackLine<String>]) -> [String] {
        lines.map { line in
            switch line {
            case .frame(let f): f
            case .omitted(let count, let note): "-\(count)" + (note.map { ": \($0)" } ?? "")
            }
        }
    }

    private func fit(_ frames: [String], limit: Int = ErrorReports.maxFrames) -> [ErrorReports.StackLine<String>] {
        ErrorReports.fit(frames.map { ErrorReports.StackLine<String>.frame($0) }, limit: limit, inApp: { $0.hasPrefix("app") }, name: { $0 })
    }

    @Test func aStackThatFitsIsSentAsItIs() {
        let frames = ["a", "b", "a", "b", "a", "b", "c"]
        #expect(text(fit(frames)) == frames)
        #expect(text(fit((0..<64).map { "f\($0)" })).count == 64)
    }

    @Test func aRecursionIsKeptOnceWithAFrameForItsRepeats() {
        // The hang the issue is about: SwiftUI on top, a two-frame UIKit recursion hundreds deep, the app's frame below it.
        let top = (0..<30).map { "swiftui\($0)" }
        let bottom = (0..<12).map { "runloop\($0)" }
        let frames = top + Array(repeating: ["uikit+48", "uikit+404"], count: 300).flatMap { $0 } + ["uikit+48", "app.view"] + bottom
        let lines = text(fit(frames))
        #expect(lines == top + ["uikit+48", "uikit+404", "-598: uikit+48, uikit+404 repeated 299 more times", "uikit+48", "app.view"] + bottom)
    }

    @Test func aOneFrameRecursionAndShortRepeatsAreFoldedOnlyWhereThatSavesAFrame() {
        let frames = ["a", "a"] + Array(repeating: "r", count: 100) + ["b", "c", "b", "c"]
        #expect(text(fit(frames)) == ["a", "a", "r", "-99: r repeated 99 more times", "b", "c", "-2: b, c repeated 1 more time"])
    }

    @Test func aStackStillTooLongKeepsItsTopItsBottomAndTheAppsFramesWithAFrameForEachGap() {
        let frames = (0..<500).map { $0 == 200 || $0 == 300 ? "app\($0)" : "f\($0)" }
        let lines = fit(frames)
        let t = text(lines)
        #expect(lines.count == ErrorReports.maxFrames)
        #expect(Array(t.prefix(ErrorReports.keptTop)) == (0..<ErrorReports.keptTop).map { "f\($0)" })
        #expect(Array(t.suffix(ErrorReports.keptBottom)) == (500 - ErrorReports.keptBottom..<500).map { "f\($0)" })
        #expect(t.contains("app200") && t.contains("app300"))
        // Every frame is either sent or counted once by the frame for its gap, and no two gap frames are side by side.
        let counts = lines.map { line -> Int in
            if case .omitted(let n, _) = line { n } else { 1 }
        }
        #expect(counts.reduce(0, +) == 500)
        #expect(!zip(t, t.dropFirst()).contains { $0.hasPrefix("-") && $1.hasPrefix("-") })
    }

    @Test func aFittedStackNeverPassesTheLimitAndAccountsForEveryFrame() {
        for n in [65, 100, 257, 1000] {
            for limit in [8, 24, 25, 64] {
                let frames = (0..<n).map { $0 % 7 == 3 ? "app\($0)" : "f\($0)" }
                let lines = fit(frames, limit: limit)
                let total = lines.reduce(0) { sum, line in
                    if case .omitted(let c, _) = line { sum + c } else { sum + 1 }
                }
                #expect(lines.count <= limit && total == n, "n \(n) limit \(limit): \(lines.count) lines, \(total) frames")
            }
        }
    }

    @Test func anUncaughtExceptionBecomesAFatalCrashForTheNextLaunch() {
        let e = NSException(name: .rangeException, reason: "index 5 beyond bounds", userInfo: nil)
        let r = ErrorReports.report(exception: e, callStack: ["0   Persona   0x0000000100000000 f + 1"], at: now)
        #expect(r.kind == "crash" && r.level == "fatal" && r.previousLaunch == true)
        #expect(r.message == "NSRangeException")
        #expect(r.exceptions?.first?.type == "NSRangeException")
        #expect(r.exceptions?.first?.value == "index 5 beyond bounds")
        #expect(r.exceptions?.first?.frames?.first?.inApp == true)
        let long = NSException(name: .genericException, reason: String(repeating: "y", count: 4000), userInfo: nil)
        #expect((ErrorReports.report(exception: long, callStack: [], at: now).exceptions?.first?.value?.utf8.count ?? 0) <= ErrorReports.maxText)
    }
}

/// A transport whose first request waits for `release`; later ones go through at once.
private actor HeldPosts {
    private(set) var count = 0
    private var held: CheckedContinuation<Void, Never>?

    func arrive() async {
        count += 1
        if count == 1 { await withCheckedContinuation { held = $0 } }
    }

    func release() {
        held?.resume()
        held = nil
    }
}
