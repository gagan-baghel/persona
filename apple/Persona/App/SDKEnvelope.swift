import Foundation

/// What the Sentry SDK's envelopes may carry when they leave the phone (#35649, docs/apple/ios.md "Sentry SDK"): every
/// envelope passes through here on its way to the server (`SDKTelemetry`), which forwards it as it is. The SDK's own
/// options already leave out screenshots, the view hierarchy, session replay, network breadcrumbs and HTTP spans; this
/// is the last line, on the bytes, so whatever an SDK release adds is held to the same rule as the app's error reports:
/// no install or device id, no account, no bundle identifier, no path on the device, no text the user wrote.
///
/// An envelope is a JSON header line, then for each item a JSON header line and its payload (`length` bytes, or up to the
/// next newline). Only the items the server forwards are kept, each payload rewritten; anything else is dropped.
nonisolated enum SDKEnvelope {
    /// The item types kept: errors and hangs (`event`), traces (`transaction`), release health (`session`,
    /// `sessions`) and the SDK's counts of what it dropped (`client_report`). Attachments, replays, profiles and logs
    /// are never sent.
    static let keptItems: Set<String> = ["event", "transaction", "session", "sessions", "client_report"]

    /// Breadcrumb categories kept: screens, the app's and the device's state, and the app's own (`persona.*`) and the
    /// SDK's (`sentry.*`) marks. Others (console lines, network, taps that carry a button's title) are dropped.
    static let keptCrumbs: Set<String> = ["navigation", "ui.lifecycle", "app.lifecycle", "device.orientation", "device.event",
                                          "network.event"]

    /// The breadcrumb data keys kept: names the code chose, never a title or text on the screen.
    static let keptCrumbData: Set<String> = ["screen", "action", "state", "position", "connectivity", "from", "to"]

    /// The span operations dropped from a transaction: requests and file or database access name hosts, paths and
    /// queries. The SDK records none of them with the app's options.
    static let droppedSpanOps = ["http", "file", "db"]

    /// `data` (an envelope, plain) with only what may leave; nil when it is not an envelope. `bundleID` is the app's,
    /// replaced by `<app>` wherever text names it.
    static func scrubbed(_ data: Data, bundleID: String?) -> Data? {
        guard var reader = Reader(data), let header = reader.line(), var top = object(header) else { return nil }
        top.removeValue(forKey: "dsn")
        if var trace = top["trace"] as? [String: Any] {
            trace.removeValue(forKey: "user_id")
            trace.removeValue(forKey: "user_segment")
            top["trace"] = trace
        }
        guard let topLine = json(top) else { return nil }
        var out = topLine
        out.append(0x0A)
        while !reader.done {
            guard let itemLine = reader.line(), !itemLine.isEmpty else { continue }
            guard var item = object(itemLine) else { return nil }
            let payload: Data?
            if let length = item["length"] as? Int {
                payload = reader.bytes(length)
                reader.skipNewline()
            } else {
                payload = reader.line()
            }
            guard let payload else { return nil }
            guard let type = item["type"] as? String, keptItems.contains(type),
                  let kept = rewritten(type: type, payload: payload, bundleID: bundleID) else { continue }
            item["length"] = kept.count
            guard let line = json(item) else { return nil }
            out.append(line)
            out.append(0x0A)
            out.append(kept)
            out.append(0x0A)
        }
        return out
    }

    /// One item's payload with what may leave.
    static func rewritten(type: String, payload: Data, bundleID: String?) -> Data? {
        guard var body = object(payload) else { return type == "client_report" ? payload : nil }
        switch type {
        case "session":
            body.removeValue(forKey: "did")
        case "sessions":
            if let aggregates = body["aggregates"] as? [[String: Any]] {
                body["aggregates"] = aggregates.map { a in a.filter { $0.key != "did" } }
            }
        case "event", "transaction":
            scrubEvent(&body, bundleID: bundleID)
        default:
            break
        }
        return json(body)
    }

    /// An event's or a transaction's fields that could tell the user or the device apart, or carry their text.
    static func scrubEvent(_ e: inout [String: Any], bundleID: String?) {
        for key in ["user", "server_name", "request"] { e.removeValue(forKey: key) }
        if var contexts = e["contexts"] as? [String: Any] {
            if var app = contexts["app"] as? [String: Any] {
                app.removeValue(forKey: "app_identifier")
                app.removeValue(forKey: "device_app_hash")
                contexts["app"] = app
            }
            if var device = contexts["device"] as? [String: Any] {
                device.removeValue(forKey: "name")
                contexts["device"] = device
            }
            e["contexts"] = contexts
        }
        if var exception = e["exception"] as? [String: Any], var values = exception["values"] as? [[String: Any]] {
            for i in values.indices {
                if let value = values[i]["value"] as? String { values[i]["value"] = text(value, bundleID: bundleID) }
                if var trace = values[i]["stacktrace"] as? [String: Any] {
                    scrubFrames(&trace)
                    values[i]["stacktrace"] = trace
                }
            }
            exception["values"] = values
            e["exception"] = exception
        }
        if var threads = e["threads"] as? [String: Any], var values = threads["values"] as? [[String: Any]] {
            for i in values.indices {
                if var trace = values[i]["stacktrace"] as? [String: Any] {
                    scrubFrames(&trace)
                    values[i]["stacktrace"] = trace
                }
            }
            threads["values"] = values
            e["threads"] = threads
        }
        if var meta = e["debug_meta"] as? [String: Any], var images = meta["images"] as? [[String: Any]] {
            for i in images.indices {
                for key in ["code_file", "debug_file"] {
                    if let path = images[i][key] as? String { images[i][key] = lastComponent(path) }
                }
            }
            meta["images"] = images
            e["debug_meta"] = meta
        }
        if var crumbs = e["breadcrumbs"] as? [String: Any], let values = crumbs["values"] as? [[String: Any]] {
            crumbs["values"] = values.compactMap(crumb)
            e["breadcrumbs"] = crumbs
        } else if let values = e["breadcrumbs"] as? [[String: Any]] {
            e["breadcrumbs"] = values.compactMap(crumb)
        }
        if let spans = e["spans"] as? [[String: Any]] {
            e["spans"] = spans.filter { span in
                let op = span["op"] as? String ?? ""
                return !droppedSpanOps.contains { op == $0 || op.hasPrefix($0 + ".") }
            }
        }
    }

    /// A breadcrumb that may leave, with only its kept data; nil to drop it.
    static func crumb(_ c: [String: Any]) -> [String: Any]? {
        let category = c["category"] as? String ?? ""
        let ours = category.hasPrefix("persona.") || category.hasPrefix("sentry.")
        guard ours || keptCrumbs.contains(category) else { return nil }
        var out = c.filter { ["type", "category", "level", "timestamp"].contains($0.key) }
        if ours, let message = c["message"] { out["message"] = message }
        if let data = c["data"] as? [String: Any] {
            let kept = data.filter { keptCrumbData.contains($0.key) }
            if !kept.isEmpty { out["data"] = kept }
        }
        return out
    }

    /// A stack trace's frames with each image path cut to its file name (the app's lies in a directory named by a
    /// per-install id).
    static func scrubFrames(_ trace: inout [String: Any]) {
        guard var frames = trace["frames"] as? [[String: Any]] else { return }
        for i in frames.indices {
            for key in ["package", "abs_path", "filename"] {
                if let path = frames[i][key] as? String { frames[i][key] = lastComponent(path) }
            }
        }
        trace["frames"] = frames
    }

    /// An exception's text as the app's error reports send it (`MetricKitReports.scrubbed`): the bundle identifier as
    /// `<app>`, a path on the device cut to its last component.
    static func text(_ s: String, bundleID: String?) -> String {
        MetricKitReports.scrubbed(reason: s, app: MetricKitReports.App(bundleIdentifier: bundleID, images: [], pid: 0))
    }

    static func lastComponent(_ path: String) -> String {
        guard let slash = path.lastIndex(where: { $0 == "/" || $0 == "\\" }) else { return path }
        return String(path[path.index(after: slash)...])
    }

    private static func object(_ data: Data) -> [String: Any]? {
        (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
    }

    private static func json(_ object: [String: Any]) -> Data? {
        try? JSONSerialization.data(withJSONObject: object, options: [.withoutEscapingSlashes])
    }

    /// Reads an envelope's lines and payloads.
    struct Reader {
        let data: Data
        var at: Data.Index

        init?(_ data: Data) {
            guard !data.isEmpty else { return nil }
            self.data = data
            at = data.startIndex
        }

        var done: Bool { at >= data.endIndex }

        /// The bytes up to the next newline (or the end), the newline read too; nil at the end.
        mutating func line() -> Data? {
            guard !done else { return nil }
            let end = data[at...].firstIndex(of: 0x0A) ?? data.endIndex
            let out = data[at..<end]
            at = end < data.endIndex ? data.index(after: end) : end
            return Data(out)
        }

        /// The next `count` bytes; nil when there are fewer.
        mutating func bytes(_ count: Int) -> Data? {
            guard count >= 0, data.distance(from: at, to: data.endIndex) >= count else { return nil }
            let end = data.index(at, offsetBy: count)
            defer { at = end }
            return Data(data[at..<end])
        }

        mutating func skipNewline() {
            if !done, data[at] == 0x0A { at = data.index(after: at) }
        }
    }

    // MARK: gzip

    /// The bytes a gzip member (RFC 1952) holds; nil when `data` is not one. The SDK compresses every envelope it sends.
    static func gunzipped(_ data: Data) -> Data? {
        let b = [UInt8](data.prefix(10))
        guard b.count == 10, b[0] == 0x1F, b[1] == 0x8B, b[2] == 8 else { return nil }
        let flags = b[3]
        var i = 10
        let bytes = [UInt8](data)
        if flags & 0x04 != 0 { // FEXTRA
            guard bytes.count >= i + 2 else { return nil }
            i += 2 + Int(bytes[i]) + Int(bytes[i + 1]) << 8
        }
        for flag: UInt8 in [0x08, 0x10] where flags & flag != 0 { // FNAME, FCOMMENT: zero-terminated
            guard let zero = bytes[min(i, bytes.count)...].firstIndex(of: 0) else { return nil }
            i = zero + 1
        }
        if flags & 0x02 != 0 { i += 2 } // FHCRC
        guard bytes.count >= i + 8 else { return nil }
        let deflated = Data(bytes[i..<(bytes.count - 8)])
        return try? (deflated as NSData).decompressed(using: .zlib) as Data
    }
}
