import CoreGraphics
import Foundation
import ImageIO
import Testing
import UIKit
import UniformTypeIdentifiers
@testable import Persona
import PersonaWire

/// Shared online-meeting artifacts, minutes citations, live refresh, and Feishu meeting bot device labeling
/// (`nwverse/persona#25390`, iOS follow-up to `#25440`).
@MainActor struct RecordingArtifactsTests {
    private static let samplePNG: Data = {
        let size = CGSize(width: 40, height: 30)
        let renderer = UIGraphicsImageRenderer(size: size)
        return renderer.image { ctx in
            UIColor.systemBlue.setFill()
            ctx.fill(CGRect(origin: .zero, size: size))
        }.pngData() ?? Data()
    }()

    private func path(_ id: UUID, _ route: String) -> String {
        "/api/v1/recordings/\(id.uuidString.lowercased())/\(route)"
    }

    private func until(_ what: String, _ done: () -> Bool, sourceLocation: SourceLocation = #_sourceLocation) async {
        for _ in 0..<500 {
            if done() { return }
            try? await Task.sleep(for: .milliseconds(10))
        }
        #expect(done(), "timed out waiting: \(what)", sourceLocation: sourceLocation)
    }

    // MARK: 1. RecordingArtifact decoding

    @Test func decodeArtifactsListSortsAndSkipsMalformed() throws {
        let json = """
        {
          "artifacts": [
            {
              "n": 2,
              "id": "chat-img-2",
              "kind": "image",
              "source": "chat",
              "at": 120.5,
              "shared_at": "2026-12-07T09:02:00Z",
              "sharer": "Maya Lin",
              "title": "Rollout Topology",
              "caption": "Staging regions",
              "note": "Regional failover diagram",
              "has_image": true,
              "mime": "image/png",
              "width": 640,
              "height": 480,
              "cited": true,
              "added_at": "2026-12-07T09:02:05Z"
            },
            {
              "n": 0,
              "id": "bad-zero-n",
              "kind": "doc"
            },
            {
              "n": 3,
              "id": "   ",
              "kind": "doc"
            },
            "not-an-object",
            {
              "n": 1,
              "id": "ms-doc-1",
              "kind": "doc",
              "source": "magic_share",
              "at": -5,
              "shared_at": "2026-12-07T09:00:30Z",
              "ended_at": "2026-12-07T09:05:00Z",
              "sharer": "Alex Chen",
              "share_id": "share-101",
              "title": "Q3 Launch Checklist",
              "url": "https://example.com/docs/checklist",
              "content": "1. Verify migration\\n2. Confirm rollback",
              "unreadable_reason": "ignored because content exists",
              "has_image": false,
              "cited": true
            },
            {
              "n": 3,
              "id": "ms-unreadable",
              "url": "https://example.com/docs/restricted",
              "unreadable_reason": "Missing document read permission"
            }
          ]
        }
        """
        let list = try #require(RecordingArtifact.decodeList(from: Data(json.utf8)))
        #expect(list.map(\.n) == [1, 2, 3])

        let first = list[0]
        #expect(first.id == "ms-doc-1")
        #expect(first.kind == "doc")
        #expect(first.source == "magic_share")
        #expect(first.at == 0)
        #expect(first.sharer == "Alex Chen")
        #expect(first.shareID == "share-101")
        #expect(first.endedAt == "2026-12-07T09:05:00Z")
        #expect(first.safeURL?.absoluteString == "https://example.com/docs/checklist")
        #expect(first.content?.contains("Verify migration") == true)
        #expect(first.cited)
        #expect(!first.showsUnreadableReason, "unreadable_reason hidden when content is present")

        let second = list[1]
        #expect(second.kind == "image")
        #expect(second.source == "chat")
        #expect(second.at == 120.5)
        #expect(second.hasImage)
        #expect(second.mime == "image/png")
        #expect(second.width == 640 && second.height == 480)
        #expect(second.caption == "Staging regions")
        #expect(second.note == "Regional failover diagram")
        #expect(second.iconSymbol == Theme.Icon.photo)

        let third = list[2]
        #expect(third.kind == "doc", "defaults to doc")
        #expect(third.source == "magic_share", "defaults to magic_share")
        #expect(third.displayTitle == "https://example.com/docs/restricted")
        #expect(third.showsUnreadableReason)
    }

