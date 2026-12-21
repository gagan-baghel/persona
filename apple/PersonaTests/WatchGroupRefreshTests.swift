import Foundation
import Testing
@testable import Persona
import PersonaWire

/// #4369: with several hub groups on the watch, one group's failed refresh keeps that group's last cards and agents,
/// and the same card does not buzz again when the group recovers.
struct WatchGroupRefreshTests {
    private func interaction(_ id: String, group: String) -> Interaction {
        var ix = Interaction(id: id, machineID: "m", sessionID: "s", kind: .permission)
        ix.group = group
        return ix
    }

    private func machine(_ id: String, group: String) -> Machine {
        var m = Machine(id: id, name: id, kind: "ssh", online: true)
        m.group = group
        return m
    }

    private func data(group: String, interaction id: String) -> WatchGroupData {
        WatchGroupData(sessions: [], interactions: [interaction(id, group: group)],
                       machines: [machine("m-\(group)", group: group)])
    }

    @Test func failingGroupKeepsItsLastSuccessfulData() {
        let old = ["g1": data(group: "g1", interaction: "a"), "g2": data(group: "g2", interaction: "b")]
        let newer = ["g1": data(group: "g1", interaction: "a2")]
        let out = WatchGroupRefresh.mergeGroups(old: old, new: newer, failures: ["g2"])
        #expect(out.staleFailed == ["g2"])
        // The failed group is not replaced with an empty answer; the group that answered is.
        #expect(out.data["g2"] == old["g2"])
        #expect(out.data["g1"] == newer["g1"])
    }

    @Test func recoveredGroupReplacesOldDataAndLeavesTheBannerList() {
        let old = ["g2": data(group: "g2", interaction: "b")]
        let out = WatchGroupRefresh.mergeGroups(old: old, new: ["g2": data(group: "g2", interaction: "b2")], failures: [])
        #expect(out.staleFailed.isEmpty)
        #expect(out.data["g2"]?.interactions.first?.id == "b2")
    }

    @Test func everyGroupFailingBeforeItsFirstSuccessHasNothingStaleToShow() {
        let out = WatchGroupRefresh.mergeGroups(old: [:], new: [:], failures: ["", "g2"])
        #expect(out.data.isEmpty)
        #expect(out.staleFailed.isEmpty) // the watch shows its whole-page offline state instead
    }

    @Test func groupNotAttemptedThisRoundKeepsItsDataWithoutABanner() {
        let old = ["g1": data(group: "g1", interaction: "a"), "g2": data(group: "g2", interaction: "b")]
        // g2 has no credential this round, so it is neither fetched nor in failures.
        let out = WatchGroupRefresh.mergeGroups(old: old, new: ["g1": data(group: "g1", interaction: "a2")], failures: [])
        #expect(out.data["g2"] == old["g2"])
        #expect(out.staleFailed.isEmpty)
    }

    @Test func cardBuzzesOnceAcrossFailureAndRecovery() {
        let card = interaction("card", group: "g2")
        var remembered: [String] = []

        // First success: the new card buzzes and is remembered.
        let first = WatchGroupRefresh.newHapticUids(seen: Set(remembered), current: [card])
        #expect(first == ["g2|card"])
        remembered = WatchGroupRefresh.rememberSeen(remembered, adding: first)

        // g2 fails: its old card is kept and marked stale, applying it again buzzes for nothing.
        let stored = ["g2": WatchGroupData(sessions: [], interactions: [card], machines: [])]
        let failed = WatchGroupRefresh.mergeGroups(old: stored, new: [:], failures: ["g2"])
        #expect(failed.staleFailed == ["g2"])
        // The coalescing stays outside #expect: its property-access macro treats the whole expression as the
        // optional root and generates a chain on the already non-optional [String].
        let failedCards = failed.data["g2"]?.interactions ?? []
        #expect(WatchGroupRefresh.newHapticUids(seen: Set(remembered), current: failedCards).isEmpty)

        // g2 recovers with the same card: replaced with fresh data, still no buzz.
        let recovered = WatchGroupRefresh.mergeGroups(old: failed.data, new: stored, failures: [])
        #expect(recovered.staleFailed.isEmpty)
        let recoveredCards = recovered.data["g2"]?.interactions ?? []
        #expect(WatchGroupRefresh.newHapticUids(seen: Set(remembered), current: recoveredCards).isEmpty)

        // A genuinely new card buzzes; the one already seen does not.
        let next = interaction("card2", group: "g2")
        #expect(WatchGroupRefresh.newHapticUids(seen: Set(remembered), current: [card, next]) == ["g2|card2"])
    }

