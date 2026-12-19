import Foundation
import PersonaAgentSwitch
import PersonaWire
import Testing

struct EligibilityAndWireTests {
    private let machine = MachineID("box")
    private let a = SessionID("a")
    private let codex = SwitchLauncher(name: "work-codex", engine: .codex, defaultModelRowID: "default")

    @Test func eligibleNativePairAndAdvertisedAffordances() throws {
        let claude = snapshot(a, .claude, "work-claude")
        let liveCodex = snapshot(a, .codex, "work-codex")
        #expect(access().ineligibility(for: claude) == nil)
        #expect(access(model: false).ineligibility(for: claude) == .modelControlUnavailable)
        #expect(access(model: false).ineligibility(for: liveCodex) == nil)
        #expect(access(canSend: false).ineligibility(for: liveCodex) == .unavailable)
        #expect(access(activity: .offline).ineligibility(for: liveCodex) == .unavailable)
        #expect(access().ineligibility(for: snapshot(a, .agy, "agy")) == .unsupportedEngine)
        let back = try SwitchPick.resolve(session: liveCodex, access: access(),
                                          launcher: .init(name: "work-claude", engine: .claude), model: nil, effort: nil)
        #expect(back.target.engine == .claude)
    }

    @Test func rejectsMissingPaneAndOtherSessionOwners() {
        let fields: [AgentSwitchSessionFields] = [
            .init(sessionId: a, launcher: "claude"),
            .init(sessionId: a, launcher: "claude", paneId: "p", assistant: true),
            .init(sessionId: a, launcher: "claude", paneId: "p", sourceKind: "runtime"),
            .init(sessionId: a, launcher: "claude", paneId: "p", agentSurface: "desktop"),
            .init(sessionId: a, launcher: "claude", paneId: "botmux:p"),
            .init(sessionId: a, launcher: "claude", paneId: "p", host: "botmux"),
        ]
        for row in fields {
            #expect(access().ineligibility(for: SwitchSession(machineID: machine, fields: row)) == .nonTerminal)
        }
        #expect(access().ineligibility(for: snapshot(a, .claude, "")) == .unknownLauncher)
    }

