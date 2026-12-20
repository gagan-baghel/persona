import Foundation
import Testing
@testable import Persona
import PersonaWire

/// MetricKit's crash, hang and launch diagnostics as error reports (#34775, docs/apple/ios.md "Error reports"): the
/// call-stack tree read without recursion, what each kind becomes, and what never leaves the device.
struct MetricKitReportsTests {
    private let now = Date(timeIntervalSince1970: 1_750_000_000)
    private let app = MetricKitReports.App(bundleIdentifier: "com.example.persona", images: ["Persona", "PersonaKit"], pid: 4242)

    private static let imageNames = ["libswiftCore.dylib", "Persona", "PersonaKit", "SwiftUICore", "UIKitCore", "libsystem_kernel.dylib"]

    /// An image's UUID as MetricKit writes it (upper case) and where the fixtures load it.
    private func uuid(_ image: String) -> String {
        String(format: "0A1B2C3D-0000-4000-8000-%012X", (Self.imageNames.firstIndex(of: image) ?? 99) + 1)
    }

    private func base(_ image: String) -> UInt64 { 0x1_0000_0000 + UInt64((Self.imageNames.firstIndex(of: image) ?? 99) + 1) * 0x100_0000 }

    /// One frame's JSON around `inner` (its caller's frames), keys in MetricKit's order or with `subFrames` first.
    private func frame(_ image: String, _ offset: Int, inner: String? = nil, subFramesFirst: Bool = false) -> String {
        let fields = #""binaryName":"\#(image)","binaryUUID":"\#(uuid(image))","offsetIntoBinaryTextSegment":\#(offset),"sampleCount":1,"address":\#(base(image) + UInt64(offset))"#
        guard let inner else { return "{\(fields)}" }
        return subFramesFirst ? #"{"subFrames":[\#(inner)],\#(fields)}"# : #"{\#(fields),"subFrames":[\#(inner)]}"#
    }

    /// A stack innermost first as nested frames.
    private func stack(_ frames: [(String, Int)], subFramesFirst: Bool = false) -> String {
        var json: String?
        for (image, offset) in frames.reversed() { json = frame(image, offset, inner: json, subFramesFirst: subFramesFirst) }
        return json ?? ""
    }

    private func tree(_ threads: [(attributed: Bool, root: String)]) -> Data {
        let stacks = threads.map { #"{"threadAttributed":\#($0.attributed),"callStackRootFrames":[\#($0.root)]}"# }
        return Data(#"{"callStackPerThread":true,"callStacks":[\#(stacks.joined(separator: ","))]}"#.utf8)
    }

    private let crashed: [(String, Int)] = [("libswiftCore.dylib", 100), ("Persona", 2000), ("PersonaKit", 300),
                                            ("SwiftUICore", 40), ("UIKitCore", 50), ("Persona", 10)]

    private func crash(_ tree: Data? = nil) -> MetricKitReports.Diagnostic {
        var d = MetricKitReports.Diagnostic(kind: .crash, callStackTree: tree ?? self.tree([(false, stack([("libsystem_kernel.dylib", 7)])),
                                                                                            (true, stack(crashed))]), time: now)
        d.appVersion = "1.4.0"
        d.appBuild = "612"
        d.osVersion = "iPhone OS 18.6 (22G86)"
        d.deviceType = "iPhone17,1"
        d.pid = 812
        d.exceptionType = 6
        d.exceptionCode = 1
        d.signal = 5
        return d
    }

    // MARK: Call-stack tree

    @Test func theAttributedThreadIsTheStackInnermostLast() throws {
        let r = try #require(MetricKitReports.report(crash(), app: app))
        let frames = try #require(r.exceptions?.first?.frames)
        #expect(frames.map(\.function) == ["Persona + 10", "UIKitCore + 50", "SwiftUICore + 40", "PersonaKit + 300",
                                           "Persona + 2000", "libswiftCore.dylib + 100"])
        #expect(frames.map(\.module) == ["Persona", "UIKitCore", "SwiftUICore", "PersonaKit", "Persona", "libswiftCore.dylib"])
        #expect(frames.map(\.inApp) == [true, false, false, true, true, false])
        #expect(frames.allSatisfy { $0.file == nil && $0.line == nil })
        #expect(frames.map(\.address) == crashed.reversed().map { ErrorReports.hex(base($0.0) + UInt64($0.1)) })
    }

