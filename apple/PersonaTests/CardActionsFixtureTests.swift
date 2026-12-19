import XCTest
@testable import Persona
import PersonaWire

/// Replays the shared fixture spec/fixtures/card-actions/cases.json (#24104, #24224) through `CardActions`: every case's
/// card, carried on the card as the hub sends it, is drawn on the iPhone as the table and its README's decided rules say
/// (the hub's Go tests and the web's read the same file). Without the card (a hub before it), and with one this build
/// cannot read, the app keeps its own rules and every card keeps its answers.
@MainActor
final class CardActionsFixtureTests: XCTestCase {
    private static let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()

    private struct Case {
        var name: String
        var shape: String
        var input: [String: Any]
        /// The card as the hub declares it; nil for `{}`, no card at all.
        var card: [String: Any]?
        var expected: PendingCard?
    }

    private static func cases() throws -> [Case] {
        let data = try Data(contentsOf: repo.appending(path: "spec/fixtures/card-actions/cases.json"))
        let root = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(root["schema_version"] as? Int, 1)
        let list = try XCTUnwrap(root["cases"] as? [[String: Any]])
        return try list.map { c in
            let name = try XCTUnwrap(c["name"] as? String)
            let input = try XCTUnwrap(c["input"] as? [String: Any], name)
            let expected = try XCTUnwrap(c["expected"] as? [String: Any], name)
            let card: [String: Any]? = expected.isEmpty ? nil : expected
            let decoded = try card.map { try JSON.decoder.decode(PendingCard.self, from: JSONSerialization.data(withJSONObject: $0)) }
            return Case(name: name, shape: try XCTUnwrap(input["shape"] as? String, name), input: input, card: card, expected: decoded)
        }
    }

    private static func decode<T: Decodable>(_ type: T.Type, _ object: Any) throws -> T {
        try JSON.decoder.decode(type, from: JSONSerialization.data(withJSONObject: object))
    }

    private static func has(_ card: PendingCard?, _ key: PendingCardActionKey) -> PendingCardAction? {
        card?.actions?.first { $0.key == key }
    }

    /// The to-do and its open ask as the iPhone reads them from the case's facts, the hub's card on the ask (`with`).
    private static func decision(_ c: Case, with card: [String: Any]?) throws -> (todo: TodoItem, ask: TodoAsk)? {
        guard let facts = c.input["facts"] as? [String: Any], var ask = facts["ask"] as? [String: Any] else { return nil }
        if let card { ask["card"] = card }
        var todo = facts
        todo["ask"] = ask
        todo["id"] = "t1"
        todo["title"] = "Fix the export"
        let item = try decode(TodoItem.self, todo)
        return (item, try XCTUnwrap(item.ask, c.name))
    }

    private static func interaction(_ c: Case, with card: [String: Any]?) -> Interaction? {
        guard var ix = c.input["interaction"] as? [String: Any] else { return nil }
        if let card { ix["card"] = card }
        // A kind this app draws no card for (a module's) is no `Interaction` here.
        return try? decode(Interaction.self, ix)
    }

    // MARK: The table

    func testEveryCaseIsDrawnAsTheTableSays() throws {
        let cases = try Self.cases()
        XCTAssertGreaterThanOrEqual(cases.count, 30)
        var shapes: Set<String> = []
        for c in cases {
            shapes.insert(c.shape)
            switch c.shape {
            case "decision": try checkDecision(c)
            case "interaction": try checkInteraction(c)
            case "reply_draft":
                let drawn = CardActions.replyDraft(c.expected)
                XCTAssertEqual(drawn.later != nil, Self.has(c.expected, .later) != nil, c.name)
                XCTAssertEqual(drawn.dismiss != nil, Self.has(c.expected, .dismiss) != nil, c.name)
                XCTAssertNotNil(drawn.later, "\(c.name): a waiting draft can be put aside")
            case "write_back":
                // The class only: its Later is the suggestion's (`offers.actions`, later in every case), always drawn.
                XCTAssertEqual(c.expected?.cardClass, .confirmSend, c.name)
                XCTAssertNil(c.expected?.actions, c.name)
            default:
                XCTFail("\(c.name): a shape this test does not know: \(c.shape)")
            }
        }
        XCTAssertEqual(shapes, ["decision", "interaction", "reply_draft", "write_back"])
    }

