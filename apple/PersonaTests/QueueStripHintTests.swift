import SwiftUI
import Testing
import UIKit
@testable import Persona
import PersonaWire

/// Send Now on the queue strip sends at one tap (#7169, as the web since #7154), so what its confirmation used to say is
/// its VoiceOver hint: for a Claude, a running command keeps running in the background and a reply being written starts
/// again; for Persona, the step under way stops or goes on in the background. The UI tests (`QueueSteerUITests`,
/// `PersonaQueueUITests`) see that one tap sends; XCUITest cannot read a hint, so this reads what VoiceOver gets off the
/// hosted strip (`RuntimeCLI.elements`, the elements VoiceOver moves through). The button sits in the disclosure's row,
/// so VoiceOver has one element there: the row, whose actions offer Send Now and whose hint is the button's.
@MainActor struct QueueStripHintTests {
    @Test(arguments: [nil, "Persona"] as [String?])
    func voiceOverHearsWhatSendingNowDoes(persona: String?) async throws {
        // With no assistive technology running SwiftUI builds no accessibility elements: turn on what XCUITest turns on
        // (`RuntimeCLI.enableAccessibilityTree`), and off again after, for the tests that follow in this process.
        try automation(true)
        defer { try? automation(false) }
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 240)
        let strip = QueueStrip(key: SessionKey(machineID: "macbook", sessionID: "queue-hint"), queued: ["Update the screenshots too"],
                               own: 1, sendsNow: true, persona: persona)
            .environment(AppModel())
        window.rootViewController = UIHostingController(rootView: strip)
        window.isHidden = false
        window.layoutIfNeeded()

