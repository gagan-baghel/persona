import Foundation
import PersonaWire
import SwiftUI
import Testing
@testable import Persona

@MainActor
@Suite(.serialized)
struct OverviewModelTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_796_463_000) // 2026-12-05 09:30:00 UTC

    private static var utcCalendar: Calendar {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(secondsFromGMT: 0)!
        return cal
    }

    private static let emptyHours = #"{"usage":{"zone":"UTC","hours":[],"machines":[],"total":{}}}"#

    private static func binding(_ host: String, group: String = "", manager: String? = nil) -> OverviewHubBinding {
        OverviewHubBinding(group: group, url: URL(string: "https://\(host).example.invalid")!, manager: manager)
    }

    private static func machine(_ id: String, name: String, online: Bool = true, cores: Int = 8) throws -> Machine {
        let json = """
        {"id":"\(id)","name":"\(name)","kind":"local","online":\(online ? "true" : "false"),"system":{"os":"darwin","distro":"macos","name":"macOS","cores":\(cores),"memory":17179869184}}
        """
        return try JSON.decoder.decode(Machine.self, from: Data(json.utf8))
    }

    @Test func independentTileLoadingIsolatesSingleTileFailureAndUsesTodayFallback() async throws {
        let hub = FakeHub(url: "https://hub-a.example.invalid")
        let box = try Self.machine("mac-1", name: "Studio", online: true, cores: 8)
        let offline = try Self.machine("mac-2", name: "Laptop", online: false, cores: 4)

        let nowUnix = Int64(Self.fixedNow.timeIntervalSince1970)
        // Computers metrics succeed and include a UsageCard (12_000 tokens today), Tokens' number without the hub's hours.
        hub.on("GET", "/api/v1/metrics", json: """
        {"machines":[
          {"machine_id":"mac-1","online":true,"system":{"os":"darwin","distro":"macos","name":"macOS","cores":8,"memory":17179869184},
           "latest":{"t":\(nowUnix),"cpu":45,"mem_used":8589934592,"mem_total":17179869184,"swap_used":0,"swap_total":0,"disk_used":0,"disk_total":0},
           "points":[],
           "usage":{"today":{"in":5000,"out":2000,"cache_write":1000,"cache_read":4000,"req":12},"per_minute":100,"recent":[]}}
        ]}
        """)
        hub.on("GET", "/api/v1/machines/mac-1/metrics", json: """
        {"metrics":{"machine_id":"mac-1","online":true,"points":[
          {"t":\(nowUnix - 3600),"cpu":30},
          {"t":\(nowUnix - 600),"cpu":50}
        ]}}
        """)
        // Usage hours returns 404 (older hub), while usage windows succeeds.
        hub.on("GET", "/api/v1/usage/hours") { _ in throw APIError(status: 404, message: "Not Found") }
        hub.on("GET", "/api/v1/usage/windows", json: """
        {"accounts":[{"id":"acct-1","provider":"claude","name":"Max","stale":false,
          "sampled_at":"2026-12-05T09:25:00Z",
          "windows":[{"label":"5h","window_minutes":300,"used_percent":70,"resets_at":"2026-12-05T11:30:00Z"}]}]}
        """)
        // Knowledge stats succeeds and all 8 lists return valid items (1 recent entry).
        hub.on("GET", KBStats.path, json: """
        {"entries":{"total":20,"projects":5,"docs":10,"meetings":5}}
        """)
        for kind in KBStats.EntryKind.allCases {
            if kind == .docs {
                hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: """
                {"items":[{"modified_at":"2026-12-05T08:00:00Z"},{"modified_at":"2026-11-01T08:00:00Z"}]}
                """)
            } else {
                hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[]}"#)
            }
        }
        // Scheduled tasks returns 500, yet meetings and todos still populate Calendar & Today.
        hub.on("GET", "/api/v1/assistant/tasks") { _ in throw APIError(status: 500, message: "Internal Error") }

        let meeting = TodayBody.Meeting(
            start: Self.fixedNow.addingTimeInterval(15 * 60),
            end: Self.fixedNow.addingTimeInterval(75 * 60),
            title: "Design Sync"
        )
        let deps = OverviewDeps(
            binding: { Self.binding("hub-a") },
            api: { hub.client },
            hubFeatures: { [KBStats.feature] },
            scopedMachines: { [box, offline] },
            cachedTodayMeetings: { _, _ in [meeting] },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        )

        let model = OverviewModel.testing(deps: deps)
        await model.refresh()

        #expect(model.computers.summary.fleet.online == 1)
        #expect(model.computers.summary.fleet.total == 2)
        #expect(model.computers.summary.fleet.exceptions.first?.level == .offline)
        #expect(!model.computers.summary.cpuTrend.isEmpty)

        #expect(model.tokens.summary.today == 12_000, "404 usage/hours falls back to the computer cards' today")
        #expect(model.tokens.summary.aheadPercent == nil)
        #expect(model.tokens.deltaText == nil, "no pace, no comparison")
        #expect(model.tokens.quotaAccountName == "Max")
        #expect(!model.tokens.hasError)

        #expect(model.knowledge.summary.totalEntries == 20)
        #expect(model.knowledge.summary.segments.count == 3)
        #expect(model.knowledge.summary.recent?.newOrChanged == 1)
        #expect(!model.knowledge.statsUnsupported)

        #expect(model.calendarTile.meetingTitle == "Design Sync")
        #expect(!model.calendarTile.isInProgress)
        #expect(model.today.timed.count == 1)
        #expect(model.today.nowIndex == 0)
    }

    @Test func olderHubKBStats404FallsBackCleanlyWhileKeepingListActivity() async throws {
        let hub = FakeHub(url: "https://old-hub.example.invalid")
        hub.on("GET", "/api/v1/metrics") { _ in throw APIError(status: 404, message: "Not Found") }
        hub.on("GET", "/api/v1/usage/hours") { _ in throw APIError(status: 404, message: "Not Found") }
        hub.on("GET", "/api/v1/usage/windows") { _ in throw APIError(status: 404, message: "Not Found") }
        hub.on("GET", "/api/v1/assistant/tasks", json: #"{"tasks":[]}"#)
        // Advertises kb_stats in hello, yet returns 404 on /api/v1/kb/stats -> compatibility fallback.
        hub.on("GET", KBStats.path) { _ in throw APIError(status: 404, message: "Not Found") }
        for kind in KBStats.EntryKind.allCases {
            if kind == .meetings {
                hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: """
                {"items":[{"updated":"2026-12-05T07:00:00Z"}]}
                """)
            } else {
                hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[]}"#)
            }
        }

        let deps = OverviewDeps(
            binding: { Self.binding("old-hub") },
            api: { hub.client },
            hubFeatures: { [KBStats.feature] },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        )

        let model = OverviewModel.testing(deps: deps)
        await model.refresh()

        #expect(KBStats.isUnsupported(statusCode: 404))
        #expect(model.knowledge.statsUnsupported)
        #expect(!model.knowledge.hasError)
        #expect(model.knowledge.summary.totalEntries == nil)
        #expect(model.knowledge.summary.segments.isEmpty)
        #expect(model.knowledge.summary.recent?.newOrChanged == 1)
        #expect(model.knowledge.recentText != nil)
    }

    @Test func hubSwitchCancelsStaleReadsAndPreventsOldResponsesFromOverwritingNewHub() async throws {
        let firstHub = FakeHub(url: "https://hub-first.example.invalid")
        let secondHub = FakeHub(url: "https://hub-second.example.invalid")
        let gate = AsyncGate()

        firstHub.on("GET", "/api/v1/metrics", json: #"{"machines":[]}"#)
        firstHub.on("GET", "/api/v1/usage/hours", json: Self.emptyHours)
        firstHub.on("GET", "/api/v1/usage/windows", json: #"{"accounts":[]}"#)
        firstHub.on("GET", "/api/v1/assistant/tasks", json: #"{"tasks":[]}"#)
        firstHub.onAsync("GET", KBStats.path) { _ in await gate.wait() }
        for kind in KBStats.EntryKind.allCases {
            firstHub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[]}"#)
        }

        secondHub.on("GET", "/api/v1/metrics", json: #"{"machines":[]}"#)
        secondHub.on("GET", "/api/v1/usage/hours", json: Self.emptyHours)
        secondHub.on("GET", "/api/v1/usage/windows", json: #"{"accounts":[]}"#)
        secondHub.on("GET", "/api/v1/assistant/tasks", json: #"{"tasks":[]}"#)
        secondHub.on("GET", KBStats.path, json: #"{"entries":{"total":42,"projects":42}}"#)
        for kind in KBStats.EntryKind.allCases {
            secondHub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[]}"#)
        }

        var activeHub = firstHub
        var activeBinding = Self.binding("hub-first")

        let deps = OverviewDeps(
            binding: { activeBinding },
            api: { activeHub.client },
            hubFeatures: { [KBStats.feature] },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        )

        let model = OverviewModel.testing(deps: deps)
        let firstRefresh = Task { await model.refresh() }
        await gate.arrived()

        // Switch hub before the first hub's KB stats response completes.
        activeHub = secondHub
        activeBinding = Self.binding("hub-second")
        await model.refresh()
        #expect(model.knowledge.summary.totalEntries == 42)

        // First hub answers late with stale total 999; it must be discarded.
        gate.resume(Data(#"{"entries":{"total":999,"projects":999}}"#.utf8))
        await firstRefresh.value
        #expect(model.knowledge.summary.totalEntries == 42)
    }

    @Test func incompleteKBListDropsActivityAndOngoingMeetingWinsOverUpcoming() async throws {
        let hub = FakeHub(url: "https://hub-c.example.invalid")
        hub.on("GET", "/api/v1/metrics", json: #"{"machines":[]}"#)
        hub.on("GET", "/api/v1/usage/hours", json: Self.emptyHours)
        hub.on("GET", "/api/v1/usage/windows", json: #"{"accounts":[]}"#)
        hub.on("GET", "/api/v1/assistant/tasks", json: #"{"tasks":[]}"#)
        hub.on("GET", KBStats.path, json: #"{"entries":{"total":10,"docs":7,"future_kind":2}}"#)
        for kind in KBStats.EntryKind.allCases {
            if kind == .recordings {
                // Missing `items` field makes the complete snapshot unavailable -> recent must be nil.
                hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{}"#)
            } else {
                hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[{"modified_at":"2026-12-05T08:00:00Z"}]}"#)
            }
        }

        let ongoing = TodayBody.Meeting(
            start: Self.fixedNow.addingTimeInterval(-10 * 60),
            end: Self.fixedNow.addingTimeInterval(20 * 60),
            title: "Standup"
        )
        let upcoming = TodayBody.Meeting(
            start: Self.fixedNow.addingTimeInterval(30 * 60),
            end: Self.fixedNow.addingTimeInterval(90 * 60),
            title: "Architecture Review"
        )
        let allDayTodo = TodoItem(id: "todo-allday", title: "Ship PR 2", dueDate: "2026-12-05")
        let waitingTodo = TodoItem(
            id: "todo-wait",
            title: "Approve release",
            ask: TodoAsk(outcome: "decide", askedAt: "2026-12-05T09:00:00Z", question: "Ready to tag?")
        )
        let interaction = try JSON.decoder.decode(
            Interaction.self,
            from: Data(#"{"id":"ix-1","machine_id":"mac-1","session_id":"sess-1","kind":"question","session_title":"Refactor","summary":"Pick API shape"}"#.utf8)
        )
        let delegatingQuestion = try JSON.decoder.decode(
            Interaction.self,
            from: Data(#"{"id":"ix-q-del","machine_id":"mac-1","session_id":"sess-2","kind":"question","delegating":true,"session_title":"Clarify","summary":"Confirm copy"}"#.utf8)
        )
        let supervisorHeldPermission = try JSON.decoder.decode(
            Interaction.self,
            from: Data(#"{"id":"ix-held","machine_id":"mac-1","session_id":"sess-3","kind":"permission","delegating":true,"session_title":"Worker","summary":"Run bash"}"#.utf8)
        )
        let displayMirror = try JSON.decoder.decode(
            Interaction.self,
            from: Data(#"{"id":"ix-mirror","machine_id":"mac-1","session_id":"sess-1","kind":"question","mirror_of":"ix-1","session_title":"Refactor","summary":"Mirror copy"}"#.utf8)
        )

        let deps = OverviewDeps(
            binding: { Self.binding("hub-c") },
            api: { hub.client },
            hubFeatures: { [KBStats.feature] },
            scopedInteractions: { [interaction, delegatingQuestion, supervisorHeldPermission, displayMirror] },
            todos: { [allDayTodo, waitingTodo] },
            cachedTodayMeetings: { _, _ in [upcoming, ongoing] },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        )

        let model = OverviewModel.testing(deps: deps)
        await model.refresh()

        // Stats total & segments (known + unknown + unclassified remainder) still display even when activity is incomplete.
        #expect(model.knowledge.summary.totalEntries == 10)
        #expect(model.knowledge.summary.segments.count == 3)
        #expect(model.knowledge.summary.recent == nil)

        // Ongoing meeting takes precedence over upcoming meeting.
        #expect(model.calendarTile.meetingTitle == "Standup")
        #expect(model.calendarTile.isInProgress)

        // Today timeline splits all-day strip and ordered timed items with nowIndex right after ongoing start.
        #expect(model.today.allDay.map(\.title) == ["Ship PR 2"])
        #expect(model.today.timed.map(\.title) == ["Standup", "Architecture Review"])
        #expect(model.today.nowIndex == 1)

        // Needs You renders owner-waiting items directly, excluding supervisor-held cards and display mirrors.
        #expect(model.needsYou.map(\.id) == ["interaction:ix-1", "interaction:ix-q-del", "todo:todo-wait"])
    }

    @Test func tokensTileShowsThePacesTodayAndComparesItWithAUsualDayByNow() async throws {
        let hub = FakeHub(url: "https://hub-pace.example.invalid")
        let nowUnix = Int64(Self.fixedNow.timeIntervalSince1970)
        hub.on("GET", "/api/v1/metrics", json: """
        {"machines":[{"machine_id":"mac-1","online":true,"points":[],
          "usage":{"today":{"in":5000,"out":0,"cache_write":0,"cache_read":0,"req":1},"per_minute":0,"recent":[]}}]}
        """)
        // Early in the day: a part of today against whole days read -100% (#23635's review); the pace compares like with like.
        hub.on("GET", "/api/v1/usage/hours", json: """
        {"usage":{"zone":"UTC","hours":[{"t":\(nowUnix - 3600),"date":"2026-12-05","hour":8,"in":200000}],"machines":[],"total":{"in":200000},
          "pace":{"today":324328,"usual_by_now":9518201,"usual_day":1899893688,"projected":1890699814,"days":7,"usual_hours":[]}}}
        """)
        hub.on("GET", "/api/v1/usage/windows", json: #"{"accounts":[]}"#)
        hub.on("GET", "/api/v1/assistant/tasks", json: #"{"tasks":[]}"#)

        let model = OverviewModel.testing(deps: OverviewDeps(
            binding: { Self.binding("hub-pace") },
            api: { hub.client },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        ))
        await model.refresh()

        #expect(hub.sent("GET", "/api/v1/usage/hours").first?.query["days"] == "1")
        #expect(hub.sent("GET", "/api/v1/usage/days").isEmpty)
        #expect(model.tokens.summary.today == 324_328, "the number is the pace's today, not the hours' or the cards'")
        #expect(model.tokens.summary.aheadPercent == -97)
        #expect(model.tokens.deltaAhead == -97)
        #expect(model.tokens.deltaText == OverviewModel.paceText(-97))
        #expect(model.tokens.todayText == TokenFormat.count(324_328))
    }

    @Test func openingOverviewNeverWritesAndMeetingsComeOnlyFromTheTodayCardOnThisDevice() async throws {
        let hub = FakeHub(url: "https://hub-read.example.invalid")
        hub.on("GET", "/api/v1/metrics", json: #"{"machines":[]}"#)
        hub.on("GET", "/api/v1/usage/hours", json: Self.emptyHours)
        hub.on("GET", "/api/v1/usage/windows", json: #"{"accounts":[]}"#)
        hub.on("GET", "/api/v1/assistant/tasks", json: #"{"tasks":[]}"#)
        hub.on("GET", KBStats.path, json: #"{"entries":{"total":1,"docs":1}}"#)
        for kind in KBStats.EntryKind.allCases {
            hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[]}"#)
        }
        // A hub would make the day's Today card in the main chat on this call: Overview must never reach it.
        hub.on("POST", "/api/v1/assistant/conversations/main-1/today") { _ in
            Issue.record("Overview asked the hub for the Today card")
            return Data(#"{"item":{"id":"t","kind":"today","ref":"2026-12-05"}}"#.utf8)
        }

        var held: [TodayBody.Meeting] = []
        let model = OverviewModel.testing(deps: OverviewDeps(
            binding: { Self.binding("hub-read") },
            api: { hub.client },
            hubFeatures: { [KBStats.feature] },
            cachedTodayMeetings: { _, _ in held },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        ))
        await model.refresh()
        await model.refresh(force: true) // pull to refresh

        #expect(!hub.requests.isEmpty)
        #expect(hub.requests.allSatisfy { $0.method == "GET" }, "opening or refreshing Overview only reads")
        #expect(model.calendarTile.meetingTitle == nil, "no Today card on the device, no meetings")
        #expect(model.calendarTile.isLoaded)

        // The main chat loads the day's card later: the next projection shows its meeting without asking the hub.
        held = [TodayBody.Meeting(start: Self.fixedNow.addingTimeInterval(20 * 60), end: Self.fixedNow.addingTimeInterval(80 * 60), title: "Design Sync")]
        await model.tick()
        #expect(model.calendarTile.meetingTitle == "Design Sync")
        #expect(hub.requests.allSatisfy { $0.method == "GET" })
    }

    @Test func navigationRoutingDispatchesDestinationsAndSidebarRootsCorrectly() throws {
        var recorded: [OverviewDestination] = []
        let deps = OverviewDeps(
            binding: { nil },
            api: { nil },
            navigate: { recorded.append($0) }
        )
        let model = OverviewModel.testing(deps: deps)
        let machineRef = MachineRef(group: "", id: "mac-1")
        let sessionKey = SessionKey(machineID: "mac-1", sessionID: "sess-1")

        model.open(.computers)
        model.open(.machine(machineRef))
        model.open(.tokens)
        model.open(.knowledge)
        model.open(.calendar)
        model.open(.todo("todo-1"))
        model.open(.routine)
        model.open(.agent(sessionKey))

        #expect(recorded == [
            .computers,
            .machine(machineRef),
            .tokens,
            .knowledge,
            .calendar,
            .todo("todo-1"),
            .routine,
            .agent(sessionKey),
        ])

        var path = NavigationPath()
        let binding = Binding(get: { path }, set: { path = $0 })
        OverviewNavigation.perform(.computers, path: binding)
        OverviewNavigation.perform(.tokens, path: binding)
        OverviewNavigation.perform(.machine(machineRef), path: binding)
        OverviewNavigation.perform(.todo("todo-1"), path: binding)
        #expect(path.count == 4)

        // Sidebar root & place identity for Overview.
        #expect(ShellPage.overview.isSidebarPlace)
        #expect(SidebarPageRoot.of(.overview) == .page(ShellRoute.overview))
        #expect(SidebarPageRoot.page(ShellRoute.overview).place == .overview)
    }

    @Test func todayTimelineShowsHonestScheduledRunPhasesAndDirectChatNavigation() async throws {
        let hub = FakeHub(url: "https://hub-sched.example.invalid")
        hub.on("GET", "/api/v1/metrics", json: #"{"machines":[]}"#)
        hub.on("GET", "/api/v1/usage/hours", json: Self.emptyHours)
        hub.on("GET", "/api/v1/usage/windows", json: #"{"accounts":[]}"#)
        hub.on("GET", KBStats.path) { _ in throw APIError(status: 404, message: "Not Found") }
        for kind in KBStats.EntryKind.allCases {
            hub.on("GET", "/api/v1/kb/\(kind.rawValue)", json: #"{"items":[]}"#)
        }
        hub.on("GET", "/api/v1/assistant/tasks", json: #"""
        {"tasks":[
          {"id":"t_ok","title":"Morning brief","prompt":"p","repeat":"daily","time":"08:00","weekdays":[],"enabled":true,
           "last_run":"2026-12-05T08:00:00Z","last_status":"ok","last_phase":"succeeded","last_phase_at":"2026-12-05T08:00:02Z"},
          {"id":"t_run","title":"PR patrol","prompt":"p","repeat":"interval","every_minutes":30,"enabled":true,
           "last_run":"2026-12-04T08:00:00Z","last_status":"ok","last_phase":"running","last_phase_at":"2026-12-05T09:10:00Z",
           "last_session_id":"s_run","run_machine_id":"mac-1","run_session_id":"s_run"},
          {"id":"t_unc","title":"Deploy check","prompt":"p","repeat":"daily","time":"09:15","weekdays":[],"enabled":true,
           "machine_id":"mac-orig","session_id":"s_orig",
           "last_run":"2026-12-05T09:15:00Z","last_status":"failed","last_phase":"unconfirmed","last_phase_at":"2026-12-05T09:15:01Z"},
          {"id":"t_leg","title":"Legacy job","prompt":"p","repeat":"daily","time":"07:00","weekdays":[],"enabled":true,
           "last_run":"2026-12-05T07:00:00Z","last_status":"ok"}
        ]}
        """#)
        hub.on("GET", "/api/v1/assistant/runs", json: #"""
        {"runs":[
          {"id":"r_ok","kind":"routine","ref_id":"t_ok","title":"Morning brief","due":"2026-12-05T08:00:00Z","at":"2026-12-05T08:00:02Z","status":"ok","phase":"succeeded","machine_id":"mac-1","session_id":"s_ok"}
         ],
         "run_states":[
          {"id":"r_run","kind":"routine","ref_id":"t_run","title":"PR patrol","due":"2026-12-05T09:10:00Z","at":"2026-12-05T09:10:00Z","status":"ok","phase":"running","machine_id":"mac-1","session_id":"s_run"},
          {"id":"r_unc","kind":"routine","ref_id":"t_unc","title":"Deploy check","due":"2026-12-05T09:15:00Z","at":"2026-12-05T09:15:01Z","status":"failed","delivery_unknown":true,"origin_machine_id":"mac-orig","origin_session_id":"s_orig"},
          {"id":"r_fut","kind":"followup","ref_id":"fu_1","title":"Future phase","due":"2026-12-05T09:20:00Z","at":"2026-12-05T09:20:00Z","status":"ok","phase":"verifying_remote","machine_id":"mac-1","session_id":"s_fut"},
          {"id":"r_ok","kind":"routine","ref_id":"t_ok","title":"Morning brief","due":"2026-12-05T08:00:00Z","at":"2026-12-05T08:00:02Z","status":"ok","phase":"succeeded","machine_id":"mac-1","session_id":"s_ok"}
         ]}
        """#)

        let model = OverviewModel.testing(deps: OverviewDeps(
            binding: { Self.binding("hub-sched") },
            api: { hub.client },
            assistantMachineID: { "mac-1" },
            now: { Self.fixedNow },
            calendar: { Self.utcCalendar }
        ))
        await model.refresh()

        let rowsByTitle = Dictionary(uniqueKeysWithValues: model.today.timed.map { ($0.title, $0) })
        let okRow = try #require(rowsByTitle["Morning brief"])
        #expect(okRow.statusTone == .positive)
        #expect(okRow.symbol == Theme.Icon.successFilled)
        #expect(okRow.destination == .routine)

        let legacyRow = try #require(rowsByTitle["Legacy job"])
        #expect(legacyRow.statusTone == .neutral)
        #expect(legacyRow.symbol != Theme.Icon.successFilled, "legacy ok without phase must not earn green checkmark")

        let runRow = try #require(rowsByTitle["PR patrol"])
        #expect(runRow.statusTone == .working)
        #expect(runRow.isOngoing)
        #expect(runRow.destination == .assistantChat(SessionKey(machineID: "mac-1", sessionID: "s_run")))

        let uncRow = try #require(rowsByTitle["Deploy check"])
        #expect(uncRow.statusTone == .caution)
        #expect(uncRow.symbol == Theme.Icon.infoFilled)
        #expect(uncRow.destination == .assistantChat(SessionKey(machineID: "mac-orig", sessionID: "s_orig")))

        let futRow = try #require(rowsByTitle["Future phase"])
        #expect(futRow.statusTone == .caution)
        #expect(futRow.symbol != Theme.Icon.successFilled)
        #expect(futRow.destination == .assistantChat(SessionKey(machineID: "mac-1", sessionID: "s_fut")))
    }

    private final class AsyncGate {
        private var continuation: CheckedContinuation<Data, Never>?
        private var arrival: CheckedContinuation<Void, Never>?

        func wait() async -> Data {
            await withCheckedContinuation { cont in
                continuation = cont
                arrival?.resume()
                arrival = nil
            }
        }

        func arrived() async {
            if continuation == nil {
                await withCheckedContinuation { arrival = $0 }
            }
        }

        func resume(_ data: Data) {
            continuation?.resume(returning: data)
            continuation = nil
        }
    }
}