    private func checkDecision(_ c: Case) throws {
        guard let read = try Self.decision(c, with: c.card) else {
            XCTAssertNil(c.expected, "\(c.name): no ask, no card")
            return
        }
        let todo = read.todo, ask = read.ask
        XCTAssertEqual(ask.card, c.expected, "\(c.name): the ask carries the hub's card")
        // Which row draws the ask: a decision with options is answered on its row, any other ask keeps its one button.
        let options = !ask.decisionOptions.isEmpty
        if !options {
            XCTAssertNil(Self.has(c.expected, .askInMain), "\(c.name): Ask in Main Chat on a row that has no ⋯ for it")
            XCTAssertNil(Self.has(c.expected, .writeOther), "\(c.name): Other… on a row that has no options")
        }
        let tray = CardActions.decision(ask.card, todo: todo, tray: true, options: options)
        XCTAssertEqual(tray.later, Self.has(c.expected, .later).map { _ in CardActions.Drawn() }, "\(c.name): Later, always usable")
        XCTAssertEqual(tray.dismiss, Self.has(c.expected, .dismiss).map { CardActions.Drawn(disabled: $0.disabled == true) },
                       "\(c.name): Don't handle, disabled where the hub refuses it")
        XCTAssertEqual(tray.askInMain != nil, options && Self.has(c.expected, .askInMain) != nil, "\(c.name): Ask in Main Chat")
        XCTAssertEqual(tray.writeOther != nil, options && Self.has(c.expected, .writeOther) != nil, "\(c.name): Other…")
        // Only the Needs You tray puts a decision aside: not the board, nor anywhere else.
        let board = CardActions.decision(ask.card, todo: todo, tray: false, options: options)
        XCTAssertNil(board.later, c.name)
        XCTAssertNil(board.dismiss, c.name)
        XCTAssertEqual(board.askInMain, tray.askInMain, c.name)
        XCTAssertEqual(board.writeOther, tray.writeOther, c.name)
    }

    private func checkInteraction(_ c: Case) throws {
        guard let ix = Self.interaction(c, with: c.card) else {
            XCTAssertNil(c.expected, "\(c.name): a card the app does not draw has no card from the hub")
            return
        }
        XCTAssertEqual(ix.card, c.expected, "\(c.name): the card carries the hub's")
        let drawn = CardActions.agentCard(ix, localOnly: false)
        XCTAssertEqual(drawn.skip != nil, Self.has(c.expected, .skip) != nil, "\(c.name): Skip")
        XCTAssertEqual(drawn.handBack != nil, Self.has(c.expected, .handBack) != nil, "\(c.name): hand back")
        XCTAssertEqual(drawn.writeOther != nil, Self.has(c.expected, .writeOther) != nil, "\(c.name): an answer of one's own")
        // A stopped Agent's work card sends it nothing: no Skip, no typed answer, whatever the hub declares.
        let stopped = CardActions.agentCard(ix, localOnly: true)
        XCTAssertNil(stopped.skip, c.name)
        XCTAssertNil(stopped.writeOther, c.name)
        XCTAssertEqual(stopped.handBack, drawn.handBack, c.name)
        if ix.supervisorHeld { XCTAssertEqual(drawn, CardActions.AgentCard(), "\(c.name): a held card is read-only") }
    }

    // MARK: Without the hub's card

