import PersonaWire
import SwiftUI
import XCTest
@testable import Persona

/// The progress summary in the capsule row (#25535, #24076): which card it is, its entry's number and New, its status
/// line, the Summary entry's place, and `opened` only while the hub says the card is new.
@MainActor
final class SummaryCardTests: XCTestCase {
    private func card(_ id: String, _ at: String, pin: ExtensionAssistantViewPin? = nil, entryCount: Int? = nil,
                      needsLook: Bool? = nil) -> ExtensionAssistantView {
        ExtensionAssistantView(id: id, conversation: "main", version: 1,
            view: ExtensionView(title: "While you were away", fallback: "While you were away\nUpdated 18:38\n\nIn progress: 2",
                                entryCount: entryCount, needsLook: needsLook),
            createdAt: at, updatedAt: at, pin: pin)
    }

    func testTheNewestPinnedCardIsTheSummary() {
        let views = ["a": card("a", "2026-12-04T10:00:00Z", pin: .top), "b": card("b", "2026-12-04T11:00:00Z", pin: .top),
                     "c": card("c", "2026-12-04T12:00:00Z"), "d": card("d", "2026-12-04T13:00:00Z", pin: .unknown("side"))]
        XCTAssertEqual(SummaryCard.card(views)?.id, "b")
        XCTAssertNil(SummaryCard.card(["c": views["c"]!, "d": views["d"]!]), "a pin this app does not know is no pin")
    }

    /// The entry's number is the hub's `entry_count`, never a number of its counts; a hub without it shows none.
    func testTheEntryCountIsTheHubs() throws {
        XCTAssertEqual(SummaryCard.count(card("a", "2026-12-04T10:00:00Z", pin: .top, entryCount: 3)), 3)
        XCTAssertEqual(SummaryCard.count(card("a", "2026-12-04T10:00:00Z", pin: .top)), 0, "an older hub: no number")
        XCTAssertEqual(SummaryCard.count(card("a", "2026-12-04T10:00:00Z", pin: .top, entryCount: -1)), 0)
        XCTAssertEqual(SummaryCard.count(nil), 0)
        let raw = #"{"title":"While you were away","fallback":"x","sections":[],"counts":[{"label":"Your call","count":7}],"entry_count":2,"needs_look":true}"#
        let view = try JSONDecoder().decode(ExtensionView.self, from: Data(raw.utf8))
        XCTAssertEqual(view.entryCount, 2)
        XCTAssertEqual(view.needsLook, true)
    }

    func testNewIsTheHubsNeedsLook() {
        XCTAssertTrue(SummaryCard.isNew(card("a", "2026-12-04T10:00:00Z", pin: .top, needsLook: true)))
        XCTAssertFalse(SummaryCard.isNew(card("a", "2026-12-04T10:00:00Z", pin: .top, needsLook: false)))
        XCTAssertFalse(SummaryCard.isNew(card("a", "2026-12-04T10:00:00Z", pin: .top)), "an older hub never says new")
    }

    /// The status line is the leading `status` section's words, never a line of the fallback; the card in the tray
    /// leaves that section out.
    func testTheStatusIsTheLeadingStatusSection() {
        let status = ExtensionSection(key: "status", items: [.text(ExtensionTextComponent(text: "Updated 18:38", style: "caption"))])
        let working = ExtensionSection(key: "working", title: "In progress", items: [])
        let view = ExtensionView(title: "While you were away", sections: [status, working], fallback: "While you were away\nsomething else")
        XCTAssertEqual(SummaryCard.status(view), "Updated 18:38")
        XCTAssertEqual(withoutLeadingStatus(view).sections.map(\.key), ["working"])
        let later = ExtensionView(title: "While you were away", sections: [working, status], fallback: "While you were away\nUpdated 18:38")
        XCTAssertEqual(SummaryCard.status(later), "", "only a leading status section is the tray's status line, and the fallback is never read")
        XCTAssertEqual(withoutLeadingStatus(later).sections.map(\.key), ["working", "status"])
        XCTAssertEqual(pinnedInk("gray"), .secondary, "gray reads as the quiet ink")
        XCTAssertEqual(pinnedInk("blue"), Theme.Hue.blue)
    }

    /// Summary is the row's last entry, only while the conversation has a summary card (or its tray is open); its count
    /// is the card's entry count, its tray never links to Finished.
    func testSummaryIsTheLastEntryWhileThereIsACard() {
        var content = ActionTrayContent()
        XCTAssertFalse(content.entries(open: nil).contains(.summary))
        XCTAssertEqual(content.entries(open: .summary).last, .summary, "its tray open: there, to close it")
        content.summary = card("a", "2026-12-04T10:00:00Z", pin: .top, entryCount: 3)
        XCTAssertEqual(content.entries(open: nil), [.needsYou, .running, .summary])
        XCTAssertEqual(content.entries(open: .finished).last, .summary)
        XCTAssertEqual(content.count(.summary), 3)
        XCTAssertTrue(content.rows(.summary).isEmpty)
        XCTAssertFalse(content.offersFinishedLink(for: .summary))
        content.summary = card("a", "2026-12-04T10:00:00Z", pin: .top)
        XCTAssertEqual(content.count(.summary), 0, "an older hub: the entry is there, with no number")
        XCTAssertTrue(content.entries(open: nil).contains(.summary))
    }

    /// `opened` goes to the card's actions route only while the hub says the card is new, with a new message id each time.
    func testOpenedIsSentOnlyWhileNew() async throws {
        let scope = AssistantViewScope(group: "g", conversation: "main")
        var sent: [(AssistantViewScope, String, ExtensionViewActionInput)] = []
        let record: SummaryCard.Send = { sent.append(($0, $1, $2)) }
        XCTAssertNil(SummaryCard.opened(nil, scope: scope, send: record))
        XCTAssertNil(SummaryCard.opened(card("a", "2026-12-04T10:00:00Z", pin: .top, needsLook: false), scope: scope, send: record))
        XCTAssertNil(SummaryCard.opened(card("a", "2026-12-04T10:00:00Z", pin: .top), scope: scope, send: record), "an older hub")
        let first = try XCTUnwrap(SummaryCard.opened(card("a", "2026-12-04T10:00:00Z", pin: .top, needsLook: true), scope: scope, send: record))
        await first.value
        let second = try XCTUnwrap(SummaryCard.opened(card("a", "2026-12-04T10:00:00Z", pin: .top, needsLook: true), scope: scope, send: record))
        await second.value
        XCTAssertEqual(sent.count, 2)
        XCTAssertEqual(sent.map(\.0), [scope, scope])
        XCTAssertEqual(sent.map(\.1), ["a", "a"])
        XCTAssertEqual(sent.map(\.2.action), ["opened", "opened"])
        XCTAssertFalse(sent[0].2.clientMsgId.isEmpty)
        XCTAssertNotEqual(sent[0].2.clientMsgId, sent[1].2.clientMsgId)
    }
}
