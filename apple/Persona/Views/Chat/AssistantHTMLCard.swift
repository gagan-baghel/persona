import PersonaWire
import SwiftUI
import WebKit

// The assistant's free drawing (#2025, docs/assistant/assistant-views.md「Free-form HTML rendering」): an `html` component is a self-contained page
// (HTML / SVG / canvas / JS) the assistant wrote. It runs in a web view that can reach nothing: no network (a content
// rule list blocks every load but the page itself and inline data), no cookies or storage of the app (a non-persistent
// data store), no navigation away, no new windows, no downloads. Its only way out is `window.persona.reply(text)` /
// `window.persona.open(url)` and SEP-1865 JSON-RPC 2.0 routed through the same `persona` message handler; both replies
// and links are shown to the user in a native dialog first, and a card sends at most one reply. It runs only while
// visible in the active tab and scene, and is torn down otherwise.

/// What a card's page asked the app for, read from what it posted to the `persona` handler.
nonisolated enum HTMLCardRequest: Equatable, Sendable {
    /// Send this as the user's reply in the conversation.
    case reply(String)
    /// Open this in the app (`AssistantViewLink.allowed`).
    case open(URL)

    /// A reply's longest text (the same as an action's `reply`).
    static let maxReply = 2000
    /// A link's longest text.
    static let maxURL = 4096

    /// The request in a posted message, nil for anything else: another frame's, another shape, too long, empty, or a
    /// link the app does not open.
    static func parse(_ body: Any, mainFrame: Bool) -> HTMLCardRequest? {
        guard mainFrame, let m = body as? [String: Any], let kind = m["kind"] as? String else { return nil }
        switch kind {
        case "reply":
            guard let t = m["text"] as? String else { return nil }
            let text = t.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !text.isEmpty, text.count <= maxReply else { return nil }
            return .reply(text)
        case "open":
            guard let s = m["url"] as? String, s.count <= maxURL, AssistantViewLink.allowed(s), let url = URL(string: s) else { return nil }
            return .open(url)
        default:
            return nil
        }
    }
}

/// What a card may open (an `open` action, a page's `persona.open`): an https page, or one of the app's own places
/// `persona://session|task|kb|file|terminal|ext-terminal/<something>`. Nothing else: no http, no other app's scheme, no javascript:.
nonisolated enum AssistantViewLink {
    static let places: Set<String> = ["session", "task", "kb", "file", "terminal", "ext-terminal"]

    /// Terminal destinations always require explicit owner confirmation before navigation.
    static func requiresConfirmation(_ raw: String?) -> Bool {
        guard let raw, allowed(raw), let comps = URLComponents(string: raw),
              let host = comps.host?.lowercased() else { return false }
        return host == "terminal" || host == "ext-terminal"
    }

    static func allowed(_ url: URL) -> Bool { allowed(url.absoluteString) }

    private static func validTerminalSegment(_ s: String) -> Bool {
        guard !s.isEmpty, s.count <= 128, s != ".", s != ".." else { return false }
        return !s.unicodeScalars.contains {
            CharacterSet.controlCharacters.contains($0) || CharacterSet.whitespacesAndNewlines.contains($0) ||
            $0 == "/" || $0 == "\\" || $0 == "?" || $0 == "#"
        }
    }

    private static func validExtensionID(_ s: String) -> Bool {
        guard !s.isEmpty, s.count <= 32 else { return false }
        for (i, ch) in s.utf8.enumerated() {
            let ok = (ch >= 48 && ch <= 57) || (ch >= 97 && ch <= 122) || (i > 0 && (ch == 45 || ch == 95))
            if !ok { return false }
        }
        return true
    }

    /// Inspect the original spelling before URL normalizes malformed percent escapes or control characters.
    static func allowed(_ raw: String) -> Bool {
        if let components = validatedComponents(raw), components.scheme?.lowercased() == "https" {
            return components.url?.host()?.isEmpty == false
        }
        return parseInternal(raw) != nil
    }

    /// Parses an internal `persona://` (or legacy-scheme) target once with full structural validation.
    static func parseInternal(_ raw: String, caseSensitiveHost: Bool = false) -> (host: String, parts: [String])? {
        guard !raw.contains("?"), !raw.contains("#"),
              let components = validatedComponents(raw),
              let scheme = components.scheme?.lowercased(),
              scheme == "persona" || scheme == LegacyNames.urlScheme,
              let rawHost = components.host,
              components.port == nil, components.query == nil, components.fragment == nil else { return nil }
        let host = caseSensitiveHost ? rawHost : rawHost.lowercased()
        guard places.contains(host) else { return nil }
        let path = components.percentEncodedPath.split(separator: "/", omittingEmptySubsequences: false)
        guard path.first == "" else { return nil }
        let parts = path.dropFirst().compactMap { String($0).removingPercentEncoding }
        guard parts.count == path.count - 1,
              parts.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." && !$0.contains("\\") }) else { return nil }
        if host == "file" {
            // The hub's wire format is machine plus one percent-encoded absolute path, not many URL segments.
            return parts.count == 2 && !parts[0].contains("/") && parts[1].hasPrefix("/") ? (host, parts) : nil
        }
        guard parts.allSatisfy({ !$0.contains("/") }) else { return nil }
        switch host {
        case "session" where parts.count == 2,
             "task" where parts.count == 1,
             "kb" where !parts.isEmpty:
            return (host, parts)
        case "terminal" where parts.count == 1 && validTerminalSegment(parts[0]),
             "ext-terminal" where parts.count == 2 && validExtensionID(parts[0]) && validTerminalSegment(parts[1]):
            return (host, parts)
        default:
            return nil
        }
    }

    private static func validatedComponents(_ raw: String) -> URLComponents? {
        guard raw.count <= HTMLCardRequest.maxURL, !raw.contains("\\"), validEscapes(raw),
              let decoded = raw.removingPercentEncoding,
              !decoded.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains),
              let components = URLComponents(string: raw), components.url != nil,
              components.user == nil, components.password == nil else { return nil }
        return components
    }

    private static func validEscapes(_ text: String) -> Bool {
        let bytes = Array(text.utf8)
        func hex(_ byte: UInt8) -> Bool { (48...57).contains(byte) || (65...70).contains(byte) || (97...102).contains(byte) }
        var i = 0
        while i < bytes.count {
            if bytes[i] == 37 {
                guard i + 2 < bytes.count, hex(bytes[i + 1]), hex(bytes[i + 2]) else { return false }
                i += 3
            } else {
                i += 1
            }
        }
        return true
    }
}

