#if os(iOS)
import Foundation
import os
import Testing
@testable import Persona
import PersonaWire

/// Voice connections must await hub route selection before dialing so that an unreachable center hub does not fail
/// calls when a mesh member hub is selected (Refs #21994).
@MainActor
@Suite(.serialized, .timeLimit(.minutes(1)))
struct VoiceMemberRouteTests {
    private let center = ServerConfig(url: URL(string: "https://center.invalid")!, token: "center-token")
    private let member = ServerConfig(url: URL(string: "https://member.invalid")!, token: "member-token")

    @MainActor private final class HeldRoute {
        private var continuations: [CheckedContinuation<ServerConfig?, Never>] = []
        private(set) var calls = 0

        var isWaiting: Bool { !continuations.isEmpty }

        func pick() async -> ServerConfig? {
            calls += 1
            return await withCheckedContinuation { continuations.append($0) }
        }

        func finish(_ config: ServerConfig?) {
            let pending = continuations
            continuations.removeAll()
            for cont in pending { cont.resume(returning: config) }
        }
    }

    private func makeModel(group: String) -> AppModel {
        let model = AppModel(
            stateFolder: FileManager.default.temporaryDirectory.appending(path: "voice-member-route-" + UUID().uuidString),
            readHubRegistry: { .registry(HubRegistry()) },
            hubSelectionDefaults: UserDefaults(suiteName: "PersonaTests.VoiceMemberRoute." + UUID().uuidString)!
        )
        let centerHub = PairedHub(id: "center-" + UUID().uuidString, config: center, group: group)
        let memberHub = PairedHub(id: "member-" + UUID().uuidString, config: member, group: group)
        model.registry = HubRegistry(hubs: [centerHub, memberHub])
        model.buildLinks()
        return model
    }

    private func waitUntil(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !condition(), ContinuousClock.now < deadline { await Task.yield() }
        try #require(condition())
    }

    private func voiceCall(rig: VoiceRig, model: AppModel, surface: VoiceSurface = .phone) -> VoiceConversation {
        var deps = rig.deps
        let group = rig.key.group
        deps.api = { model.api(group) }
        return VoiceConversation(key: rig.key, extensionID: "voice", surface: surface, deps: deps)
    }

    /// Continue (`restart()`) skips `resolveModel` because `resolved == true`: if route selection is still undecided,
    /// `connect()` must wait instead of dialing the unreachable center hub, then dial the selected member hub with
    /// the member route's token.
    @Test func continueRestartWaitsForUndecidedMemberRouteAndUsesMemberToken() async throws {
        let rig = VoiceRig()
        let model = makeModel(group: rig.key.group)
        let link = try #require(model.link(rig.key.group))
        link.transportForTests = rig.hub.client.transport

        // First call resolves model and finishes cleanly so `resolved == true`.
        link.live.route = { self.member }
        link.live.connect(center)
        defer { link.live.disconnect() }
        try await waitUntil { link.live.currentConfig == member }

        let call = voiceCall(rig: rig, model: model)
        await call.begin()
        let first = try #require(rig.socket)
        first.ready(rig.key)
        rig.audio.emit(.interrupted)
        rig.audio.emit(.interruptionEnded(shouldResume: false))
        #expect(call.phase == .ended(.interrupted))

        // Reset link to undecided route selection starting from unreachable center fallback.
        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.connect(center)
        defer { gate.finish(nil) }
        try await waitUntil { gate.isWaiting }
        #expect(link.live.currentConfig == center)

        let restarting = Task { await call.restart() }
        try await waitUntil { link.live.waitingForRouteForTests >= 1 || rig.sockets.count > 1 }
        #expect(rig.sockets.count == 1, "must wait for route selection instead of dialing center.invalid")

        gate.finish(member)
        await restarting.value
        let resumed = try #require(rig.sockets.count == 2 ? rig.socket : nil)
        #expect(resumed.request.url?.scheme == "wss")
        #expect(resumed.request.url?.host() == "member.invalid")
        #expect(resumed.request.url?.path().hasSuffix("/voice/ws") == true)
        #expect(resumed.request.value(forHTTPHeaderField: "Authorization") == "Bearer member-token")
        call.end(.user)
    }

