#if os(iOS)
import Foundation
import os
import Testing
@testable import Persona
import PersonaWire

/// A voice extension that runs on another manager than the default (Refs #21994, defect (c); docs/protocol/protocol.md
/// "Per-manager routing"). The merged `GET /api/v1/extensions` stamps every item with its manager, and every request to
/// the voice extension the app picked (`/info`, `/models`, `/voices`, `/speak`, `/ws` and its use `plugin.<id>`) names
/// that manager (`X-Persona-Manager`); unnamed, the hub sends it to the default manager, which answers 404. The default
/// manager's voice extension, and one on a hub from before managers, name none, as before.
@MainActor
@Suite(.serialized, .timeLimit(.minutes(1)))
struct VoiceManagerRoutingTests {
    private static let header = APIClient.managerHeader
    private static let protocol2 = #"{"protocol":2,"features":["target","runs","asks","resume","suspend","speak"]}"#
    private static let assistantJSON = #"{"machine_id":"m1","launcher":"claude","cwd":"/tmp","conversations":[],"main":"main-1"}"#

    /// The merged list with the voice extension stamped `manager` (nil: unstamped, a hub from before managers).
    private static func extensions(manager: String?) -> String {
        let stamp = manager.map { #","manager":"\#($0)""# } ?? ""
        return #"{"extensions":[{"id":"voice","name":"Voice","kind":"voice","status":"running"\#(stamp)}]}"#
    }

    private static func list(manager: String?) throws -> [HubExtension] {
        try JSON.decoder.decode(HubExtensionList.self, from: Data(extensions(manager: manager).utf8)).plugins
    }

    /// `/info` as the hub answers it when the voice extension runs on `owner`: a request that names another manager, or
    /// none while `owner` is not the default, reaches a manager without it (404).
    private static func info(on hub: FakeHub, owner: String?) {
        hub.on("GET", "/api/v1/extensions/voice/info") { req in
            guard req.headers[header] == owner else { throw APIError(status: 404, message: "extension not found") }
            return Data(protocol2.utf8)
        }
    }

    /// A whole hub whose voice extension runs on manager `owner`, under both extension prefixes (whichever the client's
    /// hello picked): the merged list, and `/info` and `/models` answered only for requests that name `owner`.
    private static func serve(_ hub: FakeHub, owner: String) {
        hub.on("GET", "/api/v1/assistant", json: assistantJSON)
        for prefix in ["/api/v1/extensions", "/api/v1/plugins"] {
            hub.on("GET", prefix, json: extensions(manager: owner))
            hub.on("GET", prefix + "/voice/info") { req in
                guard req.headers[header] == owner else { throw APIError(status: 404, message: "extension not found") }
                return Data(protocol2.utf8)
            }
            hub.on("GET", prefix + "/voice/models") { req in
                guard req.headers[header] == owner else { throw APIError(status: 404, message: "extension not found") }
                return Data(#"{"models":[{"id":"custom/live"}],"default":"custom/live"}"#.utf8)
            }
        }
    }

    /// What `hub` was asked under either extension prefix for `rest` ("/voice/models"), by the manager each named.
    private static func named(_ hub: FakeHub, _ rest: String) -> [String?] {
        (hub.sent("GET", "/api/v1/extensions" + rest) + hub.sent("GET", "/api/v1/plugins" + rest)).map { $0.headers[header] }
    }

    private func makeModel(_ hubs: [PairedHub]) -> AppModel {
        let model = AppModel(
            stateFolder: FileManager.default.temporaryDirectory.appending(path: "voice-manager-" + UUID().uuidString),
            readHubRegistry: { .registry(HubRegistry()) },
            hubSelectionDefaults: UserDefaults(suiteName: "PersonaTests.VoiceManager." + UUID().uuidString)!
        )
        model.registry = HubRegistry(hubs: hubs)
        model.buildLinks()
        return model
    }

    private func waitUntil(_ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now.advanced(by: .seconds(5))
        while !condition(), ContinuousClock.now < deadline { await Task.yield() }
        try #require(condition())
    }

    // MARK: Availability (`/info`)

    @Test func infoAsksTheManagerTheVoiceExtensionRunsOn() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions", json: Self.extensions(manager: "m-2"))
        Self.info(on: hub, owner: "m-2")
        var api = hub.client
        api.extensionsAPI = true
        let support = VoiceSupport()
        await support.refresh(group: "", api: api, platform: .phone)
        #expect(hub.sent("GET", "/api/v1/extensions/voice/info").map { $0.headers[Self.header] } == ["m-2"])
        #expect(support.extensionAvailability(group: "").isAvailable, "the extension's own manager answers /info")
    }

    /// The default manager's voice extension (stamped with the hub's own assistant before the roster is read) and an
    /// unstamped one name no manager: the requests are as before.
    @Test(arguments: ["assistant", nil] as [String?])
    func theDefaultManagersVoiceExtensionNamesNone(_ stamp: String?) async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions", json: Self.extensions(manager: stamp))
        Self.info(on: hub, owner: nil)
        var api = hub.client
        api.extensionsAPI = true
        let support = VoiceSupport()
        await support.refresh(group: "", api: api, platform: .phone)
        #expect(hub.sent("GET", "/api/v1/extensions/voice/info").map { $0.headers[Self.header] } == [nil])
        #expect(support.extensionAvailability(group: "") == .available(extensionID: "voice"))
    }

