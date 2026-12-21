import Foundation
import os
import Testing
@testable import Persona

private let audioAnchor = Date(timeIntervalSince1970: 1_800_000_000)

private final class AudioTestClock: Sendable {
    private let value = OSAllocatedUnfairLock(initialState: audioAnchor.addingTimeInterval(600))
    var now: Date { value.withLock { $0 } }
    func advance(_ seconds: TimeInterval) { value.withLock { $0 = $0.addingTimeInterval(seconds) } }
}

private func audioRefusal(_ status: Int, _ code: String? = nil) -> APIError {
    var fields: [String: String] = [:]
    if let code { fields["code"] = code }
    return APIError(status: status, message: "refused", fields: fields)
}

/// Fake hub for all-day audio staging: records every `PUT .../audio?from_sample=N`, `POST .../audio/complete`,
/// `PUT /api/v1/recordings/day-audio-upload`, and `GET /api/v1/recordings`; tracks merged `held` sample spans per
/// recording `hubID` and supports injectable failures and in-flight blocking gates.
private final class FakeDayAudioHub: Sendable {
    struct PutCall: Sendable {
        var hubID: String
        var fromSample: Int64
        var byteCount: Int
        var wifiOnly: Bool
        var allowConstrained: Bool
        var body: Data
    }

    struct CompleteCall: Sendable {
        var hubID: String
    }

    private struct State: Sendable {
        var puts: [PutCall] = []
        var completes: [CompleteCall] = []
        var toggleCalls: [Bool] = []
        var heldSpans: [String: [(Int64, Int64)]] = [:]
        var putFailures: [Error] = []
        var completeFailures: [Error] = []
        var toggleFailure: Error?
        var gateHeld = false
        var gateArrived = 0
    }

    private let state = OSAllocatedUnfairLock(initialState: State())

    var putCalls: [PutCall] { state.withLock { $0.puts } }
    var completeCalls: [CompleteCall] { state.withLock { $0.completes } }
    var toggleHistory: [Bool] { state.withLock { $0.toggleCalls } }
    var arrivedAtGate: Int { state.withLock { $0.gateArrived } }

    func failPut(_ error: Error) { state.withLock { $0.putFailures.append(error) } }
    func failComplete(_ error: Error) { state.withLock { $0.completeFailures.append(error) } }
    func setToggleFailure(_ error: Error?) { state.withLock { $0.toggleFailure = error } }
    func holdGate() { state.withLock { $0.gateHeld = true } }
    func releaseGate() { state.withLock { $0.gateHeld = false } }

    func seedHeld(_ hubID: UUID, fromSample: Int64, sampleCount: Int64) {
        state.withLock {
            let key = hubID.uuidString.lowercased()
            $0.heldSpans[key, default: []].append((fromSample, fromSample + sampleCount))
        }
    }

    func handle(_ request: LocalRequest) async throws -> Data {
        if request.method == "PUT", request.path.hasSuffix("/audio") {
            while state.withLock({ $0.gateHeld }) {
                state.withLock { $0.gateArrived += 1 }
                try Task.checkCancellation()
                try await Task.sleep(for: .milliseconds(2))
            }
            try Task.checkCancellation()
        }
        return try handleSync(request)
    }

    private func handleSync(_ request: LocalRequest) throws -> Data {
        if request.method == "PUT", request.path == "/api/v1/recordings/day-audio-upload" {
            let enabled: Bool = {
                guard let body = request.body,
                      let obj = try? JSONSerialization.jsonObject(with: body) as? [String: Any],
                      let value = obj["enabled"] as? Bool else { return false }
                return value
            }()
            return try state.withLock { s in
                if let failure = s.toggleFailure { throw failure }
                s.toggleCalls.append(enabled)
                return try JSONSerialization.data(withJSONObject: ["day_audio_upload": enabled])
            }
        }

        if request.method == "PUT", request.path.hasSuffix("/audio") {
            return try state.withLock { s in
                if !s.putFailures.isEmpty {
                    throw s.putFailures.removeFirst()
                }
                let comps = request.path.split(separator: "/").map(String.init)
                let hubID = comps[3]
                let fromSample = Int64(request.query["from_sample"] ?? "") ?? -1
                let body = request.body ?? Data()
                s.puts.append(PutCall(
                    hubID: hubID,
                    fromSample: fromSample,
                    byteCount: body.count,
                    wifiOnly: request.wifiOnly,
                    allowConstrained: request.allowConstrained,
                    body: body
                ))
                let sampleCount = Int64(body.count / 2)
                s.heldSpans[hubID, default: []].append((fromSample, fromSample + sampleCount))
                let spans = Self.mergedSeconds(for: hubID, in: s.heldSpans)
                return try JSONSerialization.data(withJSONObject: ["held": spans])
            }
        }

        if request.method == "POST", request.path.hasSuffix("/audio/complete") {
            return try state.withLock { s in
                if !s.completeFailures.isEmpty {
                    throw s.completeFailures.removeFirst()
                }
                let comps = request.path.split(separator: "/").map(String.init)
                let hubID = comps[3]
                s.completes.append(CompleteCall(hubID: hubID))
                let spans = Self.mergedSeconds(for: hubID, in: s.heldSpans)
                return try JSONSerialization.data(withJSONObject: [
                    "held": spans,
                    "audio_upload_complete": true,
                    "audio_sealed_at": "2027-01-15T10:00:00Z",
                    "audio_until": "2027-01-17T10:00:00Z",
                ])
            }
        }

        throw audioRefusal(404)
    }

