import Foundation
import SwiftUI
import Testing
#if os(iOS)
import UIKit
#endif
@testable import Persona
import PersonaWire

@MainActor @Suite(.serialized)
struct ExtensionConversationSheetTests {
    private static let path = "/api/v1/plugins/example/-/ui/page"
    private static let intentJSON = #"{"conversation":{"scope":"note","object_ref":"obj_abcd","prompt_id":"review","presentation":"panel"}}"#
    private static let validRowJSON = #"{"sessions":[{"machine_id":"box","session_id":"thread","assistant":true,"manager":"owner"}]}"#

    private func makePage(
        hub: FakeHub,
        host: ExtensionConversationHostController,
        manager: String = "owner",
        destinations: @escaping (SessionKey) -> Void = { _ in }
    ) -> ExtensionViewModel {
        let connection = ExtensionPageStreamTests.Socket(features: ["extension_ui_conversation_v1"]).connect()
        host.bindingRPCConnected = true
        var client = hub.client
        client.group = "group"
        client.sessionLookup = true
        let model = ExtensionViewModel(
            plugin: "example",
            ui: "page",
            context: .here().forPage(),
            deps: .init(
                api: { client },
                connection: { connection },
                conversationOwner: { requested in
                    guard requested == manager else { return nil }
                    return .init(
                        group: "group",
                        manager: manager,
                        defaultManager: "default",
                        connection: ObjectIdentifier(host),
                        generation: 1
                    )
                },
                openConversation: { key, chosenManager in
                    guard chosenManager == manager else { return false }
                    destinations(key)
                    return true
                }
            ),
            manager: manager
        )
        model.mountConversationHost(host)
        model.setVisible(true)
        return model
    }

    @Test func layoutModePrefersSidePanelOnWideWindowsAndFallsBackToSheet() {
        #expect(ExtensionConversationLayout.mode(horizontalSizeClass: .compact, containerWidth: 393) == .sheet)
        #expect(ExtensionConversationLayout.mode(horizontalSizeClass: .compact, containerWidth: 900) == .sheet)
        #expect(ExtensionConversationLayout.mode(horizontalSizeClass: .regular, containerWidth: 744) == .sheet)
        #expect(ExtensionConversationLayout.mode(horizontalSizeClass: .regular, containerWidth: 779) == .sheet)
        #expect(ExtensionConversationLayout.mode(horizontalSizeClass: .regular, containerWidth: 780) == .sidePanel)
        #expect(ExtensionConversationLayout.mode(horizontalSizeClass: .regular, containerWidth: 1194) == .sidePanel)

        #expect(ExtensionConversationLayout.advertisedPresentation(horizontalSizeClass: .compact, containerWidth: 0) == .sheet)
        #expect(ExtensionConversationLayout.advertisedPresentation(horizontalSizeClass: .regular, containerWidth: 0) == .panel)
        #expect(ExtensionConversationLayout.advertisedPresentation(horizontalSizeClass: .regular, containerWidth: 680) == .sheet)
        #expect(ExtensionConversationLayout.advertisedPresentation(horizontalSizeClass: .regular, containerWidth: 1024) == .panel)

        // Panel width always leaves at least Theme.Size.splitPageMin for the extension page.
        let narrowWide: CGFloat = 780
        let panelWidth = ExtensionConversationLayout.resolvedPanelWidth(for: narrowWide)
        #expect(narrowWide - panelWidth >= Theme.Size.splitPageMin)
        #expect(ExtensionConversationLayout.resolvedPanelWidth(for: 1280) == Theme.Size.extensionConversationPanel)
    }

    @Test func resizingBetweenSidePanelAndSheetPreservesOpenVisitAndDraft() async throws {
        let hub = FakeHub()
        let host = ExtensionConversationHostController()
        host.updateLayout(horizontalSizeClass: .regular, width: 1024)
        #expect(host.advertisedPresentation == .panel)

        let page = makePage(hub: hub, host: host)
        hub.on("POST", Self.path, json: Self.intentJSON)
        _ = await page.perform(.init(id: "open"))

        let visit = try #require(host.activeVisit)
        #expect(host.isPresentingSidePanel && !host.isPresentingSheet)
        host.setDraft("Keep this thought")

        // Shrinking to a narrow split view falls back to native sheet without closing or clearing the draft.
        host.updateLayout(horizontalSizeClass: .regular, width: 640)
        #expect(host.isPresentingSheet && !host.isPresentingSidePanel)
        #expect(visit.isCurrent && visit.draft == "Keep this thought")

        // Widening back returns to the side panel; SwiftUI sheet onDismiss must not tear down the active visit.
        host.updateLayout(horizontalSizeClass: .regular, width: 1100)
        host.handleSheetDismiss()
        #expect(host.isPresentingSidePanel && visit.isCurrent && visit.draft == "Keep this thought")

        // Explicit close clears the visit and leaves page values intact.
        page.values["filter"] = "unread"
        host.dismiss()
        #expect(host.activeVisit == nil && !visit.isCurrent && visit.draft.isEmpty)
        #expect(page.values["filter"] == "unread")
    }

