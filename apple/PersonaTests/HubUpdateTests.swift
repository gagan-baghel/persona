import Foundation
import Testing
@testable import Persona
import PersonaWire

/// Settings › hub and the line over the Agents list (docs/operations/hub-update.md「In the App」), against a FakeHub.
@MainActor
struct HubUpdateTests {
    static let available = #"{"version":"v1-202611021500","build":202611021500,"channel":"release","can_update":true,"#
        + #""latest":{"version":"v2-202611021700","build":202611021700,"released":"2026-11-02T09:00:00Z","notes":"更快的推送","newer":true,"bad":false},"#
        + #""state":"available","busy":[],"auto":false,"auto_notice":false,"last_check":"2026-11-02T09:05:00.123456789Z","confirmed":true}"#
    static let waiting = #"{"version":"v1","build":202611021500,"channel":"release","can_update":true,"#
        + #""latest":{"version":"v2","build":202611021700,"newer":true,"bad":false},"state":"waiting_idle","#
        + #""busy":[{"machine_id":"box","machine":"Box","session_id":"s1","title":"migrate the db"}],"auto":true,"auto_notice":false,"confirmed":true}"#
    private static let webDevIdle = #"{"source":"web-dev","can_update":true,"supports_preview":true,"state":"idle"}"#
    private static let webDevBuilding = #"{"source":"web-dev","can_update":true,"state":"building","can_cancel":true}"#
    private static let cancelledRecord = #"{"from_version":"web-dev-1","to_version":"web-dev-2","to_build":2,"result":"cancelled","auto":false,"source":"web-dev","commit":"abcdef012345"}"#

    private func model(_ hub: FakeHub, report: @escaping (Error) -> Void = { _ in },
                       published: @escaping (HubUpdateStatus) -> Void = { _ in }) -> HubUpdateModel {
        HubUpdateModel(deps: HubUpdateDeps(api: { hub.client }, report: report, publish: published))
    }

    private func status(_ json: String) throws -> HubUpdateStatus {
        try JSON.decoder.decode(HubUpdateStatus.self, from: Data(json.utf8))
    }

    private func body<T: Equatable>(_ request: LocalRequest, as: T.Type) throws -> T {
        let data = try #require(request.body)
        return try #require(JSONSerialization.jsonObject(with: data) as? T)
    }

    private struct HeldReply {
        private let requested = AsyncStream<Void>.makeStream()
        private let response = AsyncStream<Void>.makeStream()

        func waitForRequest() async { for await _ in requested.stream { break } }
        func hold() async {
            requested.continuation.yield(())
            for await _ in response.stream { break }
        }
        func release() { response.continuation.finish() }
    }

    @Test func readsBackgroundCheckAndKeepsTheCandidateBlock() async throws {
        let hub = FakeHub()
        let id = String(repeating: "a", count: 32)
        let pending = #"{"check_id":"\#(id)","check_stage":"downloading","candidate_version":"v2"}"#
        let block = #"{"state":"available","can_update":false,"why_not":"Update requires attention","error":"Update requires attention","upgrade":{"epoch":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","revision":3,"risk":"hard_block"}}"#
        let path = "/api/v1/hub/update/check"
        hub.on("POST", path, json: pending)
        hub.on("GET", "\(path)/\(id)", json: block)
        let m = model(hub)
        await m.check()
        #expect(!m.checking && m.status?.isHardBlocked == true)
        #expect(m.status?.error == "Update requires attention")
        #expect(hub.sent("POST", path).map(\.query) == [["async": "1"]])
        #expect(hub.sent("GET", "\(path)/\(id)").count == 1)
    }