    @Test func eachImageTheFramesRunThroughIsListedOnceWithItsLoadAddress() throws {
        var d = crash()
        d.arch = "arm64e"
        let r = try #require(MetricKitReports.report(d, app: app))
        let images = try #require(r.images)
        #expect(images.map(\.name) == ["libswiftCore.dylib", "Persona", "PersonaKit", "SwiftUICore", "UIKitCore"])
        #expect(images.map(\.uuid) == images.compactMap(\.name).map { uuid($0).lowercased() })
        #expect(images.map(\.address) == images.compactMap(\.name).map { ErrorReports.hex(base($0)) })
        #expect(images.allSatisfy { $0.arch == "arm64e" && $0.size == nil })
        // The other thread's image is not listed: only the frames sent are symbolicated.
        #expect(!images.contains { $0.name == "libsystem_kernel.dylib" })
    }

    @Test func aFrameWithoutAUUIDOrAnAddressListsNoImage() throws {
        let json = Data(#"{"callStacks":[{"threadAttributed":true,"callStackRootFrames":[{"binaryName":"A","binaryUUID":"not a uuid","offsetIntoBinaryTextSegment":5,"address":105,"subFrames":[{"binaryName":"B","binaryUUID":"\#(uuid("Persona"))","offsetIntoBinaryTextSegment":5}]}]}]}"#.utf8)
        let stack = MetricKitReports.stack(json, images: [])
        #expect(stack.frames.map(\.address) == [nil, "0x69"])
        #expect(stack.images.isEmpty)
        #expect(ErrorReports.uuid("70b89f2716343580a69557cdb41d7743") == "70b89f27-1634-3580-a695-57cdb41d7743")
        #expect(ErrorReports.uuid("70B89F27-1634-3580-A695-57CDB41D7743") == "70b89f27-1634-3580-a695-57cdb41d7743")
        #expect(ErrorReports.uuid("70b89f27") == nil && ErrorReports.uuid("zzb89f2716343580a69557cdb41d7743") == nil)
        #expect(ErrorReports.hex(0) == "0x0" && ErrorReports.hex(UInt64.max) == "0xffffffffffffffff")
    }

    @Test func aFrameReadsTheSameWhateverTheKeyOrder() {
        let a = CallStackTree.threads(tree([(true, stack(crashed))]), limit: 64)
        let b = CallStackTree.threads(tree([(true, stack(crashed, subFramesFirst: true))]), limit: 64)
        #expect(a != nil && a == b)
        #expect(a?.first?.frames.first == CallStackTree.Frame(image: "libswiftCore.dylib", uuid: uuid("libswiftCore.dylib"),
                                                                offset: 100, address: base("libswiftCore.dylib") + 100))
    }

    @Test func aStackOverflowsThousandsOfFramesAreReadWithoutRecursion() throws {
        let depth = 20_000
        var json = ""
        for i in 0..<depth { json += #"{"binaryName":"Persona","offsetIntoBinaryTextSegment":\#(i),"subFrames":["# }
        json += #"{"binaryName":"dyld","offsetIntoBinaryTextSegment":1}"#
        json += String(repeating: "]}", count: depth)
        let data = tree([(true, json)])
        let threads = try #require(CallStackTree.threads(data, limit: ErrorReports.maxFrames))
        #expect(threads.first?.frames.count == ErrorReports.maxFrames)
        #expect(threads.first?.frames.first?.offset == 0) // the top of the stack, where it overflowed
        #expect(threads.first?.unread == depth + 1 - ErrorReports.maxFrames)
        let frames = MetricKitReports.frames(data, images: app.images)
        #expect(frames.count == ErrorReports.maxFrames && frames.last?.function == "Persona + 0")
        #expect(frames.first?.function == "dyld + 1") // and its bottom: the whole path is read
    }

    @Test func aStackLongerThanItIsReadEndsInAFrameCountingTheRest() throws {
        var json = ""
        for i in 0..<100 { json += #"{"binaryName":"Lib","offsetIntoBinaryTextSegment":\#(i),"subFrames":["# }
        json += #"{"binaryName":"dyld","offsetIntoBinaryTextSegment":1}"# + String(repeating: "]}", count: 100)
        let threads = try #require(CallStackTree.threads(tree([(true, json)]), limit: 10))
        #expect(threads.first?.frames.map(\.offset) == (0..<10).map { UInt64($0) } && threads.first?.unread == 91)
        // Past the limit, a frame's own fields are not read into the frames before it.
        #expect(threads.first?.frames.allSatisfy { $0.image == "Lib" } == true)
    }

    @Test func aHangDeepInARecursionKeepsTheAppsFramesBelowIt() throws {
        // A watchdog kill of a hung main thread: SwiftUI on top, a UIKit layout recursion hundreds of frames deep, then
        // the app's frame that started it and the run loop.
        let top = (0..<30).map { ("SwiftUICore", 1000 + $0) }
        let recursion = Array(repeating: [("UIKitCore", 4096), ("UIKitCore", 8192)], count: 400).flatMap { $0 }
        let below = [("Persona", 2000)] + (0..<12).map { ("libswiftCore.dylib", 500 + $0) }
        var d = crash(tree([(true, stack(top + recursion + below))]))
        d.exceptionType = 10
        d.signal = 9
        let r = try #require(MetricKitReports.report(d, app: app))
        let frames = try #require(r.exceptions?.first?.frames)
        #expect(frames.count <= ErrorReports.maxFrames)
        #expect(frames.first?.function == "libswiftCore.dylib + 511" && frames.last?.function == "SwiftUICore + 1000")
        #expect(frames.contains { $0.function == "Persona + 2000" && $0.inApp == true })
        #expect(frames.contains { $0.function == "<798 frames left out: UIKitCore + 4096, UIKitCore + 8192 repeated 399 more times>" })
        #expect(r.images?.map(\.name) == ["SwiftUICore", "UIKitCore", "Persona", "libswiftCore.dylib"])
    }

    @Test func onlyTheFirstChildPathIsAStack() throws {
        // A sampled tree (CPU exceptions): a second root and a second child are other samples, not this stack.
        let sampled = #"{"binaryName":"A","offsetIntoBinaryTextSegment":1,"subFrames":[\#(frame("B", 2)),\#(frame("C", 3))]},\#(frame("D", 4))"#
        let threads = try #require(CallStackTree.threads(tree([(false, sampled)]), limit: 64))
        #expect(threads.first?.frames.map(\.image) == ["A", "B"])
    }

    @Test func whatIsNotJSONHasNoFrames() {
        for bad in ["", "{", #"{"callStacks":[}"#, #"{"callStacks":[{"callStackRootFrames":[{"binaryName":"A"]}]}"#, "{} {}", "nul"] {
            #expect(CallStackTree.threads(Data(bad.utf8), limit: 64) == nil, "\(bad)")
        }
        var d = crash(Data("not json".utf8))
        d.terminationReason = nil
        #expect(MetricKitReports.report(d, app: app)?.exceptions?.first?.frames == nil)
    }

    @Test func escapedStringsAreDecoded() {
        let json = Data(#"{"callStacks":[{"threadAttributed":true,"callStackRootFrames":[{"binaryName":"Lib\u0041\/x \ud83d\ude00","offsetIntoBinaryTextSegment":5}]}]}"#.utf8)
        #expect(CallStackTree.threads(json, limit: 64)?.first?.frames.first?.image == "LibA/x 😀")
    }

    // MARK: Reports

    @Test func aSignalCrashNamesTheExceptionAndTheSignal() throws {
        let r = try #require(MetricKitReports.report(crash(), app: app))
        #expect(r.kind == "crash" && r.level == "fatal" && r.previousLaunch == true)
        #expect(r.exceptions?.first?.type == "EXC_BREAKPOINT (SIGTRAP)" && r.message == "EXC_BREAKPOINT (SIGTRAP)")
        #expect(r.exceptions?.first?.value == "code 1")
        #expect(r.source == ErrorReports.source && r.time == "2025-06-15T15:06:40Z")
        #expect(r.release == "1.4.0" && r.build == "612" && r.osVersion == "18.6" && r.deviceModel == "iPhone17,1")
        #expect(r.tags == ["mechanism": "metrickit"])
        #expect(r.id.hasPrefix("mk-") && r.id.count <= 64)
        #expect(MetricKitReports.crashType(exception: 1, signal: 11) == "EXC_BAD_ACCESS (SIGSEGV)")
        #expect(MetricKitReports.crashType(exception: nil, signal: 6) == "SIGABRT")
        #expect(MetricKitReports.crashType(exception: 99, signal: nil) == "EXC_99")
        #expect(MetricKitReports.crashType(exception: nil, signal: nil) == "Crash")
    }

    @Test func theSameDiagnosticIsTheSameReport() throws {
        let a = try #require(MetricKitReports.report(crash(), app: app))
        let b = try #require(MetricKitReports.report(crash(), app: app))
        var other = crash()
        other.pid = 813
        let c = try #require(MetricKitReports.report(other, app: app))
        #expect(a.id == b.id && a.id != c.id)
    }

    @Test func theTerminationReasonLosesTheAppsIdentifierAndPaths() throws {
        var d = crash()
        d.exceptionType = 10
        d.signal = 9
        d.terminationReason = "Namespace FRONTBOARD, Code 2343432205 <RBSTerminateContext| domain:10 code:0x8BADF00D "
            + "explanation:scene-update watchdog transgression: application<com.example.persona>:812 exhausted real time; "
            + "image /private/var/containers/Bundle/Application/0A1B2C3D-0000-4000-8000-00000000AAAA/Persona.app/Persona, "
            + "home /var/mobile/Containers/Data/Application/0A1B2C3D-0000-4000-8000-00000000BBBB/Library and "
            + "widget COM.EXAMPLE.PERSONA.Widgets"
        let r = try #require(MetricKitReports.report(d, app: app))
        let value = try #require(r.exceptions?.first?.value)
        #expect(value.hasPrefix("code 1; Namespace FRONTBOARD"))
        #expect(value.contains("application<<app>>:812") && value.contains("image Persona,") && value.contains("home Library and"))
        #expect(value.contains("widget <app>.Widgets"))
        let sent = String(decoding: try JSON.encoder.encode(r), as: UTF8.self)
        for leak in ["com.example", "COM.EXAMPLE", "/var/", "/private/", "0A1B2C3D", "Containers"] {
            #expect(!sent.contains(leak), "\(leak)")
        }
    }

    @Test func anObjectiveCExceptionKeepsItsNameAndFormatNeverItsArguments() throws {
        var d = crash()
        d.exceptionType = 10
        d.signal = 6
        d.objcExceptionName = "NSRangeException"
        d.objcExceptionFormat = "*** -[__NSArrayM objectAtIndex:]: index %lu beyond bounds [0 .. %lu]"
        let r = try #require(MetricKitReports.report(d, app: app))
        #expect(r.message == "NSRangeException" && r.exceptions?.first?.type == "NSRangeException")
        #expect(r.exceptions?.first?.value == d.objcExceptionFormat)
    }

    @Test func aHangOfASecondOrMoreIsAnANRWarning() throws {
        var d = MetricKitReports.Diagnostic(kind: .hang, callStackTree: tree([(true, stack(crashed))]), time: now)
        d.duration = 0.9
        #expect(MetricKitReports.report(d, app: app) == nil)
        d.duration = 2.46
        let r = try #require(MetricKitReports.report(d, app: app))
        #expect(r.kind == "anr" && r.level == "warning" && r.message == "The app hung for 2.5 s")
        #expect(r.exceptions?.first?.type == "Hang" && r.exceptions?.first?.frames?.count == crashed.count)
        #expect(r.previousLaunch == true) // no pid: from an earlier run, as MetricKit delivers them
    }

    @Test func aSlowLaunchIsAnANRWarning() throws {
        var d = MetricKitReports.Diagnostic(kind: .launch, callStackTree: tree([(true, stack(crashed))]), time: now)
        d.duration = 4
        d.pid = app.pid
        let r = try #require(MetricKitReports.report(d, app: app))
        #expect(r.kind == "anr" && r.level == "warning" && r.message == "Launch took 4.0 s")
        #expect(r.exceptions?.first?.type == "Slow launch" && r.previousLaunch == nil) // this run's
    }

    @Test func theProcessIsTaggedWhenTheSystemNamesIt() throws {
        var d = crash()
        d.bundleIdentifier = "com.example.persona"
        #expect(MetricKitReports.report(d, app: app)?.tags?["process"] == "app")
        d.bundleIdentifier = "com.example.persona.widgets"
        #expect(MetricKitReports.report(d, app: app)?.tags?["process"] == "extension")
    }

    @Test func aTimeAheadOfNowIsNow() throws {
        var d = crash()
        d.time = Date().addingTimeInterval(3600)
        let r = try #require(MetricKitReports.report(d, app: app))
        #expect(try #require(ErrorReports.date(r.time)) <= Date())
    }

    // MARK: The handler's exception, once

    @Test func anExceptionTheHandlerWroteIsNotWrittenAgain() {
        let dir = URL.temporaryDirectory.appending(path: "error-reports-" + UUID().uuidString)
        let queue = ErrorReportQueue(directory: dir, now: { Date() })
        let reporter = MetricKitReporter(queue: queue)
        var d = crash()
        d.time = Date() // within the queue's seven days
        d.objcExceptionName = "NSInvalidArgumentException"
        d.objcExceptionFormat = "unrecognized selector"
        queue.noteException(pid: 812, name: "NSInvalidArgumentException")
        reporter.keep(d)
        #expect(queue.pending().isEmpty)
        reporter.keep(d) // the note went with the first: the system's next one is reported
        #expect(queue.pending().count == 1)
        queue.noteException(pid: 812, name: "NSGenericException")
        #expect(queue.takeExceptionNote(pid: 812, name: "NSInvalidArgumentException") == false)
        #expect(queue.takeExceptionNote(pid: 812, name: "NSGenericException") == false) // gone with the first ask
    }

    @Test func aShortHangIsNotWritten() {
        let dir = URL.temporaryDirectory.appending(path: "error-reports-" + UUID().uuidString)
        let queue = ErrorReportQueue(directory: dir, now: { Date() })
        var d = MetricKitReports.Diagnostic(kind: .hang, callStackTree: Data(), time: Date())
        d.duration = 0.3
        MetricKitReporter(queue: queue).keep(d)
        #expect(queue.pending().isEmpty)
    }
}