    @Test func unconnectedLocalDraftNeverFakesSendAndPreservesDraftAcrossAllStates() async throws {
        let hub = FakeHub()
        let host = ExtensionConversationHostController()
        host.defaultTitle = "Reading Notes"
        let page = makePage(hub: hub, host: host)
        hub.on("POST", Self.path, json: Self.intentJSON)
        _ = await page.perform(.init(id: "open"))

        let visit = try #require(host.activeVisit)
        #expect(host.displayState.binding == .localDraft)
        #expect(host.displayState.headerTitle == "Reading Notes")
        #expect(!host.displayState.canSendDraft)
        #expect(!host.displayState.canSubmitDraft)

        host.useSuggestedPrompt("Summarize the key points")
        #expect(visit.draft == "Summarize the key points")
        #expect(host.displayState.canSubmitDraft)

        // Appending a second suggestion adds a new line without overwriting existing notes.
        host.useSuggestedPrompt("Focus on open questions")
        #expect(visit.draft == "Summarize the key points\nFocus on open questions")

        // Sending while unconnected shows calm info feedback, returns false, and never clears the draft.
        let sent = await host.sendDraft()
        #expect(!sent)
        #expect(visit.draft == "Summarize the key points\nFocus on open questions")
        #expect(host.displayState.feedback?.tone == .info)

        // Transitioning to invalidated or unsupported/error preserves the user's draft intact.
        host.applyBinding(.invalidated(reason: "The item was updated elsewhere."), for: visit)
        #expect(host.displayState.binding.statusKey == "invalidated")
        #expect(host.displayState.binding.showsDraftDock)
        #expect(host.displayState.binding.showsDraftPreservedNotice)
        #expect(!host.displayState.binding.showsSendAction)
        #expect(visit.draft == "Summarize the key points\nFocus on open questions")

        host.applyBinding(.unsupported(reason: nil), for: visit)
        #expect(host.displayState.binding.statusKey == "unsupported")
        #expect(!host.displayState.binding.isErrorVariant)
        #expect(visit.draft == "Summarize the key points\nFocus on open questions")

        host.applyBinding(.unsupported(reason: "Temporary service interruption"), for: visit)
        #expect(host.displayState.binding.isErrorVariant)
        #expect(visit.draft == "Summarize the key points\nFocus on open questions")
    }

    @Test func boundActiveAndArchivedSessionsRequireExactAssistantVerification() async throws {
        let hub = FakeHub()
        let host = ExtensionConversationHostController()
        var fullHandoffs: [SessionKey] = []
        let page = makePage(hub: hub, host: host) { fullHandoffs.append($0) }

        hub.on("POST", Self.path, json: Self.intentJSON)
        _ = await page.perform(.init(id: "open"))
        let visit = try #require(host.activeVisit)
        host.setDraft("Keep me safe")

        // Non-assistant row is rejected and never mounts embedded ChatView.
        hub.on("GET", "/api/v1/sessions", json: Self.validRowJSON.replacingOccurrences(of: "true", with: "false"))
        host.applyBinding(.active(machine: "box", session: "thread", title: "Weekly Plan"), for: visit)
        for _ in 0..<40 where host.verifyingSession { await Task.yield() }
        #expect(!host.displayState.showsEmbeddedChat)
        #expect(host.displayState.verifiedSessionKey == nil)
        #expect(host.displayState.binding.statusKey == "invalidated")
        #expect(visit.draft == "Keep me safe")

        // Exact Assistant row passes verification and enables embedded ChatView for both active and archived states.
        hub.on("GET", "/api/v1/sessions", json: Self.validRowJSON)
        host.applyBinding(.active(machine: "box", session: "thread", title: "Weekly Plan"), for: visit)
        for _ in 0..<40 where host.verifyingSession { await Task.yield() }
        let expectedKey = SessionKey(group: "group", machineID: "box", sessionID: "thread")
        #expect(host.displayState.showsEmbeddedChat)
        #expect(host.displayState.verifiedSessionKey == expectedKey)
        #expect(!host.displayState.binding.showsArchivedBanner)
        #expect(host.displayState.canOpenFull)

        host.applyBinding(.archived(machine: "box", session: "thread", title: "Archived Plan"), for: visit)
        for _ in 0..<40 where host.verifyingSession { await Task.yield() }
        #expect(host.displayState.showsEmbeddedChat)
        #expect(host.displayState.verifiedSessionKey == expectedKey)
        #expect(host.displayState.binding.showsArchivedBanner)
        #expect(host.displayState.headerTitle == "Archived Plan")

        // Explicit full-screen handoff re-verifies the exact row and closes the sheet cleanly.
        #expect(await host.openFullConversation())
        #expect(fullHandoffs == [expectedKey])
        #expect(host.activeVisit == nil && !visit.isCurrent)
    }