    /// Mid-call reconnect (`dropped` -> `retry`) while the app is picking a new route must wait for the member hub
    /// route rather than immediately dialing the unreachable center hub.
    @Test func droppedReconnectWaitsForUndecidedMemberRouteAndUsesMemberToken() async throws {
        let rig = VoiceRig()
        let model = makeModel(group: rig.key.group)
        let link = try #require(model.link(rig.key.group))
        link.transportForTests = rig.hub.client.transport

        link.live.route = { self.center }
        link.live.connect(center)
        defer { link.live.disconnect() }
        try await waitUntil { link.live.currentConfig == center }

        let call = voiceCall(rig: rig, model: model)
        await call.begin()
        let first = try #require(rig.socket)
        first.ready(rig.key)

        // Link starts re-routing while the voice WebSocket drops.
        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.reconnectNow()
        defer { gate.finish(nil) }
        try await waitUntil { gate.isWaiting }

        first.drop()
        #expect(call.phase == .reconnecting(attempt: 1))
        await rig.advance(1, sleepers: 2)
        try await waitUntil { link.live.waitingForRouteForTests >= 1 || rig.sockets.count > 1 }
        #expect(rig.sockets.count == 1, "reconnect must wait for route selection instead of dialing center.invalid")

        gate.finish(member)
        try await waitUntil { rig.sockets.count == 2 }
        let reconnected = try #require(rig.socket)
        #expect(reconnected.request.url?.host() == "member.invalid")
        #expect(reconnected.request.url?.path().hasSuffix("/voice/ws") == true)
        #expect(reconnected.request.value(forHTTPHeaderField: "Authorization") == "Bearer member-token")
        call.end(.user)
    }

    /// Initial `begin()` when a foreground route attempt is superseded during `resolveModel` must still wait for the
    /// replacement route attempt and connect to the selected member hub with its token.
    @Test func initialBeginWaitsForReplacementMemberRouteAfterSupersededAttempt() async throws {
        let rig = VoiceRig()
        let model = makeModel(group: rig.key.group)
        let link = try #require(model.link(rig.key.group))
        link.transportForTests = rig.hub.client.transport

        let firstGate = HeldRoute()
        let secondGate = HeldRoute()
        link.live.route = { await firstGate.pick() }
        link.live.connect(center)
        defer { firstGate.finish(nil); secondGate.finish(nil); link.live.disconnect() }
        try await waitUntil { firstGate.isWaiting }

        let call = voiceCall(rig: rig, model: model)
        let starting = Task { await call.begin() }
        try await waitUntil { link.live.waitingForRouteForTests >= 1 }

        // Supersede the first route attempt (e.g. network change / reconnectNow); replacement picks member hub.
        link.live.route = { await secondGate.pick() }
        link.live.reconnectNow()
        try await waitUntil { secondGate.isWaiting }
        firstGate.finish(nil)

        try await waitUntil { link.live.waitingForRouteForTests >= 1 || !rig.sockets.isEmpty }
        #expect(rig.sockets.isEmpty, "must wait for replacement route instead of dialing center.invalid")

        secondGate.finish(member)
        await starting.value
        let socket = try #require(rig.socket)
        #expect(socket.request.url?.host() == "member.invalid")
        #expect(socket.request.url?.path().hasSuffix("/voice/ws") == true)
        #expect(socket.request.value(forHTTPHeaderField: "Authorization") == "Bearer member-token")
        call.end(.user)
    }

    /// If route selection never settles within the timeout, the call gives up cleanly with `.lost` (existing "Can't
    /// reach the hub" prompt) without opening a socket to the unreachable primary hub.
    @Test func hungRouteTimesOutWithoutOpeningSocketAndEndsAsLost() async throws {
        let rig = VoiceRig()
        let model = makeModel(group: rig.key.group)
        let link = try #require(model.link(rig.key.group))
        link.transportForTests = rig.hub.client.transport

        // First call succeeds so `resolved == true`, then restart under a hung route.
        link.live.route = { self.member }
        link.live.connect(center)
        defer { link.live.disconnect() }
        try await waitUntil { link.live.currentConfig == member }

        let call = voiceCall(rig: rig, model: model)
        await call.begin()
        let first = try #require(rig.socket)
        first.ready(rig.key)
        rig.audio.emit(.interrupted)
        rig.audio.emit(.interruptionEnded(shouldResume: false))
        #expect(call.phase == .ended(.interrupted))

        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.connect(center)
        defer { gate.finish(nil) }
        try await waitUntil { gate.isWaiting }

        let restarting = Task { await call.restart() }
        try await waitUntil { link.live.waitingForRouteForTests >= 1 || rig.sockets.count > 1 }
        #expect(rig.sockets.count == 1, "must not open a socket while route is undecided")

        await rig.advance(15, sleepers: 2)
        await restarting.value
        #expect(rig.sockets.count == 1, "must not open a socket after route timeout")
        #expect(call.phase == .ended(.lost))
    }