    @Test func decodeArtifactsListHandlesNullEmptyAndInvalidPayloads() {
        #expect(RecordingArtifact.decodeList(from: Data(#"{"artifacts":[]}"#.utf8)) == [])
        #expect(RecordingArtifact.decodeList(from: Data(#"{"artifacts":null}"#.utf8)) == [])
        #expect(RecordingArtifact.decodeList(from: Data(#"{}"#.utf8)) == nil)
        #expect(RecordingArtifact.decodeList(from: Data(#"{"artifacts":"bad"}"#.utf8)) == nil)
        #expect(RecordingArtifact.decodeList(from: Data("not json".utf8)) == nil)
    }

    // MARK: 2. Safe http(s)-only link validation

    @Test func safeURLAllowsOnlySafeHTTPAndHTTPS() {
        #expect(RecordingArtifactLink.safeURL("https://example.com/docs/q3")?.absoluteString == "https://example.com/docs/q3")
        #expect(RecordingArtifactLink.safeURL("  http://example.com/path?x=1#top  ")?.absoluteString == "http://example.com/path?x=1#top")
        #expect(RecordingArtifactLink.safeURL("HTTPS://EXAMPLE.COM/spec")?.scheme?.lowercased() == "https")

        let unsafe = [
            nil,
            "",
            "   ",
            "javascript:alert(1)",
            "file:///etc/passwd",
            "data:text/html,<h1>x</h1>",
            "persona://open/session",
            "ftp://example.com/file.txt",
            "https://user:pass@example.com/doc",
            "https://example.com@evil.example/doc",
            "https://evil.example\\@example.com/doc",
            "https://example.com/line\nbreak",
            "https://example.com/tab\tchar",
            "https://",
            "example.com/no-scheme",
        ]
        for raw in unsafe {
            #expect(RecordingArtifactLink.safeURL(raw) == nil, "must reject: \(String(describing: raw))")
        }
    }

    // MARK: 3. Feishu meeting bot device label

    @Test func larkDeviceMapsToFeishuMeetingBotNotPhoneOrComputer() throws {
        let lark = RecordingDeviceLabel.title(for: "lark")
        let phone = RecordingDeviceLabel.title(for: "phone")
        let computer = RecordingDeviceLabel.title(for: "computer")
        let watch = RecordingDeviceLabel.title(for: "watch")

        #expect(!lark.isEmpty)
        #expect(lark != phone)
        #expect(lark != computer)
        #expect(lark != watch)
        #expect(MeetingElsewhere.device("lark") == lark)

        // Verify localizations in Localizable.xcstrings include en, ja, and zh-Hans for Feishu meeting bot.
        let xcstrings = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .appending(path: "Shared/Localization/Localizable.xcstrings")
        let root = try JSONSerialization.jsonObject(with: Data(contentsOf: xcstrings)) as? [String: Any]
        let strings = try #require(root?["strings"] as? [String: Any])
        let entry = try #require(strings["Feishu meeting bot [Meeting Device]"] as? [String: Any])
        let locs = try #require(entry["localizations"] as? [String: Any])
        func value(_ lang: String) -> String? {
            ((locs[lang] as? [String: Any])?["stringUnit"] as? [String: Any])?["value"] as? String
        }
        #expect(value("en") == "Feishu meeting bot")
        #expect(value("ja") == "Feishu 会議ボット")
        #expect(value("zh-Hans") == "飞书会议机器人")
    }

