import Foundation
import Testing
@testable import Persona

/// The Inbox History list's lines (#23228): a scheduled task's successes in a row on one day fold into one line; a
/// failure, a skipped run, a held record, a reminder, another task's run or midnight ends the fold; the lines sit under
/// a heading for each day; each line's tile says kind and outcome.
@MainActor
struct InboxHistoryRowsTests {
    private func routine(_ id: String, task: String, status: String = "ok", title: String? = nil,
                         held: Bool = false, at: String = "") -> AssistantNotificationEntry {
        let record = AssistantNotification(id: id, kind: "routine_push", title: title ?? task, at: at, taskID: "task-\(task)",
                                           taskTitle: task, runStatus: status, held: held ? true : nil,
                                           heldReason: held ? "ln_p1_held" : nil)
        return AssistantNotificationsLogic.entries(from: [record])[0]
    }

    private func reminder(_ id: String) -> AssistantNotificationEntry {
        AssistantNotificationsLogic.entries(from: [AssistantNotification(id: id, title: "Flight leaves at 16:40")])[0]
    }

    private func shape(_ items: [InboxHistoryItem]) -> [String] {
        items.map {
            switch $0 {
            case .record(let entry): entry.id
            case .runs(let runs): "\(runs.title)×" + runs.entries.map(\.id).joined(separator: "+")
            case .answer(let answer): answer.id
            case .decision(let decision): decision.id
            }
        }
    }

    @Test func successesOfOneTaskInARowFoldUnderTheTasksName() {
        let items = InboxHistoryRows.items([
            routine("r1", task: "Evening review"),
            routine("r2", task: "Morning brief"),
            routine("result", task: "Weekly report", title: "3 things done, 2 meetings tomorrow"),
            routine("r3", task: "Weekly report"),
            reminder("flight"),
            routine("r4", task: "Backup", status: "failed"),
        ])
        #expect(shape(items) == ["r1", "r2", "Weekly report×result+r3", "flight", "r4"])
    }

    @Test func anythingBetweenEndsTheFold() {
        let items = InboxHistoryRows.items([
            routine("a1", task: "A"),
            routine("a2", task: "A", status: "failed"),
            routine("a3", task: "A"),
            routine("a4", task: "A", status: "skipped"),
            routine("a5", task: "A"),
            routine("a6", task: "A", held: true),
            routine("a7", task: "A"),
            routine("b1", task: "B"),
        ])
        #expect(shape(items) == ["a1", "a2", "a3", "a4", "a5", "a6", "a7", "b1"])
    }

    private var shanghai: Calendar {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        return cal
    }

    /// Each day has its heading, so a fold never reaches across midnight.
    @Test func aFoldEndsAtMidnight() {
        let items = InboxHistoryRows.items([
            routine("r3", task: "A", at: "2026-12-05T08:00:00+08:00"),
            routine("r2", task: "A", at: "2026-12-05T00:30:00+08:00"),
            routine("r1", task: "A", at: "2026-12-04T21:00:00+08:00"),
            routine("r0", task: "A", at: "2026-12-04T09:00:00+08:00"),
        ], calendar: shanghai)
        #expect(shape(items) == ["A×r3+r2", "A×r1+r0"])
    }

    /// The lines by day, newest day first, today's flagged (its rows say how long ago); a line with no time is today's.
    @Test func linesSitUnderTheirDay() throws {
        let now = try #require(ISO8601DateFormatter().date(from: "2026-12-05T09:41:00+08:00"))
        let items = InboxHistoryRows.items([
            routine("today", task: "A", status: "failed", at: "2026-12-05T08:00:00+08:00"),
            reminder("undated"),
            routine("dec4", task: "B", status: "failed", at: "2026-12-04T23:59:00+08:00"),
            routine("dec3", task: "C", status: "failed", at: "2026-12-03T10:00:00+08:00"),
        ], calendar: shanghai)
        let days = InboxHistoryRows.days(items, now: now, calendar: shanghai)
        #expect(days.map { $0.items.map(\.id) } == [["today", "undated"], ["dec4"], ["dec3"]])
        #expect(days.map(\.isToday) == [true, false, false])
        #expect(days[1].day == shanghai.startOfDay(for: try #require(items.first { $0.id == "dec4" }?.date)))
        #expect(Set(days.map(\.id)).count == 3)
    }

    @Test func aNewRunJoiningAtTheTopKeepsTheLine() throws {
        let before = InboxHistoryRows.items([routine("r2", task: "A"), routine("r1", task: "A")])
        let after = InboxHistoryRows.items([routine("r3", task: "A"), routine("r2", task: "A"), routine("r1", task: "A")])
        #expect(shape(after) == ["A×r3+r2+r1"])
        #expect(before.map(\.id) == after.map(\.id))
        #expect(InboxHistoryList.runs(holding: "r2", in: after) == after[0].id)
        #expect(InboxHistoryList.runs(holding: "r9", in: after) == nil)
    }