    /// A hub before #24198: the app's own rules, which draw what the table does except where the iPhone had no such
    /// action (Ask in Main Chat) or no such card (an independent review), and a verification it did not put aside.
    func testWithoutTheCardTheAppKeepsItsOwnRules() throws {
        let differs: [String: String] = [
            "task-decision": "ask_in_main", "task-decision-earlier-round-set-aside": "ask_in_main",
            "task-verification": "later, dismiss", "task-decision-expired-question": "write_other",
            "independent-review": "hand_back, write_other",
            // a blocked round (#25490) comes only from a hub that sends its card (#25603)
            "task-decision-blocked": "dismiss, write_other",
        ]
        for c in try Self.cases() {
            switch c.shape {
            case "decision":
                guard let read = try Self.decision(c, with: nil) else { continue }
                let todo = read.todo, ask = read.ask
                XCTAssertNil(ask.card, c.name)
                let options = !ask.decisionOptions.isEmpty
                let offered = ask.row(for: todo).isDecision || todo.supervision?.state == "needs_user"
                let own = CardActions.decision(nil, todo: todo, tray: true, offeredBefore: offered, options: options)
                let hubs = CardActions.decision(c.expected, todo: todo, tray: true, offeredBefore: offered, options: options)
                XCTAssertNil(own.askInMain, "\(c.name): no Ask in Main Chat without the hub's word")
                XCTAssertEqual(own.later == nil, own.dismiss == nil, c.name)
                if let differ = differs[c.name] {
                    XCTAssertNotEqual(own, hubs, "\(c.name) no longer differs (\(differ)): drop it from the list")
                } else {
                    XCTAssertEqual(own, hubs, c.name)
                }
            case "interaction":
                guard let ix = Self.interaction(c, with: nil) else { continue }
                XCTAssertNil(ix.card, c.name)
                let own = CardActions.agentCard(ix, localOnly: false)
                let hubs = CardActions.agentCard(Self.interaction(c, with: c.card) ?? ix, localOnly: false)
                if let differ = differs[c.name] {
                    XCTAssertNotEqual(own, hubs, "\(c.name) no longer differs (\(differ)): drop it from the list")
                } else {
                    XCTAssertEqual(own, hubs, c.name)
                }
            default:
                XCTAssertEqual(CardActions.replyDraft(nil), CardActions.ReplyDraft(later: .init(), dismiss: .init()), c.name)
            }
        }
    }

    /// A card from a newer hub (a class or an action this build does not know) or in a shape it cannot read: the card
    /// and its answers stay, and the app keeps its own rules for the actions beside them.
    func testACardThisBuildCannotReadKeepsTheAppsRules() throws {
        let question: [String: Any] = [
            "id": "ix-1", "machine_id": "mac-1", "session_id": "agent-1", "kind": "question", "tool_name": "AskUserQuestion",
            "can_cancel": true, "questions": [["question": "Which branch?", "options": [["label": "main"], ["label": "release"]]]],
        ]
        let unread: [Any] = [
            ["card_class": "negotiate", "actions": [["key": "skip"]]],
            ["card_class": "answer", "actions": [["key": "skip"], ["key": "snooze"]]],
            ["card_class": "answer", "actions": [["key": 5]]],
            ["card_class": 7],
            "a card",
            [:] as [String: Any],
        ]
        let own = CardActions.agentCard(try Self.decode(Interaction.self, question), localOnly: false)
        XCTAssertEqual(own, CardActions.AgentCard(skip: .init(), handBack: .init(), writeOther: .init()))
        for card in unread {
            var raw = question
            raw["card"] = card
            let ix = try Self.decode(Interaction.self, raw)
            XCTAssertEqual(ix.questions?.first?.options.map(\.label), ["main", "release"], "\(card): the card lost its answers")
            XCTAssertEqual(CardActions.agentCard(ix, localOnly: false), own, "\(card)")
        }
        var ask: [String: Any] = ["outcome": "decide", "verdict": "Merge now?", "asked_at": "2026-12-01T10:00:00Z",
                                  "options": [["label": "Merge now"], ["label": "Wait"]]]
        ask["card"] = ["card_class": "answer", "actions": [["key": "later"], ["key": "snooze"]]]
        let todo = try Self.decode(TodoItem.self, ["id": "t1", "title": "Fix the export", "ask": ask])
        let open = try XCTUnwrap(todo.openAsk)
        XCTAssertEqual(open.decisionOptions.map(\.label), ["Merge now", "Wait"])
        XCTAssertEqual(CardActions.decision(open.card, todo: todo, tray: true, options: true),
                       CardActions.decision(nil, todo: todo, tray: true, options: true))
    }