    /// Whose a voice extension is, as the requests name it: the stamp, unless it is the default's (the roster's, or the
    /// hub's own assistant before the roster is read) or there is none (a hub from before managers).
    @Test func theManagerTheRequestsName() throws {
        func named(_ stamp: String?, _ defaultID: String?) throws -> String? {
            VoiceAvailability.manager(of: try #require(Self.list(manager: stamp).first), defaultID: defaultID)
        }
        #expect(try named("m-2", nil) == "m-2")
        #expect(try named("m-2", "assistant") == "m-2")
        #expect(try named("assistant", nil) == nil)
        #expect(try named(nil, nil) == nil, "a hub from before managers")
        #expect(try named("m-1", "m-1") == nil, "the default the roster names")
        #expect(try named("assistant", "m-1") == "assistant", "the hub's own assistant after another became the default")
        #expect(try named("", nil) == nil)
    }

    @Test func anAvailableExtensionCarriesItsManager() async {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions", json: Self.extensions(manager: "m-2"))
        Self.info(on: hub, owner: "m-2")
        var api = hub.client
        api.extensionsAPI = true
        let support = VoiceSupport()
        await support.refresh(group: "", api: api, platform: .phone)
        #expect(support.extensionAvailability(group: "") == .available(extensionID: "voice", manager: "m-2"))
        #expect(support.probes[""]?.manager == "m-2")
        let session = try? JSON.decoder.decode(Session.self, from: Data(#"{"machine_id":"m1","session_id":"s1","status":"idle"}"#.utf8))
        #expect(support.availability(for: session, group: "", platform: .phone) == .available(extensionID: "voice", manager: "m-2"))
    }

    /// The roster's default (another manager than the hub's own assistant) names none; the hub's own assistant, no longer
    /// the default, is named.
    @Test func theRostersDefaultNamesNone() async {
        let mine = FakeHub()
        mine.on("GET", "/api/v1/extensions", json: Self.extensions(manager: "m-1"))
        Self.info(on: mine, owner: nil)
        var api = mine.client
        api.extensionsAPI = true
        let support = VoiceSupport(defaultManager: { _ in "m-1" })
        await support.refresh(group: "", api: api, platform: .phone)
        #expect(mine.sent("GET", "/api/v1/extensions/voice/info").map { $0.headers[Self.header] } == [nil])
        #expect(support.extensionAvailability(group: "") == .available(extensionID: "voice"))

        let moved = FakeHub()
        moved.on("GET", "/api/v1/extensions", json: Self.extensions(manager: "assistant"))
        Self.info(on: moved, owner: "assistant")
        var other = moved.client
        other.extensionsAPI = true
        let after = VoiceSupport(defaultManager: { _ in "m-1" })
        await after.refresh(group: "", api: other, platform: .phone)
        #expect(after.extensionAvailability(group: "") == .available(extensionID: "voice", manager: "assistant"))
    }

    // MARK: The call (`/models`, the use, `/ws`, `/voices`)

    /// A call to another manager's voice extension names it on its use, its models and its socket, also on the socket a
    /// dropped connection opens again; the default's names none.
    @Test(arguments: ["m-2", nil] as [String?])
    func aCallNamesItsManagerOnEveryConnection(_ manager: String?) async throws {
        let rig = VoiceRig()
        rig.hub.on("GET", "/api/v1/model-config/purposes/plugin.voice") { req in
            guard req.headers[Self.header] == manager else { throw APIError(status: 404, message: "not found") }
            return Data(#"{"purpose":{"id":"plugin.voice","name":"Voice","group":"Voice","kind":"plugin","override":{},"effective":{"model":"custom/live"},"revision":0},"providers":[]}"#.utf8)
        }
        rig.hub.on("GET", "/api/v1/extensions/voice/models") { req in
            guard req.headers[Self.header] == manager else { throw APIError(status: 404, message: "extension not found") }
            return Data(#"{"models":[{"id":"custom/live"}],"default":"custom/live"}"#.utf8)
        }
        let call = VoiceConversation(key: rig.key, extensionID: "voice", manager: manager, surface: .phone, deps: rig.deps)
        await call.begin()
        let first = try #require(rig.socket)
        #expect(call.model == "custom/live", "the use and the models of the extension's own manager")
        #expect(rig.hub.sent("GET", "/api/v1/model-config/purposes/plugin.voice").map { $0.headers[Self.header] } == [manager])
        #expect(rig.hub.sent("GET", "/api/v1/extensions/voice/models").map { $0.headers[Self.header] } == [manager])
        #expect(first.request.url?.absoluteString == "wss://fake.invalid/api/v1/extensions/voice/ws")
        #expect(first.request.value(forHTTPHeaderField: Self.header) == manager)
        first.ready(rig.key)
        first.drop()
        await rig.advance(1, sleepers: 2)
        let second = try #require(rig.sockets.count == 2 ? rig.socket : nil)
        #expect(second.request.value(forHTTPHeaderField: Self.header) == manager, "a reconnect asks the same manager")
        call.end(.user)
    }

    /// `VoiceCalls` starts the call with the manager it was given, and takes another manager's call for another call.
    @Test func voiceCallsKeepTheManager() async throws {
        let rig = VoiceRig()
        let calls = VoiceCalls()
        await calls.start(rig.key, extensionID: "voice", manager: "m-2", surface: .phone, deps: rig.deps)
        let first = try #require(calls.current)
        #expect(first.manager == "m-2")
        #expect(rig.socket?.request.value(forHTTPHeaderField: Self.header) == "m-2")
        await calls.start(rig.key, extensionID: "voice", surface: .phone, deps: rig.deps)
        #expect(calls.current !== first && calls.current?.manager == nil, "the default manager's extension is another call")
        #expect(rig.socket?.request.value(forHTTPHeaderField: Self.header) == nil)
        calls.current?.end(.user)
    }

    /// The call's voice picker (⋯ › Voice) lists the voices of the extension's own manager.
    @Test(arguments: ["m-2", nil] as [String?])
    func theCallsVoicePickerAsksItsManager(_ manager: String?) async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/extensions/voice/voices") { req in
            guard req.headers[Self.header] == manager else { throw APIError(status: 404, message: "extension not found") }
            return Data(#"{"voices":[{"id":"marin","name":"Marin"}],"default":"marin"}"#.utf8)
        }
        var api = hub.client
        api.extensionsAPI = true
        let loader = VoiceVoicesLoader(extensionID: "voice", manager: manager, api: { api }, clock: FakeVoiceClock())
        loader.show(model: "custom/live")
        try await waitUntil { loader.voices != nil }
        #expect(loader.voices?.voices.map(\.id) == ["marin"])
        #expect(hub.sent("GET", "/api/v1/extensions/voice/voices").map { $0.headers[Self.header] } == [manager])
        loader.stop()
    }

    // MARK: The call's socket (`/ws`)

    @Test func theCallSocketNamesTheManagerItsClientIsFor() {
        var api = FakeHub().client
        api.extensionsAPI = true
        let other = VoiceEndpoint.request(api.manager("m-2"), extensionID: "voice")
        #expect(other.value(forHTTPHeaderField: Self.header) == "m-2")
        #expect(other.url?.absoluteString == "wss://fake.invalid/api/v1/extensions/voice/ws")
        let plain = VoiceEndpoint.request(api, extensionID: "voice")
        #expect(plain.value(forHTTPHeaderField: Self.header) == nil)
        #expect(plain.url == other.url)
        // The manager the Persona page shows is for the assistant's own routes, never the voice extension's.
        #expect(VoiceEndpoint.request(api.showing("m-3"), extensionID: "voice").value(forHTTPHeaderField: Self.header) == nil)
    }

    /// CarPlay picks the voice extension from the merged list itself: its call's model and socket go to that manager.
    @Test func carPlayTalksToTheVoiceExtensionsManager() async throws {
        let config = ServerConfig(url: URL(string: "https://carplay-manager.invalid")!, token: "t-car")
        let hub = PairedHub(id: "carplay-manager-" + UUID().uuidString, config: config, group: "g-car-" + UUID().uuidString)
        let model = makeModel([hub])
        let fake = FakeHub(url: config.url.absoluteString)
        Self.serve(fake, owner: "m-2")
        let link = try #require(model.link(hub.group))
        link.transportForTests = fake.client.transport
        link.live.suspended = true
        let calls = VoiceCalls()
        model.voiceCallsForTests = calls
        let rig = VoiceRig()
        let failure = await CarPlayVoiceSession.start(model: model, calls: calls, onPhoneCall: { nil }, micBlockReason: { nil },
                                                      makeDeps: { g in
                                                          var d = rig.deps
                                                          d.api = { model.api(g) }
                                                          return d
                                                      })
        #expect(failure == nil)
        let socket = try #require(rig.socket)
        #expect(socket.request.url?.host() == "carplay-manager.invalid")
        #expect(socket.request.url?.path().hasSuffix("/voice/ws") == true)
        #expect(socket.request.value(forHTTPHeaderField: Self.header) == "m-2")
        #expect(Self.named(fake, "/voice/models") == ["m-2"])
        #expect(fake.sent("GET", "/api/v1/model-config/purposes/plugin.voice").map { $0.headers[Self.header] } == ["m-2"])
        calls.end(.user, from: .carPlay)
    }

    /// A call to Persona (Recents, Siri) starts from what `VoiceSupport` heard: it talks to the manager it asked.
    @Test func aCallToPersonaTalksToTheVoiceExtensionsManager() async throws {
        let group = "g-owner-manager-" + UUID().uuidString
        let config = ServerConfig(url: URL(string: "https://owner-manager.invalid")!, token: "t-owner")
        let model = makeModel([PairedHub(id: "owner-manager-" + UUID().uuidString, config: config, group: group)])
        let link = try #require(model.link(group))
        link.received(HubHello(features: ["extensions"]))
        defer { VoiceSupport.shared.forget(group: group) }
        let fake = FakeHub(url: config.url.absoluteString)
        Self.serve(fake, owner: "m-2")
        link.transportForTests = fake.client.transport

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
        await liveCalls.call(nil, group: nil, origin: .siri, model: model, routeTimeout: .seconds(5), micPermission: { true })
        #expect(liveCalls.refusal == nil)
        let placed = try #require(liveCalls.ownerCall)
        rig.system.act(.start, placed.id)
        try await waitUntil { rig.voice.socket != nil }
        let socket = try #require(rig.voice.socket)
        #expect(socket.request.url?.host() == "owner-manager.invalid")
        #expect(socket.request.url?.path().hasSuffix("/voice/ws") == true)
        #expect(socket.request.value(forHTTPHeaderField: Self.header) == "m-2")
        #expect(Self.named(fake, "/voice/info") == ["m-2"])
        liveCalls.hangUp()
        rig.system.act(.end, placed.id)
    }

    // MARK: A spoken answer (`/models`, the use, `/speak`)

    /// The meeting's and the replies' read-aloud voice (`MeetingVoiceRoutes.realtimeRoute`): its model and the speech
    /// itself go to the voice extension's manager; the default's name none.
    @Test(arguments: [("m-2", "m-2"), ("assistant", nil), (nil, nil)] as [(String?, String?)])
    func aSpokenAnswerAsksTheVoiceExtensionsManager(_ stamp: String?, _ named: String?) async throws {
        let host = "speak-" + UUID().uuidString.lowercased() + ".invalid"
        let session = VoiceManagerProtocol.session()
        defer { session.invalidateAndCancel() }
        var api = APIClient(config: ServerConfig(url: URL(string: "https://" + host)!, token: "t"))
        api.session = session
        api.extensionsAPI = true
        let probe = VoiceSupport.Probe(extensions: try Self.list(manager: stamp),
                                       info: .info(VoiceInfo(protocolVersion: 2, features: [VoiceInfo.speakFeature])))
        let route = try #require(await MeetingVoiceRoutes().realtimeRoute(api: api, group: "g-" + host, probe: probe))
        #expect(route.extensionID == "voice")
        let speech = try await route.synthesize("Hello", lang: "en")
        for try await _ in speech.audio {}
        let asked = VoiceManagerProtocol.requests(host: host)
        #expect(Set(asked.map(\.path)) == ["/api/v1/model-config/purposes/plugin.voice", "/api/v1/extensions/voice/models",
                                           "/api/v1/extensions/voice/speak"])
        for request in asked {
            #expect(request.manager == named, "\(request.method) \(request.path)")
        }
    }
}

/// Answers the voice extension's routes over a real `URLSession` (a streamed `/speak` cannot go through `FakeHub`), and
/// keeps what each request named, per host.
private final class VoiceManagerProtocol: URLProtocol, @unchecked Sendable {
    struct Seen: Sendable {
        var host: String
        var method: String
        var path: String
        var manager: String?
    }

    private static let seen = OSAllocatedUnfairLock(initialState: [Seen]())

    static func requests(host: String) -> [Seen] { seen.withLock { $0.filter { $0.host == host } } }

    static func session() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [VoiceManagerProtocol.self]
        return URLSession(configuration: config)
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let url = request.url!
        let path = url.path()
        Self.seen.withLock {
            $0.append(Seen(host: url.host() ?? "", method: request.httpMethod ?? "GET", path: path,
                           manager: request.value(forHTTPHeaderField: APIClient.managerHeader)))
        }
        var headers = ["Content-Type": "application/json"]
        let body: Data
        if path.hasSuffix("/speak") {
            headers = ["Content-Type": "application/octet-stream", VoiceSpeech.rateHeader: "24000"]
            body = Data(count: VoiceSpeech.pieceBytes)
        } else if path.hasSuffix("/models") {
            body = Data(#"{"models":[{"id":"custom/live"}],"default":"custom/live"}"#.utf8)
        } else {
            body = Data(#"{"purpose":{"id":"plugin.voice","name":"Voice","group":"Voice","kind":"plugin","override":{},"effective":{"model":"custom/live"},"revision":0},"providers":[]}"#.utf8)
        }
        let response = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: headers)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: body)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
#endif