    @Test func minutesAnswerAndKBDetailDecodeLarkDeviceMinutesAndSegments() throws {
        let detailJSON = """
        {
          "detail": {
            "kind": "recordings",
            "id": "00000000-0000-0000-0000-000000025441",
            "path": "recordings/00000000-0000-0000-0000-000000025441",
            "meta": {
              "kind": "meeting",
              "device": "lark",
              "minutes_state": "ready",
              "started_at": "2026-12-07T09:00:00Z",
              "duration_sec": 1800,
              "trimmed_at": "2026-12-14T09:00:00Z"
            },
            "minutes": {
              "title": "Architecture Review",
              "points": [{"text": "Reviewed launch doc", "at": 45, "artifact": 1}],
              "references": [
                {"n": 1, "kind": "doc", "title": "Launch Plan", "url": "https://example.com/plan", "sharer": "Alex", "at": 40, "cited": true}
              ]
            },
            "segments": [
              {"start": 10, "end": 20, "text": "Hello team"},
              {"start": 21, "end": 25, "text": "echo line", "echo": true},
              {"start": 45, "end": 55, "text": "Let's check the launch plan"}
            ]
          }
        }
        """
        let answer = try JSON.decoder.decode(RecordingMinutesModel.Answer.self, from: Data(detailJSON.utf8))
        #expect(answer.detail.meta?.device == "lark")
        #expect(answer.detail.minutes?.points.first?.artifact == 1)
        #expect(answer.detail.minutes?.references?.count == 1)

        let kb = try JSON.decoder.decode(KBDetailResponse.self, from: Data(detailJSON.utf8))
        let recMeta = try #require(kb.detail.recordingMeta)
        #expect(recMeta.device == "lark")
        #expect(recMeta.deviceLabel == RecordingDeviceLabel.title(for: "lark"))
        #expect(recMeta.durationSeconds == 1800)
        #expect(recMeta.isTrimmed)
        #expect(kb.detail.recordingSentences.map(\.text) == ["Hello team", "Let's check the launch plan"])
        #expect(kb.detail.minutes?.references?.first?.title == "Launch Plan")
    }

    // MARK: 4. Minutes artifact citations & references decoding + cards view model

