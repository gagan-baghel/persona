import Foundation
import PersonaWire
import WebKit

/// Frozen capability descriptor exposed to sandboxed HTML & MCP Apps via `window.persona.host` (v1.1).
nonisolated struct HTMLHostCapabilities: Codable, Equatable, Hashable, Sendable {
    var bridgeVersion: String = "1.1"
    var displayModes: [String] = ["inline", "fullscreen"]
    var tier: String = "tier1"
    var mcpAppsReady: Bool = true
    var networkAllowed: Bool = false

    static let iosTier1 = HTMLHostCapabilities()
}

/// Effective display mode for an assistant HTML card or UI v14 card.
nonisolated enum AssistantCardDisplayMode: String, CaseIterable, Codable, Hashable, Sendable {
    case inline
    case sidePanel = "side_panel"
    case fullscreen

    static func parse(_ raw: String?) -> AssistantCardDisplayMode {
        guard let raw, !raw.isEmpty else { return .inline }
        switch raw {
        case "fullscreen": return .fullscreen
        case "side_panel", "pip": return .sidePanel
        default: return .inline
        }
    }

    /// On compact iOS screens `side_panel` / `pip` expands cleanly to fullscreen modal presentation.
    var iosPresentationMode: AssistantCardDisplayMode {
        self == .sidePanel ? .fullscreen : self
    }
}

/// Incoming SEP-1865 JSON-RPC 2.0 request or notification parsed from a sandboxed main-frame message.
nonisolated struct SEP1865Incoming: Equatable, Sendable {
    var id: JSONValue?
    var method: String
    var params: [String: JSONValue]
}

/// Host-side outcome of dispatching one SEP-1865 JSON-RPC 2.0 call.
nonisolated enum SEP1865DispatchEffect: Equatable, Sendable {
    /// Reply directly to the guest with a JSON-RPC 2.0 response payload (when `id != nil`).
    case respond(JSONValue)
    /// Route through Persona's native confirmation flow (`persona.reply` / `persona.open`), never silently.
    case confirm(HTMLCardRequest, ack: JSONValue?)
    /// Adjust container height smoothly within `[44..640]`.
    case resize(CGFloat, ack: JSONValue?)
    /// Request display mode change (`inline` / `fullscreen`).
    case displayMode(AssistantCardDisplayMode, ack: JSONValue?)
}