    private static func mergedSeconds(for hubID: String, in heldSpans: [String: [(Int64, Int64)]]) -> [[Double]] {
        let raw = (heldSpans[hubID] ?? []).sorted { ($0.0, $0.1) < ($1.0, $1.1) }
        guard !raw.isEmpty else { return [] }
        var merged: [(Int64, Int64)] = [raw[0]]
        for span in raw.dropFirst() {
            if span.0 <= merged[merged.count - 1].1 {
                merged[merged.count - 1].1 = max(merged[merged.count - 1].1, span.1)
            } else {
                merged.append(span)
            }
        }
        let rate = Double(RecordingDayAudioDecoder.sampleRate)
        return merged.map { [Double($0.0) / rate, Double($0.1) / rate] }
    }
}

/// Test harness for `RecordingDayAudioSync` using isolated temp storage, isolated `UserDefaults`, deterministic
/// synthetic PCM decoding, and fake network/tunnel controls.
@MainActor private final class DayAudioHarness {
    let root = FileManager.default.temporaryDirectory.appendingPathComponent("day-audio-sync-\(UUID().uuidString)", isDirectory: true)
    let suiteName = "persona.test.day-audio.\(UUID().uuidString)"
    let defaults: UserDefaults
    let library: RecordingLibrary
    let store: RecordingDayStore
    let hub = FakeDayAudioHub()
    let clock = AudioTestClock()
    let dayID = UUID()

    var networkKind: MeetingNetworkKind = .unmetered
    var isConstrained = false
    var tunnelStartedAt: Date? = nil
    var meteredUntilAt: Date? = nil
    var onDecode: (@Sendable (Int, URL) async -> Void)?

    init() {
        defaults = UserDefaults(suiteName: suiteName)!
        library = RecordingLibrary(root: root)
        let lib = library, clk = clock
        store = RecordingDayStore(root: root, isDeleted: { lib.isDeletedSnapshot($0) }, now: { clk.now }, writeDelay: 3600)
        library.adoptDay(id: dayID, day: "2027-01-15", timeZone: "Asia/Shanghai", createdAt: audioAnchor)
    }

    deinit {
        UserDefaults(suiteName: suiteName)?.removePersistentDomain(forName: suiteName)
        try? FileManager.default.removeItem(at: root)
    }

    func makeSync(
        staging: Bool = true,
        uploadEnabled: Bool = true,
        wifiOnly: Bool = true
    ) -> RecordingDayAudioSync {
        RecordingDayAudioDefaults.setStagingSupported(staging, defaults)
        RecordingDayAudioDefaults.setUploadEnabled(uploadEnabled, defaults)
        RecordingDayAudioDefaults.setWiFiOnly(wifiOnly, defaults)
        let hub = self.hub
        let client = APIClient(
            config: ServerConfig(url: URL(string: "https://hub.invalid")!, token: "test-token"),
            transport: { try await hub.handle($0) }
        )
        let decodeHook = self.onDecode
        return RecordingDayAudioSync(
            store: store,
            library: library,
            defaults: defaults,
            api: { client },
            now: { [clock] in clock.now },
            audioDays: { 14 },
            appState: RecordingDayForeground(),
            network: { [unowned self] in self.networkKind },
            constrained: { [unowned self] in self.isConstrained },
            tunnel: { [unowned self] in self.tunnelStartedAt },
            meteredUntil: { [unowned self] in self.meteredUntilAt },
            decode: { url, duration in
                let name = url.deletingPathExtension().lastPathComponent
                let seq = Int(name.replacingOccurrences(of: "seg-", with: "")) ?? 0
                if let decodeHook {
                    await decodeHook(seq, url)
                }
                let secs = duration ?? 10.0
                let count = max(1, Int((secs * Double(RecordingDayAudioDecoder.sampleRate)).rounded()))
                // Deterministic tag value per chunk so sliced bytes can be inspected.
                return (0..<count).map { idx in Int16(truncatingIfNeeded: seq * 1000 + (idx % 97)) }
            },
            onDayFinished: { _ in },
            debounce: .zero
        )
    }

    /// Stores a chunk with dummy audio bytes on disk and updates its metadata in `RecordingDayStore`.
    func addChunk(
        seq: Int,
        offsetSeconds: Double,
        duration: Double = 10,
        level: Double? = -25,
        state: RecordingDayChunk.State = .transcribed,
        sentences: [RecordingSentence]? = nil,
        positions: [RecordingDayPosition]? = nil,
        erased: Bool = false,
        lost: Bool = false
    ) async throws {
        let header = RecordingDayHeader(
            recording: dayID,
            recordingStartedAt: audioAnchor,
            tz: "Asia/Shanghai",
            day: "2027-01-15",
            seq: seq,
            startedAt: audioAnchor.addingTimeInterval(offsetSeconds),
            duration: duration,
            level: level
        )
        _ = try store.store(header: header, audio: Data([0x01, 0x02, 0x03, 0x04]))
        await store.update(dayID) { record in
            record.chunks[seq]?.state = state
            record.chunks[seq]?.sentences = sentences
            record.chunks[seq]?.positions = positions
            if erased {
                record.chunks[seq]?.erased = true
                record.chunks[seq]?.hasAudio = false
            }
            if lost {
                record.chunks[seq]?.lost = true
                record.chunks[seq]?.hasAudio = false
            }
        }
    }
}