    @Test func minutesDecodesArtifactCitationsAndReferencesDefensively() throws {
        let json = """
        {
          "version": 3,
          "title": "Q3 Launch Review",
          "points": [
            {"text": "Staging passed", "at": 15, "who": "Alex", "artifact": 1},
            {"text": "Bad zero artifact ignored", "at": 20, "artifact": 0},
            {"text": "Bad string artifact ignored", "at": 25, "artifact": "2"}
          ],
          "decisions": [
            {"text": "Keep 0.2% rollback threshold", "at": 75, "artifact": 1}
          ],
          "actions": [
            {"id": "a1", "what": "Publish migration guide", "who": "Alex", "by": "Wed", "at": 210, "artifact": 1}
          ],
          "open": [
            {"text": "Vendor security timeline", "at": 248, "artifact": 3}
          ],
          "overview": {
            "headline": "Launch gates passed",
            "conclusions": [
              {"text": "Rollback threshold stays at 0.2%", "strong": ["0.2%"], "at": 75, "artifact": 1},
              {"text": "Invalid conclusion artifact ignored", "at": 80, "artifact": -2}
            ],
            "groups": [
              {
                "title": "Release",
                "topics": [
                  {
                    "title": "Gates",
                    "icon": "release",
                    "bullets": [
                      {"text": "Staging passed", "at": 15, "who": "Alex", "artifact": 1},
                      {"text": "Keep 0.2% rollback threshold", "at": 75, "decision": true, "artifact": 2},
                      {"text": "Non-integer artifact dropped cleanly", "at": 90, "artifact": 1.5}
                    ]
                  }
                ]
              }
            ]
          },
          "references": [
            {"n": 3, "kind": "doc", "title": "Vendor Security", "url": "javascript:alert(1)", "sharer": "Jordan", "at": 248, "cited": false, "unreadable_reason": "No read scope"},
            {"n": 0, "kind": "doc", "title": "Invalid zero"},
            {"n": 2, "kind": "image", "title": "Rollout Topology", "sharer": "Maya", "at": 162, "cited": true, "has_image": true},
            {"n": 1, "kind": "doc", "title": "Q3 Checklist", "url": "https://example.com/docs/checklist", "sharer": "Alex", "at": 75, "cited": true}
          ]
        }
        """
        let minutes = try JSON.decoder.decode(RecordingMinutes.self, from: Data(json.utf8))
        #expect(minutes.points.map(\.artifact) == [1, nil, nil])
        #expect(minutes.decisions.map(\.artifact) == [1])
        #expect(minutes.actions.map(\.artifact) == [1])
        #expect(minutes.openQuestions.map(\.artifact) == [3])

        let overview = try #require(minutes.overview)
        #expect(overview.conclusions.map(\.artifact) == [1, nil])
        let bullets = try #require(overview.groups.first?.topics.first?.bullets)
        #expect(bullets.map(\.artifact) == [1, 2, nil])

        let refs = try #require(minutes.references)
        #expect(refs.map(\.n) == [1, 2, 3])
        #expect(refs[0].safeURL?.absoluteString == "https://example.com/docs/checklist")
        #expect(refs[1].hasImage == true)
        #expect(refs[2].safeURL == nil, "unsafe URL in reference rejected")
        #expect(refs[2].unreadableReason == "No read scope")

        // Round-trip encode/decode preserves artifact citations and references.
        let roundTrip = try JSON.decoder.decode(RecordingMinutes.self, from: JSON.encoder.encode(minutes))
        #expect(roundTrip.points.first?.artifact == 1)
        #expect(roundTrip.overview?.conclusions.first?.artifact == 1)
        #expect(roundTrip.references?.map(\.n) == [1, 2, 3])

        // View-model projection (`RecordingMinutesCards.summary`) propagates citations and builds O(1) lookup.
        let summary = RecordingMinutesCards.summary(minutes, sentences: [])
        #expect(summary.references.map(\.n) == [1, 2, 3])
        #expect(summary.referencesByNumber[1]?.title == "Q3 Checklist")
        #expect(summary.referencesByNumber[3]?.unreadableReason == "No read scope")
        #expect(summary.overview?.conclusions.map(\.artifact) == [1, nil])
        #expect(summary.overview?.groups.first?.topics.first?.bullets.map(\.artifact) == [1, 2, nil])
        #expect(summary.cards.first { $0.kind == .points }?.items.first?.artifact == 1)
        #expect(summary.cards.first { $0.kind == .decisions }?.items.first?.artifact == 1)
        #expect(summary.cards.first { $0.kind == .actions }?.items.first?.artifact == 1)
        #expect(summary.cards.first { $0.kind == .open }?.items.first?.artifact == 3)

        // Legacy Markdown includes inline [M<n>] and Referenced material without unsafe URLs.
        let markdown = minutes.text(title: "Fallback")
        #expect(markdown.contains("[M1]"))
        #expect(markdown.contains("https://example.com/docs/checklist"))
        #expect(!markdown.contains("javascript:alert"))
        #expect(markdown.contains("No read scope"))
    }

    // MARK: 5. MeetingArtifacts store: fetch, full-credential image loading, caching, eviction, live events