    /// Audit verification: `VoiceSupport.refresh` (`/extensions` + `/info`, and the speech setup's calls offer since
    /// #23457) and `VoiceVoicesLoader` (`/voices`) already wait for `HubLink.api.requestRoute` (`live.waitForRoute()`)
    /// and send requests to the member hub with the member route's token.
    @Test func voiceAvailabilityAndVoicesWaitForMemberRouteAndUseMemberToken() async throws {
        VoiceMemberEchoProtocol.reset()
        let group = "g-voice-audit-" + UUID().uuidString
        let model = makeModel(group: group)
        let link = try #require(model.link(group))
        link.received(HubHello(features: ["extensions"]))

        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.connect(center)
        defer { gate.finish(nil); link.live.disconnect() }
        try await waitUntil { gate.isWaiting }

        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [VoiceMemberEchoProtocol.self]
        let session = URLSession(configuration: config)
        defer { session.invalidateAndCancel() }

        let routedAPI: () -> APIClient? = {
            guard var api = model.api(group) else { return nil }
            api.session = session
            return api
        }

        let support = VoiceSupport(watchesApp: false)
        let loader = VoiceVoicesLoader(extensionID: "voice", api: routedAPI, clock: FakeVoiceClock())
        let availabilityTask = Task {
            if let api = routedAPI() {
                await support.refresh(group: group, api: api)
            }
        }
        loader.show(model: "m1")

        try await waitUntil { link.live.waitingForRouteForTests == 2 }
        #expect(VoiceMemberEchoProtocol.recorded().isEmpty, "HTTP voice requests must wait for route selection")

        gate.finish(member)
        await availabilityTask.value
        try await waitUntil { loader.voices != nil }

        #expect(support.extensionAvailability(group: group) == .available(extensionID: "voice"))
        #expect(loader.voices?.voices.map(\.id) == ["marin"])

        let requests = VoiceMemberEchoProtocol.recorded()
        #expect(requests.count == 4)
        for req in requests {
            #expect(req.host == "member.invalid", "expected member hub for \(req.path), got \(req.host)")
            #expect(req.authorization == "Bearer member-token", "expected member token for \(req.path)")
        }
        #expect(requests.map(\.path).contains("/api/v1/extensions"))
        #expect(requests.map(\.path).contains("/api/v1/extensions/voice/info"))
        #expect(requests.map(\.path).contains("/api/v1/extensions/voice/voices"))
        #expect(requests.map(\.path).contains("/api/v1/extensions/-/speech-setup"))
    }