@MainActor struct RecordingDayAudioSyncTests {
    @Test func defaultsKeepConsentVersionTwoAndOptInOffWithWiFiOnlyOn() {
        #expect(RecordingDayConsent.version == 2, "must never bump consent version on upgrade")
        let suite = "persona.test.defaults.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }

        #expect(RecordingDayAudioDefaults.uploadEnabled(defaults) == false)
        #expect(RecordingDayAudioDefaults.wifiOnly(defaults) == true)
        #expect(RecordingDayAudioDefaults.stagingSupported(defaults) == false)

        var meetingReq = URLRequest(url: URL(string: "https://hub.invalid/api/v1/recordings/test/audio")!)
        meetingReq.keepOnWiFi(true)
        #expect(meetingReq.allowsCellularAccess == false)
        #expect(meetingReq.allowsExpensiveNetworkAccess == false)
        #expect(meetingReq.allowsConstrainedNetworkAccess == true, "meeting transcription keeps existing Low Data Mode behavior")

        var dayReq = URLRequest(url: URL(string: "https://hub.invalid/api/v1/recordings/test/audio")!)
        dayReq.keepOnWiFi(true, allowConstrained: false)
        #expect(dayReq.allowsCellularAccess == false)
        #expect(dayReq.allowsExpensiveNetworkAccess == false)
        #expect(dayReq.allowsConstrainedNetworkAccess == false)
    }

