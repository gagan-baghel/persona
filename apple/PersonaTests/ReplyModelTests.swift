import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Reply model labels, non-message `model_switch` projection, cost-card suppression, composer picked-model precedence,
/// and compatible effort preservation (#26534, parity with `web/src/views/chat/ReplyModel.test.tsx`).
@MainActor
struct ReplyModelTests {
    private static let routed = "model_api/seed-serving-dev-test-20261128"
    private static let orchestrator = "gemini-pro-orchestrator-neon"
    private static let answered = "gemini-4-neon-high"
    private static let other = "gemini-4-hydrogen-low"

    private func item(_ seq: Int, role: String = "assistant", kind: ItemKind = .text, text: String? = nil,
                      model: String? = nil, modelSwitch: String? = nil, part: Int = 0) -> Item {
        var value = Item(id: "\(seq)#\(part)", seq: seq, ts: nil, role: role, kind: kind, text: text,
                         toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
        value.model = model
        value.modelSwitch = modelSwitch
        return value
    }

    private func user(_ seq: Int, _ text: String = "Question") -> Item {
        item(seq, role: "user", text: text)
    }

    private func said(_ seq: Int, _ model: String?, _ text: String = "Answer") -> Item {
        item(seq, text: text, model: model)
    }

    private func switched(_ seq: Int, _ model: String) -> Item {
        item(seq, role: "system", kind: .notice, text: "Set model to \(model)", modelSwitch: model)
    }

    private func call(_ seq: Int, _ model: String?) -> Item {
        var value = item(seq, kind: .toolUse, model: model)
        value.toolUseID = "call-\(seq)"
        value.toolName = "Read"
        value.toolInput = .object(["file_path": .string("/tmp/a.txt")])
        return value
    }

    private func result(_ seq: Int, of use: Item) -> Item {
        var value = item(seq, role: "user", kind: .toolResult, text: "ok")
        value.toolUseID = use.toolUseID
        return value
    }

    private func refusal(_ seq: Int, to fallback: String, from original: String? = orchestrator,
                         scope: String? = "session") -> Item {
        var value = item(seq, role: "system", kind: .notice, text: "Upstream refused")
        value.modelRefusal = ModelRefusal(subtype: ModelRefusal.fallbackSubtype, originalModel: original,
                                          fallbackModel: fallback, category: "frontier_llm", scope: scope)
        return value
    }

    private func exchange(_ seq: Int, _ model: String) -> [Item] {
        [user(seq, "Question \(seq)"), said(seq + 1, model, "Answer \(seq)")]
    }

    private func project(_ items: [Item], asked: String? = nil, agent: String? = nil,
                         activeFallback: ModelRefusal? = nil, stale: Bool = false,
                         liveID: String? = nil, folded: Bool = false) -> [ChatLine] {
        let blocks = ChatStore.rebuild(items, settled: nil).blocks
        let builder = ChatLines(openWork: [], foldSupervision: folded, foldBackground: folded, main: folded)
        var lines = builder.build(blocks, live: liveID)
        lines = ModelChanges.mark(lines)
        return ModelChanges.markReplyModels(lines, asked: asked, replyModelAgent: agent,
                                            activeModelFallback: activeFallback, stale: stale)
    }

    private func replyModels(_ lines: [ChatLine]) -> [ReplyModel] {
        lines.compactMap(\.replyModel)
    }

    // MARK: Decoding `model_switch`

    @Test func itemDecodesOptionalModelSwitchField() throws {
        let json = #"{"id":"n7#0","seq":7,"role":"system","kind":"notice","text":"Set model to seed-lite","model_switch":"seed-lite"}"#
        let decoded = try JSON.decoder.decode(Item.self, from: Data(json.utf8))
        #expect(decoded.modelSwitch == "seed-lite")
        #expect(decoded.isModelSwitch)

        let plainNotice = try JSON.decoder.decode(Item.self, from: Data(#"{"id":"n8#0","seq":8,"role":"system","kind":"notice","text":"Set model to seed-lite"}"#.utf8))
        #expect(plainNotice.modelSwitch == nil)
        #expect(!plainNotice.isModelSwitch)
    }

    // MARK: Reply model attribution & `model_switch` projection

    @Test func quietLabelAndMismatchWarning() {
        let quiet = ReplyModel(answered: Self.routed)
        #expect(quiet.answeredName == "Seed Serving Dev Test")
        #expect(!quiet.off && quiet.pickedDetailID == nil)
        #expect(ReplyModelText.label(quiet) == "Seed Serving Dev Test")

        let lines = project(exchange(1, Self.routed) + exchange(3, Self.routed), asked: "seed-ultrafast[1m]")
        let models = replyModels(lines)
        #expect(models.count == 2)
        for m in models {
            #expect(m.off)
            #expect(m.answered == Self.routed)
            #expect(m.answeredName == "Seed Serving Dev Test")
            #expect(m.picked == "seed-ultrafast[1m]")
            #expect(m.pickedName == "Seed Ultrafast")
            #expect(m.pickedDetailID == "seed-ultrafast[1m]")
        }
    }

    @Test func modelSwitchNoticeIsNotAMessageAndMarksTheNextReply() {
        let items = [
            user(1, "three places"),
            said(2, Self.routed, "Cascais"),
            switched(3, "seed-lite"),
            user(4, "which one"),
            said(5, "seed-lite-20261124-1", "Ericeira"),
        ]
        let lines = project(items, asked: "seed-lite")
        // Consumed switch notice never renders as a user message, notice, or divider across the chat.
        #expect(!lines.contains { if case .row(.notice(let n)) = $0.content { n.isModelSwitch } else { false } })
        #expect(!lines.contains { if case .modelChange = $0.content { true } else { false } })
        let models = replyModels(lines)
        #expect(models.count == 2)
        #expect(models[0].answered == Self.routed && !models[0].off && models[0].switched == nil)
        #expect(models[1].answered == "seed-lite-20261124-1" && !models[1].off)
        #expect(models[1].switched == "seed-lite" && models[1].switchedName == "Seed Lite")
    }

    @Test func olderHubSlashModelFallbackRemainsIntact() {
        let items = [
            user(1, "q1"), said(2, Self.routed, "a1"),
            user(3, "/model seed-lite"),
            item(4, role: "system", kind: .notice, text: "Set model to seed-lite"),
            user(5, "q2"), said(6, "seed-lite-20261124-1", "a2"),
        ]
        let lines = project(items, asked: "seed-lite")
        #expect(lines.contains { if case .row(.user(let u)) = $0.content { u.text == "/model seed-lite" } else { false } })
    }

    @Test func storedConfirmationSwitchMatchesWithoutBackticksOrWarning() {
        for recorded in ["`seed Lite`", "seed Lite", "`seed Lite` and saved as your default for new sessions"] {
            let items = [
                user(1, "q1"), said(2, "claude-opus-5-5", "a1"),
                switched(3, recorded),
                user(4, "q2"), said(5, "seed-lite", "a2"),
                user(6, "q3"), said(7, "passthrough/model_api/seed-lite", "a3"),
            ]
            for asked in [nil, "seed-lite", "seed Lite"] as [String?] {
                let models = replyModels(project(items, asked: asked))
                #expect(models.count == 3)
                #expect(!models[1].off && models[1].switchedName == "Seed Lite")
                #expect(!models[2].off && models[2].pickedName == "Seed Lite")
                #expect(!(models[1].pickedDetailID ?? "").contains("`"))
            }
        }
        // A real mismatch after a wrapped confirmation switch still warns with clean names.
        let mismatched = replyModels(project([user(1, "q1"), switched(2, "`seed Lite`"), user(3, "q2"), said(4, Self.routed, "a2")]))
        #expect(mismatched.count == 1)
        #expect(mismatched[0].off && mismatched[0].answeredName == "Seed Serving Dev Test" && mismatched[0].pickedName == "Seed Lite")
        #expect(mismatched[0].pickedDetailID == "seed Lite")
    }

    @Test func unexplainedChangeAndUnansweredLatestTurnDoNotMisattribute() {
        let changed = replyModels(project([
            user(1, "q1"), said(2, "claude-opus-5-5", "a1"),
            user(3, "q2"), said(4, "claude-sonnet-5-5", "a2"),
        ], asked: "claude-sonnet-5-5"))
        #expect(changed.count == 2)
        #expect(changed[0].picked == nil && !changed[0].off)
        #expect(changed[1].picked == "claude-sonnet-5-5" && !changed[1].off)

        let pendingTurn = replyModels(project([
            user(1, "q1"), said(2, "claude-opus-5-5", "a1"),
            user(3, "q2"),
        ], asked: "claude-sonnet-5-5"))
        #expect(pendingTurn.count == 1)
        #expect(pendingTurn[0].picked == nil && !pendingTurn[0].off)
    }

    @Test func workOnlyFinishedExchangeGetsReplyModelAndLiveTurnGetsNone() {
        let toolCall = call(2, Self.routed)
        let items = [user(1, "check"), toolCall, result(3, of: toolCall)]
        let finished = project(items, asked: "seed-ultrafast[1m]")
        let workLine = finished.first { if case .work = $0.content { true } else { false } }
        #expect(workLine?.replyModel?.answered == Self.routed)
        #expect(workLine?.replyModel?.off == true)

        let blocks = ChatStore.rebuild(items, settled: nil).blocks
        let turnID: String? = blocks.compactMap { if case .turn(let t) = $0 { t.id } else { nil } }.first
        let live = project(items, asked: "seed-ultrafast[1m]", liveID: turnID)
        #expect(replyModels(live).isEmpty)
    }

    // MARK: Antigravity Orchestrator attribution

    @Test func orchestratorAlternatingAnswersStayQuietUnlessFallback() {
        let answers = [Self.answered, Self.other, Self.answered, Self.other]
        let alternating = answers.enumerated().flatMap { i, m in exchange(i * 2 + 1, m) }
        let recorded = [switched(0, Self.orchestrator)] + alternating
        let models = replyModels(project(recorded, agent: "agy"))
        #expect(models.count == 4)
        for (i, m) in models.enumerated() {
            #expect(m.answered == answers[i])
            #expect(m.picked == Self.orchestrator)
            #expect(m.switched == nil)
            #expect(!m.off)
        }

        // Non-agy runtime still warns on the same ID.
        let nonAgy = replyModels(project(exchange(1, Self.answered), asked: Self.orchestrator, agent: "claude"))
        #expect(nonAgy.first?.off == true)

        // Explicit fallback notice triggers warning on the affected replies and clears once another model answers.
        let withFallback = [switched(0, Self.orchestrator)]
            + exchange(1, Self.answered)
            + exchange(3, Self.other)
            + [refusal(5, to: Self.other)]
            + exchange(6, Self.other)
            + exchange(8, Self.answered)
        let fbModels = replyModels(project(withFallback, agent: "agy"))
        #expect(fbModels.map(\.off) == [false, true, true, false])

        // Active session fallback applies only to newest reply when not stale.
        let activeFB = ModelRefusal(subtype: ModelRefusal.fallbackSubtype, originalModel: Self.orchestrator,
                                    fallbackModel: Self.other, category: "frontier_llm", scope: "session")
        let liveFB = replyModels(project(recorded, agent: "agy", activeFallback: activeFB, stale: false))
        #expect(liveFB.map(\.off) == [false, false, false, true])
        let staleFB = replyModels(project(recorded, agent: "agy", activeFallback: activeFB, stale: true))
        #expect(staleFB.map(\.off) == [false, false, false, false])

        // Fresh live Orchestrator pick attaches to newest reply only.
        let liveOnly = replyModels(project(alternating, asked: Self.orchestrator, agent: "agy"))
        #expect(liveOnly.map(\.picked) == [nil, nil, nil, Self.orchestrator])
        #expect(liveOnly.allSatisfy { !$0.off })
    }

    @Test func engineSwitchHandoffDoesNotCarryPriorAttribution() {
        let handoff = #"<persona-context kind="engine-switch" from="claude" to="agy">Handoff</persona-context>"#
        let items = [switched(0, Self.orchestrator)]
            + exchange(1, Self.answered)
            + [user(3, "\(handoff)\n\nContinue here"), said(4, Self.answered, "Continued")]
            + exchange(5, Self.answered)
        let models = replyModels(project(items, asked: Self.orchestrator, agent: "agy"))
        #expect(models.count == 3)
        #expect(models[0].off == true && models[0].switched == Self.orchestrator)
        #expect(models[1].picked == nil && !models[1].off)
        #expect(models[2].picked == Self.orchestrator && !models[2].off)
    }

    // MARK: Cost-card suppression

    @Test func costCardSuppressesOnlyQuietLabel() {
        let quiet = ReplyModel(answered: Self.routed)
        let sw = ReplyModel(answered: "seed-lite-20261124-1", picked: "seed-lite", switched: "seed-lite", off: false)
        let off = ReplyModel(answered: Self.routed, picked: "seed-ultrafast[1m]", off: true)

        #expect(ReplyModelText.shouldShow(model: quiet, hasCostCard: false, usagePending: false))
        #expect(!ReplyModelText.shouldShow(model: quiet, hasCostCard: true, usagePending: false))
        #expect(!ReplyModelText.shouldShow(model: quiet, hasCostCard: false, usagePending: true))

        #expect(ReplyModelText.shouldShow(model: sw, hasCostCard: true, usagePending: false))
        #expect(ReplyModelText.shouldShow(model: sw, hasCostCard: false, usagePending: true))
        #expect(ReplyModelText.shouldShow(model: off, hasCostCard: true, usagePending: false))
        #expect(ReplyModelText.shouldShow(model: off, hasCostCard: false, usagePending: true))
    }

    // MARK: Composer picked model & effort preservation

    @Test func composerTitleUsesPickedModelAndHidesAutoEffort() throws {
        let routedSession = try JSON.decoder.decode(Session.self, from: Data(
            #"{"machine_id":"box","session_id":"s1","status":"idle","state":"idle","model":"model_api/seed-serving-dev-test-20261128","requested_model":"seed-ultrafast[1m]","effort":"high"}"#.utf8
        ))
        let title = try #require(SessionModesMenu.title(routedSession, setsModes: true))
        #expect(title.model == "Seed Ultrafast")
        #expect(title.effort != nil)

        let autoEffortSession = try JSON.decoder.decode(Session.self, from: Data(
            #"{"machine_id":"box","session_id":"s2","status":"idle","state":"idle","model":"seed-lite-20261124-1","requested_model":"seed-lite","effort":"auto"}"#.utf8
        ))
        let autoTitle = try #require(SessionModesMenu.title(autoEffortSession, setsModes: true))
        #expect(autoTitle.model == "Seed Lite")
        #expect(autoTitle.effort == nil)
    }

    @Test func keptEffortPreservesCompatibleLevelsAcrossModelSwitches() {
        let catalog = [
            AgentModel(id: "default", name: "Default", resolved: "seed-ultrafast[1m]", isDefault: true, efforts: ["low", "medium", "high", "xhigh"]),
            AgentModel(id: "seed-ultrafast[1m]", name: "seed-ultrafast[1m]", efforts: ["low", "medium", "high", "xhigh"]),
            AgentModel(id: "claude-fable-5-2", name: "claude-fable-5-2", efforts: ["low", "medium", "high"]),
            AgentModel(id: "seed-lite", name: "seed-lite"),
            AgentModel(id: "custom/my-model", name: "custom/my-model", custom: true),
        ]
        #expect(SessionModes.keptEffort(current: "high", targetID: "claude-fable-5-2", list: catalog) == "high")
        #expect(SessionModes.keptEffort(current: "xhigh", targetID: "claude-fable-5-2", list: catalog) == nil)
        #expect(SessionModes.keptEffort(current: "high", targetID: "seed-lite", list: catalog) == nil)
        #expect(SessionModes.keptEffort(current: "auto", targetID: "claude-fable-5-2", list: catalog) == nil)
        #expect(SessionModes.keptEffort(current: "high", targetID: "custom/my-model", list: catalog) == "high")
        #expect(SessionModes.keptEffort(current: "high", targetID: "default", list: catalog) == "high")
        #expect(SessionModes.keptEffort(current: "high", targetID: "haiku", list: nil) == nil)
        #expect(SessionModes.keptEffort(current: "high", targetID: "sonnet", list: nil) == "high")

        // Assistant picker effort preservation also clears effort for non-custom catalog models without efforts.
        let seedLite = catalog[3]
        #expect(AssistantModelChoice.resolvedEffort(
            currentEffort: "high", currentEngine: "claude", targetEngine: "claude",
            targetModel: seedLite, targetRuntimeEfforts: ["low", "medium", "high"]
        ) == nil)
        let fable = catalog[2]
        #expect(AssistantModelChoice.resolvedEffort(
            currentEffort: "high", currentEngine: "claude", targetEngine: "claude",
            targetModel: fable, targetRuntimeEfforts: nil
        ) == "high")
    }

    @Test func assistantEffectivePrefersRequestedModelOverGatewayEcho() throws {
        let session = try JSON.decoder.decode(Session.self, from: Data(
            #"{"machine_id":"box","session_id":"s1","assistant":true,"launcher":"doubao-api","model":"model_api/seed-serving-dev-test-20261128","requested_model":"seed-ultrafast[1m]","effort":"high"}"#.utf8
        ))
        let eff = AssistantModelChoice.effective(session: session, response: nil, rule: .own)
        #expect(eff.model == "seed-ultrafast[1m]")
        #expect(AssistantModelChoice.displayName(eff, response: nil) == "Seed Ultrafast")
    }
}