/// One native confirmation at a time and one accepted reply for the card's lifetime. Opens remain usable.
/// Restarting a page may unmute declined requests, but does not clear a completed reply.
nonisolated struct HTMLCardActions: Equatable, Sendable {
    private(set) var pending: HTMLCardRequest?
    private(set) var sending = false
    private(set) var consumed = false
    private(set) var muted = false

    mutating func receive(_ request: HTMLCardRequest, answered: Bool) {
        guard !muted, !sending, pending == nil else { return }
        if case .reply = request, answered || consumed { return }
        pending = request
    }

    mutating func approve(_ request: HTMLCardRequest, answered: Bool) -> Bool {
        guard pending == request, !sending else { return false }
        if case .reply = request, answered || consumed {
            pending = nil
            return false
        }
        pending = nil
        sending = true
        return true
    }

    mutating func complete(_ request: HTMLCardRequest, success: Bool) {
        sending = false
        if case .reply = request { consumed = consumed || success }
    }

    mutating func decline() {
        guard pending != nil else { return }
        pending = nil
        muted = true
    }

    mutating func dismiss() { pending = nil }
    mutating func restart() { pending = nil; muted = false }
}

/// An `html` component in the assistant's reply: its title and Run; once run, the page in its sandbox. A page asking
/// to reply or open something is shown what it asks first.
struct AssistantHTMLCard: View {
    var title: String?
    var html: String
    /// The height the assistant asked for (160–640; kept in that range initially; dynamic ResizeObserver clamps to 44–640).
    var height: Int?
    /// What it says in words (shown when it cannot run here).
    var fallback: String?
    /// A reply from this card was already sent (here or on another device): it sends no more.
    var answered = false
    /// Whether this platform and hub allow execution. Disabled cards show only their fallback.
    var enabled = true
    /// Cards automatically run only while visible. The sample may opt out to exercise a manual retry.
    var autoRun = true
    /// Sends the reply (the view action endpoint); false when it did not go.
    var onReply: (String) async -> Bool
    var onOpen: (URL) -> Void
    var version: Int64 = 1
    var bridgeEnabled = true
    /// Phase 1: Seamless/Flat/Compact de-noised chrome (`intelligent_ui_v1`).
    var seamless = false
    /// Phase 1: Visual presentation density (`visual_answers_density`).
    var density: VisualAnswersDensity = .auto
    /// Phase 1/3: Preferred display mode (`inline` | `side_panel` | `fullscreen`).
    var displayMode: AssistantCardDisplayMode = .inline
    /// Phase 3: True while HTML is streaming incrementally (routes through throttled `morphdom`).
    var isStreaming = false
    var onConfirmedRequest: ((HTMLCardRequest, Int64) async -> Bool)? = nil

    @Environment(\.scenePhase) private var phase
    @Environment(\.tabIsActive) private var tabActive
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    /// Drawn for Full Page (#1609): a web view draws nothing off screen, so the card is its title and its words.
    @Environment(\.fullPageExport) private var exporting
    @State private var onScreen = false
    @State private var stopped = false
    @State private var running = false
    @State private var actions = HTMLCardActions()
    @State private var pendingVersion: Int64?
    @State private var executionOwner = UUID()
    @State private var measuredHeight: CGFloat? = nil
    @State private var compactExpanded = false
    @State private var fullscreenPresented = false

    private var eligible: Bool {
        density != .textOnly
            && (density != .compact || compactExpanded || fullscreenPresented)
            && enabled && !exporting && (onScreen || fullscreenPresented) && tabActive && phase == .active
            && (running || (autoRun && !stopped))
    }
    private var executing: Bool { eligible && HTMLExecutionBudget.shared.owners.contains(executionOwner) }
    private var themeTokens: HTMLThemeTokens { HTMLThemeTokens.current(for: colorScheme) }
    private var effectiveInlineHeight: CGFloat {
        measuredHeight ?? Self.clampedHeight(height)
    }

    static let minDynamicHeight = 44
    static let minHeight = 160
    static let maxHeight = 640
    static let defaultHeight = 320

    static func clampedHeight(_ h: Int?) -> CGFloat {
        CGFloat(min(max(h ?? defaultHeight, minHeight), maxHeight))
    }

    static func clampedDynamicHeight(_ h: Double) -> CGFloat? {
        guard h.isFinite, h >= 0, h <= SEP1865HostAdapter.maxReportedContentHeight else { return nil }
        return CGFloat(min(max(Int(h.rounded()), minDynamicHeight), maxHeight))
    }

    var body: some View {
        let isSeamlessFlush = seamless && executing && density != .textOnly && !(density == .compact && !compactExpanded)
        Group {
            if density == .textOnly {
                textOnlyView
            } else if density == .compact && !compactExpanded {
                compactCollapsedView
            } else if seamless {
                seamlessBody
            } else {
                classicBody
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .modifier(HTMLCardSurface(seamless: seamless, padding: isSeamlessFlush ? Theme.Space.flush : (seamless ? EditorialV35.cardPadding : Theme.Space.m)))
        .onScrollVisibilityChange(threshold: Theme.Visibility.richCardThreshold) { onScreen = $0 }
        // Scrolling away, inactive tabs and background scenes release the WebView even in retained shells.
        .onChange(of: eligible) { _, eligible in
            if eligible { _ = HTMLExecutionBudget.shared.acquire(executionOwner) } else { HTMLExecutionBudget.shared.release(executionOwner) }
        }
        .onChange(of: HTMLExecutionBudget.shared.owners) { _, _ in
            if eligible { _ = HTMLExecutionBudget.shared.acquire(executionOwner) }
        }
        .onChange(of: executing) { _, executing in if !executing { actions.dismiss(); pendingVersion = nil } }
        .onDisappear {
            onScreen = false; running = false; actions.dismiss(); pendingVersion = nil
            HTMLExecutionBudget.shared.release(executionOwner)
        }
        .onChange(of: answered) { _, answered in if answered { actions.dismiss() } }
        .onChange(of: html) { _, _ in actions.dismiss(); pendingVersion = nil }
        .onChange(of: version) { _, _ in actions.dismiss(); pendingVersion = nil; measuredHeight = nil }
        .fullScreenCover(isPresented: $fullscreenPresented) {
            fullscreenModal
        }
        .alert(alertTitle, isPresented: Binding(get: { actions.pending != nil }, set: { if !$0 { actions.decline() } }), presenting: actions.pending) { request in
            Button(confirmTitle(request)) {
                // Claim the confirmation before yielding: a second tap or an automatic dismissal cannot race it.
                guard let expectedVersion = pendingVersion, expectedVersion == version,
                      actions.approve(request, answered: answered) else { return }
                pendingVersion = nil
                Task { await accept(request, version: expectedVersion) }
            }
            Button("Cancel", role: .cancel) { actions.decline() }
        } message: { request in
            switch request {
            case .reply(let text): Text(text)
            case .open(let url): Text(url.absoluteString)
            }
        }
    }

    private var classicBody: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(spacing: Theme.Space.s) {
                if let title, !title.isEmpty {
                    Text(title).font(Theme.Font.heading).lineLimit(2).accessibilityAddTraits(.isHeader)
                }
                Spacer(minLength: Theme.Space.s)
                if executing {
                    Button { fullscreenPresented = true } label: { ThemedIcon(Theme.Icon.expandMessage) }
                        .themedButton()
                        .accessibilityLabel(String(localized: "Expand"))
                        .accessibilityIdentifier("html-card-expand")
                    Button("Stop [Assistant H T M L Card ca4d97]", systemImage: Theme.Icon.interrupt) { stop() }
                        .labelStyle(.iconOnly)
                        .themedButton()
                        .accessibilityIdentifier("html-card-stop")
                }
            }
            if executing {
                Text("Page drawn by the assistant · Sandboxed").font(Theme.Font.caption).foregroundStyle(.secondary)
                sandboxWebView(presentation: .inline)
                    .frame(height: effectiveInlineHeight)
                    .animation(reduceMotion ? nil : Theme.Motion.layout, value: effectiveInlineHeight)
                    .clipShape(.rect(cornerRadius: Theme.Radius.control, style: .continuous))
                    .accessibilityIdentifier("html-card-page")
            } else {
                idle
            }
        }
    }