    @Test func resolvesCatalogDefaultsLocksAndExplicitModels() throws {
        let claude = snapshot(a, .claude, "work-claude")
        let explicit = try SwitchPick.resolve(session: claude, access: access(), launcher: codex, model: "gateway/gpt-5", effort: "high")
        #expect(explicit.from == "work-claude")
        #expect(explicit.target.model == "gateway/gpt-5")
        #expect(explicit.target.effort == "high")
        #expect(explicit.needsConfirmation(scheduled: nil, skipConfirmation: false))
        #expect(!explicit.needsConfirmation(scheduled: nil, skipConfirmation: true))

        let locked = SwitchLauncher(name: "fixed", engine: nil, modelListEngine: .codex, defaultModelRowID: "gpt-5", locked: true)
        let defaults = try SwitchPick.resolve(session: claude, access: access(), launcher: locked, model: "gpt-5", effort: nil)
        #expect(defaults.target.launcher == "fixed")
        #expect(defaults.target.model == nil)
        #expect(defaults.target.effort == nil)
        #expect(throws: SwitchPick.Rejection.lockedModel) {
            try SwitchPick.resolve(session: claude, access: access(), launcher: locked, model: "gpt-6", effort: nil)
        }
        #expect(throws: SwitchPick.Rejection.invalidModel) {
            try SwitchPick.resolve(session: claude, access: access(), launcher: codex, model: "with spaces", effort: nil)
        }
        for engine in [AgentSwitchEngine.claude, .agy, .unknown("future"), nil] {
            let other = SwitchLauncher(name: "other", engine: engine, modelListEngine: engine == .claude ? .codex : nil)
            #expect(throws: SwitchPick.Rejection.incompatibleLauncher) {
                try SwitchPick.resolve(session: claude, access: access(), launcher: other, model: nil, effort: nil)
            }
        }
    }

    @Test func oldHubAndUnknownFieldsDegradeWithoutInventingSwitches() throws {
        let fields = try JSONDecoder().decode(AgentSwitchSessionFields.self, from: json(#"{"session_id":"a","unrelated":{"v":1}}"#))
        let old = SwitchSession(machineID: machine, fields: fields)
        #expect(old.earlierLegs.isEmpty)
        #expect(old.scheduled == nil)
        #expect(old.engine == .claude)
        #expect(access(features: []).ineligibility(for: old) == .featureUnavailable)

        let newer = try JSONDecoder().decode(AgentSwitchSessionFields.self, from: json("""
        {"session_id":"b","agent":"codex","launcher":"codex","pane_id":"p",
         "pending_switch":{"launcher":"future","agent":"future","at":"2026-01-02T00:00:00Z","extra":1},
         "engine_history":[{"session_id":"a","agent":"future","until":"2026-01-02T00:00:01.123456789Z","extra":1}]}
        """))
        let session = SwitchSession(machineID: machine, fields: newer)
        #expect(session.scheduled == nil)
        #expect(session.earlierLegs.first?.agent == .unknown("future"))
        let sections = EngineTimeline<String>.stitch(current: session, sources: [:], id: { $0 }, timestamp: { _ in nil }).sections
        #expect(sections.first?.window.engine == .unknown("future"))
        #expect(sections.count == 2)

        let sameEngine = AgentPendingSwitchFields(launcher: "another-claude", at: "2026-01-02T00:00:00Z")
        #expect(snapshot(a, .claude, "claude", pending: sameEngine).scheduled == nil)
    }

    @Test func encodesAdditiveMessageFieldsAndPreservesNormalBody() throws {
        let original: [String: JSONValue] = [
            "text": .string("Please continue"), "client_msg_id": .string("message-id"), "future_field": .array([.bool(true)]),
        ]
        let decoder = JSONDecoder()
        let encoder = JSONEncoder()
        let applying = try decoder.decode([String: JSONValue].self, from: encoder.encode(SwitchMessageBody(original, applySwitch: true)))
        #expect(applying == original.merging(["apply_switch": .bool(true)]) { _, next in next })
        let ordinary = try decoder.decode([String: JSONValue].self, from: encoder.encode(SwitchMessageBody(original, applySwitch: false)))
        #expect(ordinary == original)
    }

    @Test func decodesSuccessRefusalsAndUncertainDelivery() {
        #expect(SwitchModesResult(status: 200, body: json(#"{"ok":true,"changed":true,"future":"x"}"#)) == .acknowledged(changed: true))
        #expect(SwitchModesResult(status: 200, body: json(#"{"ok":true}"#)) == .uncertain)
        #expect(SwitchModesResult(status: 409, body: json(#"{"code":"node_outdated","error":"Update the node"}"#)) ==
                .refused(SwitchFailure(code: "node_outdated", message: "Update the node")))
        #expect(SwitchSendResult(status: 200, body: json(#"{"ok":true,"queued":true,"waits_on_computer":true}"#)) ==
                .accepted(queued: true, waitsOnComputer: true))
        #expect(SwitchSendResult(status: 200, body: json("{}")) == .accepted(queued: false, waitsOnComputer: false))
        #expect(SwitchSendResult(status: 200, body: json("invalid")) == .uncertain)
        #expect(SwitchSendResult(status: 200, body: json(#"{"delivered":false}"#)) == .uncertain)
        #expect(SwitchSendResult(status: 202, body: json(#"{"state":"pending"}"#)) == .uncertain)
        #expect(SwitchSendResult(status: 202, body: json(#"{"delivered":"later"}"#)) == .kept)
        #expect(SwitchSendResult(status: 502, body: json(#"{"delivered":"unknown","code":"delivery_unknown"}"#)) == .uncertain)
        #expect(SwitchSendResult(status: 200, body: json(#"{"delivered":"future"}"#)) == .uncertain)
        #expect(SwitchSendResult(status: 409, body: json(#"{"delivered":"none","code":"switch_failed","detail":"Rolled back"}"#)) ==
                .refused(SwitchFailure(code: "switch_failed", detail: "Rolled back"), restoreDraft: true))
        #expect(SwitchSendResult(status: 409, body: json(#"{"delivered":"none","code":"input_draft"}"#)) ==
                .refused(SwitchFailure(code: "input_draft"), restoreDraft: false))
    }

    private func access(
        features: Set<String> = [SwitchAccess.feature], canSend: Bool = true, model: Bool? = nil,
        activity: SwitchAccess.Activity = .running
    ) -> SwitchAccess {
        SwitchAccess(hubFeatures: features, canSend: canSend, canChangeModel: model, activity: activity)
    }

    private func json(_ value: String) -> Data { Data(value.utf8) }
}
