import Foundation
import XCTest
@testable import Persona

@MainActor
final class ChatQuestionReadLayoutTests: XCTestCase {
    private let target = ChatQuestionReadTarget(inputID: "question#0", answeredAt: nil)!

    func testDrawnPartIsMeasuredAgainstTheFullAnswer() {
        let parts = ChatQuestionReadLayout.Part(target: target, firstID: "answer", lastID: "last")
        let frames = [
            "answer": placement(y: 0, height: 35, part: parts),
            "middle": placement(y: 40, height: 35, part: parts),
            "last": placement(y: 80, height: 30, part: parts)
        ]
        func qualified(_ drawn: [String], top: CGFloat) -> [ChatQuestionReadTarget] {
            ChatQuestionReadLayout.qualified(drawn, viewport: rect(y: top, height: 100), placement: { frames[$0] })
        }
        XCTAssertTrue(qualified(["last"], top: 78).isEmpty)
        XCTAssertEqual(qualified(["last", "middle"], top: 55), [target])
        XCTAssertTrue(qualified(["another"], top: 55).isEmpty)
    }

    func testMiddlePartCanProveHalfTheViewportWhileBothEndpointsAreOutsideTheLazyLayout() {
        let parts = ChatQuestionReadLayout.Part(target: target, firstID: "answer", lastID: "last")
        let middle = placement(y: 50, height: 140, part: parts)
        func qualified(height: CGFloat) -> [ChatQuestionReadTarget] {
            ChatQuestionReadLayout.qualified(["middle"], viewport: rect(y: 0, height: height),
                                             placement: { $0 == "middle" ? middle : nil })
        }
        XCTAssertEqual(qualified(height: 100), [target])
        XCTAssertTrue(qualified(height: 99).isEmpty)
    }

    func testLayoutOnlyQueriesTheDrawnCandidateAndItsEndpoints() {
        let parts = ChatQuestionReadLayout.Part(target: target, firstID: "answer", lastID: "last")
        let middle = placement(y: 0, height: 100, part: parts)
        var measured: [String] = []
        let result = ChatQuestionReadLayout.qualified(["middle"], viewport: rect(y: 0, height: 100), placement: { id in
            measured.append(id)
            return id == "middle" ? middle : nil
        })
        XCTAssertEqual(result, [target])
        XCTAssertEqual(measured, ["middle", "answer", "last"])
    }

    func testCollapsedLazyRowDoesNotSupplyAnswerBounds() {
        let part = ChatQuestionReadLayout.Part(target: target, firstID: "answer", lastID: "answer")
        XCTAssertNil(ChatQuestionReadLayout.Placement(rect(y: 30, height: 1), part: part))
    }

    func testProjectionOnlyGivesTheCompletedAnswerAndItsOwningInputAReceipt() throws {
        let finishedInput = item(1, role: "user", text: "First question")
        let finishedReply = item(2, role: "assistant", text: "Finished answer")
        let runningInput = item(3, role: "user", text: "Second question")
        let runningReply = item(4, role: "assistant", text: "Working on it")
        let queuedInput = item(5, role: "user", text: "Third question")
        let blocks = ChatStore.rebuild([finishedInput, finishedReply, runningInput, runningReply, queuedInput], settled: nil).blocks
        let beforeQueue = ChatStore.rebuild([finishedInput, finishedReply, runningInput, runningReply], settled: nil).blocks
        let builder = ChatLines(openWork: [])
        let running = builder.build(beforeQueue, live: runningInput.id)
        let lines = builder.build(blocks, live: queuedInput.id)

        let first = try XCTUnwrap(running.first(where: { $0.id == finishedInput.id }))
        let answer = try XCTUnwrap(running.first(where: { $0.id == finishedReply.id })?.questionReadPart)
        let destination = ChatUserNavigation.line(for: .init(id: finishedInput.id, text: "", seq: 1, ordinal: 1), lines: running)
        XCTAssertEqual(destination?.questionRead, answer.target)
        XCTAssertEqual(first.questionRead?.id.rawValue, "1")
        XCTAssertEqual(answer.target.answeredAt, finishedReply.ts)
        XCTAssertNil(running.first(where: { $0.id == runningInput.id })?.questionRead)
        XCTAssertNil(running.first(where: { $0.id == runningReply.id })?.questionReadPart)
        XCTAssertNil(lines.first(where: { $0.id == queuedInput.id })?.questionRead)
    }

    func testModelErrorClearsTheInputsJumpReceipt() throws {
        let input = item(1, role: "user", text: "Question")
        let modelError = item(2, role: "assistant", text: "API Error: 500 unavailable")
        let blocks = ChatStore.rebuild([input, modelError], settled: nil).blocks
        let lines = ChatLines(openWork: []).build(blocks, live: nil)
        let prompt = try XCTUnwrap(lines.first(where: { $0.id == input.id }))
        XCTAssertNil(prompt.questionRead)
        XCTAssertTrue(lines.allSatisfy { $0.questionReadPart == nil })
    }

    private func rect(y: CGFloat, height: CGFloat) -> CGRect { CGRect(x: 0, y: y, width: 100, height: height) }

    private func placement(y: CGFloat, height: CGFloat, part: ChatQuestionReadLayout.Part) -> ChatQuestionReadLayout.Placement {
        .init(rect(y: y, height: height), part: part)!
    }

    private func item(_ seq: Int, role: String, text: String) -> Item {
        Item(id: "\(seq)#0", seq: seq, ts: Date(timeIntervalSince1970: Double(seq)), role: role, kind: .text,
             text: text, toolUseID: nil, toolName: nil, toolInput: nil, isError: nil, image: nil)
    }
}