/// Pure, testable SEP-1865 JSON-RPC 2.0 host bridge adapter layered over `SandboxedHTMLCoordinator`.
nonisolated enum SEP1865HostAdapter {
    static let protocolVersion = "2026-01-26"
    static let minInlineHeight: Double = 44
    static let maxInlineHeight: Double = 640
    static let maxReportedContentHeight: Double = 100_000

    private static let forbiddenToolInputKeys: Set<String> = [
        "cookie", "cookies", "authorization", "token", "hub_token", "hubtoken", "password", "secret",
    ]

    /// Parses a main-frame message body carrying `{ kind: "sep1865", payload: { jsonrpc: "2.0", ... } }`.
    static func parse(_ body: Any, mainFrame: Bool) -> SEP1865Incoming? {
        guard mainFrame,
              let dict = body as? [String: Any],
              let kind = dict["kind"] as? String, kind == "sep1865",
              let rawPayload = dict["payload"] as? [String: Any],
              rawPayload["jsonrpc"] as? String == "2.0",
              let method = rawPayload["method"] as? String, !method.isEmpty else {
            return nil
        }
        let id = rawPayload["id"].flatMap(jsonValue(from:))
        let params: [String: JSONValue]
        if let rawParams = rawPayload["params"] as? [String: Any],
           case .object(let map) = jsonValue(from: rawParams) {
            params = map
        } else {
            params = [:]
        }
        return SEP1865Incoming(id: id, method: method, params: params)
    }

    /// Dispatches a validated SEP-1865 method against the current host context and security invariants.
    static func dispatch(
        _ incoming: SEP1865Incoming,
        tokens: HTMLThemeTokens,
        displayMode: AssistantCardDisplayMode,
        locale: String = Locale.current.identifier,
        capabilities: HTMLHostCapabilities = .iosTier1
    ) -> SEP1865DispatchEffect {
        switch incoming.method {
        case "ui/initialize":
            var vars: [String: JSONValue] = [:]
            for (k, v) in tokens.variables { vars[k] = .string(v) }
            let result: JSONValue = .object([
                "protocolVersion": .string(protocolVersion),
                "hostInfo": .object([
                    "name": .string("Persona"),
                    "version": .string(capabilities.bridgeVersion),
                ]),
                "capabilities": .object([
                    "bridgeVersion": .string(capabilities.bridgeVersion),
                    "displayModes": .array(capabilities.displayModes.map { .string($0) }),
                    "tier": .string(capabilities.tier),
                    "mcpAppsReady": .bool(capabilities.mcpAppsReady),
                    "networkAllowed": .bool(capabilities.networkAllowed),
                ]),
                "hostContext": .object([
                    "theme": .string(tokens.dark ? "dark" : "light"),
                    "style": .string(tokens.styleID),
                    "locale": .string(locale),
                    "displayMode": .string(displayMode.rawValue),
                    "variables": .object(vars),
                ]),
            ])
            return .respond(rpcSuccess(id: incoming.id, result: result))

        case "ui/size-changed":
            let rawHeight = numericParam(incoming.params["height"]) ?? numericParam(incoming.params["preferredHeight"])
            guard let rawHeight, rawHeight.isFinite, rawHeight >= 0, rawHeight <= maxReportedContentHeight else {
                return .respond(rpcError(id: incoming.id, code: -32602, message: "Invalid height"))
            }
            let clamped = CGFloat(min(max(rawHeight.rounded(), minInlineHeight), maxInlineHeight))
            let ack = incoming.id.map { rpcSuccess(id: $0, result: .object(["height": .number(Double(clamped))])) }
            return .resize(clamped, ack: ack)

        case "ui/message":
            guard let text = extractMessageText(from: incoming.params) else {
                return .respond(rpcError(id: incoming.id, code: -32602, message: "Invalid message text"))
            }
            let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty, trimmed.count <= HTMLCardRequest.maxReply else {
                return .respond(rpcError(id: incoming.id, code: -32602, message: "Message exceeds allowed length"))
            }
            let ack = incoming.id.map { rpcSuccess(id: $0, result: .object(["status": .string("pending_confirmation")])) }
            return .confirm(.reply(trimmed), ack: ack)

        case "ui/open-link":
            guard let rawURL = incoming.params["url"]?.string,
                  rawURL.count <= HTMLCardRequest.maxURL,
                  AssistantViewLink.allowed(rawURL),
                  let url = URL(string: rawURL) else {
                return .respond(rpcError(id: incoming.id, code: -32602, message: "Link target not allowed"))
            }
            let ack = incoming.id.map { rpcSuccess(id: $0, result: .object(["status": .string("pending_confirmation")])) }
            return .confirm(.open(url), ack: ack)

        case "ui/request-display-mode":
            let rawMode = incoming.params["mode"]?.string ?? incoming.params["displayMode"]?.string
            guard let rawMode, ["inline", "fullscreen", "pip", "side_panel"].contains(rawMode) else {
                return .respond(rpcError(id: incoming.id, code: -32602, message: "Unsupported display mode"))
            }
            let target = AssistantCardDisplayMode.parse(rawMode).iosPresentationMode
            let ack = incoming.id.map { rpcSuccess(id: $0, result: .object(["mode": .string(target.rawValue)])) }
            return .displayMode(target, ack: ack)

        default:
            return .respond(rpcError(id: incoming.id, code: -32601, message: "Method not found: \(incoming.method)"))
        }
    }

    /// Builds a Host -> Guest `ui/notifications/host-context-changed` JSON-RPC 2.0 notification.
    static func hostContextNotification(
        tokens: HTMLThemeTokens,
        displayMode: AssistantCardDisplayMode,
        viewportWidth: Double? = nil,
        locale: String = Locale.current.identifier
    ) -> JSONValue {
        var vars: [String: JSONValue] = [:]
        for (k, v) in tokens.variables { vars[k] = .string(v) }
        var params: [String: JSONValue] = [
            "theme": .string(tokens.dark ? "dark" : "light"),
            "style": .string(tokens.styleID),
            "locale": .string(locale),
            "displayMode": .string(displayMode.rawValue),
            "variables": .object(vars),
        ]
        if let viewportWidth, viewportWidth.isFinite, viewportWidth > 0 {
            params["viewportWidth"] = .number(viewportWidth)
        }
        return .object([
            "jsonrpc": .string("2.0"),
            "method": .string("ui/notifications/host-context-changed"),
            "params": .object(params),
        ])
    }

    /// Builds a sanitized Host -> Guest `ui/notifications/tool-input` or `ui/notifications/tool-input-partial` notification.
    static func toolInputNotification(arguments: JSONValue, partial: Bool) -> JSONValue {
        let method = partial ? "ui/notifications/tool-input-partial" : "ui/notifications/tool-input"
        return .object([
            "jsonrpc": .string("2.0"),
            "method": .string(method),
            "params": .object([
                "arguments": sanitizeToolInput(arguments),
                "partial": .bool(partial),
            ]),
        ])
    }

    /// Recursively strips sensitive credential keys before delivering tool inputs into any HTML/MCP guest frame.
    static func sanitizeToolInput(_ value: JSONValue) -> JSONValue {
        switch value {
        case .object(let map):
            var out: [String: JSONValue] = [:]
            for (k, v) in map {
                if forbiddenToolInputKeys.contains(k.lowercased()) { continue }
                out[k] = sanitizeToolInput(v)
            }
            return .object(out)
        case .array(let list):
            return .array(list.map(sanitizeToolInput))
        default:
            return value
        }
    }

    /// Serializes a JSON-RPC response or notification into a JS dispatch call for the running guest frame.
    static func guestDispatchScript(for message: JSONValue) -> String? {
        guard let data = try? JSON.encoder.encode(message),
              let json = String(data: data, encoding: .utf8) else { return nil }
        return "window.__personaReceiveHostRPC && window.__personaReceiveHostRPC(\(json));"
    }

    /// Strips `<script>` elements and inline `on*=` attributes during streaming morphs so partial HTML never executes half-written JS.
    static func stripScriptsForStreaming(_ html: String) -> String {
        var sanitized = html
        // Remove complete <script ...>...</script> blocks and any unclosed trailing <script... fragment.
        sanitized = sanitized.replacingOccurrences(
            of: #"(?is)<script\b[^>]*>.*?(?:</script>|$)"#,
            with: "",
            options: .regularExpression
        )
        // Strip inline event handlers like onclick="..." / onerror='...' during streaming preview.
        sanitized = sanitized.replacingOccurrences(
            of: #"(?i)\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)"#,
            with: "",
            options: .regularExpression
        )
        return sanitized
    }

    // MARK: - Private helpers

    private static func rpcSuccess(id: JSONValue?, result: JSONValue) -> JSONValue {
        var obj: [String: JSONValue] = ["jsonrpc": .string("2.0"), "result": result]
        if let id { obj["id"] = id }
        return .object(obj)
    }

    private static func rpcError(id: JSONValue?, code: Int, message: String) -> JSONValue {
        var obj: [String: JSONValue] = [
            "jsonrpc": .string("2.0"),
            "error": .object(["code": .number(Double(code)), "message": .string(message)]),
        ]
        if let id { obj["id"] = id }
        return .object(obj)
    }

    private static func numericParam(_ value: JSONValue?) -> Double? {
        guard let value else { return nil }
        switch value {
        case .number(let n): return Double(n)
        default: return nil
        }
    }

    private static func extractMessageText(from params: [String: JSONValue]) -> String? {
        if let s = params["text"]?.string { return s }
        if let s = params["message"]?.string { return s }
        if case .object(let content)? = params["content"], let s = content["text"]?.string { return s }
        if case .array(let items)? = params["content"] {
            let texts = items.compactMap { item -> String? in
                guard case .object(let o) = item else { return nil }
                return o["text"]?.string
            }
            if !texts.isEmpty { return texts.joined(separator: "\n") }
        }
        return nil
    }

    static func jsonValue(from raw: Any) -> JSONValue {
        switch raw {
        case is NSNull: return .null
        case let b as Bool: return .bool(b)
        case let n as NSNumber:
            if CFGetTypeID(n) == CFBooleanGetTypeID() { return .bool(n.boolValue) }
            return .number(n.doubleValue)
        case let s as String: return .string(s)
        case let arr as [Any]: return .array(arr.map(jsonValue(from:)))
        case let dict as [String: Any]:
            var out: [String: JSONValue] = [:]
            for (k, v) in dict { out[k] = jsonValue(from: v) }
            return .object(out)
        default:
            return .null
        }
    }
}