    /// v3.5 Borderless Seamless Flat container (`intelligent_ui_v1`): zero outer stroke, 20pt radius, and quiet
    /// borderless bottom micro-controls so rendered HTML content never overlaps chrome.
    private var seamlessBody: some View {
        Group {
            if executing {
                VStack(alignment: .trailing, spacing: Theme.Space.flush) {
                    sandboxWebView(presentation: .inline)
                        .frame(height: effectiveInlineHeight)
                        .animation(reduceMotion ? nil : Theme.Motion.layout, value: effectiveInlineHeight)
                        .clipShape(.rect(cornerRadius: EditorialV35.cardRadius, style: .continuous))
                        .accessibilityIdentifier("html-card-page")
                    seamlessControlsOverlay
                        .padding(.horizontal, EditorialV35.cardPadding)
                        .padding(.bottom, Theme.Space.m)
                        .padding(.top, Theme.Space.xs)
                }
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("html-card-seamless")
            } else {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    if let title, !title.isEmpty {
                        Text(title)
                            .font(EditorialV35.cardTitleFont)
                            .foregroundStyle(EditorialV35.ink)
                            .lineLimit(2)
                            .accessibilityAddTraits(.isHeader)
                    }
                    idle
                }
            }
        }
    }

    private var seamlessControlsOverlay: some View {
        HStack(spacing: Theme.Space.s) {
            Text("Drawn by assistant")
                .font(Theme.Font.label)
                .foregroundStyle(EditorialV35.ink3)
                .lineLimit(1)
            Spacer(minLength: Theme.Space.s)
            Button { fullscreenPresented = true } label: {
                ThemedIcon(Theme.Icon.expandMessage)
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(EditorialV35.ink2)
                    .frame(width: EditorialV35.microButtonSize, height: EditorialV35.microButtonSize)
                    .background(EditorialV35.inset, in: .circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(String(localized: "Expand"))
            .accessibilityIdentifier("html-card-expand")
            Button { stop() } label: {
                ThemedIcon(Theme.Icon.interrupt)
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(EditorialV35.ink2)
                    .frame(width: EditorialV35.microButtonSize, height: EditorialV35.microButtonSize)
                    .background(EditorialV35.inset, in: .circle)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(String(localized: "Stop [Assistant H T M L Card ca4d97]"))
            .accessibilityIdentifier("html-card-stop")
        }
    }

    private var textOnlyView: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if let title, !title.isEmpty {
                Text(title).font(Theme.Font.heading).lineLimit(2).accessibilityAddTraits(.isHeader)
            }
            if let fallback, !fallback.isEmpty {
                Text(fallback).font(Theme.Font.body).textSelection(.enabled)
                    .accessibilityIdentifier("html-card-fallback")
            }
        }
    }

    private var compactCollapsedView: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(spacing: Theme.Space.m) {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    if let title, !title.isEmpty {
                        Text(title)
                            .font(seamless ? EditorialV35.cardTitleFont : Theme.Font.heading)
                            .foregroundStyle(seamless ? EditorialV35.ink : Color.primary)
                            .lineLimit(1)
                            .accessibilityAddTraits(.isHeader)
                    }
                    if let fallback, !fallback.isEmpty {
                        Text(fallback)
                            .font(Theme.Font.secondary)
                            .foregroundStyle(seamless ? EditorialV35.ink2 : Color.secondary)
                            .lineLimit(2)
                    }
                }
                Spacer(minLength: Theme.Space.s)
                if seamless {
                    Button {
                        compactExpanded = true
                        if displayMode.iosPresentationMode == .fullscreen { fullscreenPresented = true }
                    } label: {
                        Label(String(localized: "Expand"), systemImage: Theme.Icon.expandMessage)
                            .font(Theme.Font.captionStrong)
                            .foregroundStyle(EditorialV35.inkInverse)
                            .lineLimit(1)
                            .padding(.horizontal, EditorialV35.ctaPadH)
                            .padding(.vertical, EditorialV35.pillPadV)
                            .background(EditorialV35.ink, in: .capsule)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("html-card-compact-expand")
                } else {
                    Button {
                        compactExpanded = true
                        if displayMode.iosPresentationMode == .fullscreen { fullscreenPresented = true }
                    } label: {
                        Label(String(localized: "Expand"), systemImage: Theme.Icon.expandMessage).lineLimit(1)
                    }
                    .themedButton()
                    .accessibilityIdentifier("html-card-compact-expand")
                }
            }
        }
    }

    private var fullscreenModal: some View {
        NavigationStack {
            sandboxWebView(presentation: .fullscreen)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .ignoresSafeArea(edges: .bottom)
                .navigationTitle(title ?? "")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    SheetClose(id: "html-card-fullscreen-close") { fullscreenPresented = false }
                }
        }
        .accessibilityIdentifier("html-card-fullscreen")
    }

    private func sandboxWebView(presentation: AssistantCardDisplayMode) -> some View {
        SandboxedHTMLView(
            html: html,
            themeTokens: themeTokens,
            displayMode: presentation,
            isStreaming: isStreaming,
            onRequest: { request in
                guard executing, bridgeEnabled else { return }
                actions.receive(request, answered: answered)
                if actions.pending == request, pendingVersion == nil { pendingVersion = version }
            },
            onResize: { nextHeight in
                guard presentation == .inline else { return }
                // Quantize and skip sub-2pt churn to prevent layout feedback loops (P7).
                let quantized = nextHeight.rounded()
                if let current = measuredHeight, abs(current - quantized) < 2 { return }
                measuredHeight = quantized
            },
            onDisplayMode: { requested in
                switch requested.iosPresentationMode {
                case .fullscreen: fullscreenPresented = true
                case .inline, .sidePanel: fullscreenPresented = false
                }
            },
            onUnavailable: { stop() }
        )
        .id(version)
    }

    private var idle: some View {
        // Full Page draws the card as the words it gave, whole, and says it is their summary (no Run on paper).
        let live = enabled && !exporting
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let fallback, !fallback.isEmpty {
                Text(fallback).font(Theme.Font.secondary).foregroundStyle(.secondary).lineLimit(live ? 4 : nil)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(fallback)
                    .accessibilityIdentifier("html-card-fallback")
            }
            if live {
                Button { running = true; stopped = false; actions.restart() } label: {
                    Label(autoRun ? String(localized: "Retry [Components b8784c]") : String(localized: "Run"), systemImage: Theme.Icon.run).lineLimit(1)
                }
                .themedButton(prominent: true)
                .accessibilityIdentifier("html-card-run")
            }
            Text(live ? String(localized: "Page drawn by the assistant · Sandboxed. Replies and links need your confirmation.") : String(localized: "Page drawn by the assistant · Showing text summary"))
                .font(Theme.Font.caption).foregroundStyle(.secondary)
        }
    }

    private var alertTitle: String {
        switch actions.pending {
        case .open: String(localized: "The Card Wants to Open a Link")
        default: String(localized: "The Card Wants to Reply for You")
        }
    }

    private func confirmTitle(_ r: HTMLCardRequest) -> String {
        if case .open = r { return String(localized: "Open") }
        return String(localized: "Send")
    }

    private func stop() {
        running = false
        stopped = true
        fullscreenPresented = false
        actions.dismiss()
    }

    private func accept(_ r: HTMLCardRequest, version: Int64) async {
        if let onConfirmedRequest {
            actions.complete(r, success: await onConfirmedRequest(r, version))
            return
        }
        switch r {
        case .open(let url):
            onOpen(url)
            actions.complete(r, success: true)
        case .reply(let text):
            actions.complete(r, success: await onReply(text))
        }
    }
}

