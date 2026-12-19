import Foundation
import MetricKit

/// MetricKit for Developing Persona (#9460, closes #4265): while the switch is on, the system's daily metric payloads
/// (CPU, run time, network, disk, GPU, display, animation, responsiveness, memory, exits, cellular) and its diagnostic
/// payloads (crashes, hangs, CPU and disk-write exceptions, with unsymbolicated call stacks) are kept as delivered,
/// with any text in them scrubbed. Turning the switch on also keeps what the system still has from before
/// (`pastPayloads`, `pastDiagnosticPayloads`).
nonisolated final class DevMetrics: NSObject, MXMetricManagerSubscriber, @unchecked Sendable {
    static let shared = DevMetrics(store: .shared)

    let store: DevStore

    init(store: DevStore) { self.store = store }

    /// Maximum JSON container depth accepted by `scrubbed(_:)` (>16,000 call-stack frames, while bounding malformed input).
    static let maxScrubDepth = 32_768

    func start() {
        let manager = MXMetricManager.shared
        manager.add(self)
        let metrics = manager.pastPayloads
        let diagnostics = manager.pastDiagnosticPayloads
        guard !metrics.isEmpty || !diagnostics.isEmpty else { return }
        let box = LargeStack.Box((metrics, diagnostics))
        Self.onLargeStack(wait: false) { [self] in
            for p in box.value.0 { self.keep(p) }
            for p in box.value.1 { self.keep(p) }
        }
    }

    func stop() { MXMetricManager.shared.remove(self) }

    func didReceive(_ payloads: [MXMetricPayload]) {
        guard !payloads.isEmpty else { return }
        let box = LargeStack.Box(payloads)
        Self.onLargeStack(wait: true) { [self] in
            for p in box.value { self.keep(p) }
        }
    }

    func didReceive(_ payloads: [MXDiagnosticPayload]) {
        guard !payloads.isEmpty else { return }
        let box = LargeStack.Box(payloads)
        Self.onLargeStack(wait: true) { [self] in
            for p in box.value { self.keep(p) }
        }
    }

    private func keep(_ payload: MXMetricPayload) {
        keepMetric(begin: payload.timeStampBegin, end: payload.timeStampEnd) {
            payload.jsonRepresentation()
        }
    }

    private func keep(_ payload: MXDiagnosticPayload) {
        keepDiagnostic(payload.jsonRepresentation(), ended: payload.timeStampEnd)
    }

    /// Writes one metric payload unless its file is already on disk, skipping `makeJSON` and scrubbing on repeats.
    func keepMetric(begin: Date, end: Date, makeJSON: () -> Data) {
        let name = "metrics-\(Self.name(begin))-\(Self.name(end)).json"
        guard !store.hasMetric(name: name) else { return }
        store.writeMetric(Self.scrubbed(makeJSON()), name: name)
    }

    /// Writes one diagnostic payload unless its digest is already on disk, skipping scrubbing on repeats.
    func keepDiagnostic(_ json: Data, ended: Date) {
        // Several can share an end: the bytes tell them apart.
        let name = "diagnostics-\(Self.name(ended))-\(Self.digest(json)).json"
        guard !store.hasMetric(name: name) else { return }
        store.writeMetric(Self.scrubbed(json), name: name)
    }

    static func name(_ date: Date) -> String {
        date.formatted(.iso8601.year().month().day().dateSeparator(.omitted).time(includingFractionalSeconds: false).timeSeparator(.omitted))
    }

    /// A short, stable tag for some bytes (FNV-1a).
    static func digest(_ data: Data) -> String {
        var hash: UInt64 = 0xcbf29ce484222325
        for byte in data { hash = (hash ^ UInt64(byte)) &* 0x100000001b3 }
        return String(hash, radix: 16)
    }

    /// The payload's JSON with every string through `DevScrub.text` (an exception's reason can carry anything); numbers,
    /// binary names and addresses stay as they are. Bytes that aren't JSON stay out.
    ///
    /// Iterative (heap-backed stack, O(1) call stack): Foundation's `JSONSerialization.data(options: [.sortedKeys, ...])`
    /// overflows a 512 KB background thread stack around 118 nested `subFrames`, and `JSONSerialization.jsonObject`
    /// rejects payloads deeper than 512 JSON containers (~253 frames), discarding valid deep crash stacks (#18817).
    static func scrubbed(_ json: Data) -> Data {
        json.withUnsafeBytes { raw in
            let bytes = raw.bindMemory(to: UInt8.self)
            var scrubber = JSONScrubber(bytes: bytes, kept: kept, maxDepth: maxScrubDepth)
            return scrubber.run() ?? Data("{}".utf8)
        }
    }

    /// Keys whose strings are the system's own identifiers (binary names and UUIDs, versions, device types), kept whole.
    private static let kept: Set<String> = ["binaryName", "binaryUUID", "appVersion", "appBuildVersion", "osVersion", "deviceType",
                                           "platformArchitecture", "regionFormat", "bundleIdentifier", "metaVersion", "timeStampBegin",
                                           "timeStampEnd", "terminationReason", "exceptionType", "exceptionCode", "signal",
                                           "virtualMemoryRegionInfo", "callStackPerThread", "lowPowerModeEnabled", "isTestFlightApp"]

    /// Payload serialization (`p.jsonRepresentation()`) on a 4 MB stack: the system's own JSON serializer walks a deep
    /// call-stack tree recursively, while `scrubbed(_:)` itself uses O(1) call stack.
    private static func onLargeStack(wait: Bool, _ work: @escaping @Sendable () -> Void) {
        LargeStack.run(name: "persona.dev-mode.metrickit", wait: wait, work)
    }

    /// Iterative RFC 8259 JSON validator and string-value scrubber: O(1) call-stack depth regardless of nesting.
    private struct JSONScrubber {
        private enum Container {
            case object(key: String?)
            case array(key: String?)

            var activeKey: String? {
                switch self {
                case .object(let key), .array(let key): key
                }
            }
        }

        private enum Expect {
            case value
            case objectKeyOrEnd
            case objectKey
            case arrayValueOrEnd
            case afterValue
        }

        private static let maxIndentDepth = 8
        private static let hexDigits: [UInt8] = Array("0123456789ABCDEF".utf8)

        let bytes: UnsafeBufferPointer<UInt8>
        let kept: Set<String>
        let maxDepth: Int
        var index = 0
        var out: [UInt8] = []

        init(bytes: UnsafeBufferPointer<UInt8>, kept: Set<String>, maxDepth: Int) {
            self.bytes = bytes
            self.kept = kept
            self.maxDepth = maxDepth
            self.out.reserveCapacity(bytes.count)
        }

        mutating func run() -> Data? {
            skipWhitespace()
            guard index < bytes.count else { return nil }

            var stack: [Container] = []
            var expect: Expect

            switch bytes[index] {
            case 0x7B: // {
                index += 1
                stack.append(.object(key: nil))
                out.append(0x7B)
                expect = .objectKeyOrEnd
            case 0x5B: // [
                index += 1
                stack.append(.array(key: nil))
                out.append(0x5B)
                expect = .arrayValueOrEnd
            default:
                return nil
            }

            while true {
                skipWhitespace()
                switch expect {
                case .objectKeyOrEnd:
                    guard index < bytes.count else { return nil }
                    if bytes[index] == 0x7D { // }
                        index += 1
                        stack.removeLast()
                        out.append(0x7D)
                        expect = .afterValue
                        continue
                    }
                    guard parseObjectKey(&stack, first: true) else { return nil }
                    expect = .value

                case .objectKey:
                    guard parseObjectKey(&stack, first: false) else { return nil }
                    expect = .value

                case .arrayValueOrEnd:
                    guard index < bytes.count else { return nil }
                    if bytes[index] == 0x5D { // ]
                        index += 1
                        stack.removeLast()
                        out.append(0x5D)
                        expect = .afterValue
                        continue
                    }
                    appendNewlineIndent(stack.count)
                    expect = .value

                case .value:
                    guard index < bytes.count else { return nil }
                    switch bytes[index] {
                    case 0x7B: // {
                        guard stack.count < maxDepth else { return nil }
                        index += 1
                        stack.append(.object(key: nil))
                        out.append(0x7B)
                        expect = .objectKeyOrEnd
                    case 0x5B: // [
                        guard stack.count < maxDepth else { return nil }
                        let inherited = stack.last?.activeKey
                        index += 1
                        stack.append(.array(key: inherited))
                        out.append(0x5B)
                        expect = .arrayValueOrEnd
                    case 0x22: // "
                        guard let text = parseString() else { return nil }
                        let key = stack.last?.activeKey
                        let clean = key.map(kept.contains) == true ? text : DevScrub.text(text)
                        appendJSONString(clean)
                        expect = .afterValue
                    case 0x74: // t
                        guard copyLiteral([0x74, 0x72, 0x75, 0x65]) else { return nil } // true
                        expect = .afterValue
                    case 0x66: // f
                        guard copyLiteral([0x66, 0x61, 0x6C, 0x73, 0x65]) else { return nil } // false
                        expect = .afterValue
                    case 0x6E: // n
                        guard copyLiteral([0x6E, 0x75, 0x6C, 0x6C]) else { return nil } // null
                        expect = .afterValue
                    case 0x2D, 0x30...0x39:
                        guard copyNumber() else { return nil }
                        expect = .afterValue
                    default:
                        return nil
                    }

                case .afterValue:
                    guard let container = stack.last else {
                        guard index == bytes.count else { return nil }
                        return Data(out)
                    }
                    guard index < bytes.count else { return nil }
                    switch container {
                    case .object:
                        switch bytes[index] {
                        case 0x2C: // ,
                            index += 1
                            out.append(0x2C)
                            appendNewlineIndent(stack.count)
                            expect = .objectKey
                        case 0x7D: // }
                            index += 1
                            stack.removeLast()
                            appendNewlineIndent(stack.count)
                            out.append(0x7D)
                            expect = .afterValue
                        default:
                            return nil
                        }
                    case .array:
                        switch bytes[index] {
                        case 0x2C: // ,
                            index += 1
                            out.append(0x2C)
                            appendNewlineIndent(stack.count)
                            expect = .value
                        case 0x5D: // ]
                            index += 1
                            stack.removeLast()
                            appendNewlineIndent(stack.count)
                            out.append(0x5D)
                            expect = .afterValue
                        default:
                            return nil
                        }
                    }
                }
            }
        }

        private mutating func parseObjectKey(_ stack: inout [Container], first: Bool) -> Bool {
            guard index < bytes.count, bytes[index] == 0x22, let key = parseString() else { return false }
            skipWhitespace()
            guard index < bytes.count, bytes[index] == 0x3A else { return false } // :
            index += 1
            stack[stack.count - 1] = .object(key: key)
            if first { appendNewlineIndent(stack.count) }
            appendJSONString(key)
            out.append(contentsOf: [0x20, 0x3A, 0x20]) // " : "
            return true
        }

        private mutating func skipWhitespace() {
            while index < bytes.count {
                switch bytes[index] {
                case 0x20, 0x09, 0x0A, 0x0D: index += 1
                default: return
                }
            }
        }

        private mutating func appendNewlineIndent(_ depth: Int) {
            out.append(0x0A)
            let spaces = min(depth, Self.maxIndentDepth) * 2
            if spaces > 0 {
                for _ in 0..<spaces { out.append(0x20) }
            }
        }

        private mutating func copyLiteral(_ literal: [UInt8]) -> Bool {
            guard index + literal.count <= bytes.count else { return false }
            for offset in 0..<literal.count where bytes[index + offset] != literal[offset] { return false }
            out.append(contentsOf: literal)
            index += literal.count
            return true
        }

        private mutating func copyNumber() -> Bool {
            let start = index
            if index < bytes.count, bytes[index] == 0x2D { index += 1 }
            guard index < bytes.count else { return false }
            if bytes[index] == 0x30 {
                index += 1
            } else if (0x31...0x39).contains(bytes[index]) {
                index += 1
                while index < bytes.count, (0x30...0x39).contains(bytes[index]) { index += 1 }
            } else {
                return false
            }
            if index < bytes.count, bytes[index] == 0x2E {
                index += 1
                guard index < bytes.count, (0x30...0x39).contains(bytes[index]) else { return false }
                while index < bytes.count, (0x30...0x39).contains(bytes[index]) { index += 1 }
            }
            if index < bytes.count, bytes[index] == 0x65 || bytes[index] == 0x45 {
                index += 1
                if index < bytes.count, bytes[index] == 0x2B || bytes[index] == 0x2D { index += 1 }
                guard index < bytes.count, (0x30...0x39).contains(bytes[index]) else { return false }
                while index < bytes.count, (0x30...0x39).contains(bytes[index]) { index += 1 }
            }
            out.append(contentsOf: bytes[start..<index])
            return true
        }

        private mutating func parseString() -> String? {
            guard index < bytes.count, bytes[index] == 0x22 else { return nil }
            index += 1
            var rawStart = index
            var decoded: [UInt8] = []
            var hasEscapes = false

            while index < bytes.count {
                let b = bytes[index]
                if b == 0x22 {
                    let slice = bytes[rawStart..<index]
                    index += 1
                    if !hasEscapes {
                        return String(bytes: slice, encoding: .utf8)
                    }
                    decoded.append(contentsOf: slice)
                    return String(bytes: decoded, encoding: .utf8)
                }
                if b < 0x20 { return nil }
                if b == 0x5C {
                    if !hasEscapes {
                        hasEscapes = true
                        decoded.reserveCapacity(64)
                    }
                    decoded.append(contentsOf: bytes[rawStart..<index])
                    index += 1
                    guard index < bytes.count else { return nil }
                    switch bytes[index] {
                    case 0x22: decoded.append(0x22); index += 1
                    case 0x5C: decoded.append(0x5C); index += 1
                    case 0x2F: decoded.append(0x2F); index += 1
                    case 0x62: decoded.append(0x08); index += 1
                    case 0x66: decoded.append(0x0C); index += 1
                    case 0x6E: decoded.append(0x0A); index += 1
                    case 0x72: decoded.append(0x0D); index += 1
                    case 0x74: decoded.append(0x09); index += 1
                    case 0x75:
                        index += 1
                        guard let u1 = readHex4() else { return nil }
                        if (0xD800...0xDBFF).contains(u1) {
                            guard index + 2 <= bytes.count, bytes[index] == 0x5C, bytes[index + 1] == 0x75 else { return nil }
                            index += 2
                            guard let u2 = readHex4(), (0xDC00...0xDFFF).contains(u2) else { return nil }
                            let codePoint = 0x10000 + (UInt32(u1 - 0xD800) << 10) + UInt32(u2 - 0xDC00)
                            guard let scalar = UnicodeScalar(codePoint) else { return nil }
                            decoded.append(contentsOf: scalar.utf8)
                        } else if (0xDC00...0xDFFF).contains(u1) {
                            return nil
                        } else {
                            guard let scalar = UnicodeScalar(u1) else { return nil }
                            decoded.append(contentsOf: scalar.utf8)
                        }
                    default:
                        return nil
                    }
                    rawStart = index
                } else {
                    index += 1
                }
            }
            return nil
        }

        private mutating func readHex4() -> UInt16? {
            guard index + 4 <= bytes.count else { return nil }
            var value: UInt16 = 0
            for _ in 0..<4 {
                let b = bytes[index]
                let digit: UInt16
                switch b {
                case 0x30...0x39: digit = UInt16(b - 0x30)
                case 0x41...0x46: digit = UInt16(b - 0x41 + 10)
                case 0x61...0x66: digit = UInt16(b - 0x61 + 10)
                default: return nil
                }
                value = (value << 4) | digit
                index += 1
            }
            return value
        }

        private mutating func appendJSONString(_ text: String) {
            out.append(0x22)
            for b in text.utf8 {
                switch b {
                case 0x22: out.append(contentsOf: [0x5C, 0x22])
                case 0x5C: out.append(contentsOf: [0x5C, 0x5C])
                case 0x08: out.append(contentsOf: [0x5C, 0x62])
                case 0x0C: out.append(contentsOf: [0x5C, 0x66])
                case 0x0A: out.append(contentsOf: [0x5C, 0x6E])
                case 0x0D: out.append(contentsOf: [0x5C, 0x72])
                case 0x09: out.append(contentsOf: [0x5C, 0x74])
                case 0x00..<0x20:
                    out.append(contentsOf: [0x5C, 0x75, 0x30, 0x30, Self.hexDigits[Int(b >> 4)], Self.hexDigits[Int(b & 0x0F)]])
                default:
                    out.append(b)
                }
            }
            out.append(0x22)
        }
    }
}