    /// `VoiceDeps.live(group:model:)` routes through `AppModel.ensureRoute` when the link is idle on cold start and
    /// when a live call reconnects while the phone app is suspended in the background, adopting the member hub and
    /// honoring traded device credentials.
    @Test func liveDepsEnsureRouteHandlesIdleStartAndSuspendedBackgroundReconnect() async throws {
        let rig = VoiceRig()
        let group = rig.key.group
        let model = makeModel(group: group)
        let link = try #require(model.link(group))
        link.transportForTests = rig.hub.client.transport
        link.received(HubHello(features: ["extensions"]))

        // Idle link (no connect yet, `currentConfig == nil`): `VoiceDeps.live` triggers route selection and connects to member.
        let idleGate = HeldRoute()
        link.live.route = { await idleGate.pick() }
        defer { idleGate.finish(nil); link.live.disconnect() }
        #expect(link.live.state == .idle && link.live.currentConfig == nil)

        var deps = VoiceDeps.live(group: group, model: model)
        deps.socket = rig.deps.socket
        deps.audio = rig.deps.audio
        deps.mic = rig.deps.mic
        deps.microphone = rig.microphone
        deps.idleTimer = rig.idleTimer
        deps.clock = rig.clock
        deps.session = rig.deps.session
        deps.voice = rig.deps.voice
        deps.leads = rig.leads

        let call = VoiceConversation(key: rig.key, extensionID: "voice", surface: .call, deps: deps)
        let starting = Task { await call.begin() }
        try await waitUntil { idleGate.isWaiting }
        #expect(rig.sockets.isEmpty)

        idleGate.finish(member)
        await starting.value
        let first = try #require(rig.socket)
        #expect(first.request.url?.absoluteString == "wss://member.invalid/api/v1/extensions/voice/ws")
        #expect(first.request.value(forHTTPHeaderField: "Authorization") == "Bearer member-token")
        first.ready(rig.key)

        // Phone locks (link suspended and idle) while the member route is traded for a device token; voice drops and
        // reconnects in the background through `ensureRoute` -> `adoptRoute`.
        let traded = ServerConfig(url: member.url, token: "traded-member-token")
        link.live.credential = { config in config.url == self.member.url ? traded : config }
        link.live.suspended = true
        link.live.disconnect()
        #expect(link.live.state == .idle)

        let bgGate = HeldRoute()
        link.live.route = { await bgGate.pick() }
        defer { bgGate.finish(nil) }

        first.drop()
        #expect(call.phase == .reconnecting(attempt: 1))
        await rig.advance(1, sleepers: 2)
        try await waitUntil { bgGate.isWaiting }
        #expect(rig.sockets.count == 1, "background reconnect must wait for background route pick")

        bgGate.finish(member)
        try await waitUntil { rig.sockets.count == 2 }
        let reconnected = try #require(rig.socket)
        #expect(link.live.state == .idle, "main WebSocket must remain suspended in background")
        #expect(link.live.currentConfig == traded)
        #expect(reconnected.request.url?.absoluteString == "wss://member.invalid/api/v1/extensions/voice/ws")
        #expect(reconnected.request.value(forHTTPHeaderField: "Authorization") == "Bearer traded-member-token")
        call.end(.user)
    }

    /// Changing voice mid-call (`reopen()`) while route selection is in flight must wait for the member hub route
    /// instead of dialing the unreachable center hub.
    @Test func reopenChangeVoiceWaitsForUndecidedMemberRoute() async throws {
        let rig = VoiceRig()
        let model = makeModel(group: rig.key.group)
        let link = try #require(model.link(rig.key.group))
        link.transportForTests = rig.hub.client.transport
        link.received(HubHello(features: ["extensions"]))

        link.live.route = { self.center }
        link.live.connect(center)
        defer { link.live.disconnect() }
        try await waitUntil { link.live.currentConfig == center }

        let call = voiceCall(rig: rig, model: model)
        await call.begin()
        let first = try #require(rig.socket)
        first.ready(rig.key)

        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.reconnectNow()
        defer { gate.finish(nil) }
        try await waitUntil { gate.isWaiting }

        call.change(voice: "cedar")
        try await waitUntil { link.live.waitingForRouteForTests >= 1 || rig.sockets.count > 1 }
        #expect(rig.sockets.count == 1)

        gate.finish(member)
        try await waitUntil { rig.sockets.count == 2 }
        let reopened = try #require(rig.socket)
        #expect(reopened.request.url?.absoluteString == "wss://member.invalid/api/v1/extensions/voice/ws")
        #expect(reopened.request.value(forHTTPHeaderField: "Authorization") == "Bearer member-token")
        #expect(reopened.start?["voice"] as? String == "cedar")
        call.end(.user)
    }

    /// Ending a call while waiting for route selection cancels the wait immediately and opens no late socket.
    @Test func endingCallWhileWaitingForRouteCancelsWithoutOpeningSocket() async throws {
        let rig = VoiceRig()
        let model = makeModel(group: rig.key.group)
        let link = try #require(model.link(rig.key.group))
        link.transportForTests = rig.hub.client.transport

        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.connect(center)
        defer { gate.finish(nil); link.live.disconnect() }
        try await waitUntil { gate.isWaiting }

        let call = voiceCall(rig: rig, model: model)
        let starting = Task { await call.begin() }
        try await waitUntil { link.live.waitingForRouteForTests >= 1 }

        call.end(.user)
        await starting.value
        #expect(call.phase == .ended(.user))
        #expect(rig.sockets.isEmpty)

        gate.finish(member)
        try await waitUntil { link.live.currentConfig == member }
        #expect(rig.sockets.isEmpty, "late route resolution after end must not open a socket")
    }