private struct HTMLCardSurface: ViewModifier {
    var seamless: Bool
    var padding: CGFloat

    func body(content: Content) -> some View {
        if seamless {
            content.editorialCard(padding: padding)
        } else {
            content.card(padding: padding)
        }
    }
}

// MARK: - The sandbox

private let sandboxDocumentPrefix = """
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'">
<meta name="viewport" content="width=device-width,initial-scale=1">
"""

/// The only script the app adds: frozen `window.persona` (`reply`, `open`, `host` v1.1, SEP-1865 JSON-RPC 2.0 shim),
/// semantic `--p-*` CSS variables, debounced `ResizeObserver`, and compact zero-dependency `__personaApplyMorph`.
func assistantHTMLBridgeScript(
    instance: String,
    themeTokens: HTMLThemeTokens = HTMLThemeTokens.resolve(style: .current, dark: false),
    capabilities: HTMLHostCapabilities = .iosTier1
) -> String {
    let styleJSON = (try? JSONSerialization.data(withJSONObject: [themeTokens.rootStyleCSS], options: []))
        .flatMap { String(data: $0, encoding: .utf8) } ?? #"["":root{}"]"#
    let modesJSON = (try? JSONSerialization.data(withJSONObject: capabilities.displayModes, options: []))
        .flatMap { String(data: $0, encoding: .utf8) } ?? #"["inline","fullscreen"]"#
    return """
(() => {
  const h = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.persona;
  const send = (m) => { try { h && h.postMessage({ ...m, instance: "\(instance)" }); } catch (_) {} };
  const rpcListeners = new Set();
  const pendingRPC = new Map();
  let rpcSeq = 0;

  const hostInfo = Object.freeze({
    bridgeVersion: "\(capabilities.bridgeVersion)",
    displayModes: Object.freeze(\(modesJSON)),
    tier: "\(capabilities.tier)",
    mcpAppsReady: \(capabilities.mcpAppsReady ? "true" : "false"),
    networkAllowed: \(capabilities.networkAllowed ? "true" : "false"),
  });

  const postRPC = (payload) => {
    if (!payload || payload.jsonrpc !== "2.0" || typeof payload.method !== "string") return;
    send({ kind: "sep1865", payload });
  };

  Object.defineProperty(window, "persona", {
    value: Object.freeze({
      reply(text) { send({ kind: "reply", text: String(text) }); },
      open(url) { send({ kind: "open", url: String(url) }); },
      host: hostInfo,
      rpc(method, params) {
        const id = ++rpcSeq;
        return new Promise((resolve, reject) => {
          pendingRPC.set(id, { resolve, reject });
          postRPC({ jsonrpc: "2.0", id, method: String(method), params: params || {} });
        });
      },
      onHostNotification(fn) {
        if (typeof fn === "function") rpcListeners.add(fn);
        return () => rpcListeners.delete(fn);
      },
    }),
    writable: false, configurable: false,
  });

  window.__personaReceiveHostRPC = (msg) => {
    if (!msg || msg.jsonrpc !== "2.0") return;
    if (msg.id !== undefined && pendingRPC.has(msg.id)) {
      const entry = pendingRPC.get(msg.id);
      pendingRPC.delete(msg.id);
      if (msg.error) entry.reject(msg.error); else entry.resolve(msg.result);
    }
    for (const fn of rpcListeners) { try { fn(msg); } catch (_) {} }
    try { window.dispatchEvent(new MessageEvent("message", { data: msg })); } catch (_) {}
  };

  window.__personaNotifyHostContext = (ctx) => {
    try { window.dispatchEvent(new CustomEvent("persona-theme-change", { detail: ctx })); } catch (_) {}
    window.__personaReceiveHostRPC({ jsonrpc: "2.0", method: "ui/notifications/host-context-changed", params: ctx });
  };

  // Standard SEP-1865 guest postMessage adapter (routes JSON-RPC 2.0 to native persona handler).
  try {
    const origPost = window.postMessage.bind(window);
    window.addEventListener("message", (ev) => {
      const d = ev && ev.data;
      if (d && d.jsonrpc === "2.0" && typeof d.method === "string" && !d.method.startsWith("ui/notifications/")) {
        postRPC(d);
      }
    });
    void origPost;
  } catch (_) {}

  // Inject initial --p-* semantic theme variables before user styles.
  const cssText = (\(styleJSON))[0];
  const s = document.createElement("style");
  s.id = "persona-theme-tokens";
  s.textContent = cssText;
  (document.head || document.documentElement).prepend(s);

  // Debounced ResizeObserver reporting content height [44..640] (capped at 100000 in guest).
  let resizeTimer = null;
  let lastHeight = -1;
  const measureAndReport = () => {
    const b = document.body;
    const d = document.documentElement;
    if (!b || !d) return;
    const rectH = Math.ceil(b.getBoundingClientRect().height || 0);
    const contentH = rectH > 0 ? rectH : Math.max(b.scrollHeight || 0, b.offsetHeight || 0);
    const bounded = Math.min(Math.max(0, Math.round(contentH)), 100000);
    if (bounded > 0 && Math.abs(bounded - lastHeight) >= 2) {
      lastHeight = bounded;
      send({ kind: "resize", height: bounded });
    }
  };
  const scheduleResize = () => {
    if (resizeTimer) clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => {
      resizeTimer = null;
      if (typeof requestAnimationFrame === "function") requestAnimationFrame(measureAndReport);
      else measureAndReport();
    }, 50);
  };
  const attachObserver = () => {
    if (typeof ResizeObserver === "function" && document.body) {
      const ro = new ResizeObserver(scheduleResize);
      ro.observe(document.body);
      ro.observe(document.documentElement);
    }
    scheduleResize();
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", attachObserver, { once: true });
  else attachObserver();

  // Compact zero-dependency morphdom engine for 50-100ms throttled streaming HTML updates.
  const morphChildren = (fromParent, toParent) => {
    const toNodes = Array.from(toParent.childNodes);
    const fromNodes = Array.from(fromParent.childNodes);
    const len = Math.max(toNodes.length, fromNodes.length);
    for (let i = 0; i < len; i++) {
      const target = toNodes[i];
      const current = fromNodes[i];
      if (!target) {
        if (current) fromParent.removeChild(current);
        continue;
      }
      if (!current) {
        fromParent.appendChild(target.cloneNode(true));
        continue;
      }
      if (current.nodeType !== target.nodeType || current.nodeName !== target.nodeName) {
        fromParent.replaceChild(target.cloneNode(true), current);
        continue;
      }
      if (target.nodeType === 3 || target.nodeType === 8) {
        if (current.nodeValue !== target.nodeValue) current.nodeValue = target.nodeValue;
        continue;
      }
      if (target.nodeType === 1) {
        const curAttrs = Array.from(current.attributes);
        for (const a of curAttrs) {
          if (!target.hasAttribute(a.name)) current.removeAttribute(a.name);
        }
        for (const a of Array.from(target.attributes)) {
          if (current.getAttribute(a.name) !== a.value) current.setAttribute(a.name, a.value);
        }
        morphChildren(current, target);
      }
    }
  };

  window.__personaApplyMorph = (fragmentHTML) => {
    try {
      const tpl = document.createElement("template");
      tpl.innerHTML = String(fragmentHTML || "");
      const body = document.body;
      if (!body) return false;
      morphChildren(body, tpl.content);
      scheduleResize();
      return true;
    } catch (_) {
      return false;
    }
  };
})();
"""
}