    /// VoiceOver reads a line's title, its second line and the exact time (`WhenText.exact`), never the short time the
    /// row shows: the long-press and the label are where the exact time lives.
    @Test func voiceOverReadsTheExactTime() throws {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = try #require(TimeZone(identifier: "Asia/Shanghai"))
        let zh = Locale(identifier: "zh-Hans")
        let at = try #require(ISO8601DateFormatter().date(from: "2026-12-05T06:41:00+08:00"))
        let now = try #require(ISO8601DateFormatter().date(from: "2026-12-05T09:41:00+08:00"))
        let spoken = InboxHistoryRows.spoken(title: "Morning brief", detail: "Done", date: at, calendar: cal, locale: zh)
        #expect(spoken.hasPrefix("Morning brief"))
        #expect(spoken.contains("Done"))
        #expect(spoken.contains(WhenText.exact(at, calendar: cal, locale: zh)))
        #expect(spoken.contains("2026年12月5日 6:41")) // i18n-ignore: the exact time in zh-Hans
        #expect(!spoken.contains(WhenText.text(at, now: now, calendar: cal, locale: zh)))
        #expect(InboxHistoryRows.spoken(title: "Morning brief", detail: nil, date: nil) == "Morning brief")
    }

    @Test func tilesSayKindAndOutcome() throws {
        #expect(InboxHistoryRows.look(routine("ok", task: "A")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .positive, status: .done))
        #expect(InboxHistoryRows.look(routine("bad", task: "A", status: "failed")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .danger, status: .failed))
        #expect(InboxHistoryRows.look(routine("skip", task: "A", status: "skipped")).status == .skipped)
        #expect(InboxHistoryRows.look(reminder("flight")) ==
            InboxHistoryLook(icon: Theme.Icon.notification, tone: .info, status: nil))
        let push = try JSONDecoder().decode(PushIntercept.self, from: Data(#"{"at":"2026-12-05T08:00:00Z","level":"P2","reason":"ln_p2_silent","title":"Agent finished"}"#.utf8))
        let held = AssistantNotificationEntry(id: "push", intercept: push, date: nil, title: "Agent finished",
                                              summary: "All green", heldReason: .silent)
        #expect(InboxHistoryRows.look(held) == InboxHistoryLook(icon: Theme.Icon.notification, tone: .quiet, status: .held))
        #expect(InboxHistoryRows.foldKey(held) == nil)
    }

    /// A line's second line after its outcome word: a held push says why it did not ring; a run its summary; a
    /// reminder its summary, else where it came from.
    @Test func whatTheSecondLineSays() throws {
        let push = try JSONDecoder().decode(PushIntercept.self, from: Data(#"{"at":"2026-12-05T08:00:00Z","level":"P2","reason":"ln_p2_silent","title":"Agent finished"}"#.utf8))
        let held = AssistantNotificationEntry(id: "push", intercept: push, date: nil, title: "Agent finished",
                                              summary: "All green", heldReason: .silent)
        #expect(InboxHistoryRows.rest(held, status: .held) == String(localized: AssistantNotificationHeldReason.silent.localizedResource))
        let run = AssistantNotificationEntry(id: "run", date: nil, title: "Mail digest", summary: "8 new", sourceLabel: "Digest",
                                             isRoutine: true)
        #expect(InboxHistoryRows.rest(run, status: .done) == "8 new")
        let bare = AssistantNotificationEntry(id: "bare", date: nil, title: "Flight", sourceLabel: "Travel")
        #expect(InboxHistoryRows.rest(bare, status: nil) == "Travel")
        #expect(InboxHistoryRows.rest(AssistantNotificationEntry(id: "run2", date: nil, title: "Backup", isRoutine: true),
                                      status: .failed) == nil)
    }

    @Test func routineOutcomesRespectPhaseAndNeverMisclassifyUnresolvedAsDone() {
        func phased(_ id: String, status: String? = nil, phase: String? = nil,
                    originMachine: String? = nil, originSession: String? = nil) -> AssistantNotificationEntry {
            let rec = AssistantNotification(id: id, kind: "routine_push", title: "Morning brief",
                                            taskID: "task-morning", taskTitle: "Morning brief",
                                            runStatus: status, runPhase: phase,
                                            originMachineID: originMachine, originSessionID: originSession)
            return AssistantNotificationsLogic.entries(from: [rec])[0]
        }

        // Server omits run_status on unresolved runs: must render neutral, never Done, and never fold.
        let omittedStatus = phased("r_unresolved", status: nil, phase: nil, originMachine: "m1", originSession: "s_orig")
        #expect(InboxHistoryRows.look(omittedStatus) == InboxHistoryLook(icon: Theme.Icon.schedule, tone: .quiet, status: nil))
        #expect(InboxHistoryRows.foldKey(omittedStatus) == nil)
        #expect(omittedStatus.destination == .sourceConversation(machineID: "m1", sessionID: "s_orig"))

        // Explicit phases stay distinct; unknown future phase is treated as unconfirmed (caution), never done.
        #expect(InboxHistoryRows.look(phased("r_acc", status: "ok", phase: "accepted")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .quiet, status: .received))
        #expect(InboxHistoryRows.look(phased("r_run", status: "ok", phase: "running")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .working, status: .running))
        #expect(InboxHistoryRows.look(phased("r_unc", status: "ok", phase: "unconfirmed")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .caution, status: .unconfirmed))
        #expect(InboxHistoryRows.look(phased("r_fut", status: "ok", phase: "queued_remote")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .caution, status: .unconfirmed))
        #expect(InboxHistoryRows.look(phased("r_ok", status: "ok", phase: "succeeded")) ==
            InboxHistoryLook(icon: Theme.Icon.schedule, tone: .positive, status: .done))

        // Unresolved rows must not fold with confirmed runs.
        let items = InboxHistoryRows.items([
            phased("r_a", status: nil, phase: nil),
            phased("r_b", status: "ok", phase: "running"),
            phased("r_c", status: "ok", phase: "succeeded"),
        ])
        #expect(shape(items) == ["r_a", "r_b", "r_c"])
    }
}