    /// A card that declares nothing beside its answers draws nothing beside them: the hub's word, not a fallback.
    func testADeclaredEmptyListDrawsNoActions() throws {
        let card = PendingCard(cardClass: .approve, actions: nil)
        XCTAssertEqual(CardActions.declared(card), [])
        let ix = Interaction(id: "ix-1", machineID: "mac-1", sessionID: "agent-1", kind: .permission, toolName: "Bash", card: card)
        XCTAssertEqual(CardActions.agentCard(ix, localOnly: false), CardActions.AgentCard())
        XCTAssertNil(CardActions.declared(PendingCard()), "an empty object declares nothing")
    }

    // MARK: The decision row

    /// The decision row's ⋯ is drawn only with something in it: off the tray, every option on a button, no fixed answer
    /// and no Ask in Main Chat leave it out (it had Complete Directly, which a decision with options no longer offers).
    func testTheDecisionMenuIsDrawnOnlyWithSomethingInIt() {
        let none = CardActions.Decision(writeOther: .init())
        XCTAssertFalse(DecisionRow.hasMenu(none, options: 2, shown: 2, responses: false))
        XCTAssertTrue(DecisionRow.hasMenu(none, options: 3, shown: 2, responses: false), "an option with no button")
        XCTAssertTrue(DecisionRow.hasMenu(none, options: 2, shown: 2, responses: true), "the fixed answers")
        XCTAssertTrue(DecisionRow.hasMenu(CardActions.Decision(askInMain: .init()), options: 2, shown: 2, responses: false))
        XCTAssertTrue(DecisionRow.hasMenu(CardActions.Decision(later: .init()), options: 2, shown: 2, responses: false))
        XCTAssertTrue(DecisionRow.hasMenu(CardActions.Decision(dismiss: .init(disabled: true)), options: 2, shown: 2, responses: false),
                      "a disabled Don't handle is still drawn")
    }

    /// Ask in Main Chat puts the decision over the main chat's composer as the web quotes it: the question, each option
    /// with what it leads to, the recommendation, and a word to Persona to leave it open; the block opens the to-do.
    func testAskInMainChatQuotesTheDecision() throws {
        let ask = try Self.decode(TodoAsk.self, [
            "outcome": "decide", "verdict": "Merge the export fix now, or wait for a review?", "asked_at": "2026-12-01T10:00:00Z",
            "options": [["label": "Merge now", "leads_to": "It ships today"], ["label": "Wait for review"]],
        ])
        let todo = TodoItem(id: "t1", title: "Fix the export")
        let ref = AskAboutDecision.context(todo, ask: ask)
        XCTAssertEqual(ref.kind, "context")
        XCTAssertEqual(ref.url, "persona://task/t1")
        let lines = ref.text.components(separatedBy: "\n")
        XCTAssertEqual(Array(lines.prefix(4)), ["Merge the export fix now, or wait for a review?", "", "- Merge now: It ships today",
                                                "- Wait for review"])
        XCTAssertEqual(lines.count, 8, ref.text)
        XCTAssertTrue(lines[5].contains("Merge now"), "the recommendation, the first option when the hub names none")
    }

    /// Later is always possible: a to-do with no round to name is put aside by an empty one, as the web keys it.
    func testLaterHasAKeyWithoutARound() {
        let todo = TodoItem(id: "t1", title: "Fix the export", manager: "owner")
        XCTAssertNil(TasksStore.decisionKey(todo))
        XCTAssertEqual(TasksStore.laterKey(todo), "decision:owner:t1:")
        let store = TasksStore(toast: { _ in })
        XCTAssertFalse(store.decisionHidden(todo))
        store.laterDecision(todo)
        XCTAssertTrue(store.decisionHidden(todo))
    }
}