        var row = RuntimeCLI.elements(matching: ["id": "queue-strip"]).first?.object
        for _ in 0..<30 where row == nil {
            try? await Task.sleep(for: .milliseconds(100))
            row = RuntimeCLI.elements(matching: ["id": "queue-strip"]).first?.object
        }
        let element = try #require(row, "VoiceOver has no queue strip")
        let expected = if let persona {
            String(localized: "\(persona) gets them right away instead of at its next step. What it is doing now stops, or goes on in the background when it can, and it starts again with your messages. [Queue Strip]")
        } else {
            String(localized: "Sends the queued messages to the agent now. A command it is running keeps running in the background; a reply it is writing starts again with your message. [Queue Strip]")
        }
        #expect(!expected.isEmpty && !expected.contains("[Queue Strip]"), "the catalog has no words for the hint: \(expected)")
        #expect(element.accessibilityHint == expected, "the hint VoiceOver reads: \(String(describing: element.accessibilityHint))")
        let actions = (element.accessibilityCustomActions ?? []).map(\.name)
        #expect(actions == [String(localized: "Send Now [Queue Strip]")], "Send Now among the row's actions: \(actions)")
    }

    @Test func allUnconfirmedQueueStripHidesSendNowAndAnnouncesDeliveryUnconfirmed() async throws {
        try automation(true)
        defer { try? automation(false) }
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 260)
        let strip = QueueStrip(
            key: SessionKey(machineID: "macbook", sessionID: "queue-unconfirmed"),
            queued: ["Earlier message"],
            own: 1,
            unconfirmed: [0],
            sendsNow: true,
            edits: true,
            agentName: "Antigravity"
        )
        .environment(AppModel())
        window.rootViewController = UIHostingController(rootView: strip)
        window.isHidden = false
        window.layoutIfNeeded()

        var row = RuntimeCLI.elements(matching: ["id": "queue-strip"]).first?.object
        for _ in 0..<30 where row == nil {
            try? await Task.sleep(for: .milliseconds(100))
            row = RuntimeCLI.elements(matching: ["id": "queue-strip"]).first?.object
        }
        let element = try #require(row, "VoiceOver has no queue strip")
        let sendNowLabel = String(localized: "Send Now [Queue Strip]")
        let actions = (element.accessibilityCustomActions ?? []).map(\.name)
        #expect(!actions.contains(sendNowLabel), "all-unconfirmed queue must not expose Send Now: \(actions)")
        #expect(RuntimeCLI.elements(matching: ["id": "queue-send-now"]).isEmpty,
                "all-unconfirmed queue must hide queue-send-now")
        let expected = String(localized: "\(1) queued · Delivery unconfirmed [Queue Strip]")
        #expect(!expected.contains("[Queue Strip]"))
        #expect((element.accessibilityLabel ?? "").contains(expected),
                "collapsed header must announce Delivery unconfirmed: \(String(describing: element.accessibilityLabel))")
    }

    @Test func mixedQueueStripKeepsSendNowAvailable() async throws {
        try automation(true)
        defer { try? automation(false) }
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 260)
        let strip = QueueStrip(
            key: SessionKey(machineID: "macbook", sessionID: "queue-mixed"),
            queued: ["Earlier uncertain", "Next sendable"],
            own: 2,
            unconfirmed: [0],
            sendsNow: true,
            edits: true,
            agentName: "Antigravity"
        )
        .environment(AppModel())
        window.rootViewController = UIHostingController(rootView: strip)
        window.isHidden = false
        window.layoutIfNeeded()

        var row = RuntimeCLI.elements(matching: ["id": "queue-strip"]).first?.object
        for _ in 0..<30 where row == nil {
            try? await Task.sleep(for: .milliseconds(100))
            row = RuntimeCLI.elements(matching: ["id": "queue-strip"]).first?.object
        }
        let element = try #require(row, "VoiceOver has no queue strip")
        let actions = (element.accessibilityCustomActions ?? []).map(\.name)
        #expect(actions.contains(String(localized: "Send Now [Queue Strip]")),
                "mixed queue must keep Send Now available for eligible items: \(actions)")
    }

    @Test func composerQueuedTopGatesSendNowAndShowsUnconfirmedHeader() async throws {
        try automation(true)
        defer { try? automation(false) }
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 280)

        let key = SessionKey(machineID: "m", sessionID: "s")
        let ref = MachineRef(group: "", id: "m")
        let model = AppModel()
        let allUnconfirmedJSON = #"{"machine_id":"m","session_id":"s","title":"t","cwd":"/tmp/p","status":"working","state":"working","assistant":true,"agent":"agy","source_kind":"runtime","queued":["Check logs"],"queued_unconfirmed":[0],"capabilities":{"read":true,"send":true,"queue_send_now":true,"queue_edit":true}}"#
        let allUnconfirmed = try JSON.decoder.decode(Session.self, from: Data(allUnconfirmedJSON.utf8))
        model.applySessions([ref: [allUnconfirmed]])

        window.rootViewController = UIHostingController(rootView: ComposerQueuedTop(key: key).environment(model))
        window.isHidden = false
        window.layoutIfNeeded()

        var toggle = RuntimeCLI.elements(matching: ["id": "queue-strip.toggle"]).first?.object
        for _ in 0..<30 where toggle == nil {
            try? await Task.sleep(for: .milliseconds(100))
            toggle = RuntimeCLI.elements(matching: ["id": "queue-strip.toggle"]).first?.object
        }
        let toggleEl = try #require(toggle, "VoiceOver has no composer queue toggle")
        let expectedHeader = String(localized: "\(1) queued, delivery unconfirmed [Queue Strip]")
        #expect(!expectedHeader.contains("[Queue Strip]"))
        #expect(toggleEl.accessibilityLabel == expectedHeader,
                "collapsed assistant header must announce delivery unconfirmed: \(String(describing: toggleEl.accessibilityLabel))")
        #expect(RuntimeCLI.elements(matching: ["id": "queue-send-now"]).isEmpty,
                "all-unconfirmed ComposerQueuedTop must hide Send Now")

        // Switch to a mixed queue: Send Now appears for the eligible item.
        let mixedJSON = #"{"machine_id":"m","session_id":"s","title":"t","cwd":"/tmp/p","status":"working","state":"working","assistant":true,"agent":"agy","source_kind":"runtime","queued":["Check logs","Follow up"],"queued_unconfirmed":[0],"capabilities":{"read":true,"send":true,"queue_send_now":true,"queue_edit":true}}"#
        let mixed = try JSON.decoder.decode(Session.self, from: Data(mixedJSON.utf8))
        model.applySessions([ref: [mixed]])

        var sendNow = RuntimeCLI.elements(matching: ["id": "queue-send-now"]).first?.object
        for _ in 0..<30 where sendNow == nil {
            try? await Task.sleep(for: .milliseconds(100))
            sendNow = RuntimeCLI.elements(matching: ["id": "queue-send-now"]).first?.object
        }
        #expect(sendNow != nil, "mixed ComposerQueuedTop must show Send Now for eligible queued items")
    }

    private func automation(_ on: Bool) throws {
        let handle = try #require(dlopen("/usr/lib/libAccessibility.dylib", RTLD_NOW))
        let set = try #require(dlsym(handle, "_AXSSetAutomationEnabled"))
        typealias Enable = @convention(c) (Int32) -> Void
        unsafeBitCast(set, to: Enable.self)(on ? 1 : 0)
    }
}