    @Test func cancellingACheckStopsThePollWithoutReportingAnError() async {
        let hub = FakeHub()
        let id = String(repeating: "a", count: 32)
        let path = "/api/v1/hub/update/check"
        let firstPoll = HeldReply()
        defer { firstPoll.release() }
        hub.on("POST", path, json: #"{"check_id":"\#(id)","check_stage":"downloading"}"#)
        hub.onAsync("GET", "\(path)/\(id)") { _ in
            await firstPoll.hold()
            return Data(Self.available.utf8)
        }
        let m = model(hub, report: { Issue.record("Unexpected error: \($0)") })
        let check = Task { await m.check() }
        await firstPoll.waitForRequest()
        #expect(m.checking)
        check.cancel()
        firstPoll.release()
        await check.value
        #expect(!m.checking && m.status == nil)
        #expect(hub.sent("GET", "\(path)/\(id)").count == 1)
    }

    @Test func decodesTheStatus() throws {
        let s = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.available.utf8))
        #expect(s.installable && s.latest?.version == "v2-202611021700" && s.lastCheck != nil && s.channelTitle == "发布版")
        let w = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.waiting.utf8))
        #expect(w.working && w.busy.first?.title == "migrate the db" && w.stateTitle == "等 1 个在忙的结束")
    }

    @Test func decodesWebDevelopmentStatusAndProgress() throws {
        let json = #"""
        {
          "version":"web-dev-202612061000", "channel":"release", "source":"web-dev", "state":"backing_up",
          "can_update":true, "supports_preview":true, "can_cancel":true, "cancelling":true,
          "development":{"configured":true,"branch":"main","current_commit":"abc0123","current_updated_at":"2026-12-06T10:00:00Z",
                         "backup_directory":"/example/backups","backup_retain":3},
          "development_progress":{"phase":"backing_up","step":"archive_files","step_index":4,"step_total":7,
                                  "steps":["preflight","quiesce","database_dump","archive_files","resume_writers","archive_programs","verify_snapshot"],
                                  "elapsed_seconds":12,"item_label":"files","item_done":0,"item_total":5,
                                  "bytes_done":0,"bytes_total":9000000000,"bytes_per_second":3000000000,"percent":0},
          "latest":{"version":"web-dev-202612071000","build":202612071000,"newer":true,"bad":false,
                    "commit":"def0456","updated_at":"2026-12-07T10:00:00Z","branch":"main","backup_id":"snapshot-2"}
        }
        """#
        let s = try status(json)
        #expect(s.updateSource == .webDev && s.isWebDevSource && s.supportsPreview == true && s.canCancel && s.cancelling)
        #expect(s.runningChannel == "web-dev" && s.channelTitle == String(localized: "Web development"))
        let development = try #require(s.development)
        #expect(development.configured && development.why == nil && development.branch == "main")
        #expect(development.currentCommit == "abc0123" && development.currentUpdatedAt == JSON.parseDate("2026-12-06T10:00:00Z"))
        #expect(development.backupDirectory == "/example/backups" && development.backupRetain == 3)
        let progress = try #require(s.developmentProgress)
        #expect(progress.phase == "backing_up" && progress.step == "archive_files" && progress.stepIndex == 4 && progress.stepTotal == 7)
        #expect(progress.steps?.count == 7 && progress.steps?[3] == "archive_files" && progress.elapsedSeconds == 12)
        #expect(progress.itemLabel == "files" && progress.itemDone == 0 && progress.itemTotal == 5)
        #expect(progress.bytesDone == 0 && progress.bytesTotal == 9_000_000_000 && progress.bytesPerSecond == 3_000_000_000 && progress.percent == 0)
        let latest = try #require(s.latest)
        #expect(latest.commit == "def0456" && latest.branch == "main" && latest.backupID == "snapshot-2")
        #expect(latest.updatedAt == JSON.parseDate("2026-12-07T10:00:00Z"))
        #expect(try JSON.decoder.decode(HubUpdateStatus.self, from: JSON.encoder.encode(s)) == s)

        let sparse = try status(#"{"development":{"configured":false,"branch":"main","why":"Backup settings are required"},"development_progress":{"phase":"building","step":"fetch","step_index":1,"step_total":6,"elapsed_seconds":0}}"#)
        #expect(sparse.development?.configured == false && sparse.development?.why == "Backup settings are required")
        #expect(sparse.development?.backupDirectory == nil && sparse.development?.currentUpdatedAt == nil)
        #expect(sparse.developmentProgress?.itemDone == nil && sparse.developmentProgress?.percent == nil && sparse.developmentProgress?.steps == nil)
    }

    @Test func decodesCancelledAndLegacyHistoryRecords() throws {
        let record = try JSON.decoder.decode(HubUpdateRecord.self, from: Data(Self.cancelledRecord.utf8))
        #expect(record.source == "web-dev" && record.commit == "abcdef012345" && record.result == "cancelled")
        #expect(record.resultTitle == String(localized: "Cancelled [History]"))
        let previous = try JSON.decoder.decode(HubUpdateRecord.self, from: Data(#"{"from_version":"v1","to_version":"v2","to_build":2,"result":"updated","auto":true}"#.utf8))
        #expect(previous.source == nil && previous.commit == nil)
        #expect(previous.resultTitle == String(localized: "Updated [Hub Update 434203]"))
    }

    @Test func runningChannelUsesTheBinaryAndKeepsLegacyDefaults() throws {
        var s = try status(Self.available)
        let latest = try #require(s.latest)
        #expect(s.source == nil && s.updateSource == .release && !s.isWebDevSource)
        #expect(s.supportsPreview == nil && !s.canCancel && !s.cancelling && s.development == nil && s.developmentProgress == nil)
        #expect(latest.commit == nil && latest.updatedAt == nil && latest.branch == nil && latest.backupID == nil)
        s.source = "web-dev"
        #expect(s.runningChannel == "release" && s.channelTitle == String(localized: "Release"))
        s.source = "future-source"
        s.channel = "beta"
        #expect(s.updateSource == .release && s.channelTitle == String(localized: "Beta (prereleases)"))
        s.channel = "docker"
        #expect(s.channelTitle == "Docker")
        s.channel = "dev"
        #expect(s.channelTitle == String(localized: "Development"))
    }

    @Test func workingPhasesHaveTheWebProgressTitles() throws {
        var s = try status(Self.webDevIdle)
        let titles = [
            "resolving": String(localized: "Checking"),
            "building": String(localized: "Building…"),
            "backing_up": String(localized: "Backing up…"),
            "applying_backup": String(localized: "Preparing backup programs…"),
            "downloading": String(localized: "Downloading"),
            "waiting_idle": String(localized: "Waiting for the assistant and agents to go idle"),
            "installing": String(localized: "Restarting; you'll be disconnected briefly"),
            "restarting": String(localized: "Restarting; you'll be disconnected briefly"),
            "confirming": String(localized: "Confirming the new version")
        ]
        for (phase, title) in titles {
            s.state = phase
            #expect(s.working && s.stateTitle == title)
            #expect(!s.shouldAutoCheckAfterSourceSwitch)
        }
        s.state = "checking"
        #expect(!s.working && !s.shouldAutoCheckAfterSourceSwitch)
    }

    @Test func automaticCheckRequiresAnUncheckedSourceAndRespectsAnExplicitPreviewOptOut() throws {
        var s = try status(Self.webDevIdle)
        #expect(s.shouldAutoCheckAfterSourceSwitch)
        s.supportsPreview = nil
        #expect(s.shouldAutoCheckAfterSourceSwitch)
        s.supportsPreview = false
        #expect(!s.shouldAutoCheckAfterSourceSwitch)
        s.source = "beta"
        #expect(s.shouldAutoCheckAfterSourceSwitch)
        s.canUpdate = false
        #expect(!s.shouldAutoCheckAfterSourceSwitch)
        let available = try status(Self.available)
        #expect(!available.shouldAutoCheckAfterSourceSwitch)
    }

    @Test func decodesControlledUpdatesWithTheExistingEventAndStatusDecoders() throws {
        let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let data = try Data(contentsOf: repo.appending(path: "spec/fixtures/hub-upgrade/events.json"))
        let fixture = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        let cases = try #require(fixture["cases"] as? [[String: Any]])
        for sample in cases {
            let event = try #require(sample["event"] as? [String: Any])
            let bytes = try JSONSerialization.data(withJSONObject: event)
            guard case let .hubUpdate(status)? = ServerEvent.decode(bytes) else {
                Issue.record("Expected a hub_update event")
                continue
            }
            #expect(status.state == sample["state"] as? String)
            #expect(status.working == sample["working"] as? Bool)
            if sample["name"] as? String == "pinned Docker" {
                #expect(!status.canUpdate && status.image?.pinned == true)
                #expect(status.image?.name == "ghcr.io/nwverse/persona")
                #expect(status.image?.tag == "1.0.0")
            } else {
                #expect(status.canUpdate && status.latest?.held?.isEmpty == false)
            }
            #expect(status.stateTitle != String(localized: "Up to Date"))
            var wire = try #require(event["update"] as? [String: Any])
            let http = try JSON.decoder.decode(HubUpdateStatus.self, from: JSONSerialization.data(withJSONObject: wire))
            #expect(status == http)
            let hadUpgrade = wire["upgrade"] != nil
            #expect((status.upgrade != nil) == hadUpgrade)
            wire.removeValue(forKey: "upgrade")
            let legacy = try JSON.decoder.decode(HubUpdateStatus.self, from: JSONSerialization.data(withJSONObject: wire))
            var stripped = status
            stripped.upgrade = nil
            #expect(stripped == legacy && legacy.upgrade == nil)
        }
    }

    @Test func loadsChecksAndUpdates() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/hub/update", json: Self.available)
        hub.on("GET", "/api/v1/hub/update/history", json: #"{"history":[{"from_version":"v0","to_version":"v1","to_build":202611021500,"result":"updated","auto":true}]}"#)
        hub.on("POST", "/api/v1/hub/update/check", json: Self.available)
        hub.on("POST", "/api/v1/hub/update", json: Self.waiting)
        var published: [HubUpdateStatus] = []
        let m = model(hub, published: { published.append($0) })
        await m.load()
        #expect(m.status?.installable == true && m.history.first?.resultTitle == "已更新" && published.count == 1)
        await m.check()
        #expect(hub.sent("POST", "/api/v1/hub/update/check").count == 1)
        #expect(hub.sent("POST", "/api/v1/hub/update/check").first?.body == nil)
        await m.update(now: false)
        #expect(m.status?.state == "waiting_idle")
        await m.update(now: true) // the second confirmation's Update Now
        let bodies = hub.sent("POST", "/api/v1/hub/update").compactMap { $0.body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Bool] } }
        #expect(bodies.map { $0["now"] } == [false, true])
    }

    @Test func autoUpdateAndTheNotice() async throws {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/hub/update/settings") { req in
            let body = (try? JSONSerialization.jsonObject(with: req.body ?? Data()) as? [String: Bool]) ?? [:]
            let auto = body["auto"] ?? true
            return Data((#"{"version":"v1","build":1,"channel":"release","can_update":true,"state":"idle","busy":[],"auto":"# + (auto ? "true" : "false")
                + #","auto_notice":false,"confirmed":true}"#).utf8)
        }
        let m = model(hub)
        await m.setAuto(false)
        #expect(m.status?.auto == false)
        await m.noticeSeen()
        let sent = hub.sent("PUT", "/api/v1/hub/update/settings").compactMap { $0.body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Bool] } }
        #expect(sent == [["auto": false], ["auto_notice_seen": true]])
    }

    @Test func betaSelectionUsesTheAuthoritativeSource() async throws {
        let hub = FakeHub()
        let beta = #"{"version":"0.6.2","build":1,"channel":"release","source":"beta","can_update":true,"state":"idle","busy":[],"auto":false,"auto_notice":false,"confirmed":true}"#
        hub.on("PUT", "/api/v1/hub/update/settings", json: beta)
        hub.on("POST", "/api/v1/hub/update/check", json: beta)
        let m = model(hub)
        await m.setBeta(true)
        #expect(m.status?.betaUpdates == true)
        let sent = hub.sent("PUT", "/api/v1/hub/update/settings").compactMap { $0.body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: String] } }
        #expect(sent == [["source": "beta"]])
        let older = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.available.utf8))
        #expect(older.source == nil && !older.betaUpdates)
    }

    @Test func legacyBetaSettingStillWritesReleaseAndOtherSettings() async throws {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/hub/update/settings", json: Self.available)
        _ = try await hub.client.setHubUpdate(auto: false, noticeSeen: true, beta: false)
        let sent = try #require(hub.sent("PUT", "/api/v1/hub/update/settings").first)
        let data = try #require(sent.body)
        let json = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(json["auto"] as? Bool == false && json["auto_notice_seen"] as? Bool == true && json["source"] as? String == "release")
    }

    @Test func sourceSwitchPreviewsTheSavedSourceAndSupersedesAnOlderCheck() async throws {
        let hub = FakeHub()
        let oldCheck = HeldReply()
        let save = HeldReply()
        let preview = HeldReply()
        defer {
            oldCheck.release()
            save.release()
            preview.release()
        }
        hub.onAsync("PUT", "/api/v1/hub/update/settings") { _ in
            await save.hold()
            return Data(Self.webDevIdle.utf8)
        }
        hub.onAsync("POST", "/api/v1/hub/update/check") { req in
            if req.body == nil {
                await oldCheck.hold()
                return Data(Self.available.utf8)
            }
            await preview.hold()
            return Data(#"{"source":"web-dev","state":"available","latest":{"version":"web-dev-next","build":2,"newer":true,"bad":false}}"#.utf8)
        }
        let m = model(hub)
        m.apply(try status(Self.available))
        let old = Task { await m.check() }
        await oldCheck.waitForRequest()
        #expect(m.checking)

        let switching = Task { await m.setSource(.webDev) }
        await save.waitForRequest()
        #expect(m.savingSource && !m.checking && m.status?.updateSource == .release)
        save.release()
        await preview.waitForRequest()
        #expect(!m.savingSource && m.checking && m.status?.updateSource == .webDev)

        oldCheck.release()
        await old.value
        #expect(m.checking && m.status?.updateSource == .webDev && m.status?.latest == nil)
        preview.release()
        await switching.value
        #expect(!m.checking && m.status?.latest?.version == "web-dev-next")

        let put = try #require(hub.sent("PUT", "/api/v1/hub/update/settings").first)
        #expect(try body(put, as: [String: String].self) == ["source": "web-dev"])
        let post = try #require(hub.sent("POST", "/api/v1/hub/update/check").last)
        #expect(try body(post, as: [String: Bool].self) == ["preview": true])
    }

    @Test func sourceSwitchSkipsPreviewWhenTheHubDisablesIt() async {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/hub/update/settings", json: #"{"source":"web-dev","can_update":true,"supports_preview":false,"state":"idle"}"#)
        let m = model(hub)
        await m.setSource(.webDev)
        #expect(m.status?.isWebDevSource == true && !m.savingSource && !m.checking)
        #expect(hub.sent("POST", "/api/v1/hub/update/check").isEmpty)
    }

    @Test func previewRejectsAReplyFromADifferentSource() async {
        let hub = FakeHub()
        hub.on("PUT", "/api/v1/hub/update/settings", json: Self.webDevIdle)
        hub.on("POST", "/api/v1/hub/update/check", json: Self.available)
        let m = model(hub)
        await m.setSource(.webDev)
        #expect(hub.sent("POST", "/api/v1/hub/update/check").count == 1)
        #expect(m.status?.isWebDevSource == true && m.status?.latest == nil && !m.checking)
    }

    @Test(arguments: [true, false])
    func aCheckCannotOverwriteAnUpdateStartedLocallyOrObservedByPush(startsLocally: Bool) async throws {
        let hub = FakeHub()
        let reply = HeldReply()
        defer { reply.release() }
        hub.onAsync("POST", "/api/v1/hub/update/check") { _ in
            await reply.hold()
            return Data((startsLocally ? Self.webDevBuilding : Self.webDevIdle).utf8)
        }
        let installing = #"{"source":"web-dev","state":"installing"}"#
        hub.on("POST", "/api/v1/hub/update", json: installing)
        let m = model(hub)
        m.apply(try status(Self.webDevIdle))
        let pending = Task { await m.check() }
        await reply.waitForRequest()
        if startsLocally {
            await m.update(now: false)
            #expect(!m.checking)
        } else {
            m.apply(try status(installing))
        }
        reply.release()
        await pending.value
        #expect(m.status?.state == "installing" && !m.checking)
    }

    @Test func webDevelopmentStartsTheLatestTargetOnlyWithPreviewSupport() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/hub/update", json: #"{"source":"web-dev","state":"building","supports_preview":true}"#)
        let m = model(hub)
        var initial = try status(Self.webDevIdle)
        m.apply(initial)
        await m.update(now: false)
        #expect(m.status?.working == true)
        await m.update(now: true)
        for support in [false, nil] as [Bool?] {
            initial.supportsPreview = support
            m.apply(initial)
            await m.update(now: false)
        }
        let bodies = hub.sent("POST", "/api/v1/hub/update")
        try #require(bodies.count == 4)
        #expect(try body(bodies[0], as: [String: String].self) == ["target": "latest"])
        #expect(try bodies.dropFirst().map { try body($0, as: [String: Bool].self) } == [["now": true], ["now": false], ["now": false]])
    }

    @Test func cancellationTracksTheRequestAndRefreshesHistoryWhenTheHubGoesIdle() async throws {
        let hub = FakeHub()
        let reply = HeldReply()
        defer { reply.release() }
        hub.onAsync("POST", "/api/v1/hub/update/cancel") { _ in
            await reply.hold()
            return Data(#"{"source":"web-dev","state":"building","can_cancel":true,"cancelling":true}"#.utf8)
        }
        hub.on("GET", "/api/v1/hub/update/history", json: #"{"history":[\#(Self.cancelledRecord)]}"#)
        let m = model(hub)
        m.apply(try status(Self.webDevBuilding))
        let pending = Task { await m.cancel() }
        await reply.waitForRequest()
        #expect(m.cancelling && m.status?.cancelling == false)
        await m.cancel()
        let requests = hub.sent("POST", "/api/v1/hub/update/cancel")
        #expect(requests.count == 1 && requests.first?.body == nil)
        reply.release()
        await pending.value
        #expect(m.cancelling && m.status?.cancelling == true)

        m.apply(try status(Self.webDevIdle))
        let deadline = ContinuousClock.now + .seconds(2)
        while m.history.isEmpty && ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        #expect(!m.cancelling && m.history.first?.result == "cancelled")
        #expect(hub.sent("GET", "/api/v1/hub/update/history").count == 1)
    }

    @Test func cancellationFailureIsReportedAndReadsTheAuthoritativeStatus() async throws {
        let hub = FakeHub()
        hub.on("POST", "/api/v1/hub/update/cancel") { _ in throw APIError(status: 409, message: "The update already finished") }
        hub.on("GET", "/api/v1/hub/update", json: Self.webDevIdle)
        hub.on("GET", "/api/v1/hub/update/history", json: #"{"history":[]}"#)
        var reported: [Int] = []
        let m = model(hub, report: { if let apiError = $0 as? APIError { reported.append(apiError.status) } })
        m.apply(try status(Self.webDevBuilding))
        await m.cancel()
        #expect(reported == [409] && m.status?.state == "idle" && !m.cancelling)
        #expect(hub.sent("GET", "/api/v1/hub/update").count == 1)
    }

    /// A hub from before updates in the app answers 404: the page says so instead of failing.
    @Test func anOlderHub() async {
        let hub = FakeHub()
        let m = model(hub)
        await m.load()
        #expect(m.unsupported && m.loaded)
    }

    /// A timeout or no network says so instead of spinning for good; a second load reads it (#3484).
    @Test func anUnreachableHubSaysSo() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/hub/update") { _ in throw URLError(.timedOut) }
        let m = model(hub)
        await m.load()
        #expect(m.status == nil && m.loaded && !m.unsupported)
        #expect(m.error == HubUpdateModel.unreachable)
        hub.on("GET", "/api/v1/hub/update", json: Self.available)
        await m.load()
        #expect(m.status?.installable == true && m.error == nil)
    }

    /// Not connected to a hub says so; a cancelled load (the page went away) says nothing.
    @Test func noHubAndACancelledLoad() async {
        let none = HubUpdateModel(deps: HubUpdateDeps(api: { nil }, report: { _ in }, publish: { _ in }))
        await none.load()
        #expect(none.error == HubUpdateModel.noHub && none.loaded)
        let hub = FakeHub()
        hub.on("GET", "/api/v1/hub/update") { _ in throw CancellationError() }
        let m = model(hub)
        await m.load()
        #expect(m.status == nil && m.error == nil)
    }

    @Test func compatibility() {
        #expect(HubCompat.of(nil, appBuild: 100) == .ok)
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 0), appBuild: 100) == .ok)
        #expect(HubCompat.of(HubHello(), appBuild: 100) == .hubTooOld) // a hub from before protocols
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 120), appBuild: 100) == .appTooOld)
    }

    @Test func theLineOverTheAgentsList() throws {
        let avail = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.available.utf8))
        let offered = HubNotice.available(version: "v2-202611021700", build: 202611021700)
        #expect(HubNotice.of(avail, compat: .ok, dismissed: []) == offered)
        #expect(HubNotice.of(avail, compat: .ok, dismissed: [offered.dismissKey!]) == nil) // closed for this build
        var auto = avail
        auto.auto = true
        #expect(HubNotice.of(auto, compat: .ok, dismissed: []) == nil) // it will install by itself
        var held = auto
        held.latest?.held = "新版本不包含这个 hub 正在运行的提交"
        #expect(HubNotice.of(held, compat: .ok, dismissed: []) == offered) // held back: it will not, so it is offered
        auto.autoNotice = true
        #expect(HubNotice.of(auto, compat: .ok, dismissed: []) == .autoOn) // told once
        let waiting = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.waiting.utf8))
        #expect(HubNotice.of(waiting, compat: .ok, dismissed: []) == .updating("等 1 个在忙的结束"))
        var back = avail
        (back.state, back.error) = ("rolled_back", "更新到 v2 没成功，已回到 v1：box 没连回来")
        let wentBack = HubNotice.rolledBack("更新到 v2 没成功，已回到 v1：box 没连回来", build: 202611021700)
        #expect(HubNotice.of(back, compat: .ok, dismissed: []) == wentBack)
        // Closing one line lets the next one through, and closing that does not bring the first back.
        #expect(HubNotice.of(back, compat: .ok, dismissed: [wentBack.dismissKey!]) == offered)
        #expect(HubNotice.of(back, compat: .ok, dismissed: [wentBack.dismissKey!, offered.dismissKey!]) == nil)
        #expect(HubNotice.of(nil, compat: .appTooOld, dismissed: []) == .appTooOld)
        #expect(HubNotice.appTooOld.dismissKey == nil) // cannot be closed
        #expect(HubNotice.of(nil, compat: .hubTooOld, dismissed: []) == .hubTooOld)
        #expect(HubNotice.of(nil, compat: .hubTooOld, dismissed: ["hubTooOld"]) == nil)
        var bad = avail
        bad.latest?.bad = true
        #expect(HubNotice.of(bad, compat: .ok, dismissed: []) == nil) // went back before: not offered again

        // Hiding routine update notices suppresses available, newImage, and autoOn, while keeping compat, updating, and rolledBack.
        var hiddenAvail = avail
        hiddenAvail.hideUpdateNotice = true
        #expect(HubNotice.of(hiddenAvail, compat: .ok, dismissed: []) == nil)
        #expect(HubNotice.of(hiddenAvail, compat: .appTooOld, dismissed: []) == .appTooOld)
        #expect(HubNotice.of(hiddenAvail, compat: .hubTooOld, dismissed: []) == .hubTooOld)
        var hiddenAutoOn = auto
        hiddenAutoOn.hideUpdateNotice = true
        #expect(HubNotice.of(hiddenAutoOn, compat: .ok, dismissed: []) == nil)
        var hiddenWaiting = waiting
        hiddenWaiting.hideUpdateNotice = true
        #expect(HubNotice.of(hiddenWaiting, compat: .ok, dismissed: []) == .updating("等 1 个在忙的结束"))
        var hiddenBack = back
        hiddenBack.hideUpdateNotice = true
        #expect(HubNotice.of(hiddenBack, compat: .ok, dismissed: []) == wentBack)
    }

    @Test func hideUpdateNoticeRoundTripsAndSaves() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/hub/update", json: #"{"version":"v1","build":1,"channel":"release","can_update":true,"state":"idle","busy":[],"auto":false,"auto_notice":false,"hide_update_notice":false,"confirmed":true}"#)
        hub.on("GET", "/api/v1/hub/update/history", json: #"{"history":[]}"#)
        hub.on("PUT", "/api/v1/hub/update/settings", json: #"{"version":"v1","build":1,"channel":"release","can_update":true,"state":"idle","busy":[],"auto":false,"auto_notice":false,"hide_update_notice":true,"confirmed":true}"#)
        let m = model(hub)
        await m.load()
        #expect(m.status?.hideUpdateNotice == false)
        await m.setHideUpdateNotice(true)
        let sent = try #require(hub.sent("PUT", "/api/v1/hub/update/settings").first)
        let data = try #require(sent.body)
        let json = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(json["hide_update_notice"] as? Bool == true)
        #expect(m.status?.hideUpdateNotice == true)
    }

    /// A release auto-update holds back says why (its code may not contain the hub's commit), and so does the history.
    @Test func aHeldRelease() throws {
        let json = Self.available.replacingOccurrences(of: #""bad":false}"#, with: #""bad":false,"held":"新版本不包含它"}"#)
        let s = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(json.utf8))
        #expect(s.latest?.held == "新版本不包含它")
        #expect(try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.available.utf8)).latest?.held == nil)
        let r = try JSON.decoder.decode(HubUpdateRecord.self, from: Data(#"{"from_version":"v1","to_version":"v2","to_build":202611021700,"result":"held","reason":"新版本不包含它","auto":true}"#.utf8))
        #expect(r.resultTitle == "没有自动装")
    }

    /// A Docker hub: a newer image gets a line (no Update, the page says what to run), closed per version.
    @Test func aDockerHub() throws {
        let docker = try JSON.decoder.decode(HubUpdateStatus.self, from: Data(Self.docker.utf8))
        #expect(docker.image == .init(name: "ghcr.io/owner/persona", tag: "0.3.0", pinned: true))
        #expect(HubNotice.of(docker, compat: .ok, dismissed: []) == .newImage(version: "0.4.0"))
        #expect(HubNotice.of(docker, compat: .ok, dismissed: ["image:0.4.0"]) == nil)
        #expect(HubNotice.of(docker, compat: .ok, dismissed: ["image:0.3.9"]) == .newImage(version: "0.4.0"))
        var current = docker
        current.latest?.newer = false
        #expect(HubNotice.of(current, compat: .ok, dismissed: []) == nil)
        var hidden = docker
        hidden.hideUpdateNotice = true
        #expect(HubNotice.of(hidden, compat: .ok, dismissed: []) == nil)
    }

    static let docker = #"{"version":"0.3.0","build":0,"channel":"docker","can_update":false,"why_not":"Docker 里的 hub 由新镜像更新","latest":{"version":"0.4.0","build":0,"newer":true,"bad":false},"state":"available","busy":[],"auto":false,"auto_notice":false,"confirmed":true,"image":{"name":"ghcr.io/owner/persona","tag":"0.3.0","pinned":true}}"#

    @Test func eventsCarryItLive() {
        guard case .hello(let info)? = ServerEvent.decode(Data(#"{"type":"hello","features":["x"],"channel":"release","build":202611021500,"protocol":1,"min_app_build":0}"#.utf8)) else {
            Issue.record("hello"); return
        }
        #expect(info == HubHello(features: ["x"], channel: "release", build: 202611021500, protocolVersion: 1, minAppBuild: 0))
        guard case .hubUpdate(let s)? = ServerEvent.decode(Data((#"{"type":"hub_update","update":"# + Self.waiting + "}").utf8)) else {
            Issue.record("hub_update"); return
        }
        #expect(s.state == "waiting_idle")
    }

    @Test func skills() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/skills", json: #"{"machine":"服务器","skills":[{"name":"lark-gateway","description":"飞书","source":"user"}]}"#)
        let m = SkillsModel(api: { hub.client })
        await m.load()
        #expect(m.skills.map(\.name) == ["lark-gateway"] && m.machine == "服务器")
    }

    /// Skills that cannot be read say why: not connected, the hub out of reach, the assistant's machine too slow, or
    /// the hub's own reason; a cancelled load says nothing (#4274).
    @Test func skillsSayWhyTheyCannotBeRead() async {
        let none = SkillsModel(api: { nil })
        await none.load()
        #expect(none.loaded && none.error == SkillsModel.noHub)
        let hub = FakeHub()
        let m = SkillsModel(api: { hub.client })
        hub.on("GET", "/api/v1/skills") { _ in throw URLError(.timedOut) }
        await m.load()
        #expect(m.loaded && m.error == SkillsModel.unreachable)
        hub.on("GET", "/api/v1/skills") { _ in throw APIError(status: 502, message: "context deadline exceeded") }
        await m.load()
        #expect(m.error == SkillsModel.machineSlow)
        hub.on("GET", "/api/v1/skills") { _ in throw APIError(status: 409, message: "还没设置助手跑在哪台电脑上") }
        await m.load()
        #expect(m.error == "还没设置助手跑在哪台电脑上")
        hub.on("GET", "/api/v1/skills", json: #"{"machine":"服务器","skills":[]}"#)
        await m.load()
        #expect(m.error == nil && m.skills.isEmpty)
        let cancelled = SkillsModel(api: { hub.client })
        hub.on("GET", "/api/v1/skills") { _ in throw CancellationError() }
        await cancelled.load()
        #expect(!cancelled.loaded && cancelled.error == nil)
    }

    @Test func sourcePickerOptionsRespectDevelopmentAvailabilityAndOlderHubs() throws {
        let configured = try status(#"""
        {"version":"v1","channel":"release","source":"release","can_update":true,"state":"idle",
         "development":{"configured":true,"branch":"main"}}
        """#)
        #expect(HubUpdatePresentation.showsSourcePicker(configured))
        #expect(HubUpdatePresentation.sourceOptions(for: configured) == [
            .init(source: .release, title: String(localized: "Release"), isSelected: true, isEnabled: true),
            .init(source: .beta, title: String(localized: "Beta (prereleases)"), isSelected: false, isEnabled: true),
            .init(source: .webDev, title: String(localized: "Web development"), isSelected: false, isEnabled: true),
        ])
        #expect(HubUpdatePresentation.developmentUnavailableReason(configured) == nil)

        let unconfigured = try status(#"""
        {"version":"web-dev-1","channel":"release","source":"web-dev","can_update":false,"state":"idle",
         "development":{"configured":false,"branch":"main","why":"Backup settings are required"}}
        """#)
        #expect(HubUpdatePresentation.showsSourcePicker(unconfigured))
        #expect(HubUpdatePresentation.sourceOptions(for: unconfigured) == [
            .init(source: .release, title: String(localized: "Release"), isSelected: false, isEnabled: true),
            .init(source: .beta, title: String(localized: "Beta (prereleases)"), isSelected: false, isEnabled: true),
            .init(source: .webDev, title: String(localized: "Web development"), isSelected: true, isEnabled: false),
        ])
        #expect(HubUpdatePresentation.developmentUnavailableReason(unconfigured) == "Backup settings are required")

        var fallbackWhy = unconfigured
        fallbackWhy.development?.why = "   "
        #expect(HubUpdatePresentation.developmentUnavailableReason(fallbackWhy)
            == String(localized: "Web development updates need a Linux or macOS hub that starts the built-in assistant."))

        let olderHub = try status(#"{"version":"0.6.2","channel":"release","source":"beta","can_update":true,"state":"idle"}"#)
        #expect(HubUpdatePresentation.showsSourcePicker(olderHub))
        #expect(HubUpdatePresentation.sourceOptions(for: olderHub) == [
            .init(source: .release, title: String(localized: "Release"), isSelected: false, isEnabled: true),
            .init(source: .beta, title: String(localized: "Beta (prereleases)"), isSelected: true, isEnabled: true),
        ])
        #expect(HubUpdatePresentation.developmentUnavailableReason(olderHub) == nil)

        let legacy = try status(Self.available)
        #expect(!HubUpdatePresentation.showsSourcePicker(legacy))
        let docker = try status(Self.docker)
        #expect(!HubUpdatePresentation.showsSourcePicker(docker))
    }

    @Test func sourceSwitchingAndActionDisablementAndFooters() throws {
        var idle = try status(#"{"version":"v1","channel":"release","source":"release","can_update":true,"state":"idle"}"#)
        #expect(!HubUpdatePresentation.isSourceSwitchDisabled(idle, savingSource: false))
        #expect(HubUpdatePresentation.isSourceSwitchDisabled(idle, savingSource: true))
        #expect(!HubUpdatePresentation.isCheckDisabled(idle, checking: false, savingSource: false))
        #expect(HubUpdatePresentation.isCheckDisabled(idle, checking: true, savingSource: false))
        #expect(HubUpdatePresentation.isCheckDisabled(idle, checking: false, savingSource: true))
        #expect(!HubUpdatePresentation.isUpdateDisabled(idle, savingSource: false))
        #expect(HubUpdatePresentation.isUpdateDisabled(idle, savingSource: true))

        let building = try status(Self.webDevBuilding)
        #expect(HubUpdatePresentation.isSourceSwitchDisabled(building, savingSource: false))
        #expect(HubUpdatePresentation.isCheckDisabled(building, checking: false, savingSource: false))
        #expect(HubUpdatePresentation.isUpdateDisabled(building, savingSource: false))

        let releaseFooter = HubUpdatePresentation.autoSectionFooter(idle)
        idle.source = "beta"
        let betaFooter = HubUpdatePresentation.autoSectionFooter(idle)
        idle.source = "web-dev"
        let webDevFooter = HubUpdatePresentation.autoSectionFooter(idle)
        idle.source = nil
        let legacyFooter = HubUpdatePresentation.autoSectionFooter(idle)
        #expect(Set([releaseFooter, betaFooter, webDevFooter, legacyFooter]).count == 4)
    }

    @Test func webDevMetadataAndLatestSubtitleStayCleanForStandardReleases() throws {
        let now = try #require(JSON.parseDate("2026-12-07T10:00:20Z"))
        let standardRelease = try status(#"""
        {"version":"v1-202611021500","channel":"release","source":"release","can_update":true,"state":"available",
         "development":{"configured":true,"branch":"main"},
         "latest":{"version":"v2-202611021700","build":2,"newer":true,"bad":false}}
        """#)
        #expect(HubUpdatePresentation.versionMetadata(for: standardRelease, now: now) == nil)
        #expect(HubUpdatePresentation.latestSubtitle(for: try #require(standardRelease.latest), now: now) == nil)

        let webDev = try status(#"""
        {"version":"web-dev-202612061000","channel":"release","source":"web-dev","can_update":true,"state":"available",
         "development":{"configured":true,"branch":"main","current_commit":"abcdef0123456789","current_updated_at":"2026-12-07T10:00:00Z"},
         "latest":{"version":"web-dev-202612071000","build":202612071000,"newer":true,"bad":false,
                   "branch":"main","commit":"fedcba9876543210","updated_at":"2026-12-07T10:00:00Z"}}
        """#)
        let meta = try #require(HubUpdatePresentation.versionMetadata(for: webDev, now: now))
        #expect(meta.branch == "main")
        #expect(meta.commit == "abcdef012345")
        #expect(meta.updatedText == String(localized: "Just now"))

        let latest = try #require(webDev.latest)
        let subtitle = try #require(HubUpdatePresentation.latestSubtitle(for: latest, now: now))
        #expect(subtitle == "main · fedcba987654 · \(String(localized: "Just now"))")
    }

    @Test func structuredDevelopmentProgressFormatsDeterminateIndeterminateAndTelemetry() throws {
        let backingUp = try status(#"""
        {
          "version":"web-dev-1","channel":"release","source":"web-dev","state":"backing_up","can_update":true,
          "can_cancel":true,"cancelling":false,
          "development_progress":{"phase":"backing_up","step":"archive_files","step_index":4,"step_total":7,
                                  "elapsed_seconds":12,"item_label":"files","item_done":2,"item_total":5,
                                  "bytes_done":0,"bytes_total":9000000000,"bytes_per_second":3000000000,"percent":45}
        }
        """#)
        let summary = try #require(HubUpdatePresentation.progressSummary(for: backingUp, cancelling: false))
        #expect(summary.phaseTitle == String(localized: "Backing up…"))
        #expect(summary.stepTitle == String(localized: "Archive history files"))
        #expect(summary.stepCounter == "4/7")
        #expect(summary.fraction == 0.45)
        #expect(summary.percentText == "45%")
        let detail = try #require(summary.detailLine)
        #expect(detail.contains("files"))
        #expect(detail.contains("0 B / 8.38 GB"))
        #expect(detail.contains("2.79 GB/s"))
        #expect(detail.contains(String(localized: "Files \(2)/\(5)")))
        #expect(summary.elapsedText == String(localized: "Elapsed \(String(localized: "\(12) s"))"))

        let cancellingBackup = try #require(HubUpdatePresentation.progressSummary(for: backingUp, cancelling: true))
        #expect(cancellingBackup.phaseTitle == String(localized: "Will stop after backup finishes…"))

        let preflight = try status(#"""
        {"version":"web-dev-1","channel":"release","source":"web-dev","state":"backing_up","can_update":true,
         "development_progress":{"phase":"backing_up","step":"preflight","step_index":1,"step_total":1,"elapsed_seconds":2}}
        """#)
        let cancellingPreflight = try #require(HubUpdatePresentation.progressSummary(for: preflight, cancelling: true))
        #expect(cancellingPreflight.phaseTitle == String(localized: "Cancelling…"))
        #expect(cancellingPreflight.fraction == nil && cancellingPreflight.percentText == nil)

        var sparse = try status(#"""
        {"version":"web-dev-1","channel":"release","source":"web-dev","state":"building","can_update":true,
         "development_progress":{"phase":"building","step":"database_dump","step_index":2,"step_total":6,"elapsed_seconds":125,
                                 "item_done":1,"item_total":3,"bytes_done":1048576,"percent":150}}
        """#)
        let clamped = try #require(HubUpdatePresentation.progressSummary(for: sparse))
        #expect(clamped.fraction == 1.0 && clamped.percentText == "100%")
        #expect(clamped.detailLine == "1.00 MB · \(String(localized: "Databases \(1)/\(3)"))")
        #expect(clamped.elapsedText == String(localized: "Elapsed \(String(localized: "\(2)m \(5)s"))"))

        sparse.developmentProgress?.percent = -10
        sparse.developmentProgress?.step = "custom_hook_step"
        sparse.developmentProgress?.bytesDone = nil
        sparse.developmentProgress?.elapsedSeconds = 3665
        let custom = try #require(HubUpdatePresentation.progressSummary(for: sparse))
        #expect(custom.fraction == 0.0 && custom.percentText == "0%")
        #expect(custom.stepTitle == "custom hook step")
        #expect(custom.detailLine == String(localized: "Items \(1)/\(3)"))
        #expect(custom.elapsedText == String(localized: "Elapsed \(String(localized: "\(1) hr \(1) min"))"))

        sparse.state = "waiting_idle"
        #expect(HubUpdatePresentation.progressSummary(for: sparse) == nil)
        #expect(HubUpdatePresentation.stepTitle("") == String(localized: "Current step"))
        #expect(HubUpdatePresentation.formatDuration(seconds: 120) == String(localized: "\(2) min [Chat View a38788]"))
    }

    @Test func cancelActionAndHistoryMetadataFormatting() throws {
        let idle = try status(Self.webDevIdle)
        #expect(HubUpdatePresentation.cancelAction(for: idle, cancelling: false) == nil)

        let building = try status(Self.webDevBuilding)
        #expect(HubUpdatePresentation.cancelAction(for: building, cancelling: false)
            == .init(title: String(localized: "Cancel Update"), isDisabled: false))
        #expect(HubUpdatePresentation.cancelAction(for: building, cancelling: true)
            == .init(title: String(localized: "Cancelling…"), isDisabled: true))

        var serverCancelling = building
        serverCancelling.cancelling = true
        #expect(HubUpdatePresentation.cancelAction(for: serverCancelling, cancelling: false)
            == .init(title: String(localized: "Cancelling…"), isDisabled: true))

        let webDevRecord = try JSON.decoder.decode(HubUpdateRecord.self, from: Data(Self.cancelledRecord.utf8))
        #expect(HubUpdatePresentation.historySourceBadge(for: webDevRecord) == String(localized: "Web development"))
        #expect(HubUpdatePresentation.historyCommit(for: webDevRecord) == "abcdef012345")

        let duplicateCommit = try JSON.decoder.decode(
            HubUpdateRecord.self,
            from: Data(#"{"from_version":"v1","to_version":"web-dev-abcdef012345","to_build":2,"result":"updated","auto":false,"source":"beta","commit":"abcdef0123456789"}"#.utf8)
        )
        #expect(HubUpdatePresentation.historySourceBadge(for: duplicateCommit) == String(localized: "Beta (prereleases)"))
        #expect(HubUpdatePresentation.historyCommit(for: duplicateCommit) == nil)

        let releaseRecord = try JSON.decoder.decode(
            HubUpdateRecord.self,
            from: Data(#"{"from_version":"v1","to_version":"v2","to_build":2,"result":"updated","auto":true,"source":"release"}"#.utf8)
        )
        #expect(HubUpdatePresentation.historySourceBadge(for: releaseRecord) == nil)
        #expect(HubUpdatePresentation.historyCommit(for: releaseRecord) == nil)
    }

    @Test func decodesHTTPUpgradeFixtureAndLenientN1Payloads() throws {
        let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        let data = try Data(contentsOf: repo.appending(path: "spec/fixtures/hub-upgrade/http.json"))
        let fixture = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        let cases = try #require(fixture["cases"] as? [[String: Any]])
        try #require(cases.count == 1)
        let httpObj = try #require(cases[0]["http"] as? [String: Any])
        let decoded = try JSON.decoder.decode(HubUpdateStatus.self, from: JSONSerialization.data(withJSONObject: httpObj))
        let upgrade = try #require(decoded.upgrade)
        #expect(decoded.canUpdate && decoded.hasClientCompatWarning && !decoded.isHardBlocked)
        #expect(upgrade.epoch == "11111111111111111111111111111111" && upgrade.revision == 1)
        #expect(upgrade.candidateID == "22222222222222222222222222222222")
        #expect(upgrade.risk == .clientCompatWarning)
        #expect(upgrade.newlyIncompatibleCount == 1 && upgrade.previouslyIncompatibleCount == 1)
        #expect(upgrade.affectedClients.count == 2)
        #expect(upgrade.affectedClients[0].name == "Phone" && upgrade.affectedClients[0].online && !upgrade.affectedClients[0].collapsed)
        #expect(upgrade.affectedClients[1].name == "Tablet" && !upgrade.affectedClients[1].online && upgrade.affectedClients[1].collapsed && upgrade.affectedClients[1].previouslyIncompatible && upgrade.affectedClients[1].lastSeen != nil)
        #expect(upgrade.checks.first?.code == "client_incompatible" && upgrade.checks.first?.nextStep == "update_client")
        #expect(try JSON.decoder.decode(HubUpdateStatus.self, from: JSON.encoder.encode(decoded)) == decoded)

        // N-1 legacy payload omits upgrade/confirm_client_compat; future non-empty unknown risk decodes and fails closed.
        let legacy = try status(Self.available)
        #expect(legacy.upgrade == nil && legacy.confirmClientCompat == nil && !legacy.isHardBlocked && !legacy.hasClientCompatWarning)
        let futureRisk = try status(#"{"version":"v1","build":1,"channel":"release","can_update":true,"state":"available","latest":{"version":"v2","build":2,"newer":true,"bad":false},"upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":2,"risk":"future_notice"}}"#)
        #expect(futureRisk.upgrade?.risk == .unknown("future_notice") && futureRisk.isHardBlocked && !futureRisk.hasClientCompatWarning && !futureRisk.installable)
    }

    @Test func unknownUpgradeRiskFailsClosedWhileBlankAndMissingStayCompatible() async throws {
        // Non-empty unknown risk fails closed as a hard block even when can_update is true and no checks are present.
        let futureGate = try status(#"""
        {
          "version":"v1","build":100,"channel":"release","can_update":true,"state":"available",
          "latest":{"version":"v2","build":200,"newer":true,"bad":false},
          "upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":2,"risk":"future_gate"}
        }
        """#)
        #expect(futureGate.upgrade?.risk == .unknown("future_gate"))
        #expect(futureGate.isHardBlocked && !futureGate.hasClientCompatWarning && !futureGate.installable)
        #expect(HubUpdatePresentation.isUpdateDisabled(futureGate, savingSource: false))
        #expect(HubNotice.of(futureGate, compat: .ok, dismissed: []) == .upgradeBlocked(version: "v2", build: 200))
        let gateBanner = try #require(HubUpdatePresentation.upgradeRiskBanner(for: futureGate))
        #expect(gateBanner.kind == .hardBlock)
        #expect(gateBanner.title == String(localized: "Update Blocked"))
        #expect(gateBanner.autoPausedMessage == nil)

        // Updating while hard-blocked by an unknown risk does not send a start request.
        let hub = FakeHub()
        let m = model(hub)
        m.apply(futureGate)
        #expect(m.riskBanner?.kind == .hardBlock)
        #expect(await m.update(now: false) == false)
        #expect(hub.sent("POST", "/api/v1/hub/update").isEmpty)

        // Padded warning strings are not exact `client_compat_warning` and fail closed too.
        let paddedWarning = try status(#"""
        {
          "version":"v1","build":100,"channel":"release","can_update":true,"state":"available",
          "latest":{"version":"v2","build":200,"newer":true,"bad":false},
          "upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":2,"risk":" client_compat_warning "}
        }
        """#)
        #expect(paddedWarning.isHardBlocked && !paddedWarning.hasClientCompatWarning && !paddedWarning.installable)
        #expect(HubUpdatePresentation.upgradeRiskBanner(for: paddedWarning)?.kind == .hardBlock)

        // Empty, whitespace-only, and omitted risk values remain N-1 compatible (not hard-blocked).
        for payload in [
            #"{"version":"v1","build":100,"channel":"release","can_update":true,"state":"available","latest":{"version":"v2","build":200,"newer":true,"bad":false},"upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":1,"risk":""}}"#,
            #"{"version":"v1","build":100,"channel":"release","can_update":true,"state":"available","latest":{"version":"v2","build":200,"newer":true,"bad":false},"upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":1,"risk":"  \t\n "}}"#,
            #"{"version":"v1","build":100,"channel":"release","can_update":true,"state":"available","latest":{"version":"v2","build":200,"newer":true,"bad":false},"upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":1}}"#,
            Self.available,
        ] {
            let compatible = try status(payload)
            #expect(!compatible.isHardBlocked && !compatible.hasClientCompatWarning && compatible.installable)
            #expect(!HubUpdatePresentation.isUpdateDisabled(compatible, savingSource: false))
            #expect(HubUpdatePresentation.upgradeRiskBanner(for: compatible) == nil)
        }

        // Known client_compat_warning remains confirmable; hard_block and recovery_blocked stay hard-blocked.
        let warning = try status(#"""
        {
          "version":"v1","build":100,"channel":"release","can_update":true,"state":"available",
          "latest":{"version":"v2","build":200,"newer":true,"bad":false},
          "upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":2,"risk":"client_compat_warning","newly_incompatible_count":1}
        }
        """#)
        #expect(!warning.isHardBlocked && warning.hasClientCompatWarning && warning.installable)
        #expect(HubUpdatePresentation.upgradeRiskBanner(for: warning)?.kind == .clientCompatWarning)

        let hardBlock = try status(#"""
        {
          "version":"v1","build":100,"channel":"release","can_update":true,"state":"available",
          "latest":{"version":"v2","build":200,"newer":true,"bad":false},
          "upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":3,"risk":"hard_block"}
        }
        """#)
        #expect(hardBlock.isHardBlocked && !hardBlock.hasClientCompatWarning && !hardBlock.installable)
        #expect(HubUpdatePresentation.upgradeRiskBanner(for: hardBlock)?.kind == .hardBlock)

        let recovery = try status(#"""
        {
          "version":"v1","build":100,"channel":"release","can_update":true,"state":"available",
          "latest":{"version":"v2","build":200,"newer":true,"bad":false},
          "upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":4,"risk":"client_compat_warning","attempt":{"phase":"recovery_blocked"}}
        }
        """#)
        #expect(recovery.isHardBlocked && !recovery.hasClientCompatWarning && !recovery.installable)
        let recoveryBanner = try #require(HubUpdatePresentation.upgradeRiskBanner(for: recovery))
        #expect(recoveryBanner.kind == .hardBlock && recoveryBanner.title == String(localized: "Hub Needs Recovery"))
    }

    @Test func hubCompatChecksMinClientProtocolBuildAndHubFloor() {
        #expect(HubCompat.minHubProtocol == 1)
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 0, minClientProtocol: 0), appBuild: 100) == .ok)
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 0, minClientProtocol: 1), appBuild: 100, clientProtocol: 1) == .ok)
        #expect(HubCompat.of(HubHello(protocolVersion: 2, minAppBuild: 0, minClientProtocol: 2), appBuild: 100, clientProtocol: 1) == .appTooOld)
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 120, minClientProtocol: 1), appBuild: 100, clientProtocol: 1) == .appTooOld)
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 0, minClientProtocol: 0), appBuild: 100, clientProtocol: 2, minHubProtocol: 2) == .hubTooOld)
        // Both app and hub floors violated: appTooOld takes precedence (matches server CheckClient).
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 120, minClientProtocol: 2), appBuild: 100, clientProtocol: 1, minHubProtocol: 2) == .appTooOld)
        // N-1 Hub omits min_client_protocol.
        #expect(HubCompat.of(HubHello(protocolVersion: 1, minAppBuild: 0, minClientProtocol: nil), appBuild: 100) == .ok)

        guard case .hello(let diagnostic)? = ServerEvent.decode(Data(#"{"build":99,"min_app_build":0,"min_client_protocol":2,"protocol":2,"server_version":"2.0.0","type":"hello"}"#.utf8)) else {
            Issue.record("expected 6-field diagnostic hello"); return
        }
        #expect(diagnostic.build == 99 && diagnostic.protocolVersion == 2 && diagnostic.minClientProtocol == 2 && diagnostic.minAppBuild == 0)
        #expect(HubCompat.of(diagnostic, appBuild: 100) == .ok)
        #expect(HubCompat.of(diagnostic, appBuild: 100, clientProtocol: 1) == .appTooOld)

        // 6-field diagnostic hello with positive min_app_build rejects appBuild == 0 directly as .appTooOld.
        let buildRejection = HubHello(protocolVersion: 2, minAppBuild: 120, minClientProtocol: 1)
        #expect(HubCompat.diagnosticRejection(for: buildRejection, appBuild: 0, clientProtocol: 1, minHubProtocol: 1) == .appTooOld)
        #expect(HubCompat.diagnosticRejection(for: HubHello(protocolVersion: 1, minAppBuild: 120, minClientProtocol: 1),
                                              appBuild: 0, clientProtocol: 1, minHubProtocol: 2) == .appTooOld)
        #expect(HubCompat.diagnosticRejection(for: HubHello(protocolVersion: 1, minAppBuild: 0, minClientProtocol: 1),
                                              appBuild: 0, clientProtocol: 1, minHubProtocol: 1) == nil)
        #expect(HubCompat.diagnosticRejection(for: HubHello(protocolVersion: 1, minAppBuild: 0, minClientProtocol: 0),
                                              appBuild: 100, clientProtocol: 2, minHubProtocol: 2) == .hubTooOld)
        #expect(HubCompat.diagnosticRejection(for: HubHello(), appBuild: 100, clientProtocol: 1, minHubProtocol: 1) == nil)
        // Normal authenticated hellos (carrying hubID or features) keep appBuild == 0 tolerant.
        let authedBoth = HubHello(features: ["counts_view"], hubID: "hub-1", protocolVersion: 1, minAppBuild: 120, minClientProtocol: 1)
        let authedHubOnly = HubHello(features: [], hubID: "hub-1", protocolVersion: 1, minAppBuild: 120, minClientProtocol: 1)
        let authedFeaturesOnly = HubHello(features: ["counts_view"], hubID: nil, protocolVersion: 1, minAppBuild: 120, minClientProtocol: 1)
        for normal in [authedBoth, authedHubOnly, authedFeaturesOnly] {
            #expect(HubCompat.diagnosticRejection(for: normal, appBuild: 0, clientProtocol: 1, minHubProtocol: 1) == nil)
            #expect(HubCompat.of(normal, appBuild: 0, clientProtocol: 1, minHubProtocol: 1) == .ok)
        }
    }

    @Test func affectedClientPartitionOrdersOnlineFirstAndCollapsesLongOfflineByDefault() throws {
        let now = try #require(JSON.parseDate("2026-12-12T12:00:00Z"))
        let recent = try #require(JSON.parseDate("2026-12-12T10:00:00Z"))
        let older = try #require(JSON.parseDate("2026-10-01T00:00:00Z"))
        let oldest = try #require(JSON.parseDate("2026-09-01T00:00:00Z"))
        let clients = [
            HubUpdateStatus.AffectedClient(name: "Old iPad", platform: "ios", version: "1.0", build: "5", online: false, lastSeen: oldest, previouslyIncompatible: true, collapsed: true),
            HubUpdateStatus.AffectedClient(name: "Recent Android", platform: "android", version: "1.1", build: "10", online: false, lastSeen: recent, previouslyIncompatible: false, collapsed: false),
            HubUpdateStatus.AffectedClient(name: "Work Mac", platform: "macos", version: "1.2", build: "12", online: true, lastSeen: nil, previouslyIncompatible: false, collapsed: false),
            HubUpdateStatus.AffectedClient(name: "Backup Phone", platform: "ios", version: "1.0", build: "4", online: false, lastSeen: older, previouslyIncompatible: false, collapsed: true),
            HubUpdateStatus.AffectedClient(name: "Daily iPhone", platform: "ios", version: "1.2", build: "12", online: true, lastSeen: nil, previouslyIncompatible: false, collapsed: false),
        ]
        let partition = HubUpdatePresentation.partitionAffectedClients(clients, now: now)
        #expect(partition.visible.map(\.title) == ["Daily iPhone", "Work Mac", "Recent Android"])
        #expect(partition.visible.prefix(2).allSatisfy { $0.online })
        #expect(!partition.visible[2].online)
        #expect(partition.collapsed.map(\.title) == ["Backup Phone", "Old iPad"])
        #expect(partition.collapsed.allSatisfy { $0.collapsed })
        #expect(Set(partition.visible.map(\.id) + partition.collapsed.map(\.id)).count == 5)
    }

    @Test func twoLevelDecisionConfirmsClientCompatWarningAndNeverSkipsHardBlock() async throws {
        let warningConflict = #"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":true,"state":"available","busy":[],"auto":true,"auto_notice":false,"confirmed":true,
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "confirm_client_compat":"token-abc",
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":2,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":1,"previously_incompatible_count":1,
            "affected_clients":[
              {"name":"Phone","platform":"ios","version":"1.2","build":"12","online":true,"previously_incompatible":false,"collapsed":false},
              {"name":"Old Tablet","platform":"android","version":"1.0","build":"5","online":false,"last_seen":"2026-10-01T00:00:00Z","previously_incompatible":true,"collapsed":true}
            ],
            "checks":[{"category":"client","severity":"warning","code":"client_incompatible","affected":["active_clients"],"next_step":"update_client"}]
          }
        }
        """#
        let hardBlockConflict = #"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":false,"state":"available","busy":[],"auto":true,"auto_notice":false,"confirmed":true,
          "error":"Database migration check failed",
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":3,"candidate_id":"22222222222222222222222222222222",
            "risk":"hard_block",
            "checks":[{"category":"db","severity":"blocking","code":"database_incompatible","affected":["hub_database"],"next_step":"check_backup"}]
          }
        }
        """#

        let warningStatus = try status(warningConflict)
        #expect(warningStatus.hasClientCompatWarning && !warningStatus.isHardBlocked && warningStatus.installable)
        let warningBanner = try #require(HubUpdatePresentation.upgradeRiskBanner(for: warningStatus))
        #expect(warningBanner.kind == .clientCompatWarning && warningBanner.autoPausedMessage != nil)
        #expect(HubNotice.of(warningStatus, compat: .ok, dismissed: []) == .clientCompatPaused(version: "v2.0.0", build: 200, count: 1))

        let hub = FakeHub()
        var reported: [Error] = []
        hub.on("POST", "/api/v1/hub/update") { req in
            let parsed = (try? JSONSerialization.jsonObject(with: req.body ?? Data()) as? [String: Any]) ?? [:]
            if parsed["confirm_client_compat"] as? String == "token-abc" {
                return Data(Self.waiting.utf8)
            }
            throw APIError(status: 409, message: "client compatibility confirmation required", rawBody: Data(warningConflict.utf8))
        }
        let m = model(hub, report: { reported.append($0) })
        m.apply(try status(Self.available))
        let started = await m.update(now: false)
        #expect(!started && reported.isEmpty)
        let pending = try #require(m.pendingClientCompat)
        #expect(pending.token == "token-abc" && pending.partition.visible.count == 1 && pending.partition.collapsed.count == 1)

        // Dismissing keeps the hub untouched.
        m.dismissClientCompatConfirmation()
        #expect(m.pendingClientCompat == nil && m.status?.state == "available")

        // Re-trigger and confirm carrying confirm_client_compat.
        _ = await m.update(now: false)
        #expect(m.pendingClientCompat?.token == "token-abc")
        await m.confirmClientCompatUpgrade()
        #expect(m.pendingClientCompat == nil && m.status?.state == "waiting_idle")
        let posts = hub.sent("POST", "/api/v1/hub/update")
        let confirmedBody = try #require(posts.last?.body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] })
        #expect(confirmedBody["confirm_client_compat"] as? String == "token-abc" && confirmedBody["now"] as? Bool == false)

        // Hard block: never installable, never opens a confirmation/skip sheet, and blocks update calls.
        let blockedHub = FakeHub()
        blockedHub.on("POST", "/api/v1/hub/update") { _ in
            throw APIError(status: 409, message: "hard block", rawBody: Data(hardBlockConflict.utf8))
        }
        let blockedModel = model(blockedHub)
        blockedModel.apply(try status(Self.available))
        _ = await blockedModel.update(now: false)
        #expect(blockedModel.pendingClientCompat == nil)
        #expect(blockedModel.status?.isHardBlocked == true && blockedModel.status?.installable == false)
        #expect(blockedModel.riskBanner?.kind == .hardBlock)
        #expect(HubUpdatePresentation.isUpdateDisabled(try #require(blockedModel.status), savingSource: false))
        #expect(HubNotice.of(blockedModel.status, compat: .ok, dismissed: []) == .upgradeBlocked(version: "v2.0.0", build: 200))
        // Calling update again while hard-blocked does not even send a request.
        #expect(await blockedModel.update(now: false) == false)
        #expect(blockedHub.sent("POST", "/api/v1/hub/update").count == 1)
    }

    @Test func redactedBroadcastPreservesAuthorizedDevicesAndTokenAndDropsOlderRevisions() throws {
        let authorized = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","source":"release","can_update":true,"state":"available",
          "confirm_client_compat":"token-live",
          "latest":{"version":"v2.0.0","build":200,"notes":"Release notes","newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":5,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":1,"previously_incompatible_count":0,
            "affected_clients":[{"name":"Phone","platform":"ios","version":"1.2","build":"12","online":true,"previously_incompatible":false,"collapsed":false}]
          }
        }
        """#)
        let redactedNewer = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","source":"release","can_update":true,"state":"available",
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":6,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":1,"previously_incompatible_count":0
          }
        }
        """#)
        let merged = authorized.mergingRedactedEvent(redactedNewer)
        #expect(merged.upgrade?.revision == 6)
        #expect(merged.upgrade?.affectedClients.count == 1)
        #expect(merged.confirmClientCompat == "token-live")
        #expect(merged.latest?.notes == "Release notes")

        let stale = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","source":"release","can_update":true,"state":"idle",
          "upgrade":{"epoch":"11111111111111111111111111111111","revision":4}
        }
        """#)
        #expect(merged.mergingRedactedEvent(stale) == merged)

        let changedCount = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","source":"release","can_update":true,"state":"available",
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":7,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":2,"previously_incompatible_count":0
          }
        }
        """#)
        let updated = merged.mergingRedactedEvent(changedCount)
        #expect(updated.upgrade?.newlyIncompatibleCount == 2)
        #expect(updated.upgrade?.affectedClients.isEmpty == true && updated.confirmClientCompat == nil)
    }

    private final class StubRejectionSocket: LocalSocket {
        var openCount = 0
        var sent: [[String: Any]] = []
        var deliver: ((Data) -> Void)?
        var dropped: (() -> Void)?
        func open(deliver: @escaping (Data) -> Void) { open(deliver: deliver, dropped: {}) }
        func open(deliver: @escaping (Data) -> Void, dropped: @escaping () -> Void) {
            openCount += 1
            self.deliver = deliver
            self.dropped = dropped
        }
        func receive(_ message: [String: Any]) { sent.append(message) }
        func close() {}
    }

    @Test func wsAdmissionRejectionRetainsPromptAfterDisconnectAndStopsAutoReconnect() {
        let socket = StubRejectionSocket()
        let live = LiveConnection()
        live.makeLocalForTests = { socket }
        live.appBuild = 100
        live.clientProtocol = 1
        live.minHubProtocol = 1
        var connectedCalls = 0
        var receivedEvents: [ServerEvent] = []
        live.onConnected = { connectedCalls += 1 }
        live.onEvent = { receivedEvents.append($0) }

        live.connect(.demo)
        #expect(socket.openCount == 1)

        // 1. 6-field diagnostic hello -> must not transition to connected or send client_hello.
        socket.deliver?(Data(#"{"build":200,"min_app_build":0,"min_client_protocol":2,"protocol":2,"server_version":"2.0.0","type":"hello"}"#.utf8))
        #expect(connectedCalls == 0 && receivedEvents.isEmpty && socket.sent.isEmpty)
        #expect(live.state == .connecting && live.incompatible == .appTooOld && live.rejectedHello?.minClientProtocol == 2)

        // 2. Admission error frame.
        socket.deliver?(Data(#"{"type":"error","code":"app_too_old","error":"Please update Persona to reconnect."}"#.utf8))
        #expect(live.incompatible == .appTooOld && live.incompatibleMessage == "Please update Persona to reconnect.")

        // 3. Close 1008 (policyViolation) -> failed state, retained notice, NO auto-reconnect.
        live.handleSocketFailure(URLError(.networkConnectionLost), gen: live.generation, response: nil,
                                 closeCode: .policyViolation, closeReason: "app_too_old")
        #expect(live.state == .failed("Please update Persona to reconnect."))
        #expect(live.incompatible == .appTooOld && live.nextTry == nil && !live.inGrace)

        // Automatic triggers must not reopen an incompatible socket.
        live.ensureConnected()
        live.reconnectNow()
        live.reroute()
        #expect(socket.openCount == 1)

        // Notice stays available even while disconnected.
        #expect(HubNotice.of(nil, compat: live.incompatible, dismissed: []) == .appTooOld)

        // Explicit user Retry Now clears incompatibility and attempts again.
        live.reconnectNow(force: true)
        #expect(live.incompatible == .ok && socket.openCount == 2)
    }

    @Test func wsAdmissionRejectionWithZeroAppBuildClassifiesSixFieldHelloDirectlyWithoutConnecting() {
        let socket = StubRejectionSocket()
        let live = LiveConnection()
        live.makeLocalForTests = { socket }
        live.appBuild = 0
        live.clientProtocol = 1
        live.minHubProtocol = 1
        var connectedCalls = 0
        var receivedEvents: [ServerEvent] = []
        live.onConnected = { connectedCalls += 1 }
        live.onEvent = { receivedEvents.append($0) }

        live.connect(.demo)
        #expect(socket.openCount == 1)

        // 6-field diagnostic hello with min_app_build > 0 and appBuild == 0 must not enter .connected or send client_hello.
        socket.deliver?(Data(#"{"build":200,"min_app_build":120,"min_client_protocol":1,"protocol":2,"server_version":"2.0.0","type":"hello"}"#.utf8))
        #expect(connectedCalls == 0 && receivedEvents.isEmpty && socket.sent.isEmpty)
        #expect(live.state == .connecting && live.incompatible == .appTooOld && live.rejectedHello?.minAppBuild == 120)

        socket.deliver?(Data(#"{"type":"error","code":"app_too_old","error":"Please update Persona to reconnect."}"#.utf8))
        live.handleSocketFailure(URLError(.networkConnectionLost), gen: live.generation, response: nil,
                                 closeCode: .policyViolation, closeReason: "app_too_old")
        #expect(live.state == .failed("Please update Persona to reconnect."))
        #expect(live.incompatible == .appTooOld && live.nextTry == nil && !live.inGrace)
        live.ensureConnected()
        live.reconnectNow()
        live.reroute()
        #expect(socket.openCount == 1)
    }

    @Test func authenticatedHelloWithZeroAppBuildConnectsNormally() {
        let payloads = [
            #"{"type":"hello","hub_id":"hub-1","features":["counts_view"],"build":200,"protocol":1,"min_app_build":120,"min_client_protocol":1}"#,
            #"{"type":"hello","hub_id":"hub-1","features":[],"build":200,"protocol":1,"min_app_build":120,"min_client_protocol":1}"#,
            #"{"type":"hello","features":["counts_view"],"build":200,"protocol":1,"min_app_build":120,"min_client_protocol":1}"#,
        ]
        for payload in payloads {
            let socket = StubRejectionSocket()
            let live = LiveConnection()
            live.makeLocalForTests = { socket }
            live.appBuild = 0
            live.clientProtocol = 1
            live.minHubProtocol = 1
            var connectedCalls = 0
            var receivedHello = false
            live.onConnected = { connectedCalls += 1 }
            live.onEvent = { event in
                if case .hello = event { receivedHello = true }
            }

            live.connect(.demo)
            socket.deliver?(Data(payload.utf8))
            #expect(live.state == .connected)
            #expect(live.incompatible == .ok)
            #expect(live.rejectedHello == nil)
            #expect(connectedCalls == 1)
            #expect(receivedHello)
            #expect(socket.sent.first?["type"] as? String == "client_hello")
        }
    }

    @Test func http409AdmissionRefusalRetainsIncompatibilityAndHaltsReconnects() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/todos") { _ in
            throw APIError(status: 409, message: "Hub is too old for this app.", fields: ["code": "hub_too_old"])
        }
        let socket = StubRejectionSocket()
        let live = LiveConnection()
        live.makeLocalForTests = { socket }
        live.connect(.demo)
        var client = hub.client
        client.onIncompatibility = { compat, message in
            Task { @MainActor in
                live.reportHTTPIncompatibility(compat, message: message)
            }
        }
        do {
            _ = try await client.todos()
            Issue.record("expected HTTP 409 hub_too_old")
        } catch let error as APIError {
            #expect(error.hubCompat == .hubTooOld)
        } catch {
            Issue.record("unexpected error: \(error)")
        }
        let deadline = ContinuousClock.now + .seconds(2)
        while live.incompatible == .ok && ContinuousClock.now < deadline {
            try? await Task.sleep(for: .milliseconds(10))
        }
        #expect(live.incompatible == .hubTooOld)
        #expect(live.incompatibleMessage == "Hub is too old for this app.")
        #expect(live.nextTry == nil)
        #expect(live.state == .failed("Hub is too old for this app."))
        live.ensureConnected()
        live.reconnectNow()
        #expect(socket.openCount == 1)
    }

    @Test func upgradeChecksDecodeInitiatingClientAndPopulateSelfLockWarning() async throws {
        let selfLockPayload = #"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":true,"state":"available","busy":[],"auto":true,"auto_notice":false,"confirmed":true,
          "latest":{"version":"v2.0.0","build":200,"notes":"  Bridge notes:\ncurl -fsSL https://example.com/install.sh | sh  ","newer":true,"bad":false},
          "confirm_client_compat":"token-self-lock",
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":2,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":1,"previously_incompatible_count":0,
            "affected_clients":[
              {"name":"This iPhone","platform":"ios","version":"1.2","build":"12","online":true,"previously_incompatible":false,"collapsed":false}
            ],
            "checks":[
              {"category":"client","severity":"warning","code":"client_incompatible","affected":["initiating_client","active_clients"],"next_step":"update_client"}
            ]
          }
        }
        """#
        let decoded = try status(selfLockPayload)
        #expect(decoded.affectsInitiatingClient)
        #expect(decoded.upgrade?.affectsInitiatingClient == true)
        #expect(decoded.upgrade?.checks.first?.affected == ["initiating_client", "active_clients"])
        #expect(decoded.upgrade?.checks.first?.affectsInitiatingClient == true)
        let warning = try #require(HubUpdatePresentation.initiatingClientLockoutWarning(for: decoded))
        #expect(warning == String(localized: "This device will disconnect after the upgrade and can't roll back. Update the Persona app on this device first."))
        #expect(HubUpdatePresentation.upgradeRiskBanner(for: decoded)?.selfLockWarning == warning)
        #expect(HubUpdatePresentation.releaseNotes(for: decoded) == "Bridge notes:\ncurl -fsSL https://example.com/install.sh | sh")

        let hub = FakeHub()
        hub.on("POST", "/api/v1/hub/update") { _ in
            throw APIError(status: 409, message: "client compatibility confirmation required", rawBody: Data(selfLockPayload.utf8))
        }
        let m = model(hub)
        m.apply(try status(Self.available))
        #expect(await m.update(now: false) == false)
        let pending = try #require(m.pendingClientCompat)
        #expect(pending.affectsInitiatingClient)
        #expect(pending.selfLockWarning == warning)
        #expect(m.latestNotes == "Bridge notes:\ncurl -fsSL https://example.com/install.sh | sh")

        // Redacted broadcast omitting `checks` for the same candidate keeps the authorized `initiating_client` check.
        let redactedEvent = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":true,"state":"available",
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":3,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":1,"previously_incompatible_count":0
          }
        }
        """#)
        let merged = decoded.mergingRedactedEvent(redactedEvent)
        #expect(merged.affectsInitiatingClient)
        #expect(merged.upgrade?.checks.first?.affected == ["initiating_client", "active_clients"])

        // When only other clients are affected (no `initiating_client`), self-lockout warning stays nil.
        let otherClientsOnly = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":true,"state":"available",
          "confirm_client_compat":"token-other",
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":2,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":1,"previously_incompatible_count":0,
            "checks":[{"category":"client","severity":"warning","code":"client_incompatible","affected":["active_clients"],"next_step":"update_client"}]
          }
        }
        """#)
        #expect(!otherClientsOnly.affectsInitiatingClient)
        #expect(HubUpdatePresentation.initiatingClientLockoutWarning(for: otherClientsOnly) == nil)
        #expect(HubUpdatePresentation.upgradeRiskBanner(for: otherClientsOnly)?.selfLockWarning == nil)
        let otherConfirm = HubUpdateModel.ClientCompatConfirmation(status: otherClientsOnly, token: "token-other", now: false, target: nil)
        #expect(!otherConfirm.affectsInitiatingClient && otherConfirm.selfLockWarning == nil)
    }

    @Test func hardBlockBannerPreservesSelectableReleaseNotesAndTrimsBlankNotes() throws {
        let bridgeBlocked = try status(#"""
        {
          "version":"v0.16.0","build":100,"channel":"release","can_update":false,"state":"available",
          "error":"Bridge release required before upgrading further.",
          "latest":{"version":"v0.22.0-bridge","build":220,"notes":"Install bridge first:\ncurl -fsSL https://example.com/bridge.sh | sh","newer":true,"bad":false},
          "upgrade":{
            "epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":3,"risk":"hard_block",
            "checks":[{"category":"db","severity":"blocking","code":"database_incompatible","affected":["hub_database"],"next_step":"check_backup"}]
          }
        }
        """#)
        let banner = try #require(HubUpdatePresentation.upgradeRiskBanner(for: bridgeBlocked))
        #expect(banner.kind == .hardBlock)
        #expect(banner.notes == "Install bridge first:\ncurl -fsSL https://example.com/bridge.sh | sh")

        let blankNotes = try status(#"""
        {
          "version":"v0.16.0","build":100,"channel":"release","can_update":false,"state":"available",
          "latest":{"version":"v0.22.0-bridge","build":220,"notes":"  \n\t  ","newer":true,"bad":false},
          "upgrade":{"epoch":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":3,"risk":"hard_block"}
        }
        """#)
        #expect(HubUpdatePresentation.releaseNotes(for: blankNotes) == nil)
        #expect(HubUpdatePresentation.upgradeRiskBanner(for: blankNotes)?.notes == nil)
    }

    @Test func hubNoticeDistinguishesHardBlockClientCompatPausedAndManualWarning() throws {
        let paused = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":true,"state":"available","busy":[],"auto":true,"auto_notice":false,"confirmed":true,
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{
            "epoch":"11111111111111111111111111111111","revision":2,"candidate_id":"22222222222222222222222222222222",
            "risk":"client_compat_warning","newly_incompatible_count":2,"previously_incompatible_count":1
          }
        }
        """#)
        let pausedNotice = HubNotice.clientCompatPaused(version: "v2.0.0", build: 200, count: 2)
        #expect(HubNotice.of(paused, compat: .ok, dismissed: []) == pausedNotice)
        #expect(pausedNotice.dismissKey == "clientCompatPaused:v2.0.0:200:2")
        #expect(HubNotice.of(paused, compat: .ok, dismissed: [try #require(pausedNotice.dismissKey)]) == nil)

        // Increasing affected client count or switching to manual mode surfaces the updated notice.
        var morePaused = paused
        morePaused.upgrade?.newlyIncompatibleCount = 3
        #expect(HubNotice.of(morePaused, compat: .ok, dismissed: [try #require(pausedNotice.dismissKey)])
            == .clientCompatPaused(version: "v2.0.0", build: 200, count: 3))

        var manualWarning = paused
        manualWarning.auto = false
        let manualNotice = HubNotice.clientCompatWarning(version: "v2.0.0", build: 200, count: 2)
        #expect(HubNotice.of(manualWarning, compat: .ok, dismissed: [try #require(pausedNotice.dismissKey)]) == manualNotice)
        #expect(manualNotice.dismissKey == "clientCompatWarning:v2.0.0:200:2")
        #expect(HubNotice.of(manualWarning, compat: .ok, dismissed: [try #require(manualNotice.dismissKey)]) == nil)

        // Held + auto + client_compat_warning stays clientCompatPaused rather than falling back to .available.
        var heldPaused = paused
        heldPaused.latest?.held = "held"
        #expect(HubNotice.of(heldPaused, compat: .ok, dismissed: []) == pausedNotice)

        // Count falls back from newlyIncompatibleCount -> previouslyIncompatibleCount -> affectedClients.count -> 0.
        var prevOnly = paused
        prevOnly.upgrade?.newlyIncompatibleCount = 0
        prevOnly.upgrade?.previouslyIncompatibleCount = 1
        #expect(HubNotice.of(prevOnly, compat: .ok, dismissed: []) == .clientCompatPaused(version: "v2.0.0", build: 200, count: 1))

        var clientsOnly = prevOnly
        clientsOnly.upgrade?.previouslyIncompatibleCount = 0
        clientsOnly.upgrade?.affectedClients = [
            .init(name: "Phone", platform: "ios", online: true),
            .init(name: "Mac", platform: "macos", online: false),
        ]
        #expect(HubNotice.of(clientsOnly, compat: .ok, dismissed: []) == .clientCompatPaused(version: "v2.0.0", build: 200, count: 2))

        var zeroCount = manualWarning
        zeroCount.upgrade?.newlyIncompatibleCount = 0
        zeroCount.upgrade?.previouslyIncompatibleCount = 0
        zeroCount.upgrade?.affectedClients = []
        #expect(HubNotice.of(zeroCount, compat: .ok, dismissed: []) == .clientCompatWarning(version: "v2.0.0", build: 200, count: 0))

        // Non-installable client_compat_warning (without hard block) emits no notice.
        var cannotUpdateWarning = paused
        cannotUpdateWarning.canUpdate = false
        #expect(!cannotUpdateWarning.installable && cannotUpdateWarning.hasClientCompatWarning)
        #expect(HubNotice.of(cannotUpdateWarning, compat: .ok, dismissed: []) == nil)

        // Hard block emits .upgradeBlocked even when can_update / installable is false, and dismissal tracks version/build.
        let hardBlocked = try status(#"""
        {
          "version":"v1.0.0","build":100,"channel":"release","can_update":false,"state":"available","busy":[],"auto":true,"auto_notice":false,"confirmed":true,
          "latest":{"version":"v2.0.0","build":200,"newer":true,"bad":false},
          "upgrade":{"epoch":"11111111111111111111111111111111","revision":3,"risk":"hard_block"}
        }
        """#)
        let blockedNotice = HubNotice.upgradeBlocked(version: "v2.0.0", build: 200)
        #expect(!hardBlocked.installable && hardBlocked.isHardBlocked)
        #expect(HubNotice.of(hardBlocked, compat: .ok, dismissed: []) == blockedNotice)
        #expect(blockedNotice.dismissKey == "upgradeBlocked:v2.0.0:200")
        #expect(HubNotice.of(hardBlocked, compat: .ok, dismissed: [try #require(blockedNotice.dismissKey)]) == nil)

        var newerBlocked = hardBlocked
        newerBlocked.latest?.version = "v2.0.1"
        newerBlocked.latest?.build = 201
        #expect(HubNotice.of(newerBlocked, compat: .ok, dismissed: [try #require(blockedNotice.dismissKey)])
            == .upgradeBlocked(version: "v2.0.1", build: 201))

        // Recovery lock also emits .upgradeBlocked even if upgrade.risk was client_compat_warning.
        var recoveryBlocked = paused
        recoveryBlocked.upgrade?.attempt = .init(phase: "recovery_blocked")
        #expect(HubNotice.of(recoveryBlocked, compat: .ok, dismissed: []) == blockedNotice)

        // Clearing the block or compat warning for the same build still surfaces .available.
        var cleared = manualWarning
        cleared.upgrade = nil
        #expect(HubNotice.of(cleared, compat: .ok, dismissed: [
            try #require(blockedNotice.dismissKey),
            try #require(pausedNotice.dismissKey),
            try #require(manualNotice.dismissKey),
        ]) == .available(version: "v2.0.0", build: 200))

        // Rolled back takes priority; dismissing rolledBack reveals the candidate notice beneath it.
        var rolledBackBlocked = hardBlocked
        rolledBackBlocked.state = "rolled_back"
        rolledBackBlocked.error = "boot failed"
        let rolledBackNotice = HubNotice.rolledBack("boot failed", build: 200)
        #expect(HubNotice.of(rolledBackBlocked, compat: .ok, dismissed: []) == rolledBackNotice)
        #expect(HubNotice.of(rolledBackBlocked, compat: .ok, dismissed: [try #require(rolledBackNotice.dismissKey)]) == blockedNotice)

        // Bad candidates and hidden update notices suppress all three variants.
        for base in [paused, manualWarning, hardBlocked] {
            var bad = base
            bad.latest?.bad = true
            #expect(HubNotice.of(bad, compat: .ok, dismissed: []) == nil)

            var hidden = base
            hidden.hideUpdateNotice = true
            #expect(HubNotice.of(hidden, compat: .ok, dismissed: []) == nil)
        }

        // Docker channel remains .newImage even if upgrade metadata is present.
        var dockerBlocked = hardBlocked
        dockerBlocked.channel = "docker"
        #expect(HubNotice.of(dockerBlocked, compat: .ok, dismissed: []) == .newImage(version: "v2.0.0"))
    }

    @Test func hubNoticeRowPresentationUsesWarningStyleAndReviewActionForBlockedAndCompatNotices() {
        let blocked = HubNotice.upgradeBlocked(version: "v2.0.0", build: 200)
        let blockedEmpty = HubNotice.upgradeBlocked(version: "", build: 200)
        let pausedZero = HubNotice.clientCompatPaused(version: "v2.0.0", build: 200, count: 0)
        let pausedOne = HubNotice.clientCompatPaused(version: "v2.0.0", build: 200, count: 1)
        let pausedMany = HubNotice.clientCompatPaused(version: "v2.0.0", build: 200, count: 3)
        let warnZero = HubNotice.clientCompatWarning(version: "v2.0.0", build: 200, count: 0)
        let warnOne = HubNotice.clientCompatWarning(version: "v2.0.0", build: 200, count: 1)
        let warnMany = HubNotice.clientCompatWarning(version: "v2.0.0", build: 200, count: 3)
        let available = HubNotice.available(version: "v2.0.0", build: 200)

        for notice in [blocked, pausedOne, warnOne] {
            #expect(HubNoticeRow.isWarning(notice))
            #expect(HubNoticeRow.symbol(notice) == Theme.Icon.error)
            #expect(HubNoticeRow.actionKind(notice) == .review)
        }
        #expect(!HubNoticeRow.isWarning(available))
        #expect(HubNoticeRow.symbol(available) == Theme.Icon.hubUpdate)
        #expect(HubNoticeRow.actionKind(available) == .update)

        #expect(HubNoticeRow.text(blocked) == String(localized: "Persona server update blocked: \("v2.0.0")"))
        #expect(HubNoticeRow.text(blockedEmpty) == String(localized: "Persona server update blocked"))
        #expect(HubNoticeRow.text(pausedZero) == String(localized: "Auto-update to \("v2.0.0") paused: older apps need an update first"))
        #expect(HubNoticeRow.text(pausedOne) == String(localized: "Auto-update to \("v2.0.0") paused: 1 older app needs an update"))
        #expect(HubNoticeRow.text(pausedMany) == String(localized: "Auto-update to \("v2.0.0") paused: \(3) older apps need an update"))
        #expect(HubNoticeRow.text(warnZero) == String(localized: "Update older apps before upgrading to \("v2.0.0")"))
        #expect(HubNoticeRow.text(warnOne) == String(localized: "Update 1 older app before upgrading to \("v2.0.0")"))
        #expect(HubNoticeRow.text(warnMany) == String(localized: "Update \(3) older apps before upgrading to \("v2.0.0")"))
    }
}