/// A web view for a card's page that can reach nothing (see the top of this file); its requests come to `onRequest`.
@MainActor
final class SandboxedHTMLCoordinator: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
    var onRequest: (HTMLCardRequest) -> Void
    var onResize: (CGFloat) -> Void = { _ in }
    var onDisplayMode: (AssistantCardDisplayMode) -> Void = { _ in }
    var onUnavailable: () -> Void = {}
    /// The page was put in: from now on every main-frame navigation is cancelled.
    private var started = false
    private var loaded: String?
    private var loadedWasStreaming = false
    private var lastSyncedTokens: HTMLThemeTokens?
    private var currentDisplayMode: AssistantCardDisplayMode = .inline
    private var generation: UInt = 0
    private var loadTask: Task<Void, Never>?
    private var navigation: WKNavigation?
    private var acceptsMessages = false
    private weak var boundWebView: WKWebView?
    private var morphThrottler: HTMLMorphStreamThrottler?
    private(set) var instance: String?
    private let rulesLoader: @MainActor () async throws -> WKContentRuleList

    init(rulesLoader: @escaping @MainActor () async throws -> WKContentRuleList = SandboxedHTMLCoordinator.compiledRules,
         onRequest: @escaping (HTMLCardRequest) -> Void) {
        self.rulesLoader = rulesLoader
        self.onRequest = onRequest
    }

    static let handler = "persona"

    static func compiledRules() async throws -> WKContentRuleList {
        try await OfflineHTMLSandbox.card.rules()
    }

    static func makeWebView(_ coordinator: SandboxedHTMLCoordinator) -> WKWebView {
        let config = OfflineHTMLSandbox.configuration()
        let content = config.userContentController
        // A weak hop: the controller keeps its handler alive, which would keep the coordinator (and its closures).
        content.add(WeakScriptHandler(coordinator), name: handler)
        let web = WKWebView(frame: .zero, configuration: config)
        #if os(iOS)
        CallMediaGuard.shared.register(web) // a card's media stays still while a system call is live
        #endif
        web.navigationDelegate = coordinator
        web.uiDelegate = coordinator
        web.allowsLinkPreview = false
        web.allowsBackForwardNavigationGestures = false
        web.isOpaque = false
        web.backgroundColor = .clear
        web.scrollView.backgroundColor = .clear
        web.scrollView.bounces = false
        return web
    }

    /// Puts the page in once the rules are in place; without the rules nothing is loaded at all.
    /// During `isStreaming`, incremental updates are coalesced (65 ms) and morphed without full reloads.
    func load(
        _ html: String,
        in web: WKWebView,
        themeTokens: HTMLThemeTokens? = nil,
        displayMode: AssistantCardDisplayMode = .inline,
        isStreaming: Bool = false
    ) {
        boundWebView = web
        let resolvedTokens = themeTokens ?? lastSyncedTokens ?? HTMLThemeTokens.resolve(style: .current, dark: false)
        currentDisplayMode = displayMode

        // Streaming morph path: once the streaming shell is already loaded and accepting messages, morph in place.
        if isStreaming, loadedWasStreaming, acceptsMessages, loaded != html {
            loaded = html
            syncTheme(resolvedTokens, in: web)
            let throttler = morphThrottler ?? {
                let t = HTMLMorphStreamThrottler { [weak self, weak web] chunk in
                    guard let self, let web, self.acceptsMessages else { return }
                    self.applyMorphFragment(chunk, in: web)
                }
                morphThrottler = t
                return t
            }()
            throttler.enqueue(html)
            return
        }

        if loaded == html && loadedWasStreaming == isStreaming {
            syncTheme(resolvedTokens, in: web)
            return
        }

        morphThrottler?.cancel()
        loadTask?.cancel()
        generation &+= 1
        let ticket = generation
        let loader = rulesLoader
        loaded = html
        loadedWasStreaming = isStreaming
        lastSyncedTokens = resolvedTokens
        navigation = nil
        instance = nil
        acceptsMessages = false
        web.stopLoading()
        let initialBody = isStreaming ? SEP1865HostAdapter.stripScriptsForStreaming(html) : html
        loadTask = Task { [weak self, weak web] in
            let rules = try? await loader()
            // Compilation may finish after a page update or teardown. Never resurrect that old page.
            guard !Task.isCancelled, let self, let web, generation == ticket else { return }
            started = false
            guard let rules else {
                web.loadHTMLString("<p>\(String(localized: "Couldn't isolate the network, so this card won't run"))</p>", baseURL: nil)
                return
            }
            let controller = web.configuration.userContentController
            controller.removeAllContentRuleLists()
            controller.add(rules)
            controller.removeAllUserScripts()
            let instance = UUID().uuidString
            self.instance = instance
            let script = assistantHTMLBridgeScript(instance: instance, themeTokens: resolvedTokens)
            controller.addUserScript(WKUserScript(source: script, injectionTime: .atDocumentStart, forMainFrameOnly: true))
            navigation = web.loadHTMLString(sandboxDocumentPrefix + initialBody, baseURL: nil)
        }
    }

    /// Hot-syncs `--p-*` semantic theme variables into a running WKWebView without reloading it.
    func syncTheme(_ tokens: HTMLThemeTokens, in web: WKWebView) {
        guard lastSyncedTokens != tokens else { return }
        lastSyncedTokens = tokens
        guard acceptsMessages else { return }
        web.evaluateJavaScript(tokens.liveSyncScript, completionHandler: nil)
    }

    /// Pushes a sanitized SEP-1865 `ui/notifications/tool-input` or `tool-input-partial` notification to the guest.
    func pushToolInput(_ arguments: JSONValue, partial: Bool, in web: WKWebView) {
        guard acceptsMessages else { return }
        let msg = SEP1865HostAdapter.toolInputNotification(arguments: arguments, partial: partial)
        if let js = SEP1865HostAdapter.guestDispatchScript(for: msg) {
            web.evaluateJavaScript(js, completionHandler: nil)
        }
    }

    private func applyMorphFragment(_ rawHTML: String, in web: WKWebView) {
        let safeFragment = SEP1865HostAdapter.stripScriptsForStreaming(rawHTML)
        guard let encoded = try? JSONSerialization.data(withJSONObject: [safeFragment], options: []),
              let jsonArray = String(data: encoded, encoding: .utf8) else { return }
        web.evaluateJavaScript("window.__personaApplyMorph && window.__personaApplyMorph((\(jsonArray))[0]);", completionHandler: nil)
    }

    /// Cancel pending compilation as well as navigation, and detach every bridge before the representable disappears.
    func dismantle(_ web: WKWebView) {
        generation &+= 1
        morphThrottler?.cancel()
        morphThrottler = nil
        loadTask?.cancel()
        loadTask = nil
        loaded = nil
        loadedWasStreaming = false
        navigation = nil
        instance = nil
        acceptsMessages = false
        boundWebView = nil
        web.stopLoading()
        web.navigationDelegate = nil
        web.uiDelegate = nil
        web.configuration.userContentController.removeAllScriptMessageHandlers()
        web.configuration.userContentController.removeAllUserScripts()
        // Clear running timers even if a snapshot temporarily retains the view after SwiftUI releases it.
        web.loadHTMLString("", baseURL: nil)
    }

    /// A terminated content process has no valid bridge. Retry must load even the same HTML into a fresh instance.
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        guard loaded != nil else { return }
        generation &+= 1
        morphThrottler?.cancel()
        loadTask?.cancel()
        loadTask = nil
        loaded = nil
        loadedWasStreaming = false
        navigation = nil
        instance = nil
        acceptsMessages = false
        started = false
        webView.configuration.userContentController.removeAllUserScripts()
        onUnavailable()
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        guard let navigation, navigation === self.navigation else { return }
        acceptsMessages = true
    }

    // MARK: Navigation: the page itself, nothing else

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 preferences: WKWebpagePreferences) async -> (WKNavigationActionPolicy, WKWebpagePreferences) {
        (allows(action), preferences)
    }

    private func allows(_ action: WKNavigationAction) -> WKNavigationActionPolicy {
        if action.shouldPerformDownload { return .cancel }
        let scheme = action.request.url?.scheme?.lowercased() ?? ""
        if action.targetFrame?.isMainFrame == false {
            // A same-origin srcdoc frame can call the parent's bridge. Cards do not need child frames.
            return .cancel
        }
        // The main frame: the one load of the page, then no navigation away (links, location =, form posts).
        guard !started, scheme == "about" else { return .cancel }
        started = true
        return .allow
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse) async -> WKNavigationResponsePolicy {
        response.canShowMIMEType ? .allow : .cancel
    }

    /// target=_blank, window.open: no new windows.
    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction,
                 windowFeatures: WKWindowFeatures) -> WKWebView? { nil }

    /// Page-script dialogs are not a bridge: ignore them instead of letting arbitrary HTML open native prompts.
    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) { completionHandler() }

    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) { completionHandler(false) }

    func webView(_ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String, defaultText: String?,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (String?) -> Void) { completionHandler(nil) }

    // MARK: The bridge

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard acceptsMessages, message.name == Self.handler,
              let instance, let body = message.body as? [String: Any], body["instance"] as? String == instance else { return }

        let mainFrame = message.frameInfo.isMainFrame

        // 1. Debounced ResizeObserver height message: { kind: "resize", height, instance }
        if mainFrame, (body["kind"] as? String) == "resize" {
            let rawHeight = (body["height"] as? NSNumber)?.doubleValue
            if let rawHeight, let clamped = AssistantHTMLCard.clampedDynamicHeight(rawHeight) {
                onResize(clamped)
            }
            return
        }

        // 2. Phase 3 SEP-1865 JSON-RPC 2.0 adapter layered over the exact same sandbox + confirmation flow.
        if let incoming = SEP1865HostAdapter.parse(body, mainFrame: mainFrame) {
            let tokens = lastSyncedTokens ?? HTMLThemeTokens.resolve(style: .current, dark: false)
            let effect = SEP1865HostAdapter.dispatch(incoming, tokens: tokens, displayMode: currentDisplayMode)
            switch effect {
            case .respond(let reply):
                sendRPCResponse(reply)
            case .confirm(let request, let ack):
                if let ack { sendRPCResponse(ack) }
                onRequest(request)
            case .resize(let height, let ack):
                if let ack { sendRPCResponse(ack) }
                onResize(height)
            case .displayMode(let mode, let ack):
                currentDisplayMode = mode
                if let ack { sendRPCResponse(ack) }
                onDisplayMode(mode)
            }
            return
        }

        // 3. Direct Persona reply/open bridge.
        if let request = HTMLCardRequest.parse(body, mainFrame: mainFrame) {
            onRequest(request)
        }
    }

    private func sendRPCResponse(_ payload: JSONValue) {
        guard let web = boundWebView, acceptsMessages,
              let js = SEP1865HostAdapter.guestDispatchScript(for: payload) else { return }
        web.evaluateJavaScript(js, completionHandler: nil)
    }
}

