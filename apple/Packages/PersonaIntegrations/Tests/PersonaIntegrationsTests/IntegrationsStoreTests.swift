import Foundation
import PersonaIntegrations
import Testing

@MainActor
struct IntegrationsStoreTests {
    @Test func channelConflictKeepsDraftUntilExplicitMerge() async throws {
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.emptyCatalog),
            .init("GET", "/api/v1/channels/shared", "assistant", body: Fixtures.channel("one", hours: 12)),
            .init("PUT", "/api/v1/channels/shared", "assistant", status: 409, body: #"{"code":"settings_moved","error":"Settings changed"}"#),
            .init("GET", "/api/v1/channels/shared", "assistant", body: Fixtures.channel("two", hours: 18)),
            .init("PUT", "/api/v1/channels/shared", "assistant", body: Fixtures.channel("three", hours: 24)),
        ])
        let store = IntegrationsStore(client: hub.client)
        let resource = Fixtures.ref(.channel)
        await store.send(.selectManager(resource.manager))
        await store.send(.showEditor(resource))
        let draft = IntegrationDraft.channel(.init(threadIdleHours: 24))
        #expect(store.viewState.editor?.base?.fields["target"]?["kind"] == .string("main"))
        #expect(store.viewState.editor?.base?.fields["target_override"]?["mode"] == .string("topics"))
        await store.send(.edit(resource, draft))
        await store.send(.save(resource))
        #expect(store.viewState.editor?.draft == draft)
        #expect(store.viewState.editor?.base?.revision == "one")
        #expect(store.viewState.editor?.conflict != nil)
        #expect(store.viewState.editor?.canSave == false)
        await store.send(.save(resource))

        await store.send(.refreshEditor(resource))
        #expect(store.viewState.editor?.conflict?.latest?.revision == "two")
        #expect(store.viewState.editor?.draft == draft)
        #expect(store.viewState.editor?.canSave == false)
        await store.send(.resolveConflict(resource, .merge(draft)))
        #expect(store.viewState.editor?.canSave == true)
        await store.send(.save(resource))
        #expect(store.viewState.editor?.base?.revision == "three")
        #expect(store.viewState.editor?.draft == nil)
        #expect(store.viewState.editor?.conflict == nil)
        let writes = try await hub.writeBodies().map { try #require(JSONSerialization.jsonObject(with: $0) as? [String: Any]) }
        #expect(writes.map { $0["expected_revision"] as? String } == ["one", "two"])
        #expect(writes.map { $0["thread_idle_hours"] as? Int } == [24, 24])
        await hub.assertConsumed()
    }

    @Test func extensionConfigConflictRefreshesFullDetailBeforeRebasing() async throws {
        let path = "/api/v1/extensions/shared/-/"
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.catalog),
            .init("GET", path + "?entry_lists=1", "assistant", body: Fixtures.config("one", folder: "First")),
            .init("PUT", path + "config?entry_lists=1", "assistant", status: 409,
                  body: #"{"code":"settings_moved","current":{"config":{"name":"Saved","folder":"Remote"},"revision":"two"}}"#),
            .init("GET", path + "?entry_lists=1", "assistant", status: 503, body: #"{"code":"assistant_offline"}"#),
            .init("GET", path + "?entry_lists=1", "assistant", body: Fixtures.config("two", folder: "Remote")),
            .init("PUT", path + "config?entry_lists=1", "assistant", body: Fixtures.config("three", folder: "Remote", name: "Edited")),
        ])
        let resource = Fixtures.ref(.extension)
        let store = IntegrationsStore(client: hub.client)
        await store.send(.selectManager(resource.manager))
        await store.send(.showEditor(resource))
        let draft = IntegrationDraft.extensionConfiguration(["name": .string("Edited"), "folder": .string("First")])
        await store.send(.edit(resource, draft))
        await store.send(.save(resource))
        await store.send(.refreshEditor(resource))
        #expect(store.viewState.editor?.conflict?.latest == nil)
        #expect(store.viewState.editor?.failure == .http(status: 503, code: "assistant_offline", message: nil))
        #expect(store.viewState.editor?.draft == draft)

        await store.send(.refreshEditor(resource))
        let latest = try #require(store.viewState.editor?.conflict?.latest)
        var merged = try #require(latest.configuration)
        merged["name"] = .string("Edited")
        await store.send(.resolveConflict(resource, .merge(.extensionConfiguration(merged))))
        await store.send(.save(resource))
        let writes = try await hub.writeBodies().map { try #require(JSONSerialization.jsonObject(with: $0) as? [String: Any]) }
        #expect(writes.map { $0["expected_revision"] as? String } == ["one", "two"])
        #expect(writes.map { ($0["config"] as? [String: String])?["folder"] } == ["First", "Remote"])
        #expect(store.viewState.editor?.base?.configuration == merged)
        await hub.assertConsumed()
    }

    @Test(.timeLimit(.minutes(1)))
    func lateCatalogAndStaleActionsCannotCrossAssistantScopes() async throws {
        let gate = RequestGate()
        let work = Fixtures.ref(.channel, manager: "m-work")
        let home = Fixtures.ref(.channel)
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.catalog, gate: gate),
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
        ] + Fixtures.legacyCollections(manager: "m-work") + [
            .init("GET", "/api/v1/channels/shared", "m-work", body: Fixtures.channel(hours: 12)),
            .init("PUT", "/api/v1/channels/shared", "m-work", body: Fixtures.channel(hours: 48)),
        ])
        let store = IntegrationsStore(client: hub.client)
        let early = Task { await store.send(.selectManager(home.manager)) }
        await gate.waitUntilStarted()
        #expect(store.viewState.catalog == .loading)
        await store.send(.selectManager(work.manager))
        await store.send(.showEditor(work))
        await store.send(.showEditor(home))
        await store.send(.edit(home, .channel(.init(threadIdleHours: 99))))
        await store.send(.save(home))
        await gate.release()
        await early.value

        #expect(store.viewState.manager == work.manager)
        guard case .loaded(.legacy(let catalog)) = store.viewState.catalog else {
            Issue.record("Previous assistant's projection replaced the active catalog")
            return
        }
        #expect(catalog.manager == work.manager)
        #expect(store.viewState.editor?.ref == work)
        #expect(store.viewState.editor?.draft == nil)
        await store.send(.edit(work, .channel(.init(threadIdleHours: 48))))
        await store.send(.save(work))
        let bodies = await hub.writeBodies()
        let body = try #require(bodies.first)
        let write = try #require(JSONSerialization.jsonObject(with: body) as? [String: Int])
        #expect(write == ["thread_idle_hours": 48])
        #expect(store.viewState.editor?.base?.fields["thread_idle_hours"] == .number(48))
        await hub.assertConsumed()
    }

    @Test(.timeLimit(.minutes(1)))
    func saveFinishesInItsOriginalEditorDuringAssistantSwitch() async {
        let gate = RequestGate()
        let home = Fixtures.ref(.channel)
        let work = Fixtures.ref(.channel, manager: "m-work")
        let roster = ScriptedHub.Exchange("GET", "/api/v1/managers", nil, body: Fixtures.roster)
        let catalog = ScriptedHub.Exchange("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.catalog)
        let hub = ScriptedHub([roster, catalog,
            .init("GET", "/api/v1/channels/shared", "assistant", body: Fixtures.channel("home-rev", hours: 12)),
            .init("PUT", "/api/v1/channels/shared", "assistant", status: 409, body: #"{"code":"settings_moved"}"#, gate: gate),
            roster,
        ] + Fixtures.legacyCollections(manager: "m-work") + [
            .init("GET", "/api/v1/channels/shared", "m-work", body: Fixtures.channel("work-rev", hours: 6)),
            roster, catalog,
        ])
        let store = IntegrationsStore(client: hub.client)
        await store.send(.selectManager(home.manager))
        await store.send(.showEditor(home))
        let homeDraft = IntegrationDraft.channel(.init(threadIdleHours: 24))
        let workDraft = IntegrationDraft.channel(.init(threadIdleHours: 48))
        await store.send(.edit(home, homeDraft))
        let pending = Task { await store.send(.save(home)) }
        await gate.waitUntilStarted()

        #expect(store.viewState.editor?.activity == .saving)
        await store.send(.selectManager(work.manager))
        await store.send(.showEditor(work))
        await store.send(.edit(work, workDraft))
        await gate.release()
        await pending.value
        #expect(store.viewState.editor?.base?.revision == "work-rev")
        #expect(store.viewState.editor?.draft == workDraft)
        #expect(store.viewState.editor?.conflict == nil)

        await store.send(.selectManager(home.manager))
        await store.send(.showEditor(home))
        #expect(store.viewState.editor?.base?.revision == "home-rev")
        #expect(store.viewState.editor?.draft == homeDraft)
        #expect(store.viewState.editor?.conflict != nil)
        await hub.assertConsumed()
    }

    @Test(.timeLimit(.minutes(1)))
    func cancelledSwitchNeverRestoresThePreviousAssistantsCatalog() async {
        let gate = RequestGate()
        let roster = Fixtures.roster.replacingOccurrences(
            of: #""name":"Work","online":true"#, with: #""name":"Work","online":true,"integrations_projection_v1":true"#
        )
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.catalog),
            .init("GET", "/api/v1/managers", nil, body: roster),
            .init("GET", "/api/v1/assistant/integrations", "m-work", body: Fixtures.emptyCatalog, gate: gate),
        ])
        let home = IntegrationManagerID("assistant")
        let work = IntegrationManagerID("m-work")
        let store = IntegrationsStore(client: hub.client)
        await store.send(.selectManager(home))
        let pending = Task { await store.send(.selectManager(work)) }
        await gate.waitUntilStarted()
        pending.cancel()
        await gate.release()
        await pending.value
        #expect(store.viewState.manager == work)
        #expect(store.viewState.catalog == .idle)
        await hub.assertConsumed()
    }

    @Test func otherConflictCodesKeepDraftWithoutOfferingRevisionMerge() async {
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.emptyCatalog),
            .init("GET", "/api/v1/channels/shared", "assistant", body: Fixtures.channel("one", hours: 12)),
            .init("PUT", "/api/v1/channels/shared", "assistant", status: 409, body: #"{"code":"read_only"}"#),
        ])
        let resource = Fixtures.ref(.channel)
        let store = IntegrationsStore(client: hub.client)
        await store.send(.selectManager(resource.manager))
        await store.send(.showEditor(resource))
        let draft = IntegrationDraft.channel(.init(enabled: false))
        await store.send(.edit(resource, draft))
        await store.send(.save(resource))
        #expect(store.viewState.editor?.draft == draft)
        #expect(store.viewState.editor?.conflict == nil)
        #expect(store.viewState.editor?.failure == .http(status: 409, code: "read_only", message: nil))
        await hub.assertConsumed()
    }

    @Test func channelThreadModeSupportsPerChatAndTopicAndUnknownForwardCompat() async throws {
        #expect(ChannelThreadMode.all == [.channelDefault, .perGroupAndTopic, .perTopic, .perChatAndTopic])
        #expect(ChannelThreadMode.all.map(\.rawValue) == [
            "channel_default",
            "per_group_and_topic",
            "per_topic",
            "per_chat_and_topic",
        ])

        for raw in ["channel_default", "per_group_and_topic", "per_topic", "per_chat_and_topic", "future_routing_v5"] {
            let encoded = try JSONEncoder().encode(ChannelThreadMode(rawValue: raw))
            let decoded = try JSONDecoder().decode(ChannelThreadMode.self, from: encoded)
            #expect(decoded.rawValue == raw)
            if raw == "future_routing_v5" {
                #expect(decoded == .unknown(raw))
            }
        }

        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.emptyCatalog),
            .init("GET", "/api/v1/channels/shared", "assistant",
                  body: #"{"revision":"one","id":"shared","enabled":true,"thread_mode":"per_topic","target":{"kind":"main"}}"#),
            .init("PUT", "/api/v1/channels/shared", "assistant",
                  body: #"{"revision":"two","id":"shared","enabled":true,"thread_mode":"per_chat_and_topic","target":{"kind":"main"},"target_override":{"mode":"chats_and_topics"}}"#),
        ])
        let resource = Fixtures.ref(.channel)
        let store = IntegrationsStore(client: hub.client)
        await store.send(.selectManager(resource.manager))
        await store.send(.showEditor(resource))
        #expect(store.viewState.editor?.base?.fields["thread_mode"] == .string("per_topic"))
        #expect(store.viewState.editor?.base?.fields["thread_idle_hours"] == nil)

        await store.send(.edit(resource, .channel(.init(threadMode: .perChatAndTopic, threadIdleHours: 72))))
        await store.send(.save(resource))
        #expect(store.viewState.editor?.base?.revision == "two")
        #expect(store.viewState.editor?.base?.fields["thread_mode"] == .string("per_chat_and_topic"))
        #expect(store.viewState.editor?.base?.fields["target_override"]?["mode"] == .string("chats_and_topics"))

        let writes = try await hub.writeBodies().map { try #require(JSONSerialization.jsonObject(with: $0) as? [String: Any]) }
        #expect(writes.count == 1)
        #expect(writes[0]["expected_revision"] as? String == "one")
        #expect(writes[0]["thread_mode"] as? String == "per_chat_and_topic")
        #expect(writes[0]["thread_idle_hours"] as? Int == 72)
        await hub.assertConsumed()
    }
}