    @Test func storeFetchesArtifactsAndImagesWithExplicitCredentialsAndEvictsRemovedImages() async throws {
        let recording = UUID()
        let defaultHub = FakeHub()
        let detailHub = FakeHub()

        var servedArtifacts: [[String: Any]] = [
            [
                "n": 1, "id": "doc-1", "kind": "doc", "source": "magic_share", "at": 12,
                "title": "Spec", "url": "https://example.com/spec", "cited": true,
            ],
            [
                "n": 2, "id": "img-2", "kind": "image", "source": "chat", "at": 45,
                "title": "Diagram", "has_image": true, "mime": "image/png", "cited": true,
            ],
        ]
        var imageCalls = 0
        detailHub.on("GET", path(recording, "artifacts")) { _ in
            try JSONSerialization.data(withJSONObject: ["artifacts": servedArtifacts])
        }
        detailHub.on("GET", path(recording, "artifacts/2")) { _ in
            imageCalls += 1
            return Self.samplePNG
        }

        let store = MeetingArtifacts(deps: MeetingArtifacts.Deps(api: { defaultHub.client }))
        let shelf = store.shelf(recording)
        #expect(!shelf.loaded)
        #expect(shelf.items.isEmpty)

        // Pass recording detail's explicit full-credential client (not defaultHub's client).
        let detailClient = detailHub.client.manager(nil)
        let ok = await store.refresh(recording, api: detailClient)
        #expect(ok)
        #expect(shelf.loaded)
        #expect(shelf.items.map(\.n) == [1, 2])
        #expect(shelf.byNumber[2]?.hasImage == true)
        #expect(defaultHub.sent("GET", path(recording, "artifacts")).isEmpty, "must use explicit recording detail client")
        let listReq = try #require(detailHub.sent("GET", path(recording, "artifacts")).first)
        #expect(listReq.headers["x-persona-manager"] == nil, "full credentials without X-Persona-Manager")

        // Load thumbnail and raw bytes via GET /api/v1/recordings/{id}/artifacts/2; second call hits cache.
        let thumb = await store.thumbnail(recording, n: 2, side: 80, api: detailClient)
        #expect(thumb != nil)
        #expect(store.hasThumbnail(recording, n: 2))
        #expect(store.hasCachedData(recording, n: 2))
        let raw = await store.data(recording, n: 2, api: detailClient)
        #expect(raw == Self.samplePNG)
        #expect(imageCalls == 1, "raw bytes cached and reused by viewer")

        // When artifact 2 loses has_image (or is removed), its cached thumbnail and bytes are evicted.
        servedArtifacts = [
            ["n": 1, "id": "doc-1", "kind": "doc", "source": "magic_share", "at": 12, "title": "Spec", "cited": true],
        ]
        _ = await store.refresh(recording, api: detailClient)
        #expect(shelf.items.map(\.n) == [1])
        #expect(!store.hasThumbnail(recording, n: 2))
        #expect(!store.hasCachedData(recording, n: 2))
    }

    @Test func storeHandles404AndLiveArtifactsEventsOnWatchedRecording() async throws {
        let recording = UUID()
        let hub = FakeHub()
        var currentTitle = "Initial Deck"
        var failNext = false
        hub.on("GET", path(recording, "artifacts")) { _ in
            if failNext {
                failNext = false
                throw URLError(.networkConnectionLost)
            }
            return try JSONSerialization.data(withJSONObject: [
                "artifacts": [
                    ["n": 1, "id": "ms-1", "kind": "doc", "source": "magic_share", "at": 30, "title": currentTitle],
                ],
            ])
        }

        let store = MeetingArtifacts(deps: MeetingArtifacts.Deps(api: { hub.client }))
        let shelf = store.shelf(recording)
        let owner = UUID()
        store.watch(recording, by: owner, api: hub.client)
        await until("initial watch load") { shelf.loaded && shelf.items.first?.title == "Initial Deck" }

        // Event without "artifacts" does not re-fetch.
        let before = hub.sent("GET", path(recording, "artifacts")).count
        store.handleLiveEvent(recordingID: recording.uuidString.lowercased(), changed: ["topics"], revs: ["topics": 2])
        try? await Task.sleep(for: .milliseconds(50))
        #expect(hub.sent("GET", path(recording, "artifacts")).count == before)

        // Failed live refresh does not advance rev, so a retry with the same rev still runs.
        currentTitle = "Updated Deck"
        failNext = true
        store.handleLiveEvent(recordingID: recording.uuidString.lowercased(), changed: ["artifacts"], revs: ["artifacts": 2])
        await until("failed attempt executed") { hub.sent("GET", path(recording, "artifacts")).count == before + 1 }
        #expect(shelf.items.first?.title == "Initial Deck")

        store.handleLiveEvent(recordingID: recording.uuidString.lowercased(), changed: ["artifacts"], revs: ["artifacts": 2])
        await until("retry applied updated deck") { shelf.items.first?.title == "Updated Deck" }

        // Older or equal rev is ignored after success.
        let afterSuccess = hub.sent("GET", path(recording, "artifacts")).count
        store.handleLiveEvent(recordingID: recording.uuidString.lowercased(), changed: ["artifacts"], revs: ["artifacts": 2])
        try? await Task.sleep(for: .milliseconds(50))
        #expect(hub.sent("GET", path(recording, "artifacts")).count == afterSuccess)

        // 404 recording_not_found clears listed artifacts and marks loaded.
        let missing = UUID()
        hub.on("GET", path(missing, "artifacts")) { _ in
            throw APIError(status: 404, message: "not found", fields: ["code": "recording_not_found"])
        }
        let missingShelf = store.shelf(missing)
        #expect(await store.refresh(missing))
        #expect(missingShelf.loaded && missingShelf.items.isEmpty)

        store.unwatch(recording, by: owner)
    }

