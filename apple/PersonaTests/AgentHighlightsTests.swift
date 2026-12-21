import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Contract fixture replay and behavioral unit tests for Agents Highlights (#18803, #18885).
/// The Apple test scheme runs in `zh-Hans`.
@MainActor
struct AgentHighlightsTests {
    private static let repo = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()

    private struct RankingFixture: Decodable {
        var version: Int
        var cases: [Case]

        struct Case: Decodable {
            var name: String
            var description: String
            var input: Input
            var expected: AgentsHighlights
        }

        struct Input: Decodable {
            var now: Date
        }
    }

    private static func loadRankingFixture() throws -> RankingFixture {
        let url = repo.appending(path: "spec/fixtures/agent-highlights/ranking.json")
        let data = try Data(contentsOf: url)
        return try JSON.decoder.decode(RankingFixture.self, from: data)
    }

    private static func samplePayloadJSON(firstID: String = "s-pin", secondID: String = "s-unread",
                                          firstReason: String = "pinned") -> String {
        #"""
        {
          "mode": "rules",
          "fallback_reason": "",
          "generated_at": "2026-11-30T12:00:00Z",
          "groups": [
            {
              "id": "needs_you",
              "kind": "needs_you",
              "title": "",
              "default_folded": false,
              "items": [
                {
                  "machine_id": "m1",
                  "session_id": "s-card",
                  "score": 1000,
                  "reason_code": "needs_you",
                  "reason_arg": "",
                  "pinned": false,
                  "summary": {
                    "machine_id": "m1",
                    "session_id": "s-card",
                    "started_by_persona": false,
                    "assistant": false,
                    "title": "Release Pipeline",
                    "cwd": "/workspace/app",
                    "status": "blocked",
                    "state": "needs_you",
                    "updated_at": "2026-11-30T11:54:00Z",
                    "pending_interactions": 1,
                    "view": { "phase": "needs_you", "counted": true, "rank": 0 }
                  }
                }
              ]
            },
            {
              "id": "focused",
              "kind": "focused",
              "title": "",
              "default_folded": false,
              "items": [
                {
                  "machine_id": "m1",
                  "session_id": "\#(firstID)",
                  "score": 57.5,
                  "reason_code": "\#(firstReason)",
                  "reason_arg": "",
                  "pinned": true,
                  "summary": {
                    "machine_id": "m1",
                    "session_id": "\#(firstID)",
                    "started_by_persona": false,
                    "assistant": false,
                    "title": "Core Notes",
                    "cwd": "/workspace/docs",
                    "status": "idle",
                    "state": "idle",
                    "updated_at": "2026-11-30T11:00:00Z",
                    "pending_interactions": 0,
                    "view": { "phase": "idle", "rank": 8 }
                  }
                },
                {
                  "machine_id": "m2",
                  "session_id": "\#(secondID)",
                  "score": 43.4,
                  "reason_code": "unread",
                  "reason_arg": "",
                  "pinned": false,
                  "summary": {
                    "machine_id": "m2",
                    "session_id": "\#(secondID)",
                    "started_by_persona": false,
                    "assistant": false,
                    "title": "Benchmark Sweep",
                    "cwd": "/workspace/bench",
                    "status": "done",
                    "state": "unread",
                    "updated_at": "2026-11-30T11:55:00Z",
                    "pending_interactions": 0,
                    "view": { "phase": "done", "rank": 5 }
                  }
                }
              ]
            }
          ]
        }
        """#
    }

    // MARK: - Shared Contract Fixture (`spec/fixtures/agent-highlights/ranking.json`)

    @Test func replaysSharedRankingContractFixture() throws {
        let fixture = try Self.loadRankingFixture()
        #expect(fixture.version == 1)
        #expect(fixture.cases.count >= 3)

        let byName = Dictionary(uniqueKeysWithValues: fixture.cases.map { ($0.name, $0) })

        // 1. empty_and_excluded_pool
        let emptyCase = try #require(byName["empty_and_excluded_pool"])
        #expect(emptyCase.expected.mode == .rules)
        #expect(emptyCase.expected.fallbackReason.isEmpty)
        #expect(emptyCase.expected.groups.isEmpty)

        // 2. three_tiers_full_mix
        let mixCase = try #require(byName["three_tiers_full_mix"])
        let now = mixCase.input.now
        let groups = mixCase.expected.groups
        #expect(groups.map(\.kind) == [.needsYou, .focused, .recentQuiet])
        #expect(groups.map(\.defaultFolded) == [false, false, true])

        let needsGroup = groups[0]
        #expect(AgentsHighlights.groupTitle(needsGroup) == StateName.needsYou.text)
        #expect(needsGroup.items.map(\.sessionID) == ["s-card", "s-err"])
        // Authoritative header count counts view.counted == true (s-card), not uncounted error row (s-err).
        #expect(AgentsHighlights.headerCount(for: needsGroup, live: { _ in nil }) == 1)
        #expect(AgentsHighlights.isFolded(needsGroup, overrides: ["needs_you": true], searching: false) == false)

        let focusedGroup = groups[1]
        #expect(AgentsHighlights.groupTitle(focusedGroup) == "正在关注")
        #expect(focusedGroup.items.map(\.sessionID) == ["s-pin", "s-unread", "s-work-dir", "s-todo", "s-dir"])
        #expect(focusedGroup.items.map(\.reasonCode) == [.pinned, .unread, .working, .todo, .direction])
        #expect(focusedGroup.items[0].pinned == true)
        #expect(AgentsHighlights.formatReason(focusedGroup.items[0], now: now) == "已置顶")
        #expect(AgentsHighlights.formatReason(focusedGroup.items[1], now: now) == "有未读回复")
        #expect(AgentsHighlights.formatReason(focusedGroup.items[2], now: now) == StateName.working.text)
        #expect(AgentsHighlights.formatReason(focusedGroup.items[3], now: now) == "待办 · Audit API metrics")
        #expect(AgentsHighlights.formatReason(focusedGroup.items[4], now: now) == "方向 · Core Reliability")
        #expect(AgentsHighlights.headerCount(for: focusedGroup, live: { _ in nil }) == 5)

        let quietGroup = groups[2]
        #expect(AgentsHighlights.groupTitle(quietGroup) == "最近看过")
        #expect(quietGroup.items.map(\.sessionID) == ["s-quiet-old"])
        #expect(AgentsHighlights.isFolded(quietGroup, overrides: [:], searching: false) == true)
        #expect(AgentsHighlights.isFolded(quietGroup, overrides: ["recent_quiet": false], searching: false) == false)
        #expect(AgentsHighlights.isFolded(quietGroup, overrides: [:], searching: true) == false)
        #expect(AgentsHighlights.formatReason(quietGroup.items[0], now: now) == "上次打开 · 1 天前")

        // 3. cold_start_unfolds_recent_quiet
        let coldCase = try #require(byName["cold_start_unfolds_recent_quiet"])
        #expect(coldCase.expected.groups.map(\.kind) == [.recentQuiet])
        let coldGroup = coldCase.expected.groups[0]
        #expect(coldGroup.defaultFolded == false)
        #expect(AgentsHighlights.isFolded(coldGroup, overrides: [:], searching: false) == false)
        #expect(coldGroup.items.count == 1)
        #expect(coldGroup.items[0].lastOpenedAt == nil)
        #expect(AgentsHighlights.formatReason(coldGroup.items[0], now: coldCase.input.now) == "最近看过")
        let resolvedCold = AgentsHighlights.resolveSession(for: coldGroup.items[0], live: { _ in nil })
        #expect(resolvedCold.title == "Legacy Notes")
        #expect(resolvedCold.machineID == "m1" && resolvedCold.sessionID == "s-cold")
    }

    // MARK: - Forward Compatibility & Projection Helpers

    @Test func decodesUnknownFutureWireValuesGracefully() throws {
        let json = #"""
        {
          "mode": "ai_v2",
          "fallback_reason": "timeout",
          "generated_at": "2026-11-30T12:00:00Z",
          "groups": [
            {
              "id": "cluster-1",
              "kind": "topic_cluster",
              "title": "Release readiness",
              "default_folded": false,
              "items": [
                {
                  "machine_id": "m1",
                  "session_id": "s-future",
                  "score": 12,
                  "reason_code": "future_signal",
                  "reason_arg": "Custom note",
                  "pinned": false
                }
              ]
            }
          ]
        }
        """#
        let decoded = try JSON.decoder.decode(AgentsHighlights.self, from: Data(json.utf8))
        #expect(decoded.mode == .unknown("ai_v2"))
        #expect(decoded.groups.count == 1)
        #expect(decoded.groups[0].kind == .unknown("topic_cluster"))
        #expect(AgentsHighlights.groupTitle(decoded.groups[0]) == "Release readiness")
        #expect(decoded.groups[0].items[0].reasonCode == .unknown("future_signal"))
        #expect(AgentsHighlights.formatReason(decoded.groups[0].items[0], now: Date()) == "Custom note")
        let placeholder = AgentsHighlights.resolveSession(for: decoded.groups[0].items[0], hubGroup: "hub-a", live: { _ in nil })
        #expect(placeholder.title == "s-future" && placeholder.hubGroup == "hub-a")
    }

    @Test func capsFocusedTierAtTenAndExpandsOnDemand() {
        let items = (1...14).map { idx in
            AgentsHighlights.Item(machineID: "m1", sessionID: "s-\(idx)", score: Double(100 - idx), reasonCode: .working)
        }
        let focused = AgentsHighlights.Group(id: "focused", kind: .focused, defaultFolded: false, items: items)
        let capped = AgentsHighlights.visibleItems(in: focused, expandedFocused: false, searching: false)
        #expect(capped.items.count == AgentsHighlights.focusedPreviewLimit)
        #expect(capped.hiddenCount == 4)

        let expanded = AgentsHighlights.visibleItems(in: focused, expandedFocused: true, searching: false)
        #expect(expanded.items.count == 14 && expanded.hiddenCount == 0)

        let searching = AgentsHighlights.visibleItems(in: focused, expandedFocused: false, searching: true)
        #expect(searching.items.count == 14 && searching.hiddenCount == 0)

        let needs = AgentsHighlights.Group(id: "needs_you", kind: .needsYou, defaultFolded: false, items: items)
        let uncapped = AgentsHighlights.visibleItems(in: needs, expandedFocused: false, searching: false)
        #expect(uncapped.items.count == 14 && uncapped.hiddenCount == 0)
    }

    @Test func locksOrderInPlaceAndFiltersBySearchQuery() throws {
        let fixture = try Self.loadRankingFixture()
        let mix = try #require(fixture.cases.first { $0.name == "three_tiers_full_mix" })
        let displayed = mix.expected.groups

        // Swap the first two focused items and change a score/reason in incoming payload.
        var incoming = displayed
        var focusedItems = incoming[1].items
        focusedItems.swapAt(0, 1)
        focusedItems[1].reasonArg = "Updated"
        incoming[1].items = focusedItems

        let locked = AgentsHighlights.lockGroupsOrder(displayed: displayed, incoming: incoming)
        #expect(locked[1].items.map(\.sessionID) == displayed[1].items.map(\.sessionID), "row order stays frozen while held")
        #expect(locked[1].items[0].reasonArg == "Updated", "metadata still updates in place")

        // Search filters across titles, cwd, reason_arg, and machine_id.
        let byReason = AgentsHighlights.filterGroups(displayed, query: "audit metrics", live: { _ in nil })
        #expect(byReason.count == 1 && byReason[0].items.map(\.sessionID) == ["s-todo"])

        let byMachine = AgentsHighlights.filterGroups(displayed, query: "m2 benchmark", live: { _ in nil })
        #expect(byMachine.count == 1 && byMachine[0].items.map(\.sessionID) == ["s-unread"])
    }

    // MARK: - Tab Visibility Policy (Default Off, No Auto-Switch, Remembered Choice, 404 Fallback)

    @Test func tabVisibilityDefaultsOffNeverAutoSwitchesAndFallsBackWhenUnsupported() {
        // Switch off: never shown even if a stale selection flag exists.
        #expect(!AgentHighlightsTab.isShowing(enabled: false, unsupported: false, selected: false))
        #expect(!AgentHighlightsTab.isShowing(enabled: false, unsupported: false, selected: true))
        // Switch enabled: does NOT auto-switch until the user manually picks Highlights.
        #expect(!AgentHighlightsTab.isShowing(enabled: true, unsupported: false, selected: false))
        // User manually picked Highlights: shown and remembered.
        #expect(AgentHighlightsTab.isShowing(enabled: true, unsupported: false, selected: true))
        // Older hub returned 404: immediately falls back to standard Agents view.
        #expect(!AgentHighlightsTab.isShowing(enabled: true, unsupported: true, selected: true))
        // Agent console mode keeps its dedicated view.
        #expect(!AgentHighlightsTab.isShowing(enabled: true, unsupported: false, selected: true, agentConsole: true))
    }

    // MARK: - Store Fetch, Throttle, Hold, and 404 Fallback

    @Test func storeFetchesThrottlesHoldsOrderAndFallsBackOnPlain404() async throws {
        var now = Date(timeIntervalSince1970: 1_700_000_000)
        let hub = FakeHub()
        var version = 0
        hub.on("GET", "/api/v1/agents/highlights") { _ in
            version += 1
            let body = version == 1
                ? Self.samplePayloadJSON(firstID: "s-pin", secondID: "s-unread")
                : Self.samplePayloadJSON(firstID: "s-unread", secondID: "s-pin")
            return Data(body.utf8)
        }
        let store = AgentHighlightsStore(deps: .init(api: { hub.client.manager("assistant") }, now: { now }, throttleInterval: 5))
        store.configure(group: "hub-a", manager: "assistant")
        await store.refresh(force: true)

        #expect(hub.sent("GET", "/api/v1/agents/highlights").count == 1)
        #expect(hub.sent("GET", "/api/v1/agents/highlights").first?.headers[APIClient.managerHeader] == "assistant")
        #expect(!store.isUnsupported && store.error == nil)
        #expect(store.displayedGroups.count == 2)
        #expect(store.displayedGroups[1].items.map(\.sessionID) == ["s-pin", "s-unread"])

        // Within 5s throttle window, non-forced refresh skips the network.
        now = now.addingTimeInterval(2)
        await store.refresh(force: false)
        #expect(hub.sent("GET", "/api/v1/agents/highlights").count == 1)

        // Past throttle window while held: fetches latest data, keeps displayed order locked until released.
        store.setHeld(true)
        now = now.addingTimeInterval(10)
        await store.refresh(force: false)
        #expect(hub.sent("GET", "/api/v1/agents/highlights").count == 2)
        #expect(store.data?.groups[1].items.map(\.sessionID) == ["s-unread", "s-pin"])
        #expect(store.displayedGroups[1].items.map(\.sessionID) == ["s-pin", "s-unread"], "order stays locked while held")

        store.setHeld(false)
        #expect(store.displayedGroups[1].items.map(\.sessionID) == ["s-unread", "s-pin"], "order unlocks when idle")

        // Older hub returns plain 404 (no error code): marks unsupported and clears data cleanly.
        let oldHub = FakeHub()
        oldHub.on("GET", "/api/v1/agents/highlights") { _ in
            throw APIError(status: 404, message: "404 page not found")
        }
        let fallbackStore = AgentHighlightsStore(deps: .init(api: { oldHub.client }, now: { now }, throttleInterval: 5))
        fallbackStore.configure(group: "old-hub", manager: nil)
        await fallbackStore.refresh(force: true)
        #expect(fallbackStore.isUnsupported == true)
        #expect(fallbackStore.data == nil && fallbackStore.displayedGroups.isEmpty && fallbackStore.error == nil)

        // Coded 404 (`no_manager`) is a manager lookup failure, not an unsupported hub.
        #expect(AgentsHighlights.isUnsupported(APIError(status: 404, message: "404 page not found")))
        #expect(!AgentsHighlights.isUnsupported(APIError(status: 404, message: "unknown manager", fields: ["code": "no_manager"])))

        // Reconnect with resetUnsupported probes again.
        oldHub.on("GET", "/api/v1/agents/highlights", json: Self.samplePayloadJSON())
        fallbackStore.configure(group: "old-hub", manager: nil, resetUnsupported: true)
        #expect(!fallbackStore.isUnsupported)
        await fallbackStore.refresh(force: true)
        #expect(!fallbackStore.isUnsupported && fallbackStore.displayedGroups.count == 2)
    }

    // MARK: - LiveConnection & AppModel `assistant_settings` Sync

    @Test func displayProjectionDoesNotChangeTheEffectiveHighlightsValue() throws {
        let savedSelection = UserDefaults.standard.object(forKey: AgentHighlightsTab.storedSelectionKey)
        defer { UserDefaults.standard.set(savedSelection, forKey: AgentHighlightsTab.storedSelectionKey) }
        UserDefaults.standard.removeObject(forKey: AgentHighlightsTab.storedSelectionKey)

        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "highlights-display-" + UUID().uuidString))
        let onAdvanced = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(#"""
        {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":true,"feature_channel":"stable","features":[{"id":"agents_highlights","stage":"beta","effective":true,"source":"override","cost":"none","display_placement":"advanced","settings_target":"agents.highlights"}]}
        """#.utf8))
        #expect(onAdvanced.featureDecision("agents_highlights")?.effective == true)
        #expect(onAdvanced.featureDecision("agents_highlights")?.source == "override")
        #expect(onAdvanced.placement(for: .agentsHighlights) == .advanced(.agentsHighlights))
        model.assistantSettingsSaved(onAdvanced)
        #expect(model.agentsHighlightsEnabled)

        let offLabs = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(#"""
        {"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":false,"feature_channel":"stable","features":[{"id":"agents_highlights","stage":"beta","effective":false,"source":"override","cost":"none","display_placement":"labs","settings_target":"agents.highlights"}]}
        """#.utf8))
        model.assistantSettingsSaved(offLabs)
        #expect(!model.agentsHighlightsEnabled)

        let oldHub = try JSON.decoder.decode(APIClient.AssistantState.self, from: Data(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":true}"#.utf8))
        #expect(oldHub.featureDecision("agents_highlights") == nil)
        #expect(oldHub.placement(for: .agentsHighlights) == .labs)
        model.assistantSettingsSaved(oldHub)
        #expect(model.agentsHighlightsEnabled)
    }

    @Test func decodesAssistantSettingsEventAndTracksAgentsHighlightsSwitch() throws {
        let savedSelection = UserDefaults.standard.object(forKey: AgentHighlightsTab.storedSelectionKey)
        defer { UserDefaults.standard.set(savedSelection, forKey: AgentHighlightsTab.storedSelectionKey) }
        UserDefaults.standard.removeObject(forKey: AgentHighlightsTab.storedSelectionKey)

        let raw = Data(#"{"type":"assistant_settings","manager":"assistant"}"#.utf8)
        let event = try #require(ServerEvent.decode(raw))
        if case .assistantSettings(let manager) = event {
            #expect(manager == "assistant")
        } else {
            Issue.record("expected .assistantSettings, got \(event)")
        }
        if case .assistantSettings(let manager) = event.stamped("hub-a") {
            #expect(manager == "assistant")
        } else {
            Issue.record("stamped(.assistantSettings) must preserve manager")
        }

        // Scope matching for built-in default vs named assistants.
        #expect(AppModel.assistantSettingsConcerns(eventManager: "assistant", shownManager: nil, defaultManager: "assistant", loadedManager: "assistant"))
        #expect(!AppModel.assistantSettingsConcerns(eventManager: "work", shownManager: nil, defaultManager: "assistant", loadedManager: "assistant"))
        #expect(AppModel.assistantSettingsConcerns(eventManager: "work", shownManager: "work", defaultManager: "assistant", loadedManager: "work"))
        #expect(AppModel.assistantSettingsConcerns(eventManager: nil, shownManager: nil, defaultManager: "assistant", loadedManager: "assistant"))

        // AppModel defaults agentsHighlightsEnabled to false and clears stored selection when explicitly turned off.
        let model = AppModel(stateFolder: FileManager.default.temporaryDirectory.appending(path: "highlights-app-" + UUID().uuidString))
        #expect(model.agentsHighlightsEnabled == false)

        let onState = try JSON.decoder.decode(
            APIClient.AssistantState.self,
            from: Data(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":true}"#.utf8)
        )
        let offState = try JSON.decoder.decode(
            APIClient.AssistantState.self,
            from: Data(#"{"machine_id":"box","launcher":"claude","cwd":"/a","conversations":[],"manager":"assistant","agents_highlights":false}"#.utf8)
        )

        model.assistantSettingsSaved(onState)
        #expect(model.agentsHighlightsEnabled == true)
        #expect(UserDefaults.standard.bool(forKey: AgentHighlightsTab.storedSelectionKey) == false, "enabling never auto-selects Highlights")

        UserDefaults.standard.set(true, forKey: AgentHighlightsTab.storedSelectionKey)
        model.assistantSettingsSaved(offState)
        #expect(model.agentsHighlightsEnabled == false)
        #expect(UserDefaults.standard.bool(forKey: AgentHighlightsTab.storedSelectionKey) == false, "disabling resets stored Highlights selection")
    }
}