    /// Hang Up on "Calling…" while the call waits for the hub's route (#28350): the call ends at once, nothing is asked of
    /// the system (it has no call yet), and once the route is picked no Start, no hub request and no socket follow.
    @Test func hangUpWhileTheRouteIsWaitedForEndsAtOnceAndPlacesNothing() async throws {
        let group = "g-owner-hangup-" + UUID().uuidString
        let model = makeModel(group: group)
        let link = try #require(model.link(group))
        defer { VoiceSupport.shared.forget(group: group) }
        let fake = FakeHub(url: member.url.absoluteString)
        link.transportForTests = fake.client.transport
        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        defer { gate.finish(nil); link.live.disconnect() }

        let rig = CallRig()
        let liveCalls = PersonaCalls(system: { rig.system }, clock: rig.voice.clock, voiceCalls: rig.voiceCalls,
                                     ownerAudio: { rig.voice.audio }, callCategory: {},
                                     assistant: { CallRig.persona(named: "Persona") }, assistantName: { "Persona" },
                                     assistantOwner: { CallAssistant.Owner(group: group, manager: nil) },
                                     prepareSystem: {}, handleKind: { .generic })
        let placing = Task {
            await liveCalls.call(nil, group: group, origin: .app, model: model, routeTimeout: .seconds(5), micPermission: { true })
        }
        try await waitUntil { gate.isWaiting }
        let call = try #require(liveCalls.ownerCall)
        #expect(call.phase == .dialing && liveCalls.presented)

        liveCalls.hangUp()
        #expect(call.phase == .ended(.hungUp), "the tap ends it at once")
        #expect(rig.system.requests.isEmpty, "nothing asked of a system that has no call")

        gate.finish(member)
        await placing.value
        #expect(rig.system.starts.isEmpty, "no Start after the hang-up")
        #expect(fake.sent("GET", "/api/v1/assistant").isEmpty && rig.voice.sockets.isEmpty)
        #expect(liveCalls.refusal == nil, "a hang-up is no refusal")
        #expect(liveCalls.ledger.ids.isEmpty, "nothing the system may hold")
    }