/// Holds the coordinator weakly for the user content controller.
@MainActor
private final class WeakScriptHandler: NSObject, WKScriptMessageHandler {
    weak var target: SandboxedHTMLCoordinator?
    init(_ target: SandboxedHTMLCoordinator) { self.target = target }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(controller, didReceive: message)
    }
}

struct SandboxedHTMLView: UIViewRepresentable {
    let html: String
    var themeTokens: HTMLThemeTokens? = nil
    var displayMode: AssistantCardDisplayMode = .inline
    var isStreaming: Bool = false
    var onRequest: (HTMLCardRequest) -> Void
    var onResize: (CGFloat) -> Void = { _ in }
    var onDisplayMode: (AssistantCardDisplayMode) -> Void = { _ in }
    var onUnavailable: () -> Void = {}

    func makeCoordinator() -> SandboxedHTMLCoordinator {
        let coordinator = SandboxedHTMLCoordinator(onRequest: onRequest)
        coordinator.onResize = onResize
        coordinator.onDisplayMode = onDisplayMode
        coordinator.onUnavailable = onUnavailable
        return coordinator
    }

    func makeUIView(context: Context) -> WKWebView {
        let web = SandboxedHTMLCoordinator.makeWebView(context.coordinator)
        context.coordinator.load(html, in: web, themeTokens: themeTokens, displayMode: displayMode, isStreaming: isStreaming)
        return web
    }

