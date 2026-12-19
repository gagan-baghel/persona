import Foundation
import Testing
import PersonaWire
@testable import Persona

@MainActor
struct CodexQuestionCapabilityTests {
    private func session() throws -> Session {
        try JSON.decoder.decode(Session.self, from: Data(#"""
        {"machine_id":"studio","session_id":"thread","title":"Test","cwd":"/test","status":"working",
         "state":"needs_you","source_kind":"codex_history","agent":"codex",
         "capabilities":{"read":true,"send":true,"approve":false,"answer_questions":true}}
        """#.utf8))
    }

    private func question() throws -> Interaction {
        try JSON.decoder.decode(Interaction.self, from: Data(#"""
        {"id":"cxq_test","machine_id":"studio","session_id":"thread","kind":"question","agent":"codex",
         "tool_name":"request_user_input_async","can_queue_answer":true,"created_at":"2026-12-05T12:00:00.123456789Z",
         "questions":[{"question":"Colour?","options":[{"label":"Green"}]}]}
        """#.utf8))
    }

    @Test func ownerRouteSurvivesSharingAndDoesNotGrantApprovals() throws {
        let ix = try question()
        var owner = try session()
        for source in ["codex_history", "codex_app_server"] {
            owner.sourceKind = source
            #expect(ix.canAnswer(session: owner))
            #expect(ix.answerBlock(session: owner) == nil)
        }
        let forwarded = try JSON.decoder.decode(Session.self, from: JSONEncoder().encode(owner))
        #expect(ix.canAnswer(session: forwarded))
        for kind in [InteractionKind.permission, .plan, .screen] {
            var other = ix
            other.kind = kind
            #expect(!other.canAnswer(session: owner))
        }
        var other = ix
        other.toolName = "request_user_input"
        #expect(!other.canAnswer(session: owner))
        other = ix
        other.agent = "claude"
        #expect(!other.canAnswer(session: owner))
        other = ix
        other.questions = []
        #expect(!other.canAnswer(session: owner))
    }

    @Test func olderOrMalformedCapabilityDoesNotGrantWriteAccess() throws {
        let ix = try question()
        var owner = try session()
        for json in [#"{"send":true}"#, #"{"send":true,"answer_questions":"yes"}"#] {
            owner.capabilities = try JSONDecoder().decode(SessionCapabilities.self, from: Data(json.utf8))
            #expect(!ix.canAnswer(session: owner))
        }
        owner.capabilities?.approve = true
        #expect(ix.canAnswer(session: owner))
        var sessionless = ix
        sessionless.sessionID = ""
        #expect(sessionless.answerBlock(session: nil) == nil)
    }

    @Test func onlyTheWritableRootWithMatchingIdentityMayAnswer() throws {
        let ix = try question()
        let owner = try session()
        var row = owner
        row.capabilities?.send = false
        #expect(!ix.canAnswer(session: row))
        row = owner
        row.capabilities?.answerQuestions = false
        #expect(!ix.canAnswer(session: row))
        row = owner
        row.machineID = "other"
        #expect(!ix.canAnswer(session: row))
        row = owner
        row.sessionID = "other"
        #expect(!ix.canAnswer(session: row))
        row = owner
        row.capabilities?.approve = true
        row.isSubagent = true
        #expect(!ix.canAnswer(session: row))
        row.isSubagent = nil
        row.parentThreadID = "parent"
        #expect(!ix.canAnswer(session: row))
        row.parentThreadID = nil
        row.sourceKind = "identity_conflict"
        #expect(!ix.canAnswer(session: row))
        var folded = ix
        folded.foldedUnder = "parent"
        #expect(!folded.canAnswer(session: nil))
    }

    @Test func sourceStateSurvivesWatchForwardingAndRecovery() throws {
        var owner = try session()
        owner.capabilities?.approve = true
        owner.capabilities?.attach = true
        var ix = try question()
        ix.questionSourceUnavailable = true
        let waiting = try JSON.decoder.decode(Interaction.self, from: JSONEncoder().encode(ix))
        #expect(!waiting.canAnswer(session: owner))
        #expect(waiting.answerBlock(session: owner) == .sourceUnavailable)
        ix.questionSourceUnavailable = false
        #expect(ix.canAnswer(session: owner))
        ix.terminalOnly = true
        #expect(ix.answerBlock(session: owner) == .computer)
        ix.kind = .screen
        let review = try JSON.decoder.decode(Interaction.self, from: JSONEncoder().encode(ix))
        #expect(!review.canAnswer(session: owner))
        #expect(review.answerBlock(session: owner) == .codexTerminal)
    }

    @Test func staleSnapshotCannotReopenOrReblockTheSameQuestion() throws {
        let ix = try question()
        var unreadable = ix
        unreadable.questionSourceUnavailable = true
        let folder = FileManager.default.temporaryDirectory.appending(path: "codex-snapshots-\(UUID().uuidString)")
        let model = AppModel(stateFolder: folder)
        defer { try? FileManager.default.removeItem(at: folder) }
        model.forgetRestoredForTests()
        model.replaceInteractions("", [ix])
        model.handle(.interaction(unreadable), group: "")
        model.replaceInteractions("", [ix], askedAt: .distantPast)
        #expect(model.interactions[ix.uid]?.codexSourceBlock == .sourceUnavailable)

        model.replaceInteractions("", [ix], askedAt: .now)
        model.replaceInteractions("", [unreadable], askedAt: .distantPast)
        let restored = try #require(model.interactions[ix.uid])
        #expect(restored.codexSourceBlock == nil)
        #expect(restored.createdAtWire == ix.createdAtWire)
        #expect(restored.questions == ix.questions)
    }

    @Test func desktopChoiceUsesResolveOnceAndWaitsForReceipt() async throws {
        let ix = try question()
        let hub = FakeHub()
        let path = "/api/v1/interactions/cxq_test/resolve"
        hub.on("POST", path, json: #"{"ok":true,"status":"queued"}"#)
        let folder = FileManager.default.temporaryDirectory.appending(path: "codex-choice-\(UUID().uuidString)")
        let model = AppModel(stateFolder: folder)
        defer { try? FileManager.default.removeItem(at: folder) }
        model.forgetRestoredForTests()
        model.apiForTests = hub.client
        model.applySessions([MachineRef(group: "", id: "studio"): [try session()]])
        let answer = Resolution(answers: ["Colour?": "Green"])
        var unreadable = ix
        unreadable.questionSourceUnavailable = true
        model.replaceInteractions("", [unreadable])
        await model.resolve(ix, answer)
        #expect(hub.sent("POST", path).isEmpty)
        model.replaceInteractions("", [ix])
        await model.resolve(ix, answer)
        await model.resolve(ix, answer)
        let sent = hub.sent("POST", path)
        #expect(sent.count == 1)
        let request = try #require(sent.first)
        #expect(request.headers["Prefer"] == "respond-async")
        #expect(request.headers["X-Persona-Interaction-Created-At"] == ix.createdAtWire)
        let body = try #require(request.body)
        #expect(try JSON.decoder.decode(Resolution.self, from: body).answers == answer.answers)
        #expect(model.interactions[ix.uid]?.answerDeliveryState == .queued)
    }
}