    /// Cold-starting `OwnerCall` from Recents or Siri while route selection is undecided waits for `ensureRoute`
    /// before issuing `/api/v1/assistant`, refreshing `VoiceSupport`, and opening the call's voice WebSocket on the
    /// selected member hub with its token.
    @Test(arguments: [CallOrigin.recents, .siri])
    func ownerCallColdStartWaitsForMemberRouteAndUsesMemberToken(origin: CallOrigin) async throws {
        let group = "g-owner-cold-" + UUID().uuidString
        let model = makeModel(group: group)
        let link = try #require(model.link(group))
        link.received(HubHello(features: ["extensions"]))
        defer { VoiceSupport.shared.forget(group: group) }

        let fake = FakeHub(url: member.url.absoluteString)
        fake.on("GET", "/api/v1/assistant", json: #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[],"main":"main-1"}"#)
        fake.on("GET", "/api/v1/extensions", json: #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running"}]}"#)
        fake.on("GET", "/api/v1/extensions/voice/info", json: #"{"protocol":2,"features":["target","runs","asks","resume","suspend","hold"]}"#)
        link.transportForTests = fake.client.transport

        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        if origin == .recents {
            link.live.connect(center)
        }
        defer { gate.finish(nil); link.live.disconnect() }

        let rig = CallRig()
        let liveCalls = PersonaCalls(
            system: { rig.system },
            clock: rig.voice.clock,
            voiceCalls: rig.voiceCalls,
            ownerAudio: { rig.voice.audio },
            ownerDeps: { g, audio, events in
                var d = VoiceDeps.systemCall(group: g, model: model, audio: audio, events: events)
                d.socket = rig.voice.deps.socket
                d.mic = rig.voice.deps.mic
                d.microphone = rig.voice.microphone
                d.idleTimer = rig.voice.idleTimer
                d.clock = rig.voice.clock
                d.session = rig.voice.deps.session
                d.voice = rig.voice.deps.voice
                d.leads = rig.voice.leads
                return d
            },
            callCategory: {},
            assistant: { CallRig.persona(named: "Persona") },
            assistantName: { "Persona" },
            assistantOwner: { CallAssistant.Owner(group: group, manager: nil) },
            prepareSystem: {},
            handleKind: { .generic }
        )

        let placing = Task {
            await liveCalls.call(nil, group: nil, origin: origin, model: model, routeTimeout: .seconds(5), micPermission: { true })
        }
        try await waitUntil { gate.isWaiting }
        if origin == .recents {
            try await waitUntil { link.live.waitingForRouteForTests >= 1 }
        }
        #expect(fake.sent("GET", "/api/v1/assistant").isEmpty, "must wait for route before calling /api/v1/assistant")
        #expect(fake.sent("GET", "/api/v1/extensions").isEmpty, "must wait for route before probing voice support")
        #expect(rig.voice.sockets.isEmpty)

        gate.finish(member)
        await placing.value

        #expect(liveCalls.refusal == nil)
        #expect(link.live.currentConfig == member)
        let placed = try #require(liveCalls.ownerCall)
        #expect(placed.phase == .dialing)

        rig.system.act(.start, placed.id)
        try await waitUntil { rig.voice.socket != nil }
        let socket = try #require(rig.voice.socket)
        #expect(socket.request.url?.absoluteString == "wss://member.invalid/api/v1/extensions/voice/ws")
        #expect(socket.request.value(forHTTPHeaderField: "Authorization") == "Bearer member-token")
        #expect(socket.start?["surface"] as? String == "call")

        liveCalls.hangUp()
        rig.system.act(.end, placed.id)
    }

    /// When route selection hangs past `routeTimeout`, `OwnerCall` refuses with the existing `unreachableNote`
    /// ("Can't reach the hub") without sending hub HTTP calls or opening a voice WebSocket.
    @Test func ownerCallRouteTimeoutRefusesWithUnreachableNote() async throws {
        let group = "g-owner-timeout-" + UUID().uuidString
        let model = makeModel(group: group)
        let link = try #require(model.link(group))
        defer { VoiceSupport.shared.forget(group: group) }

        let fake = FakeHub(url: center.url.absoluteString)
        link.transportForTests = fake.client.transport

        let gate = HeldRoute()
        link.live.route = { await gate.pick() }
        link.live.connect(center)
        defer { gate.finish(nil); link.live.disconnect() }
        try await waitUntil { gate.isWaiting }

        let rig = CallRig()
        await rig.calls.call(nil, group: group, origin: .recents, model: model, routeTimeout: .milliseconds(80), micPermission: { true })

        #expect(rig.calls.refusal == PersonaCalls.unreachableNote)
        #expect(rig.calls.ownerCall?.phase == .ended(.failed))
        #expect(fake.sent("GET", "/api/v1/assistant").isEmpty)
        #expect(rig.voice.sockets.isEmpty)
    }
}

private final class VoiceMemberEchoProtocol: URLProtocol, @unchecked Sendable {
    struct Entry: Sendable {
        var host: String
        var path: String
        var authorization: String
    }

    private static let store = OSAllocatedUnfairLock(initialState: [Entry]())

    static func reset() { store.withLock { $0.removeAll() } }
    static func recorded() -> [Entry] { store.withLock { $0 } }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let url = request.url!
        let path = url.path()
        Self.store.withLock {
            $0.append(Entry(host: url.host() ?? "", path: path,
                            authorization: request.value(forHTTPHeaderField: "Authorization") ?? ""))
        }
        let json: String
        if path.hasSuffix("/voices") {
            json = #"{"voices":[{"id":"marin","name":"Marin"}],"default":"marin"}"#
        } else if path.hasSuffix("/info") {
            json = #"{"protocol":2,"features":["target","runs","asks","resume","suspend"]}"#
        } else {
            json = #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running"}]}"#
        }
        let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil,
                                       headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(json.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
#endif
