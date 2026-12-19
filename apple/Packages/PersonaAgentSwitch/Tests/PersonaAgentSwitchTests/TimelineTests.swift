import Foundation
import PersonaAgentSwitch
import PersonaWire
import Testing

struct TimelineTests {
    private let a = SessionID("a")
    private let b = SessionID("b")
    private let c = SessionID("c")
    private let box = MachineID("box")

    private struct Item: Equatable, Sendable {
        let id: String
        let date: Date?
        init(_ id: String, _ second: Int? = nil) {
            self.id = id
            date = second.map { Date(timeIntervalSince1970: Double($0)) }
        }
    }

    @Test func resumedSessionSplitsAtExclusiveStartAndKeepsOrder() {
        let history = [leg(a, .claude, 10), leg(b, .codex, 20)]
        let projection = project(a, history, [
            a: .init(items: [Item("lead"), Item("old", 10), Item("edge", 20), Item("edge", 20),
                             Item("live", 21), Item("tail")], state: .ready(hasMore: false)),
            b: .init(items: [Item("old", 1), Item("middle", 22)], state: .ready(hasMore: false)),
        ])
        #expect(projection.sections.map { $0.items.map(\.id) } == [["lead", "old", "edge"], ["old", "middle"], ["live", "tail"]])
        #expect(projection.sections.map(\.window.engine) == [.claude, .codex, .claude])
        #expect(projection.sections.map(\.window.session.sessionID) == [a, b, a])
        #expect(projection.next == nil)
    }

    @Test func repeatedParkedSessionAndAllUntimedItems() {
        let history = [leg(a, .claude, 10), leg(b, .codex, 20), leg(a, .claude, 30)]
        let projection = project(c, history, [
            a: .init(items: [Item("untimed"), Item("also untimed")], state: .ready(hasMore: false)),
            b: .init(items: [], state: .ready(hasMore: false)),
            c: .init(items: [Item("live")], state: .ready(hasMore: false)),
        ])
        #expect(projection.sections.map { $0.items.map(\.id) } == [["untimed", "also untimed"], [], [], ["live"]])
    }

    @Test func paginationDoesNotRevealAcrossAnUnloadedLeg() {
        let history = [leg(a, .claude, 10), leg(b, .codex, 20)]
        var sources: [SessionID: HistorySource<Item>] = [
            a: .init(items: [Item("boundary", 20), Item("live", 21)], state: .ready(hasMore: true)),
            b: .init(items: [Item("partial", 15)], state: .failed),
        ]
        let failed = project(a, history, sources)
        #expect(failed.visibleSections.map(\.window.index) == [1, 2])
        #expect(failed.next?.index == 1)
        #expect(failed.visibleSections.first?.state == .failed)
        sources[b] = .init(items: [], state: .unavailable)
        let missing = project(a, history, sources)
        #expect(missing.visibleSections.map(\.window.index) == [0, 1, 2])
        #expect(missing.next?.index == 0)
        #expect(missing.visibleSections[1].state == .unavailable)
    }

    @Test func omittedMalformedOrUnorderedHistoryKeepsCurrentTranscript() {
        for history in [[], [.init(sessionId: a, agent: .claude, until: "malformed")],
                        [leg(a, .claude, 20), leg(b, .codex, 10)]] {
            let projection = project(a, history, [a: .init(items: [Item("live"), Item("live")], state: .ready(hasMore: false))])
            #expect(projection.sections.count == 1)
            #expect(projection.sections[0].items == [Item("live")])
            #expect(projection.sections[0].window.isCurrent)
        }
    }

    @Test func deepLinksUseSameComputerAndPreferAnIndependentlyListedSession() {
        let row = snapshot(c, .codex, "codex", history: [leg(a, .claude, 10)], machine: box)
        let source = SwitchSessionKey(machineID: box, sessionID: a)
        #expect(EngineHistoryRoute.activeSession(for: source, listed: [row]) == row.session)
        #expect(EngineHistoryRoute.activeSession(for: source, listed: [row, snapshot(a, .claude, "claude", machine: box)]) == nil)
        #expect(EngineHistoryRoute.activeSession(for: .init(machineID: MachineID("other"), sessionID: a), listed: [row]) == nil)
    }

    @Test func handoffUsesParsedContextAndRecognizesHistoryFromAgy() throws {
        let handoff = try #require(EngineHandoff(kind: "engine-switch", attributes: [
            "from": "agy", "to": "codex", "model": "provider/gpt", "resumed": "1", "future": "value",
        ], text: "The previous conversation"))
        #expect(handoff.from == .agy)
        #expect(handoff.to == .codex)
        #expect(handoff.model == "provider/gpt")
        #expect(handoff.resumed)
        #expect(handoff.text == "The previous conversation")
        #expect(EngineHandoff(kind: "engine-switch", attributes: ["from": "new-engine", "to": "codex"], text: "") == nil)
        #expect(EngineHandoff(kind: "engine-switch", attributes: ["from": "claude", "to": "claude"], text: "") == nil)
        #expect(EngineHandoff(kind: "note", attributes: ["from": "claude", "to": "codex"], text: "") == nil)
    }

    private func project(_ current: SessionID, _ history: [AgentEngineLegFields], _ sources: [SessionID: HistorySource<Item>]) -> EngineTimeline<Item> {
        EngineTimeline.stitch(
            current: snapshot(current, .claude, "claude", history: history, machine: box),
            sources: sources, id: \.id, timestamp: \.date
        )
    }
}