enum Fixtures {
    static let emptyCatalog = #"{"items":[],"counts":{"all":0,"channels":0,"data":0,"tools":0},"availability":[]}"#
    static let roster = """
    {"default":"assistant","managers":[
        {"id":"assistant","name":"Personal","online":true,"integrations_projection_v1":true},
        {"id":"m-work","name":"Work","online":true}
    ]}
    """

    static func ref(_ kind: IntegrationKind, manager: String = "assistant", id: String = "shared") -> IntegrationRef {
        .init(manager: .init(manager), kind: kind, id: .init(id))
    }

    static func channel(_ revision: String? = nil, hours: Int) -> String {
        let version = revision.map { #""revision":"\#($0)","# } ?? ""
        return #"{\#(version)"id":"shared","enabled":true,"thread_idle_hours":\#(hours),"target":{"kind":"main"},"target_override":{"mode":"topics"}}"#
    }

    static func config(_ revision: String, folder: String, name: String = "Saved") -> String {
        #"{"id":"shared","revision":"\#(revision)","config":{"folder":"\#(folder)","name":"\#(name)"},"form":{"fields":[]}}"#
    }
}

actor ScriptedHub {
    struct Exchange: Sendable {
        let method: String
        let path: String
        let manager: String?
        let status: Int
        let body: String
        let responseManager: String?
        let gate: RequestGate?

        init(_ method: String, _ path: String, _ manager: String?, status: Int = 200, body: String,
             responseManager: String? = nil, gate: RequestGate? = nil) {
            self.method = method
            self.path = path
            self.manager = manager
            self.status = status
            self.body = body
            self.responseManager = responseManager
            self.gate = gate
        }
    }

    private var exchanges: [Exchange]
    private var requests: [URLRequest] = []

    init(_ exchanges: [Exchange]) { self.exchanges = exchanges }

    nonisolated var client: IntegrationsClient {
        makeClient(usesExtensionRoutes: true)
    }

    nonisolated func makeClient(usesExtensionRoutes: Bool) -> IntegrationsClient {
        IntegrationsClient(baseURL: URL(string: "https://example.com")!, usesExtensionRoutes: usesExtensionRoutes) { request in
            try await self.respond(request)
        }
    }

    func respond(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = try #require(request.url)
        let path = try #require(URLComponents(url: url, resolvingAgainstBaseURL: false)).percentEncodedPath
        let target = path + (url.query.map { "?" + $0 } ?? "")
        let manager = request.value(forHTTPHeaderField: "X-Persona-Manager")
        let index = try #require(exchanges.firstIndex { $0.method == request.httpMethod && $0.path == target && $0.manager == manager })
        let exchange = exchanges.remove(at: index)
        requests.append(request)
        await exchange.gate?.hold()
        let headers = exchange.responseManager.map { ["X-Persona-Manager": $0] }
        return (Data(exchange.body.utf8), try #require(HTTPURLResponse(
            url: url, statusCode: exchange.status, httpVersion: nil, headerFields: headers
        )))
    }

    func writeBodies() -> [Data] {
        requests.filter { $0.httpMethod == "PUT" }.compactMap(\.httpBody)
    }

    func assertConsumed() { #expect(exchanges.isEmpty) }
}

actor RequestGate {
    private var started: CheckedContinuation<Void, Never>?
    private var reply: CheckedContinuation<Void, Never>?

    func waitUntilStarted() async {
        if reply != nil { return }
        await withCheckedContinuation { started = $0 }
    }

    func hold() async {
        await withCheckedContinuation {
            reply = $0
            started?.resume()
            started = nil
        }
    }

    func release() {
        reply?.resume()
        reply = nil
    }
}