    // MARK: 6. MeetingConversation live refresh (revs.artifacts & meeting_live changed)

    @Test func meetingConversationRefreshesArtifactsFromLiveRevsAndMeetingLiveEvents() async throws {
        let recording = UUID()
        let hub = FakeHub()
        var artifactsRev: Int64 = 1
        var liveQueries: [String] = []
        hub.on("GET", path(recording, "live")) { req in
            liveQueries.append(req.query["parts"] ?? "")
            return try JSONSerialization.data(withJSONObject: [
                "private": false,
                "revs": ["artifacts": artifactsRev],
            ])
        }

        var readCalls = 0
        var succeed = false
        let conv = MeetingConversation(deps: MeetingConversation.Deps(
            api: { hub.client },
            group: { "" },
            now: { .now },
            wait: { _ in },
            readPhotos: { _ in true },
            readArtifacts: { id in
                #expect(id == recording)
                readCalls += 1
                return succeed
            }
        ))

        let owner = UUID()
        conv.watch(recording, by: owner)
        await until("initial live read tried readArtifacts") { readCalls >= 1 }
        // Because readArtifacts returned false, rev must NOT advance to 1 yet.
        #expect(conv.meeting(recording).revs["artifacts"] == nil)

        // Now allow readArtifacts to succeed; meeting_live with changed: ["artifacts"] triggers it without hitting GET .../live?parts=artifacts.
        succeed = true
        let liveCallsBeforeEvent = liveQueries.count
        conv.event(recordingID: recording.uuidString.lowercased(), changed: ["artifacts"], revs: ["artifacts": 2])
        await until("event advanced artifacts rev") { conv.meeting(recording).revs["artifacts"] == 2 }
        #expect(liveQueries.count == liveCallsBeforeEvent, "artifacts-only event must not call GET .../live")
        #expect(liveQueries.allSatisfy { !$0.contains("artifacts") }, "artifacts is never requested in GET .../live?parts=")

        // Mixed event ["artifacts", "private"] calls both readArtifacts and GET .../live?parts=private.
        artifactsRev = 3
        let readsBeforeMixed = readCalls
        conv.event(recordingID: recording.uuidString.lowercased(), changed: ["artifacts", "private"], revs: ["artifacts": 3, "private": 1])
        await until("mixed event read artifacts and private") {
            readCalls > readsBeforeMixed && liveQueries.contains { $0 == "private" }
        }
        #expect(liveQueries.allSatisfy { !$0.contains("artifacts") })
        #expect(conv.meeting(recording).revs["artifacts"] == 3)

        // Direct GET .../live returning a newer revs.artifacts also triggers readArtifacts and advances rev.
        artifactsRev = 4
        let readsBeforeLivePoll = readCalls
        await conv.refresh(recording)
        await until("live poll advanced artifacts rev") {
            readCalls > readsBeforeLivePoll && conv.meeting(recording).revs["artifacts"] == 4
        }

        conv.unwatch(recording, by: owner)
    }

    // MARK: 7. MeetingAfterPart ordering

    @Test func meetingAfterPartShowsSharedMaterialNextToPhotos() {
        #expect(MeetingAfterPart.shown(photos: false, conversation: false) == [.minutes, .transcript])
        #expect(MeetingAfterPart.shown(photos: true, materials: false, conversation: true) == [.minutes, .transcript, .photos, .conversation])
        #expect(MeetingAfterPart.shown(photos: true, materials: true, conversation: true) == [.minutes, .transcript, .photos, .materials, .conversation])
        #expect(MeetingAfterPart.shown(photos: false, materials: true, conversation: false) == [.minutes, .transcript, .materials])
    }
}
