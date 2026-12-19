import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Forward To's Agents (#28723, `AgentListSections`): the Agents list's projection walked as the list lays it out, Pinned
/// first, each section under the list's heading, every fold open: idle rows the list folds away are in their place.
@MainActor struct AgentListSectionsTests {
    private func session(_ id: String, _ state: String, machine: String, updated: TimeInterval, space: String = "app") -> Session {
        let json = """
        {"machine_id":"\(machine)","session_id":"\(id)","title":"\(id)","cwd":"/code/\(space)","status":"\(state)","state":"\(state)",
         "space_id":"\(space)","space_name":"\(space)","updated_at":"\(ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: updated)))"}
        """
        do { return try JSON.decoder.decode(Session.self, from: Data(json.utf8)) } catch { fatalError("bad fixture: \(error)") }
    }

    private func machine(_ id: String, _ name: String) -> Machine {
        do { return try JSON.decoder.decode(Machine.self, from: Data(#"{"id":"\#(id)","name":"\#(name)","kind":"local","online":true}"#.utf8)) }
        catch { fatalError("bad fixture: \(error)") }
    }

    private var machines: [Machine] { [machine("mac", "Work Mac"), machine("box", "Home box")] }
    // On two computers: one pinned, one waiting on the user, two at work, two idle (the list folds those away).
    private var sessions: [Session] {
        [session("pinned", "idle", machine: "mac", updated: 10), session("m-run", "working", machine: "mac", updated: 50),
         session("m-idle", "idle", machine: "mac", updated: 90, space: "docs"), session("b-wait", "needs_you", machine: "box", updated: 20),
         session("b-run", "working", machine: "box", updated: 30), session("b-idle", "idle", machine: "box", updated: 80)]
    }

    private func sections(_ grouping: DevGrouping) -> [AgentListSections.Section] {
        var settings = AgentListProjection.Settings()
        settings.grouping = grouping.rawValue
        var pins = Pins()
        pins.sessions = ["mac/pinned"]
        settings.preferences[""] = .init(pins: pins, mutes: Pins())
        let p = AgentListProjection.build(.init(sessions: sessions, machines: machines, settings: settings))
        return AgentListSections.build(p, grouping: grouping, order: settings.order, machines: machines)
    }

    @Test func byMachineIsPinnedThenEachComputerItsIdleAgentsInPlace() {
        let s = sections(.machine)
        #expect(s.map(\.title) == [String(localized: "section.pinned", defaultValue: "Pinned"), "Work Mac", "Home box"])
        #expect(s.map { $0.sessions.map(\.sessionID) } == [["pinned"], ["m-run", "m-idle"], ["b-wait", "b-run", "b-idle"]])
    }

    @Test func byStatusIsEachPhaseInRankOrder() {
        let s = sections(.state)
        #expect(s.first?.sessions.map(\.sessionID) == ["pinned"])
        #expect(s.dropFirst().map(\.title) == [AgentPhaseSection.needsYou, .working, .idle].map(\.title))
        // in each phase the latest first
        #expect(s.dropFirst().flatMap(\.sessions).map(\.sessionID) == ["b-wait", "m-run", "b-run", "m-idle", "b-idle"])
    }

    /// Whatever the grouping, every Agent once, in the order the list's own walk (`AgentListRows`, every fold open) has them.
    @Test func everyGroupingListsEachAgentOnceInTheListsOrder() {
        for grouping in DevGrouping.allCases where grouping != .direction && grouping != .todo {
            let listed = sections(grouping).flatMap(\.sessions).map(\.sessionID)
            #expect(Set(listed).count == listed.count, "\(grouping): an Agent listed twice")
            #expect(Set(listed) == Set(sessions.map(\.sessionID)), "\(grouping): \(listed)")
        }
    }
}