    func updateUIView(_ web: WKWebView, context: Context) {
        context.coordinator.onRequest = onRequest
        context.coordinator.onResize = onResize
        context.coordinator.onDisplayMode = onDisplayMode
        context.coordinator.onUnavailable = onUnavailable
        context.coordinator.load(html, in: web, themeTokens: themeTokens, displayMode: displayMode, isStreaming: isStreaming)
    }

    static func dismantleUIView(_ web: WKWebView, coordinator: SandboxedHTMLCoordinator) {
        coordinator.dismantle(web)
    }
}

#if DEBUG
extension View {
    /// `-showSampleHTMLCard YES`: html cards in a sheet, one waiting for Run and one running, for screenshots.
    func htmlCardSample() -> some View { modifier(HTMLCardSample()) }
}

private struct HTMLCardSample: ViewModifier {
    @State private var shown = UserDefaults.standard.bool(forKey: "showSampleHTMLCard")
        || UserDefaults.standard.string(forKey: "showSampleHTMLCard") == "open"
        || UserDefaults.standard.string(forKey: "showSampleHTMLCard") == "v14"
        || UserDefaults.standard.string(forKey: "showSampleHTMLCard") == "v14-matrix"
        || UserDefaults.standard.string(forKey: "showSampleHTMLCard") == "seamless"
    @State private var replied: String?
    @State private var opened: URL?
    private let mode = UserDefaults.standard.string(forKey: "showSampleHTMLCard") ?? ""
    private var showingLinks: Bool { mode == "open" }
    private var showingV14Demo: Bool { mode == "v14" }
    private var showingV14MatrixDemo: Bool { mode == "v14-matrix" }
    private var showingSeamlessDemo: Bool { mode == "seamless" }

    // i18n-ignore
    private static let linkPage = """
        <!doctype html><meta name="viewport" content="width=device-width,initial-scale=1">
        <p>只有确认后才会打开链接。</p>
        <button onclick="persona.open('https://example.com/card')">打开链接</button>
        """

    // i18n-ignore
    static let page = """
        <!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1">
        <style>
          body{padding:12px;color:var(--p-ink,#1c1c1e)}
          .bars{display:flex;gap:10px;align-items:flex-end;height:150px}
          .bar{flex:1;border-radius:8px 8px 4px 4px;background:linear-gradient(var(--p-accent,#5e8bff),var(--p-ai,#3a63e0));position:relative}
          .bar span{position:absolute;bottom:-20px;width:100%;text-align:center;font-size:12px;color:var(--p-ink-2)}
          button{margin-top:34px;font:inherit;padding:8px 14px;border-radius:var(--p-radius-control,10px);border:0;background:var(--p-accent,#3a63e0);color:var(--p-accent-ink,#fff)}
        </style></head><body>
        <div class="bars" role="img" aria-label="三个方案的得分：A 62，B 88，C 45">
          <div class="bar" style="height:62%"><span>A</span></div>
          <div class="bar" style="height:88%"><span>B</span></div>
          <div class="bar" style="height:45%"><span>C</span></div>
        </div>
        <button onclick="persona.reply('选 B')">选 B</button>
        </body></html>
        """