    @Test func connectedSendClearsDraftOnlyAfterConfirmedActiveTransition() async throws {
        let hub = FakeHub()
        let host = ExtensionConversationHostController()
        hub.on("GET", "/api/v1/sessions", json: Self.validRowJSON)
        host.actions = ExtensionConversationActions(
            sendDraft: { draft, _ in
                #expect(draft == "Please refine this outline")
                return .active(machine: "box", session: "thread", title: "Outline")
            }
        )
        let page = makePage(hub: hub, host: host)
        hub.on("POST", Self.path, json: Self.intentJSON)
        _ = await page.perform(.init(id: "open"))

        let visit = try #require(host.activeVisit)
        host.setDraft("Please refine this outline")
        #expect(await host.sendDraft())
        #expect(visit.draft.isEmpty)
        for _ in 0..<40 where host.verifyingSession { await Task.yield() }
        #expect(host.displayState.showsEmbeddedChat)
    }

    @Test func allEverydayUserCopyExistsInThreeLocalesWithoutEngineeringJargon() throws {
        let appleDir = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        let catalogURL = appleDir.appending(path: "Shared/Localization/Localizable.xcstrings")
        let data = try Data(contentsOf: catalogURL)
        let root = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        let strings = try #require(root["strings"] as? [String: Any])

        let forbiddenTerms = [
            "manager", "scope", "object_ref", "context_ref", "rpc", "memory_sources",
            "session_id", "machine_id", "prompt_id",
        ]
        let locales = ["en", "zh-Hans", "ja"]

        for key in ExtensionConversationCopy.allCatalogKeys {
            let entry = try #require(strings[key] as? [String: Any], "Missing catalog key: \(key)")
            let localizations = try #require(entry["localizations"] as? [String: Any], "Missing localizations for \(key)")
            for locale in locales {
                let unit = try #require((localizations[locale] as? [String: Any])?["stringUnit"] as? [String: Any],
                                        "Missing \(locale) unit for \(key)")
                let value = try #require(unit["value"] as? String, "Missing \(locale) value for \(key)")
                #expect(!value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, "Empty \(locale) copy for \(key)")
                let lowered = value.lowercased()
                for forbidden in forbiddenTerms {
                    #expect(!lowered.contains(forbidden),
                            "Forbidden engineering term '\(forbidden)' in \(locale) copy for '\(key)': \(value)")
                }
            }
        }
    }

    #if os(iOS)
    @Test func fiveStatesRenderInLightDarkAndAccessibilityDynamicTypeWithoutOverflow() async throws {
        let hub = FakeHub()
        let host = ExtensionConversationHostController()
        host.updateContext(ExtensionConversationContextSummary(
            title: "Weekend Packing List",
            focus: "Rain gear",
            included: ["Selected checklist items", "Weather note"],
            excluded: ["Other notebooks", "Private drafts"]
        ))
        let page = makePage(hub: hub, host: host)
        hub.on("POST", Self.path, json: Self.intentJSON)
        _ = await page.perform(.init(id: "open"))
        let visit = try #require(host.activeVisit)
        host.setDraft("Check waterproof jacket")

        let states: [ExtensionConversationBinding] = [
            .unbound(suggestedPrompt: "What essentials am I missing for a rainy weekend?"),
            .active(machine: "box", session: "thread", title: "Packing Discussion"),
            .archived(machine: "box", session: "thread", title: "Last Trip"),
            .invalidated(reason: "This checklist was reorganized."),
            .unsupported(reason: nil),
            .unsupported(reason: "Service temporarily unreachable"),
        ]
        let expectedKey = SessionKey(group: "group", machineID: "box", sessionID: "thread")
        host.actions = ExtensionConversationActions(
            verifyBoundSession: { _, _, _ in expectedKey }
        )

        let viewport = CGRect(x: 0, y: 0, width: 390, height: 620)
        let window = UIWindow(frame: viewport)
        defer {
            window.isHidden = true
            window.rootViewController = nil
        }

        for binding in states {
            host.applyBinding(binding, for: visit)
            for _ in 0..<20 where host.verifyingSession { await Task.yield() }
            for scheme in [ColorScheme.light, ColorScheme.dark] {
                for mode in [ExtensionConversationLayoutMode.sheet, ExtensionConversationLayoutMode.sidePanel] {
                    let sheet = ExtensionConversationSheet(
                        controller: host,
                        visit: visit,
                        mode: mode,
                        onClose: {},
                        embeddedChat: { key, _ in
                            AnyView(Text(verbatim: key.sessionID).frame(maxWidth: .infinity, maxHeight: .infinity))
                        }
                    )
                    .environment(\.colorScheme, scheme)
                    .environment(\.dynamicTypeSize, .accessibility5)

                    let controller = UIHostingController(rootView: sheet)
                    controller.overrideUserInterfaceStyle = scheme == .dark ? .dark : .light
                    window.rootViewController = controller
                    window.makeKeyAndVisible()
                    controller.view.frame = viewport
                    controller.view.setNeedsLayout()
                    controller.view.layoutIfNeeded()

                    let fitted = controller.sizeThatFits(in: viewport.size)
                    #expect(fitted.width <= viewport.width + 1,
                            "Horizontal overflow in \(binding.statusKey) \(scheme) \(mode): width=\(fitted.width)")
                    #expect(fitted.height > 0 && fitted.height.isFinite,
                            "Invalid height in \(binding.statusKey) \(scheme) \(mode): height=\(fitted.height)")
                }
            }
        }
    }
    #endif
}