/// 50-100 ms coalescing throttler for streaming HTML `morphdom` updates and partial tool-input notifications (P7).
@MainActor
final class HTMLMorphStreamThrottler {
    /// Default 65 ms coalescing interval (strictly within the RFC 50-100 ms streaming window).
    let interval: Duration
    private var pendingHTML: String?
    private var lastFlush: ContinuousClock.Instant?
    private var timerTask: Task<Void, Never>?
    private let onFlush: @MainActor (String) -> Void

    init(interval: Duration = .milliseconds(65), onFlush: @escaping @MainActor (String) -> Void) {
        self.interval = interval
        self.onFlush = onFlush
    }

    func enqueue(_ html: String) {
        pendingHTML = html
        let now = ContinuousClock.now
        if let lastFlush, now - lastFlush < interval {
            if timerTask == nil {
                let remaining = interval - (now - lastFlush)
                timerTask = Task { @MainActor [weak self] in
                    try? await Task.sleep(for: remaining)
                    guard !Task.isCancelled, let self else { return }
                    self.flushNow()
                }
            }
            return
        }
        flushNow()
    }

    func flushNow() {
        timerTask?.cancel()
        timerTask = nil
        guard let html = pendingHTML else { return }
        pendingHTML = nil
        lastFlush = ContinuousClock.now
        onFlush(html)
    }

    func cancel() {
        timerTask?.cancel()
        timerTask = nil
        pendingHTML = nil
        lastFlush = nil
    }
}