    // i18n-ignore
    static let seamlessDemoHTML = """
        <!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1">
        <style>
          *{box-sizing:border-box}
          body{margin:0;padding:20px 20px 14px;background:var(--p-surface);color:var(--p-ink);font-family:var(--p-font-sans);font-variant-numeric:tabular-nums;-webkit-font-smoothing:antialiased}
          .hdr{display:flex;align-items:baseline;justify-content:space-between;gap:12px;margin-bottom:18px}
          .title{font-size:17px;font-weight:600;letter-spacing:-0.02em;color:var(--p-ink)}
          .meta{font-family:var(--p-font-mono);font-size:11px;font-weight:500;color:var(--p-ink-3);white-space:nowrap}
          .metrics{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px 18px;margin-bottom:20px}
          .m-label{font-size:12px;font-weight:500;color:var(--p-ink-3);line-height:1.3}
          .m-val-row{display:flex;align-items:baseline;gap:4px;margin-top:4px;white-space:nowrap}
          .m-num{font-size:22px;font-weight:600;letter-spacing:-0.025em;color:var(--p-ink);line-height:1.15}
          .m-unit{font-size:12px;font-weight:500;color:var(--p-ink-3)}
          .m-sub{display:flex;align-items:center;gap:6px;margin-top:5px;font-size:12px;color:var(--p-ink-2)}
          .dot{width:5.5px;height:5.5px;border-radius:999px;flex-shrink:0}
          .dot-sage{background:var(--p-green)}
          .dot-iris{background:var(--p-ai)}
          .dot-slate{background:var(--p-accent)}
          .dot-ochre{background:var(--p-orange)}
          .section-label{font-size:12px;font-weight:500;color:var(--p-ink-3);margin-bottom:10px}
          .bar-wrap{height:7px;border-radius:999px;background:var(--p-inset);overflow:hidden;display:flex;gap:2px}
          .seg1{width:77.4%;background:var(--p-accent);border-radius:3px}
          .seg2{width:22.6%;background:var(--p-orange);border-radius:3px}
          .legend{display:flex;flex-wrap:wrap;gap:14px;margin-top:10px;font-size:12px;color:var(--p-ink-2)}
          .leg-item{display:inline-flex;align-items:center;gap:6px;white-space:nowrap}
          .leg-val{font-family:var(--p-font-mono);font-weight:600;color:var(--p-ink)}
          .foot{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-top:18px}
          .note{font-size:12px;color:var(--p-ink-3);line-height:1.35}
          .cta{border:none;border-radius:999px;padding:8px 15px;font:600 12.5px/1.2 var(--p-font-sans);background:var(--p-ink);color:var(--p-accent-ink);white-space:nowrap;cursor:pointer}
        </style></head><body>
        <div class="hdr"><span class="title">Seamless Tier-1 Sandbox</span><span class="meta">SEP-1865 · v1.1</span></div>
        <div class="metrics">
          <div>
            <div class="m-label">Semantic Tokens</div>
            <div class="m-val-row"><span class="m-num">25</span><span class="m-unit">vars</span></div>
            <div class="m-sub"><span class="dot dot-slate"></span><span>90/8/2 palette</span></div>
          </div>
          <div>
            <div class="m-label">Network Isolation</div>
            <div class="m-val-row"><span class="m-num">0</span><span class="m-unit">leaks</span></div>
            <div class="m-sub"><span class="dot dot-sage"></span><span>Verified sandbox</span></div>
          </div>
          <div>
            <div class="m-label">AI Bridge</div>
            <div class="m-val-row"><span class="m-num">1.1</span><span class="m-unit">JSON-RPC</span></div>
            <div class="m-sub"><span class="dot dot-iris"></span><span>Host context sync</span></div>
          </div>
          <div>
            <div class="m-label">Auto Height</div>
            <div class="m-val-row"><span class="m-num">65</span><span class="m-unit">ms</span></div>
            <div class="m-sub"><span>ResizeObserver</span></div>
          </div>
        </div>
        <div class="section-label">Token Budget Distribution</div>
        <div class="bar-wrap"><div class="seg1"></div><div class="seg2"></div></div>
        <div class="legend">
          <span class="leg-item"><span class="dot dot-slate"></span><span>Weights</span><span class="leg-val">77.4%</span></span>
          <span class="leg-item"><span class="dot dot-ochre"></span><span>KV Cache</span><span class="leg-val">4.10 GB</span></span>
        </div>
        <div class="foot">
          <span class="note">Borderless surface · Live synced to Light &amp; Dark</span>
          <button class="cta" onclick="persona.reply('Inspect sandbox metrics')">Inspect</button>
        </div>
        </body></html>
        """

    func body(content: Content) -> some View {
        content.sheet(isPresented: $shown) {
            NavigationStack {
                ScrollView {
                    if showingV14Demo || showingV14MatrixDemo {
                        IntelligentChatUIV14DemoSheet(matrixFirst: showingV14MatrixDemo)
                    } else if showingSeamlessDemo {
                        VStack(spacing: EditorialV35.sectionGap) {
                            AssistantHTMLCard(
                                title: "Seamless Tier-1 HTML Sandbox", // i18n-ignore
                                html: Self.seamlessDemoHTML,
                                height: 340,
                                fallback: "Seamless Tier-1 HTML card with 25 --p-* CSS variables and ResizeObserver.", // i18n-ignore
                                autoRun: true,
                                onReply: { replied = $0; return true },
                                onOpen: { opened = $0 },
                                seamless: true
                            )
                            AssistantHTMLCard(
                                title: "Compact Density Mode", // i18n-ignore
                                html: Self.seamlessDemoHTML,
                                height: 340,
                                fallback: "Tap Expand to open the interactive view.", // i18n-ignore
                                autoRun: true,
                                onReply: { replied = $0; return true },
                                onOpen: { opened = $0 },
                                seamless: true,
                                density: .compact
                            )
                        }
                        .padding(Theme.Space.page)
                    } else {
                        VStack(spacing: Theme.Space.l) {
                            AssistantHTMLCard(title: showingLinks ? "链接确认" : "三个方案的得分", // i18n-ignore
                                              html: showingLinks ? Self.linkPage : Self.page, height: 240,
                                              fallback: showingLinks ? "打开前需要确认。" : "A 62 分，B 88 分，C 45 分；B 最高。", // i18n-ignore
                                              autoRun: false, onReply: { replied = $0; return true }, onOpen: { opened = $0 })
                            AssistantHTMLCard(title: showingLinks ? "链接确认（运行中）" : "三个方案的得分（运行中）", // i18n-ignore
                                              html: showingLinks ? Self.linkPage : Self.page, height: 240,
                                              fallback: showingLinks ? "打开前需要确认。" : "A 62 分，B 88 分，C 45 分。", // i18n-ignore
                                              autoRun: true, onReply: { replied = $0; return true }, onOpen: { opened = $0 })
                            if let replied { Text("已回复：\(replied)").font(Theme.Font.secondary).accessibilityIdentifier("html-card-replied") } // i18n-ignore
                            if let opened { Text("已打开：\(opened.absoluteString)").font(Theme.Font.secondary).accessibilityIdentifier("html-card-opened") } // i18n-ignore
                        }
                        .padding(Theme.Space.page)
                    }
                }
                .background(showingV14Demo || showingV14MatrixDemo || showingSeamlessDemo ? EditorialV35.page : Theme.systemPage)
                .navigationTitle(showingV14Demo || showingV14MatrixDemo ? "Intelligent Chat UI v3.5" : showingSeamlessDemo ? "Seamless Tier-1 HTML" : "HTML 卡片") // i18n-ignore
                .navigationBarTitleDisplayMode(.inline)
            }
        }
    }
}
#endif