    @Test func skipsPartsThatAreNotCreatedOrPendingRepairAndTargetsPartHubID() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(
            seq: 0,
            offsetSeconds: 0,
            sentences: [RecordingSentence(start: 1, end: 3, text: "hello")],
            positions: [RecordingDayPosition(part: 1, pos: 0)]
        )
        let part1HubID = UUID()
        // Part not created yet -> zero uploads.
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: part1HubID, part: 1, startedAt: audioAnchor, created: false)]
        }
        let sync = h.makeSync()
        _ = await sync.syncNow(h.dayID)
        #expect(h.hub.putCalls.isEmpty)

        // Part created but needsRepair -> still zero uploads.
        await h.store.update(h.dayID) { record in
            record.parts[0].created = true
            record.parts[0].needsRepair = true
        }
        _ = await sync.syncNow(h.dayID)
        #expect(h.hub.putCalls.isEmpty)

        // Part created, clean, no pendingPut -> uploads strictly to part1HubID (not local dayID).
        await h.store.update(h.dayID) { record in
            record.parts[0].needsRepair = false
            record.parts[0].pendingPut = nil
        }
        _ = await sync.syncNow(h.dayID)
        #expect(h.hub.putCalls.count == 1)
        #expect(h.hub.putCalls[0].hubID == part1HubID.uuidString.lowercased())
        #expect(h.hub.putCalls[0].hubID != h.dayID.uuidString.lowercased())
        #expect(h.hub.putCalls[0].fromSample == 0)
        #expect(h.hub.putCalls[0].byteCount == 10 * 16_000 * 2)
        #expect(h.hub.putCalls[0].wifiOnly == true)
    }

    @Test func multiPartRoutesAuthoritativelyByChunkPositionsAndSplitsBoundaryChunk() async throws {
        let h = DayAudioHarness()
        let part1HubID = h.dayID
        let part2HubID = UUID()

        // Chunk 0: all in part 1 [0s, 10s).
        try await h.addChunk(
            seq: 0,
            offsetSeconds: 0,
            duration: 10,
            sentences: [RecordingSentence(start: 1, end: 5, text: "p1")],
            positions: [RecordingDayPosition(part: 1, pos: 0)]
        )
        // Chunk 1: crosses boundary from part 1 to part 2 at sentence[1].start = 3.0s.
        // Part 1 gets [0s, 3s) (48,000 samples at from_sample = 160,000);
        // Part 2 gets [3s, 10s) (112,000 samples at from_sample = 208,000).
        try await h.addChunk(
            seq: 1,
            offsetSeconds: 10,
            duration: 10,
            sentences: [
                RecordingSentence(start: 0.5, end: 2.5, text: "still p1"),
                RecordingSentence(start: 3.0, end: 8.0, text: "starts p2"),
            ],
            positions: [
                RecordingDayPosition(part: 1, pos: 1),
                RecordingDayPosition(part: 2, pos: 0),
            ]
        )
        // Chunk 2: failed transcription (non-silent) with no positions -> follows previous placed part (part 2).
        try await h.addChunk(
            seq: 2,
            offsetSeconds: 20,
            duration: 10,
            level: -28,
            state: .failed,
            sentences: nil,
            positions: nil
        )

        // Deliberately set part1.endedAt far in the future (wall clock when uploaded offline) to prove endedAt is NOT
        // used for audio slicing.
        await h.store.update(h.dayID) { record in
            record.parts = [
                RecordingDayPart(hubID: part1HubID, part: 1, startedAt: audioAnchor, endedAt: audioAnchor.addingTimeInterval(3600), created: true),
                RecordingDayPart(hubID: part2HubID, part: 2, startedAt: audioAnchor, created: true),
            ]
        }

        let sync = h.makeSync()
        let outcome = await sync.syncNow(h.dayID)
        #expect(outcome == .done)

        let p1Calls = h.hub.putCalls.filter { $0.hubID == part1HubID.uuidString.lowercased() }
        let p2Calls = h.hub.putCalls.filter { $0.hubID == part2HubID.uuidString.lowercased() }
        #expect(p1Calls.count == 1)
        // Chunk 0 (160,000) + Chunk 1 prefix (48,000) coalesced into one contiguous batch starting at sample 0.
        #expect(p1Calls[0].fromSample == 0)
        #expect(p1Calls[0].byteCount == (160_000 + 48_000) * 2)

        #expect(p2Calls.count == 1)
        // Chunk 1 suffix (112,000 at 208,000) + Chunk 2 (160,000 at 320,000) coalesced strictly to part2HubID.
        #expect(p2Calls[0].fromSample == 208_000)
        #expect(p2Calls[0].byteCount == (112_000 + 160_000) * 2)

        // Boundary chunk records both parts uploaded; non-final part 1 seals once all its slices are uploaded while
        // open day's final part 2 does NOT seal yet.
        let updated = try #require(await h.store.record(h.dayID))
        #expect(updated.chunks[1]?.audioUploadedParts == [1, 2])
        #expect(updated.parts[0].audioSealed == true)
        #expect(updated.parts[1].audioSealed == false)
        #expect(h.hub.completeCalls.map(\.hubID) == [part1HubID.uuidString.lowercased()])
    }

    @Test func leavesHolesForErasedLostSkippedAndPausesWithoutFillingSilence() async throws {
        let h = DayAudioHarness()
        let partID = h.dayID

        // seq 0: normal [0s, 10s)
        try await h.addChunk(seq: 0, offsetSeconds: 0, state: .transcribed)
        // seq 1: silent (.skipped) [10s, 20s) -> skipped, hole
        try await h.addChunk(seq: 1, offsetSeconds: 10, level: -60, state: .skipped)
        // seq 2: erased [20s, 30s) -> skipped, hole
        try await h.addChunk(seq: 2, offsetSeconds: 20, state: .transcribed, erased: true)
        // seq 3: lost [30s, 40s) -> skipped, hole
        try await h.addChunk(seq: 3, offsetSeconds: 30, state: .transcribed, lost: true)
        // seq 4: normal after a pause [100s, 110s)
        try await h.addChunk(seq: 4, offsetSeconds: 100, state: .transcribed)

        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: partID, part: 1, startedAt: audioAnchor, created: true)]
        }

        let sync = h.makeSync()
        _ = await sync.syncNow(h.dayID)

        #expect(h.hub.putCalls.count == 2)
        #expect(h.hub.putCalls[0].fromSample == 0)
        #expect(h.hub.putCalls[0].byteCount == 10 * 16_000 * 2)
        #expect(h.hub.putCalls[1].fromSample == 100 * 16_000)
        #expect(h.hub.putCalls[1].byteCount == 10 * 16_000 * 2)
    }

    @Test func concurrentErasureDuringDecodeAbortsSend() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0, state: .transcribed)
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }

        // Simulate user erasing the chunk while it is being decoded off the main actor.
        let store = h.store
        let dayID = h.dayID
        h.onDecode = { _, _ in
            _ = await store.requestErase(dayID, from: audioAnchor, to: audioAnchor.addingTimeInterval(10))
        }

        let sync = h.makeSync()
        let outcome = await sync.syncNow(h.dayID)
        #expect(outcome == .done)
        #expect(h.hub.putCalls.isEmpty, "erased audio must be discarded and never transmitted")
    }

    @Test func resumesAcrossRestartUsingDayJSONAndServerHeldAndFillsOutOfOrderSeq() async throws {
        let h = DayAudioHarness()
        // Two separated chunks so they issue two distinct PUT requests (seq 0 at 0s, seq 2 at 100s).
        try await h.addChunk(seq: 0, offsetSeconds: 0, state: .transcribed)
        try await h.addChunk(seq: 2, offsetSeconds: 100, state: .transcribed)
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }

        // Simulate timeout on the 2nd batch: seed seq 0 succeeded, fail next PUT once, then recover after restart.
        let sync1 = h.makeSync()
        _ = await sync1.syncNow(h.dayID)
        #expect(h.hub.putCalls.count == 2)
        _ = await h.store.flush(h.dayID)

        // Late out-of-order seq 1 arrives at 30s; first attempt times out, then fresh instance (restart) uploads ONLY seq 1.
        try await h.addChunk(seq: 1, offsetSeconds: 30, state: .transcribed)
        h.hub.failPut(URLError(.timedOut))
        let failedSync = h.makeSync()
        #expect(await failedSync.syncNow(h.dayID) == .failed)
        #expect(h.hub.putCalls.count == 2)

        let sync2 = h.makeSync()
        #expect(await sync2.syncNow(h.dayID) == .done)
        #expect(h.hub.putCalls.count == 3)
        #expect(h.hub.putCalls[2].fromSample == 30 * 16_000)
        #expect(h.hub.putCalls[2].byteCount == 10 * 16_000 * 2)

        // Also test server `held` reconciliation skipping an unrecorded chunk after crash:
        // Add seq 3 (at 200s) and seq 4 (at 250s); pre-seed seq 4 on hub so seq 3's response returns held covering both.
        try await h.addChunk(seq: 3, offsetSeconds: 200, state: .transcribed)
        try await h.addChunk(seq: 4, offsetSeconds: 250, state: .transcribed)
        h.hub.seedHeld(h.dayID, fromSample: 250 * 16_000, sampleCount: 10 * 16_000)

        let sync3 = h.makeSync()
        _ = await sync3.syncNow(h.dayID)
        // Only seq 3 needed a PUT; seq 4 was confirmed via `held` in seq 3's 200 response.
        #expect(h.hub.putCalls.count == 4)
        #expect(h.hub.putCalls[3].fromSample == 200 * 16_000)
        let finalRecord = try #require(await h.store.record(h.dayID))
        #expect(finalRecord.chunks[4]?.audioUploadedParts == [1])
    }

    @Test func enforcesWiFiOnlyGuardTunnelSafetyAndCancelsOnSwitchToCellular() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0, state: .transcribed)
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }
        let sync = h.makeSync(staging: true, uploadEnabled: true, wifiOnly: true)

        // Metered, unknown, and none networks all defer with zero requests.
        for kind in [MeetingNetworkKind.metered, .unknown, .none] {
            h.networkKind = kind
            let outcome = await sync.syncNow(h.dayID)
            #expect(outcome == .waitingForWiFi)
            #expect(h.hub.putCalls.isEmpty)
        }

        // Tunnel opened while phone was metered (meteredUntil >= tunnel): must also block.
        h.networkKind = .unmetered
        h.tunnelStartedAt = audioAnchor
        h.meteredUntilAt = audioAnchor.addingTimeInterval(5)
        #expect(await sync.syncNow(h.dayID) == .waitingForWiFi)
        #expect(h.hub.putCalls.isEmpty)

        // Clean tunnel on unmetered Wi-Fi: hold gate to test mid-transfer switch to cellular.
        h.meteredUntilAt = audioAnchor.addingTimeInterval(-5)
        h.hub.holdGate()
        let task = Task { await sync.syncNow(h.dayID) }
        for _ in 0..<200 where h.hub.arrivedAtGate == 0 {
            try await Task.sleep(for: .milliseconds(2))
        }
        #expect(h.hub.arrivedAtGate > 0)
        h.networkKind = .metered
        sync.networkChanged(.metered)
        let interruptedOutcome = await task.value
        #expect(interruptedOutcome == .cancelled)
        #expect(h.hub.putCalls.isEmpty)

        // Return to unmetered Wi-Fi -> upload succeeds cleanly.
        h.hub.releaseGate()
        h.networkKind = .unmetered
        let finalOutcome = await sync.syncNow(h.dayID)
        #expect(finalOutcome == .done)
        #expect(h.hub.putCalls.count == 1)
    }

    @Test func handlesStagingOff409NotHubAnd409TranscriptionFinalSilently() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0, state: .transcribed)
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }

        // Hub does not advertise staging -> zero requests.
        let offSync = h.makeSync(staging: false, uploadEnabled: true)
        #expect(await offSync.syncNow(h.dayID) == .blocked)
        #expect(h.hub.putCalls.isEmpty)

        // Staging enabled, 409 not_hub -> silently paused until helloReceived.
        let sync = h.makeSync(staging: true, uploadEnabled: true)
        h.hub.failPut(audioRefusal(409, "not_hub"))
        #expect(await sync.syncNow(h.dayID) == .blocked)
        #expect(sync.notHubPaused == true)
        #expect(await sync.syncNow(h.dayID) == .blocked)
        #expect(h.hub.putCalls.isEmpty)

        // Reconnect hello clears pause; 409 transcription_final marks part.audioClosed permanently.
        sync.helloReceived()
        #expect(sync.notHubPaused == false)
        h.hub.failPut(audioRefusal(409, "transcription_final"))
        #expect(await sync.syncNow(h.dayID) == .done)
        let closedRecord = try #require(await h.store.record(h.dayID))
        #expect(closedRecord.parts[0].audioClosed == true)

        // Subsequent passes issue zero requests for closed part.
        #expect(await sync.syncNow(h.dayID) == .done)
        #expect(h.hub.putCalls.isEmpty)
        #expect(h.hub.completeCalls.isEmpty)
    }

    @Test func sealsOnceOnlyWhenDayClosedAndAllSeqsSettledAndNeverSealsSilentOnlyDay() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0, state: .transcribed)
        try await h.addChunk(seq: 2, offsetSeconds: 20, state: .waiting) // waiting transcription + seq 1 missing
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }

        let sync = h.makeSync()
        _ = await sync.syncNow(h.dayID)
        // Seq 0 uploaded, but day not closed, seq 1 missing, seq 2 waiting -> must NOT seal.
        #expect(h.hub.putCalls.count == 1)
        #expect(h.hub.completeCalls.isEmpty)

        // Close day with seqCount = 3, still missing seq 1 -> must NOT seal.
        await h.store.update(h.dayID) { record in
            record.closedAt = audioAnchor.addingTimeInterval(30)
            record.seqCount = 3
        }
        _ = await sync.syncNow(h.dayID)
        #expect(h.hub.completeCalls.isEmpty)

        // Settle seq 1 as skipped silence and finish seq 2 transcription -> uploads seq 2 and seals exactly once.
        try await h.addChunk(seq: 1, offsetSeconds: 10, level: -60, state: .skipped)
        await h.store.update(h.dayID) { record in
            record.chunks[2]?.state = .transcribed
        }
        _ = await sync.syncNow(h.dayID)
        #expect(h.hub.putCalls.count == 2)
        #expect(h.hub.completeCalls.count == 1)
        #expect(h.hub.completeCalls[0].hubID == h.dayID.uuidString.lowercased())

        let sealed = try #require(await h.store.record(h.dayID))
        #expect(sealed.parts[0].audioSealed == true)
        #expect(sealed.parts[0].audioUntil != nil)

        // Re-running is strictly idempotent: no second complete call.
        _ = await sync.syncNow(h.dayID)
        #expect(h.hub.completeCalls.count == 1)

        // A closed silent-only day with zero uploaded bytes never calls `/audio/complete`.
        let silentDayID = UUID()
        h.library.adoptDay(id: silentDayID, day: "2027-01-16", timeZone: "Asia/Shanghai", createdAt: audioAnchor)
        let silentHeader = RecordingDayHeader(
            recording: silentDayID,
            recordingStartedAt: audioAnchor,
            tz: "Asia/Shanghai",
            day: "2027-01-16",
            seq: 0,
            startedAt: audioAnchor,
            duration: 10,
            level: -65
        )
        _ = try h.store.store(header: silentHeader, audio: Data([1, 2]))
        await h.store.update(silentDayID) { record in
            record.chunks[0]?.state = .skipped
            record.closedAt = audioAnchor.addingTimeInterval(10)
            record.seqCount = 1
            record.parts = [RecordingDayPart(hubID: silentDayID, part: 1, startedAt: audioAnchor, created: true)]
        }
        _ = await sync.syncNow(silentDayID)
        #expect(h.hub.completeCalls.count == 1, "silent-only day must not call /audio/complete")
    }

    @Test func reconcilePropagatesDayAudioStagingAndUploadFlags() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("rec-sync-staging-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let lib = RecordingLibrary(root: root)
        let client = APIClient(
            config: ServerConfig(url: URL(string: "https://hub.invalid")!, token: "t"),
            transport: { req in
                if req.method == "GET", req.path == "/api/v1/recordings" {
                    return Data("""
                    {"days":14,"audio_days":14,"text_days":0,"day_audio_staging":true,"day_audio_upload":true,"recordings":[],"deleted":[]}
                    """.utf8)
                }
                throw audioRefusal(404)
            }
        )
        var captured: (Bool, Bool?)?
        let sync = RecordingSync(
            library: lib,
            api: { client },
            audioDaysChanged: { _ in },
            dayAudioStagingChanged: { staging, upload in captured = (staging, upload) }
        )
        await sync.reconcileNow()
        #expect(captured?.0 == true)
        #expect(captured?.1 == true)
    }

    @Test func toggleSyncsWithHubAndRollsBackOnError() async {
        let h = DayAudioHarness()
        let sync = h.makeSync(staging: true, uploadEnabled: false, wifiOnly: true)

        let ok = await sync.setUploadEnabled(true)
        #expect(ok == true)
        #expect(sync.uploadEnabled == true)
        #expect(h.hub.toggleHistory == [true])

        // Error from hub rolls back state and records failure message.
        h.hub.setToggleFailure(audioRefusal(503))
        let failed = await sync.setUploadEnabled(false)
        #expect(failed == false)
        #expect(sync.uploadEnabled == true)
        #expect(sync.settingFailure != nil)
    }

    @Test func remoteSettingsEventBypasses600SecondThrottleAndStartsOrStopsUploadImmediately() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0, sentences: [RecordingSentence(start: 1, end: 2, text: "first")])
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }

        let remoteState = OSAllocatedUnfairLock(initialState: (upload: false, reconciles: 0))
        let hub = h.hub
        let client = APIClient(
            config: ServerConfig(url: URL(string: "https://hub.invalid")!, token: "test-token"),
            transport: { req in
                if req.method == "GET", req.path == "/api/v1/recordings" {
                    let upload = remoteState.withLock { s -> Bool in
                        s.reconciles += 1
                        return s.upload
                    }
                    return Data("""
                    {"days":14,"audio_days":14,"text_days":0,"day_audio_staging":true,"day_audio_upload":\(upload),"recordings":[],"deleted":[]}
                    """.utf8)
                }
                return try await hub.handle(req)
            }
        )

        let audioSync = RecordingDayAudioSync(
            store: h.store,
            library: h.library,
            defaults: h.defaults,
            api: { client },
            now: { [clock = h.clock] in clock.now },
            audioDays: { 14 },
            appState: RecordingDayForeground(),
            network: { [unowned h] in h.networkKind },
            constrained: { [unowned h] in h.isConstrained },
            tunnel: { [unowned h] in h.tunnelStartedAt },
            meteredUntil: { [unowned h] in h.meteredUntilAt },
            decode: { _, duration in
                let count = max(1, Int(((duration ?? 10.0) * Double(RecordingDayAudioDecoder.sampleRate)).rounded()))
                return Array(repeating: Int16(42), count: count)
            },
            onDayFinished: { _ in },
            debounce: .zero
        )
        let recSync = RecordingSync(
            library: h.library,
            api: { client },
            now: { [clock = h.clock] in clock.now },
            audioDaysChanged: { _ in },
            dayAudioStagingChanged: { staging, upload in
                audioSync.stagingChanged(enabled: staging, remoteUploadEnabled: upload)
            }
        )

        // Initial reconcile: staging supported, remote upload OFF -> zero audio PUTs.
        await recSync.reconcileNow()
        #expect(remoteState.withLock { $0.reconciles } == 1)
        #expect(audioSync.stagingSupported == true)
        #expect(audioSync.uploadEnabled == false)
        #expect(h.hub.putCalls.isEmpty)

        // Only 10 seconds later (well inside the 600s throttle), hub enables day_audio_upload and sends settings event.
        h.clock.advance(10)
        remoteState.withLock { $0.upload = true }
        // Exact entry point called by AppModel.assistantSettingsChanged: bypasses 600s throttle and 1s debounce.
        recSync.assistantSettingsChanged()
        for _ in 0..<500 where h.hub.putCalls.count < 1 {
            try await Task.sleep(for: .milliseconds(5))
        }
        #expect(remoteState.withLock { $0.reconciles } == 2)
        #expect(audioSync.uploadEnabled == true)
        #expect(h.hub.putCalls.count == 1)

        // Add another chunk and hold its PUT at the gate; 10 seconds later hub disables day_audio_upload.
        try await h.addChunk(seq: 1, offsetSeconds: 10, sentences: [RecordingSentence(start: 1, end: 2, text: "second")])
        h.hub.holdGate()
        audioSync.changed(h.dayID)
        for _ in 0..<500 where h.hub.arrivedAtGate == 0 {
            try await Task.sleep(for: .milliseconds(5))
        }
        #expect(h.hub.arrivedAtGate > 0)

        h.clock.advance(10)
        remoteState.withLock { $0.upload = false }
        recSync.assistantSettingsChanged()
        for _ in 0..<500 where audioSync.uploadEnabled || audioSync.uploading != nil {
            try await Task.sleep(for: .milliseconds(5))
        }
        h.hub.releaseGate()
        #expect(remoteState.withLock { $0.reconciles } == 3)
        #expect(audioSync.uploadEnabled == false)
        #expect(audioSync.uploading == nil)
        #expect(h.hub.putCalls.count == 1, "remote disable must cancel in-flight transfer before it completes")
    }

    @Test func remoteDisableCancelsInFlightTransferImmediately() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0)
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }
        let sync = h.makeSync(staging: true, uploadEnabled: true, wifiOnly: true)
        h.hub.holdGate()

        let task = Task { await sync.syncNow(h.dayID) }
        for _ in 0..<500 where h.hub.arrivedAtGate == 0 {
            try await Task.sleep(for: .milliseconds(2))
        }
        // Staging remains true, only remote upload toggle flips false -> must cancel in-flight PUT immediately.
        sync.stagingChanged(enabled: true, remoteUploadEnabled: false)
        let outcome = await task.value
        h.hub.releaseGate()
        #expect(outcome == .cancelled)
        #expect(sync.uploadEnabled == false)
        #expect(h.hub.putCalls.isEmpty)
    }

    @Test func reconcileNowSerializesThroughWorkerWithoutConcurrentPassOverlap() async throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("rec-sync-serial-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let lib = RecordingLibrary(root: root)
        let clk = AudioTestClock()
        let gate = OSAllocatedUnfairLock(initialState: (
            holdFirst: true,
            firstEntered: false,
            active: 0,
            maxConcurrent: 0,
            calls: 0
        ))
        let client = APIClient(
            config: ServerConfig(url: URL(string: "https://hub.invalid")!, token: "t"),
            transport: { req in
                guard req.method == "GET", req.path == "/api/v1/recordings" else { throw audioRefusal(404) }
                let callNumber = gate.withLock { s -> Int in
                    s.calls += 1
                    s.active += 1
                    s.maxConcurrent = max(s.maxConcurrent, s.active)
                    if s.calls == 1 { s.firstEntered = true }
                    return s.calls
                }
                defer { gate.withLock { $0.active -= 1 } }
                if callNumber == 1 {
                    while gate.withLock({ $0.holdFirst }) {
                        try await Task.sleep(for: .milliseconds(2))
                    }
                }
                let upload = callNumber >= 2
                return Data("""
                {"days":14,"audio_days":14,"text_days":0,"day_audio_staging":true,"day_audio_upload":\(upload),"recordings":[],"deleted":[]}
                """.utf8)
            }
        )
        var captured: [(Bool, Bool?)] = []
        let sync = RecordingSync(
            library: lib,
            api: { client },
            now: { clk.now },
            audioDaysChanged: { _ in },
            dayAudioStagingChanged: { staging, upload in captured.append((staging, upload)) }
        )

        // Start a first pass via worker and pause it mid-reconcile.
        sync.kick(reconcile: true, now: true)
        for _ in 0..<500 where !gate.withLock({ $0.firstEntered }) {
            try await Task.sleep(for: .milliseconds(2))
        }

        // Call reconcileNow while the first pass is mid-flight: must queue behind worker and run a fresh second pass.
        let waiting = Task { await sync.reconcileNow() }
        for _ in 0..<20 { try await Task.sleep(for: .milliseconds(2)) }
        #expect(gate.withLock { $0.maxConcurrent } == 1, "reconcileNow must never overlap an in-flight worker pass")

        gate.withLock { $0.holdFirst = false }
        await waiting.value

        let summary = gate.withLock { ($0.calls, $0.maxConcurrent) }
        #expect(summary.0 == 2, "mid-reconcile reconcileNow must trigger a fresh second GET /api/v1/recordings")
        #expect(summary.1 == 1, "passes must remain strictly serialized")
        #expect(captured.last?.0 == true)
        #expect(captured.last?.1 == true)
    }

    @Test func lowDataModeBlocksOnlyAllDayAudioUploadWhenWiFiOnlyIsOn() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0)
        await h.store.update(h.dayID) { record in
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }

        let sync = h.makeSync(staging: true, uploadEnabled: true, wifiOnly: true)
        h.networkKind = .unmetered
        h.isConstrained = true
        let constrainedOutcome = await sync.syncNow(h.dayID)
        #expect(constrainedOutcome == .waitingForWiFi)
        #expect(h.hub.putCalls.isEmpty)

        // Leaving Low Data Mode permits upload with both wifiOnly=true and allowConstrained=false.
        h.isConstrained = false
        let unconstrainedOutcome = await sync.syncNow(h.dayID)
        #expect(unconstrainedOutcome == .done)
        #expect(h.hub.putCalls.count == 1)
        #expect(h.hub.putCalls[0].wifiOnly == true)
        #expect(h.hub.putCalls[0].allowConstrained == false)

        // With wifiOnly disabled, Low Data Mode does not block and allowConstrained stays true.
        try await h.addChunk(seq: 1, offsetSeconds: 10)
        h.isConstrained = true
        sync.setWiFiOnly(false)
        let allowedOutcome = await sync.syncNow(h.dayID)
        #expect(allowedOutcome == .done)
        #expect(h.hub.putCalls.count == 2)
        #expect(h.hub.putCalls[1].wifiOnly == false)
        #expect(h.hub.putCalls[1].allowConstrained == true)
    }

    @Test func complete404NoDayAudioDoesNotFalselySealAndAllowsReupload() async throws {
        let h = DayAudioHarness()
        try await h.addChunk(seq: 0, offsetSeconds: 0)
        await h.store.update(h.dayID) { record in
            record.closedAt = audioAnchor.addingTimeInterval(10)
            record.seqCount = 1
            record.parts = [RecordingDayPart(hubID: h.dayID, part: 1, startedAt: audioAnchor, created: true)]
        }
        let sync = h.makeSync()
        h.hub.failComplete(audioRefusal(404, "no_day_audio"))

        let firstOutcome = await sync.syncNow(h.dayID)
        #expect(firstOutcome == .failed)
        let afterNoAudio = try #require(await h.store.record(h.dayID))
        #expect(afterNoAudio.parts[0].audioSealed == false, "404 no_day_audio must never mark part sealed")
        #expect(afterNoAudio.parts[0].audioStartedAt == nil)
        #expect(afterNoAudio.chunks[0]?.audioUploadedParts == nil)

        // Next pass re-uploads the missing chunk and seals cleanly.
        let secondOutcome = await sync.syncNow(h.dayID)
        #expect(secondOutcome == .done)
        let sealed = try #require(await h.store.record(h.dayID))
        #expect(sealed.parts[0].audioSealed == true)
        #expect(h.hub.completeCalls.count == 1)

        // Generic 404 (older hub without `/audio/complete`) still marks sealed without looping.
        let oldHubDay = UUID()
        h.library.adoptDay(id: oldHubDay, day: "2027-01-16", timeZone: "Asia/Shanghai", createdAt: audioAnchor)
        let header = RecordingDayHeader(
            recording: oldHubDay,
            recordingStartedAt: audioAnchor,
            tz: "Asia/Shanghai",
            day: "2027-01-16",
            seq: 0,
            startedAt: audioAnchor,
            duration: 10,
            level: -25
        )
        _ = try h.store.store(header: header, audio: Data([1, 2, 3]))
        await h.store.update(oldHubDay) { record in
            record.chunks[0]?.state = .transcribed
            record.closedAt = audioAnchor.addingTimeInterval(10)
            record.seqCount = 1
            record.parts = [RecordingDayPart(hubID: oldHubDay, part: 1, startedAt: audioAnchor, created: true)]
        }
        h.hub.failComplete(audioRefusal(404))
        let oldHubOutcome = await sync.syncNow(oldHubDay)
        #expect(oldHubOutcome == .done)
        let oldSealed = try #require(await h.store.record(oldHubDay))
        #expect(oldSealed.parts[0].audioSealed == true)
    }
}
