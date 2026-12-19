import Foundation
import XCTest
@testable import PersonaMacKit

final class CardAnswersTests: XCTestCase {
    private let plain: [String: Any] = ["id": "p1", "kind": "permission", "tool_name": "Bash", "summary": "npm test"]

    private func with(_ extra: [String: Any]) -> [String: Any] { plain.merging(extra) { _, new in new } }

    func testAPlainPermissionCardTakesOneTap() {
        XCTAssertTrue(CardAnswers.quickPermission(plain))
        XCTAssertTrue(CardAnswers.quickPermission(with([
            "fields": [Any](),
            "sender_options": [Any](),
            "delegating": false,
            "editable_text": NSNull(),
            "lint_report": ["lang": "zh", "hard_blocks": [Any](), "soft_hints": [["code": "EMOJI", "msg": "Avoid emoji"]]],
        ])))
    }

    func testCardsThatNeedInputOrAreHeldOpenTheirSession() {
        let refused: [(String, [String: Any])] = [
            ("fields", with(["fields": [["key": "password", "label": "Password"]]])),
            ("sender options", with(["sender_options": [["key": "me", "label": "Me"]]])),
            ("editable_text", with(["editable_text": "Draft reply"])),
            ("empty editable_text", with(["editable_text": ""])),
            ("voice lint hard blocks", with(["lint_report": ["lang": "zh", "hard_blocks": [["code": "POLARITY_FLIP", "msg": "Polarity changed"]]]])),
            ("secret_run", with(["tool_name": "secret_run"])),
            ("secret_handoff", with(["tool_name": "secret_handoff"])),
            ("command_input", with(["tool_name": "command_input"])),
            ("supervisor held", with(["delegating": true])),
            ("question", ["id": "q1", "kind": "question", "questions": [["question": "Which?"]]]),
            ("plan", ["id": "pl1", "kind": "plan", "plan": "1. Do it"]),
        ]
        for (name, card) in refused {
            XCTAssertFalse(CardAnswers.quickPermission(card), name)
        }
    }

    func testSupervisorHeldMatchesTheWeb() {
        XCTAssertTrue(CardAnswers.supervisorHeld(with(["delegating": true])))
        XCTAssertTrue(CardAnswers.supervisorHeld(["id": "pl1", "kind": "plan", "delegating": true]))
        XCTAssertTrue(CardAnswers.supervisorHeld(["id": "sc1", "kind": "screen", "delegating": true]))
        XCTAssertFalse(CardAnswers.supervisorHeld(["id": "q1", "kind": "question", "delegating": true]), "a delegating question is the assistant's own look")
        XCTAssertFalse(CardAnswers.supervisorHeld(plain))
        XCTAssertFalse(CardAnswers.supervisorHeld(with(["delegating": false])))
    }
}