    @Test func rememberedUidsDedupAndStayBounded() {
        #expect(WatchGroupRefresh.rememberSeen(["a", "b"], adding: ["b", "c"]) == ["a", "b", "c"])
        // Past the limit the oldest first-seen uids drop, so the persisted record can not grow without end.
        #expect(WatchGroupRefresh.rememberSeen([], adding: (0..<5).map { "u\($0)" }, limit: 3) == ["u2", "u3", "u4"])
    }

    // #6257: what a phone summary carries, and whether it is still news.

    private func session(_ id: String, _ state: String, updated: TimeInterval) throws -> Session {
        let o: [String: Any] = ["machine_id": "watchsummarybox", "session_id": id, "title": id, "cwd": "/code/\(id)",
                                "status": "idle", "state": state, "started_by_persona": false, "assistant": false,
                                "pending_interactions": 0,
                                "updated_at": ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: updated))]
        return try JSON.decoder.decode(Session.self, from: JSONSerialization.data(withJSONObject: o))
    }

    @Test func aSummaryOlderThanWhatTheWatchShowsIsDropped() {
        let shown = Date(timeIntervalSince1970: 1000)
        #expect(WatchGroupRefresh.acceptsSummary(at: shown.addingTimeInterval(-1), lastUpdate: shown) == false)
        #expect(WatchGroupRefresh.acceptsSummary(at: shown, lastUpdate: shown) == false)
        #expect(WatchGroupRefresh.acceptsSummary(at: shown.addingTimeInterval(1), lastUpdate: shown))
    }

    @Test func theFirstSummaryKeepsItsOwnAgeAndAFutureOneStopsAtNow() {
        let now = Date(timeIntervalSince1970: 10_000)
        let old = now.addingTimeInterval(-3600)
        #expect(WatchGroupRefresh.acceptsSummary(at: old, lastUpdate: nil))
        #expect(WatchGroupRefresh.dataDate(ofSummaryAt: old, now: now) == old)
        #expect(WatchGroupRefresh.dataDate(ofSummaryAt: now.addingTimeInterval(5), now: now) == now)
    }

    @Test func busyAgentsOutlastTheSummaryLimit() throws {
        let idle = try (0..<3).map { try session("idle\($0)", "idle", updated: 100 + Double($0)) }
        let busy = [try session("asking", "needs_you", updated: 1), try session("working", "working", updated: 2)]
        #expect(WatchGroupRefresh.summarySessions(idle + busy, limit: 3).map(\.title) == ["idle2", "working", "asking"])
    }

    @Test func busyAgentsPastTheLimitAreAllKept() throws {
        let busy = try (0..<4).map { try session("b\($0)", "working", updated: Double($0)) }
        let idle = try session("idle", "idle", updated: 100)
        #expect(WatchGroupRefresh.summarySessions(busy + [idle], limit: 3).count == 4)
    }

    @Test func aFewAgentsAreAllKeptNewestFirst() throws {
        let all = try [session("a", "idle", updated: 1), session("b", "idle", updated: 3), session("c", "idle", updated: 2)]
        #expect(WatchGroupRefresh.summarySessions(all).map(\.title) == ["b", "c", "a"])
    }

    @MainActor @Test func thePhoneSummaryKeepsAnOldWorkingAgent() throws {
        let model = AppModel()
        model.forgetRestoredForTests() // only the agents below, not what the simulator's pairing saved (#1638)
        model.registry = HubRegistry(hubs: [PairedHub(id: "watchsummarybox",
                                                      config: ServerConfig(url: URL(string: "http://hub.example.com")!, token: "t"))])
        model.buildLinks()
        // AppModel restores paired snapshots; only this fixture belongs in the summary under test.
        model.applySessions(Dictionary(grouping: model.allSessions, by: \.machineRef).mapValues { _ in [Session]() })
        #expect(model.allSessions.isEmpty)
        try (0..<25).forEach { model.adopt(try session("idle\($0)", "idle", updated: 1000 + Double($0))) }
        model.adopt(try session("old", "working", updated: 1))
        let titles = model.watchSummary().sessions.map(\.title)
        #expect(titles.count == 20)
        #expect(titles.contains("old"))
    }

    @Test func aSummaryWithOnlyANewTimestampIsNotSentAgain() {
        let sentAt = Date(timeIntervalSince1970: 10_000)
        let first = WatchSummary(sessions: [], interactions: [], machines: [], at: sentAt)
        var gate = WatchSummaryGate()
        #expect(!gate.shouldSkip(first, now: sentAt))
        gate.sent(first, at: sentAt)
        var repeated = first
        repeated.at = sentAt.addingTimeInterval(2)
        #expect(gate.shouldSkip(repeated, now: repeated.at))
    }

    @Test func aChangedSummaryIsSentAgain() {
        let sentAt = Date(timeIntervalSince1970: 10_000)
        let machine = Machine(id: "m", name: "Computer", kind: "ssh", online: true)
        let first = WatchSummary(sessions: [], interactions: [], machines: [machine], at: sentAt)
        var gate = WatchSummaryGate()
        gate.sent(first, at: sentAt)
        var changed = first
        changed.machines[0].online = false
        changed.at = sentAt.addingTimeInterval(1)
        #expect(!gate.shouldSkip(changed, now: changed.at))
    }

    @Test func aFailedContextUpdateIsNotRememberedAsSent() {
        let sentAt = Date(timeIntervalSince1970: 10_000)
        let first = WatchSummary(sessions: [], interactions: [], machines: [], at: sentAt)
        var gate = WatchSummaryGate()
        gate.sent(first, at: sentAt, succeeded: false)
        var repeated = first
        repeated.at = sentAt.addingTimeInterval(1)
        #expect(!gate.shouldSkip(repeated, now: repeated.at))
    }

    @Test func activationResetSendsAnEqualSummaryAgain() {
        let sentAt = Date(timeIntervalSince1970: 10_000)
        let summary = WatchSummary(sessions: [], interactions: [], machines: [], at: sentAt)
        var gate = WatchSummaryGate()
        gate.sent(summary, at: sentAt)
        #expect(gate.shouldSkip(summary, now: sentAt.addingTimeInterval(1)))
        gate.reset()
        #expect(!gate.shouldSkip(summary, now: sentAt.addingTimeInterval(1)))
    }

    @Test func anUnchangedSummaryGoesAgainBeforeTheWatchFaceIsStale() {
        let sentAt = Date(timeIntervalSince1970: 10_000)
        let summary = WatchSummary(sessions: [], interactions: [], machines: [], at: sentAt)
        var gate = WatchSummaryGate()
        gate.sent(summary, at: sentAt)
        let heartbeat = WatchSummaryGate.unchangedHeartbeat
        #expect(heartbeat == 20 * 60)
        #expect(heartbeat < WatchPetSnapshot.staleAfter)
        #expect(gate.shouldSkip(summary, now: sentAt.addingTimeInterval(heartbeat - 1)))
        #expect(!gate.shouldSkip(summary, now: sentAt.addingTimeInterval(heartbeat)))
    }

    @Test func admissionRejectionClassifiesAppTooOldAndHubTooOldOnly() async throws {
        let appOldError = APIError(status: 409, message: "Client protocol too old", fields: ["code": "app_too_old"])
        let appCompat = try #require(WatchGroupCompat.of(appOldError))
        #expect(appCompat.compat == .appTooOld)
        #expect(appCompat.title == String(localized: "App Update Required"))
        #expect(appCompat.guidance == HubCompat.appTooOld.defaultFailureMessage)

        let hubOldError = APIError(status: 409, message: "Hub protocol too old", fields: ["code": "hub_too_old"])
        let hubCompat = try #require(WatchGroupCompat.of(hubOldError))
        #expect(hubCompat.compat == .hubTooOld)
        #expect(hubCompat.title == String(localized: "Hub Update Required"))
        #expect(hubCompat.guidance == HubCompat.hubTooOld.defaultFailureMessage)
        #expect(appCompat.title != hubCompat.title && appCompat.guidance != hubCompat.guidance)

        // Unrelated HTTP 409 business conflicts, server errors, and network failures are not admission rejections.
        #expect(WatchGroupCompat.of(APIError(status: 409, message: "dialog open", fields: ["code": "dialog_open"])) == nil)
        #expect(WatchGroupCompat.of(APIError(status: 409, message: "conflict")) == nil)
        #expect(WatchGroupCompat.of(APIError(status: 500, message: "internal", fields: ["code": "app_too_old"])) == nil)
        #expect(WatchGroupCompat.of(URLError(.timedOut)) == nil)

        // Verify end-to-end through APIClient (sending watch client metadata headers) against FakeHub.
        for (code, expected) in [("app_too_old", HubCompat.appTooOld), ("hub_too_old", HubCompat.hubTooOld)] {
            let hub = FakeHub()
            hub.on("GET", "/api/v1/sessions") { _ in
                throw APIError(status: 409, message: "Incompatible", fields: ["code": code])
            }
            do {
                _ = try await hub.client.sessions()
                Issue.record("expected HTTP 409 \(code)")
            } catch {
                #expect(WatchGroupCompat.of(error)?.compat == expected)
            }
        }
    }

    @Test func incompatibilityPresentationSeparatesSingleHubAndMultiHubPartialFailures() {
        let appCompat = WatchGroupCompat(compat: .appTooOld, message: nil)
        let hubCompat = WatchGroupCompat(compat: .hubTooOld, message: nil)

        // Single hub: whole-page blocking card, no multi-hub banner list.
        #expect(WatchGroupRefresh.blockingIncompatibility(groups: [""], incompatible: ["": appCompat]) == appCompat)
        #expect(WatchGroupRefresh.incompatibleGroupItems(groups: [""], incompatible: ["": appCompat]).isEmpty)
        #expect(WatchGroupRefresh.allGroupsIncompatible(groups: [""], incompatible: ["": appCompat]))
        #expect(WatchGroupRefresh.blockingIncompatibility(groups: [""], incompatible: ["": hubCompat]) == hubCompat)
        #expect(WatchGroupRefresh.blockingIncompatibility(groups: [""], incompatible: [:]) == nil)

        // Multi-hub partial failure: keep healthy groups running, show per-group banner for the incompatible one.
        let partial = ["home": hubCompat]
        #expect(WatchGroupRefresh.blockingIncompatibility(groups: ["", "home"], incompatible: partial) == nil)
        #expect(!WatchGroupRefresh.allGroupsIncompatible(groups: ["", "home"], incompatible: partial))
        let items = WatchGroupRefresh.incompatibleGroupItems(groups: ["", "home"], incompatible: partial)
        #expect(items == [WatchIncompatibleGroupItem(group: "home", compat: hubCompat)])
        #expect(hubCompat.groupBanner(name: "Home") == String(localized: "“\("Home")” is too old for this app. Update the Persona server to reconnect."))
        #expect(hubCompat.groupBanner(name: "  ") == String(localized: "A hub group is too old for this app. Update the Persona server to reconnect."))
        #expect(appCompat.groupBanner(name: "Office") == String(localized: "“\("Office")” needs a newer Persona app. Update the app to reconnect."))
        #expect(appCompat.groupBanner(name: nil) == String(localized: "A hub group needs a newer Persona app. Update the app to reconnect."))

        // Multi-hub all incompatible: preserve both distinct per-group banners in stable group order.
        let both = ["": appCompat, "home": hubCompat]
        #expect(WatchGroupRefresh.blockingIncompatibility(groups: ["", "home"], incompatible: both) == nil)
        #expect(WatchGroupRefresh.allGroupsIncompatible(groups: ["", "home"], incompatible: both))
        #expect(WatchGroupRefresh.incompatibleGroupItems(groups: ["", "home"], incompatible: both) == [
            WatchIncompatibleGroupItem(group: "", compat: appCompat),
            WatchIncompatibleGroupItem(group: "home", compat: hubCompat),
        ])
    }

    @Test func autoPollingPausesIncompatibleGroupsUntilManualRetryOrConfigReset() {
        let appCompat = WatchGroupCompat(compat: .appTooOld, message: nil)
        let hubCompat = WatchGroupCompat(compat: .hubTooOld, message: nil)

        // Single hub rejected: 8-second auto-poll stops completely; manual retry probes again.
        let singleIncompat = ["": appCompat]
        #expect(WatchGroupRefresh.pollableGroups([""], incompatible: singleIncompat, manual: false).isEmpty)
        #expect(WatchGroupRefresh.pollableGroups([""], incompatible: singleIncompat, manual: true) == [""])

        // Multi-hub partial rejection: healthy group keeps polling, incompatible group is paused.
        let partial = ["home": hubCompat]
        #expect(WatchGroupRefresh.pollableGroups(["", "home"], incompatible: partial, manual: false) == [""])
        #expect(WatchGroupRefresh.pollableGroups(["", "home"], incompatible: partial, manual: true) == ["", "home"])

        // Reconcile after auto-poll where "" succeeded and "home" was skipped: "home" stays paused.
        let afterAuto = WatchGroupRefresh.reconcileIncompatibilities(
            current: partial, activeGroups: ["", "home"], succeeded: [""], detected: [:]
        )
        #expect(afterAuto == partial)

        // Reconcile after manual retry where "home" succeeds: cleared and polling resumes.
        let afterManualRecovery = WatchGroupRefresh.reconcileIncompatibilities(
            current: afterAuto, activeGroups: ["", "home"], succeeded: ["", "home"], detected: [:]
        )
        #expect(afterManualRecovery.isEmpty)
        #expect(WatchGroupRefresh.pollableGroups(["", "home"], incompatible: afterManualRecovery, manual: false) == ["", "home"])

        // Reconcile after config removes a rejected group: dropped cleanly while newly detected rejection is kept.
        let afterConfigChange = WatchGroupRefresh.reconcileIncompatibilities(
            current: ["home": hubCompat, "legacy": appCompat],
            activeGroups: ["", "home"],
            succeeded: [],
            detected: ["": appCompat]
        )
        #expect(afterConfigChange == ["": appCompat, "home": hubCompat])
    }
}
