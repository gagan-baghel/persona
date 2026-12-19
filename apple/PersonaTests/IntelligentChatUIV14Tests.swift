import Foundation
import PersonaWire
import SwiftUI
import Testing
import UIKit
import WebKit
@testable import Persona

/// Comprehensive iOS verification for Intelligent Chat UI Phases 1–3:
/// - Phase 1: `--p-*` semantic CSS variables across all 5 AppStyles + ExtensionThemePalette + live sync + ResizeObserver + seamless/fullscreen
/// - Phase 2: UI v14 reactive engine, RFC 4.4 LLM Decode card, Action.set, Action.reply bound values, stream protocol 2, ShareCardParts static export
/// - Phase 3: SEP-1865 JSON-RPC 2.0 host bridge adapter, `window.persona.host` v1.1, and 50–100 ms throttled `morphdom`
@Suite(.serialized)
@MainActor
struct IntelligentChatUIV14Tests {

    // MARK: - Phase 1: Semantic CSS Variables & Theme Sync

    @Test func themeTokensExportAll25VariablesAcrossAllAppStylesAndExtensionThemes() throws {
        for style in AppStyle.allCases {
            for dark in [false, true] {
                let tokens = HTMLThemeTokens.resolve(style: style, dark: dark)
                #expect(tokens.variables.count == 25)
                for key in HTMLThemeTokens.allVariableNames {
                    let val = try #require(tokens.variables[key], "Missing \(key) for \(style.rawValue) dark=\(dark)")
                    #expect(!val.isEmpty)
                }
                #expect(tokens.rootStyleCSS.contains("--p-accent:"))
                #expect(tokens.liveSyncScript.contains("colorScheme"))
            }
        }

        // ExtensionThemePalette overrides accent & semantic roles
        let extPalette = try #require(ExtensionThemePalette(
            id: "test-theme",
            name: "Test",
            light: ExtensionThemeColors(accent: "#112233", positive: "#128834", caution: "#D07700", danger: "#CC2222", ai: "#6644CC"),
            dark: ExtensionThemeColors(accent: "#445566", positive: "#33DD66", caution: "#FFAA22", danger: "#FF5555", ai: "#AA88FF")
        ))
        let lightExt = HTMLThemeTokens.resolve(style: .glass, color: .extensionTheme, extensionTheme: extPalette, dark: false)
        let darkExt = HTMLThemeTokens.resolve(style: .glass, color: .extensionTheme, extensionTheme: extPalette, dark: true)
        #expect(lightExt.variables["--p-accent"] == "#112233")
        #expect(lightExt.variables["--p-green"] == "#128834")
        #expect(darkExt.variables["--p-accent"] == "#445566")
        #expect(darkExt.variables["--p-ai"] == "#AA88FF")
    }

    @Test func v35EditorialTokensExportExact9082PaletteAndRadii() throws {
        let light = HTMLThemeTokens.resolve(style: .glass, dark: false)
        #expect(light.variables["--p-page"] == "#FFFFFF")
        #expect(light.variables["--p-surface"] == "#F6F6F4")
        #expect(light.variables["--p-inset"] == "#ECECE8")
        #expect(light.variables["--p-ink"] == "#18181B")
        #expect(light.variables["--p-ink-2"] == "#6E6E75")
        #expect(light.variables["--p-ink-3"] == "#9A9AA2")
        #expect(light.variables["--p-accent"] == "#3B6399")
        #expect(light.variables["--p-accent-ink"] == "#FFFFFF")
        #expect(light.variables["--p-green"] == "#397867")
        #expect(light.variables["--p-orange"] == "#C98A55")
        #expect(light.variables["--p-red"] == "#BF6550")
        #expect(light.variables["--p-ai"] == "#6D62A6")
        #expect(light.variables["--p-radius-card"] == "20px")
        #expect(light.variables["--p-radius-control"] == "12px")

        let dark = HTMLThemeTokens.resolve(style: .glass, dark: true)
        #expect(dark.variables["--p-page"] == "#0F0F11")
        #expect(dark.variables["--p-surface"] == "#18181B")
        #expect(dark.variables["--p-inset"] == "#222226")
        #expect(dark.variables["--p-ink"] == "#F0F0F2")
        #expect(dark.variables["--p-ink-2"] == "#A1A1AA")
        #expect(dark.variables["--p-ink-3"] == "#6C6C74")
        #expect(dark.variables["--p-accent"] == "#729AD1")
        #expect(dark.variables["--p-accent-ink"] == "#111113")
        #expect(dark.variables["--p-green"] == "#5DA590")
        #expect(dark.variables["--p-orange"] == "#D89F6E")
        #expect(dark.variables["--p-red"] == "#DC8671")
        #expect(dark.variables["--p-ai"] == "#9C92D4")
        #expect(dark.variables["--p-radius-card"] == "20px")
        #expect(dark.variables["--p-radius-control"] == "12px")

        // Active matrix wash stays strictly within 8.5%–14.5% (light) and 12%–20% (dark).
        #expect(abs(EditorialV35.activeTileWashAlpha(intensity: 0, dark: false) - 0.085) < 0.0001)
        #expect(abs(EditorialV35.activeTileWashAlpha(intensity: 1, dark: false) - 0.145) < 0.0001)
        #expect(abs(EditorialV35.activeTileWashAlpha(intensity: 0, dark: true) - 0.12) < 0.0001)
        #expect(abs(EditorialV35.activeTileWashAlpha(intensity: 1, dark: true) - 0.20) < 0.0001)
    }

    @Test func editorialMetricPartsSeparatesValueAndUnitCleanly() {
        #expect(EditorialMetricParts.split("198.05 FLOP/B") == EditorialMetricParts(primary: "198.05", unit: "FLOP/B", tight: false))
        #expect(EditorialMetricParts.split("100.0%") == EditorialMetricParts(primary: "100.0", unit: "%", tight: true))
        #expect(EditorialMetricParts.split("22286 tok/s") == EditorialMetricParts(primary: "22286", unit: "tok/s", tight: false))
        #expect(EditorialMetricParts.split("9 / 16") == EditorialMetricParts(primary: "9", unit: "/ 16", tight: false))
        #expect(EditorialMetricParts.split("288 B") == EditorialMetricParts(primary: "288", unit: "B", tight: false))
        #expect(EditorialMetricParts.split("Active") == EditorialMetricParts(primary: "Active", unit: nil, tight: false))
    }

    @Test func dynamicHeightClampsBetween44And640WhileRejectingInvalidHeights() {
        #expect(AssistantHTMLCard.clampedDynamicHeight(10) == 44)
        #expect(AssistantHTMLCard.clampedDynamicHeight(44) == 44)
        #expect(AssistantHTMLCard.clampedDynamicHeight(275.4) == 275)
        #expect(AssistantHTMLCard.clampedDynamicHeight(900) == 640)
        #expect(AssistantHTMLCard.clampedDynamicHeight(-5) == nil)
        #expect(AssistantHTMLCard.clampedDynamicHeight(.nan) == nil)
        #expect(AssistantHTMLCard.clampedDynamicHeight(.infinity) == nil)
        #expect(AssistantHTMLCard.clampedDynamicHeight(200_000) == nil)
    }

    // MARK: - Phase 2: UI v14 Reactive Engine, Action.set, Bound Reply Values, Stream Protocol 2 & ShareCardParts

    private static let rfc44JSON: String = {
        let url = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent() // PersonaTests
            .deletingLastPathComponent() // apple
            .deletingLastPathComponent() // repo root
            .appendingPathComponent("schema/extension/examples/assistant/v14-llm-decode.json")
        return (try? String(contentsOf: url, encoding: .utf8)) ?? ""
    }()

    @Test func rfc44AssistantViewModelMutatesLocallyAndResolvesBoundReplyValues() async throws {
        #expect(!Self.rfc44JSON.isEmpty)
        let view = try #require(AssistantRichMarkdown.decode(Self.rfc44JSON))
        #expect(AssistantRichMarkdown.supports(view))

        var submitted: [AssistantViewSubmission] = []
        let store = AssistantViewsStore()
        let scope = AssistantViewScope(group: "test", conversation: "conv-v14")
        let vm = AssistantViewModel(
            key: "msg/0",
            scope: scope,
            view: view,
            version: 1,
            complete: true,
            registered: true,
            store: store,
            deps: .init(send: { sub in
                submitted.append(sub)
                return ExtensionViewAction(
                    key: sub.key,
                    action: sub.action,
                    values: sub.values,
                    clientMsgId: sub.clientMsgID,
                    status: "sent",
                    version: sub.version
                )
            })
        )

        // Initial batch = 32 -> 30.87 FLOP/B, caution
        #expect(vm.v14Runtime.boundSubString(literal: "", componentKey: "decode-stats", location: nil, subIndex: 0, field: "value") == "30.87 FLOP/B")
        #expect(vm.v14Runtime.boundSubTone(literal: nil, componentKey: "decode-stats", location: nil, subIndex: 0, field: "tone") == "caution")

        // Mutate locally via control_bar binding -> batch = 256 (zero Hub roundtrip!)
        #expect(vm.v14Runtime.setValue(.number(256), forKey: "batch"))
        #expect(submitted.isEmpty)
        #expect(vm.v14Runtime.boundSubString(literal: "", componentKey: "decode-stats", location: nil, subIndex: 0, field: "value") == "198.05 FLOP/B")
        #expect(vm.v14Runtime.boundSubTone(literal: nil, componentKey: "decode-stats", location: nil, subIndex: 0, field: "tone") == "positive")
        #expect(vm.v14Runtime.boundSubString(literal: "", componentKey: "decode-stats", location: nil, subIndex: 2, field: "value") == "22286")

        // Action.reply resolves bound values.selected_batch = "256"
        let replyBtn = try #require(view.sections.last?.items.compactMap { item -> ExtensionAction? in
            if case .button(let b) = item { return b.action }
            return nil
        }.first)
        _ = await vm.perform(replyBtn)
        #expect(submitted.count == 1)
        #expect(submitted.first?.values["selected_batch"] == "256")
    }

    @Test func actionSetRunsLocallyWithZeroRoundtripAndNeverConsumesReply() async throws {
        let setAction = ExtensionAction(
            id: "preset_256",
            set: ExtensionSetActionTarget(additionalProperties: ["batch": .number(256)])
        )
        let replyAction = ExtensionAction(id: "send", reply: "Go")
        let view = ExtensionView(
            title: "Set Test",
            sections: [ExtensionSection(items: [
                .button(ExtensionButtonComponent(key: "b1", title: "Set 256", action: setAction)),
                .button(ExtensionButtonComponent(key: "b2", title: "Reply", action: replyAction)),
            ])],
            fallback: "Fallback",
            model: ExtensionDataModel(additionalProperties: ["batch": .number(1)])
        )
        var sendCount = 0
        let vm = AssistantViewModel(
            key: "k1",
            scope: AssistantViewScope(group: "g", conversation: "c"),
            view: view,
            version: 1,
            complete: false, // Even while streaming, Action.set works while reply stays locked!
            registered: false,
            store: AssistantViewsStore(),
            deps: .init(send: { sub in
                sendCount += 1
                return ExtensionViewAction(key: sub.key, action: sub.action, clientMsgId: sub.clientMsgID, status: "sent", version: sub.version)
            })
        )

        #expect(vm.isEnabled(setAction))
        #expect(!vm.isEnabled(replyAction))

        _ = await vm.perform(setAction)
        #expect(sendCount == 0)
        #expect(vm.v14Runtime.model["batch"] == .number(256))
        #expect(vm.record == nil)
    }

    @Test func shareCardPartsExportsUIV14LiveModelSnapshotWithoutDegradingToFallback() throws {
        let message = "Here is the live decode analysis:\n\n```persona-view\n\(Self.rfc44JSON)\n```"
        let liveModel = ExtensionDataModel(additionalProperties: [
            "batch": .number(256),
            "weights_gb": .number(14),
            "kv_gb_per_seq": .number(0.016),
            "flops_per_tok_g": .number(14),
            "peak_tflops": .number(312),
            "mem_bw_tbs": .number(2.0),
            "ridge_point": .number(156),
        ])

        let parts = ShareCardParts.of(message, liveModels: ["msg-1/0": liveModel], itemID: "msg-1")
        let cardView = parts.compactMap { part -> ExtensionView? in
            if case .card(let v) = part { return v }
            return nil
        }.first
        let exported = try #require(cardView, "UI v14 card must export as .card, never degrade to .words fallback")
        #expect(ShareCardParts.drawable(exported))
        #expect(exported.model?.additionalProperties["batch"] == .number(256))

        // Verify bindings survived snapshot copy and evaluate to Batch=256 values
        let runtime = ExtensionV14Runtime(view: exported, readOnly: true)
        #expect(runtime.boundSubString(literal: "", componentKey: "decode-stats", location: nil, subIndex: 0, field: "value") == "198.05 FLOP/B")

        // Render offscreen via ImageRenderer to prove static export produces a real non-empty image
        let renderer = ImageRenderer(content: ShareCardViewCard(view: exported).frame(width: 360).environment(AppModel.shared))
        renderer.proposedSize = ProposedViewSize(width: 360, height: nil)
        renderer.scale = 2
        let image = try #require(renderer.uiImage)
        #expect(image.size.width >= 350 && image.size.height > 120)
    }

    @Test func assistantViewsStoreProcessesStreamProtocol2Envelopes() {
        let store = AssistantViewsStore()
        let conv = "conv-stream-2"
        let group = "hub-1"

        let begin = ExtensionSurfaceStreamEnvelope(
            type: .assistantSurfaceStream,
            conversation: conv,
            surfaceId: ExtensionSurfaceID("surf_a"),
            readonly: true,
            frame: .surfaceBegin(ExtensionSurfaceBeginFrame(
                protocol: 2, surfaceId: ExtensionSurfaceID("surf_a"), seq: 1, uiVersion: 14, title: "Streaming", fallback: "Streaming fallback"
            ))
        )
        #expect(store.receiveSurface(begin, group: group))
        #expect(store.surface("surf_a", conversation: conv, group: group)?.isReadOnly == true)
        #expect(!store.isRegistered("surf_a", scope: AssistantViewScope(group: group, conversation: conv)))

        let commit = ExtensionSurfaceStreamEnvelope(
            type: .assistantSurfaceStream,
            conversation: conv,
            surfaceId: ExtensionSurfaceID("surf_a"),
            readonly: false,
            frame: .surfaceCommit(ExtensionSurfaceCommitFrame(
                protocol: 2, surfaceId: ExtensionSurfaceID("surf_a"), seq: 2, registered: true, viewKey: "card_1", version: 1
            ))
        )
        #expect(store.receiveSurface(commit, group: group))
        #expect(store.surface("surf_a", conversation: conv, group: group)?.isReadOnly == false)
        #expect(store.isRegistered("card_1", scope: AssistantViewScope(group: group, conversation: conv)))
        #expect(store.view("card_1", conversation: conv, group: group)?.version == 1)
    }

    // MARK: - Phase 3: SEP-1865 JSON-RPC 2.0 Host Adapter & Throttled morphdom

    @Test func sep1865HostAdapterRoutesMethodsSecurelyAndSanitizesToolInput() throws {
        let tokens = HTMLThemeTokens.resolve(style: .glass, dark: true)

        // 1. ui/initialize returns capabilities & 25 --p-* variables
        let initMsg = try #require(SEP1865HostAdapter.parse([
            "kind": "sep1865",
            "payload": ["jsonrpc": "2.0", "id": 1, "method": "ui/initialize", "params": [:]],
        ], mainFrame: true))
        let initEffect = SEP1865HostAdapter.dispatch(initMsg, tokens: tokens, displayMode: .inline)
        guard case .respond(let initResp) = initEffect, case .object(let respObj) = initResp,
              case .object(let res)? = respObj["result"],
              case .object(let caps)? = res["capabilities"] else {
            Issue.record("Expected JSON-RPC initialize result")
            return
        }
        #expect(caps["bridgeVersion"] == .string("1.1"))
        #expect(caps["tier"] == .string("tier1"))
        #expect(caps["networkAllowed"] == .bool(false))

        // 2. ui/message forces Persona native reply confirmation (never silent send)
        let msgCall = try #require(SEP1865HostAdapter.parse([
            "kind": "sep1865",
            "payload": ["jsonrpc": "2.0", "id": 2, "method": "ui/message", "params": ["text": "  Confirm B=256  "]],
        ], mainFrame: true))
        let msgEffect = SEP1865HostAdapter.dispatch(msgCall, tokens: tokens, displayMode: .inline)
        guard case .confirm(let req, _) = msgEffect else {
            Issue.record("ui/message must route to native confirmation")
            return
        }
        #expect(req == .reply("Confirm B=256"))

        // 3. ui/open-link allows https & persona://, rejects javascript: / http:
        let goodLink = try #require(SEP1865HostAdapter.parse([
            "kind": "sep1865",
            "payload": ["jsonrpc": "2.0", "id": 3, "method": "ui/open-link", "params": ["url": "https://example.com/docs"]],
        ], mainFrame: true))
        if case .confirm(let linkReq, _) = SEP1865HostAdapter.dispatch(goodLink, tokens: tokens, displayMode: .inline) {
            #expect(linkReq == .open(URL(string: "https://example.com/docs")!))
        } else {
            Issue.record("Allowed https link must route to native confirmation")
        }

        let badLink = try #require(SEP1865HostAdapter.parse([
            "kind": "sep1865",
            "payload": ["jsonrpc": "2.0", "id": 4, "method": "ui/open-link", "params": ["url": "javascript:alert(1)"]],
        ], mainFrame: true))
        if case .respond(let errResp) = SEP1865HostAdapter.dispatch(badLink, tokens: tokens, displayMode: .inline) {
            #expect(errResp["error"] != nil)
        } else {
            Issue.record("javascript: link must be rejected")
        }

        // 4. ui/size-changed clamps to [44..640]
        let sizeCall = try #require(SEP1865HostAdapter.parse([
            "kind": "sep1865",
            "payload": ["jsonrpc": "2.0", "id": 5, "method": "ui/size-changed", "params": ["height": 999]],
        ], mainFrame: true))
        if case .resize(let h, _) = SEP1865HostAdapter.dispatch(sizeCall, tokens: tokens, displayMode: .inline) {
            #expect(h == 640)
        } else {
            Issue.record("Expected resize effect")
        }

        // 5. ui/request-display-mode maps side_panel -> fullscreen on iOS
        let modeCall = try #require(SEP1865HostAdapter.parse([
            "kind": "sep1865",
            "payload": ["jsonrpc": "2.0", "id": 6, "method": "ui/request-display-mode", "params": ["mode": "side_panel"]],
        ], mainFrame: true))
        if case .displayMode(let mode, _) = SEP1865HostAdapter.dispatch(modeCall, tokens: tokens, displayMode: .inline) {
            #expect(mode == .fullscreen)
        } else {
            Issue.record("Expected fullscreen presentation mode")
        }

        // 6. Non-mainFrame rejected
        #expect(SEP1865HostAdapter.parse(["kind": "sep1865", "payload": ["jsonrpc": "2.0", "method": "ui/initialize"]], mainFrame: false) == nil)

        // 7. Tool input sanitizer strips secrets/cookies/tokens
        let sanitized = SEP1865HostAdapter.sanitizeToolInput(.object([
            "query": .string("roofline"),
            "cookie": .string("session=secret"),
            "hub_token": .string("tok_123"),
            "nested": .object(["authorization": .string("Bearer x"), "ok": .bool(true)]),
        ]))
        #expect(sanitized["query"] == .string("roofline"))
        #expect(sanitized["cookie"] == nil)
        #expect(sanitized["hub_token"] == nil)
        #expect(sanitized["nested"]?["authorization"] == nil)
        #expect(sanitized["nested"]?["ok"] == .bool(true))

        // 8. Streaming HTML strips scripts & inline event handlers
        let stripped = SEP1865HostAdapter.stripScriptsForStreaming("<div onclick=\"evil()\">Hello</div><script>alert(1)</script><p>Tail")
        #expect(!stripped.contains("<script"))
        #expect(!stripped.contains("onclick"))
        #expect(stripped.contains("Hello") && stripped.contains("Tail"))
    }

    @Test func realWebViewInjectsThemeTokensHostV11ResizeObserverAndMorphdom() async throws {
        var resizedHeights: [CGFloat] = []
        var requests: [HTMLCardRequest] = []
        let coordinator = SandboxedHTMLCoordinator { requests.append($0) }
        coordinator.onResize = { resizedHeights.append($0) }
        let web = SandboxedHTMLCoordinator.makeWebView(coordinator)
        defer { coordinator.dismantle(web) }

        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 360, height: 600))
        web.frame = window.bounds
        window.addSubview(web)
        window.isHidden = false
        defer { window.isHidden = true }

        let lightTokens = HTMLThemeTokens.resolve(style: .lark, dark: false)
        coordinator.load("<div id='box' style='height:180px'>v1</div>", in: web, themeTokens: lightTokens, isStreaming: true)

        for _ in 0..<80 {
            try await Task.sleep(for: .milliseconds(50))
            if (try? await web.evaluateJavaScript("document.querySelector('#box')?.textContent")) as? String == "v1" {
                break
            }
        }

        // Verify window.persona.host v1.1 + --p-accent injected + ResizeObserver reported
        let probe = try await web.callAsyncJavaScript("""
            const cs = getComputedStyle(document.documentElement);
            return {
              bridgeVersion: window.persona?.host?.bridgeVersion,
              tier: window.persona?.host?.tier,
              mcpAppsReady: window.persona?.host?.mcpAppsReady,
              frozen: Object.isFrozen(window.persona) && Object.isFrozen(window.persona.host),
              accent: cs.getPropertyValue('--p-accent').trim(),
              hasMorph: typeof window.__personaApplyMorph === 'function'
            };
            """, arguments: [:], contentWorld: .page) as? [String: Any] ?? [:]

        #expect(probe["bridgeVersion"] as? String == "1.1")
        #expect(probe["tier"] as? String == "tier1")
        #expect(probe["mcpAppsReady"] as? Bool == true)
        #expect(probe["frozen"] as? Bool == true)
        #expect(probe["accent"] as? String == lightTokens.variables["--p-accent"])
        #expect(probe["hasMorph"] as? Bool == true)

        // Hot-sync dark theme without reload
        let darkTokens = HTMLThemeTokens.resolve(style: .clay, dark: true)
        coordinator.syncTheme(darkTokens, in: web)
        try await Task.sleep(for: .milliseconds(100))
        let syncedAccent = try await web.evaluateJavaScript("getComputedStyle(document.documentElement).getPropertyValue('--p-accent').trim()") as? String
        #expect(syncedAccent == darkTokens.variables["--p-accent"])

        // Throttled morphdom streaming update mutates DOM in-place without executing injected script
        coordinator.load("<div id='box' style='height:220px'>v2-morphed</div><script>window.ranDuringStream=true</script>", in: web, themeTokens: darkTokens, isStreaming: true)
        try await Task.sleep(for: .milliseconds(250))
        let morphedText = try await web.evaluateJavaScript("document.querySelector('#box')?.textContent") as? String
        let ranDuringStream = try await web.evaluateJavaScript("window.ranDuringStream === true") as? Bool
        #expect(morphedText == "v2-morphed")
        #expect(ranDuringStream == false)

        // SEP-1865 ui/message inside real WKWebView routes cleanly through native request callback
        _ = try await web.callAsyncJavaScript("""
            window.persona.rpc('ui/message', { text: 'From SEP-1865' });
            await new Promise(r => setTimeout(r, 150));
            """, arguments: [:], contentWorld: .page)
        #expect(requests == [.reply("From SEP-1865")])
        #expect(!resizedHeights.isEmpty)
    }

    @Test func standaloneSeamlessHTMLCardAvoidsDoubleSurfaceWrapping() {
        let htmlItem = ExtensionComponent.html(ExtensionHtmlComponent(key: "sandbox", html: "<p>ok</p>", height: 320, title: "Sandbox"))
        let htmlOnly = ExtensionView(sections: [ExtensionSection(items: [htmlItem])], fallback: "Fallback")
        let mixed = ExtensionView(sections: [ExtensionSection(items: [htmlItem, .text(ExtensionTextComponent(text: "Note"))])], fallback: "Fallback")

        #expect(InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: true, density: .auto, onSubPage: false, hasRecord: false, hasAttempt: false
        ))
        #expect(InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: true, density: .compact, onSubPage: false, hasRecord: false, hasAttempt: false
        ))
        #expect(!InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: false, density: .auto, onSubPage: false, hasRecord: false, hasAttempt: false
        ))
        #expect(!InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: true, density: .textOnly, onSubPage: false, hasRecord: false, hasAttempt: false
        ))
        #expect(!InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: true, density: .auto, onSubPage: true, hasRecord: false, hasAttempt: false
        ))
        #expect(!InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: true, density: .auto, onSubPage: false, hasRecord: true, hasAttempt: false
        ))
        #expect(!InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: htmlOnly, intelligentUIV1: true, density: .auto, onSubPage: false, hasRecord: false, hasAttempt: true
        ))
        #expect(!InteractiveAssistantViewCard.usesBareHTMLSurface(
            view: mixed, intelligentUIV1: true, density: .auto, onSubPage: false, hasRecord: false, hasAttempt: false
        ))
    }
}
