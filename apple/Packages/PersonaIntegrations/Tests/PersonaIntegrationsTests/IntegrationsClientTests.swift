import Foundation
import PersonaIntegrations
import Testing

struct IntegrationsClientTests {
    @Test(arguments: [
        ("https://Mixed-Case-Hub.local", "https://mixed-case-hub.local"),
        ("HTTPS://example.com", "https://example.com"),
        ("https://example.com", "HtTpS://example.com"),
        ("https://example.com:443", "https://example.com"),
        ("http://example.com:80", "http://example.com"),
        ("https://example.com", "https://example.com:443"),
    ])
    func equivalentResponseURLsAllowCatalogLoading(_ base: String, _ responseBase: String) async throws {
        let baseURL = try #require(URL(string: base))
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.catalog),
        ])
        let client = IntegrationsClient(baseURL: baseURL, usesExtensionRoutes: true) { request in
            let (data, original) = try await hub.respond(request)
            let path = try #require(original.url?.path)
            let url = try #require(URL(string: responseBase + path))
            let response = try #require(HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil))
            return (data, response)
        }

        guard case .projection(let catalog) = try await client.catalog(for: IntegrationManagerID("assistant")) else {
            Issue.record("Expected the authoritative catalog")
            return
        }
        #expect(catalog.counts.all == 1)
        await hub.assertConsumed()
    }

    @Test(arguments: [
        "https://example.com:8444/api/v1/extensions/shared/-/?entry_lists=1",
        "https://other.example.com:8443/api/v1/extensions/shared/-/?entry_lists=1",
        "https://example.com:8443/api/v1/extensions/other/-/?entry_lists=1",
        "https://example.com:8443/api/v1/extensions/sh%61red/-/?entry_lists=1",
        "https://example.com:8443/api/v1/extensions/shared/-?entry_lists=1",
        "https://example.com:8443/api/v1/extensions/shared/-/?entry_lists=2",
        "https://example.com:8443/api/v1/extensions/shared/-/?entry_lists=%31",
        "http://example.com:8443/api/v1/extensions/shared/-/?entry_lists=1",
    ])
    func rejectsDifferentResponseURLAsInvalidResponse(_ target: String) async throws {
        let base = try #require(URL(string: "https://example.com:8443"))
        let responseURL = try #require(URL(string: target))
        let client = IntegrationsClient(baseURL: base, usesExtensionRoutes: true) { request in
            let url = try #require(request.url)
            #expect(url.absoluteString == "https://example.com:8443/api/v1/extensions/shared/-/?entry_lists=1")
            let response = try #require(HTTPURLResponse(url: responseURL, statusCode: 200, httpVersion: nil, headerFields: nil))
            return (Data(#"{"id":"shared","manager":"assistant"}"#.utf8), response)
        }

        await #expect(throws: IntegrationFailure.invalidResponse) { try await client.settings(for: Fixtures.ref(.extension)) }
    }

    @Test func readsProjectionCountsAndResolvesScopedAlias() async throws {
        let manager = IntegrationManagerID("assistant")
        let alias = Fixtures.ref(.connector, id: "team/calendar #1")
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", body: Fixtures.catalog),
            .init("GET", "/api/v1/assistant/integrations/connector/team%2Fcalendar%20%231", "assistant", body: Fixtures.detail),
        ])
        let client = hub.client
        guard case .projection(let catalog) = try await client.catalog(for: manager) else {
            Issue.record("Expected the authoritative catalog")
            return
        }
        #expect(catalog.counts.all == 1)
        #expect(catalog.counts.data == 1)
        #expect(catalog.items.first?.capabilities == [.data, .tools])
        #expect(catalog.items.first?.capabilityAvailability?.first?.availability.reason == .readFailed)
        #expect(catalog.items.first?.relationshipIssue == .ambiguousOwner)
        #expect(catalog.items.first?.subscriptionAlert?.count == 2)
        #expect(catalog.availability.first?.moduleFeature == "module.mail")

        let detail = try await client.detail(for: alias)
        #expect(detail.item.ref == Fixtures.ref(.extension))
        #expect(detail.sections.first?.ref == alias)
        #expect(detail.sections.first?.configurationGroups == [.connection])
        #expect(detail.sections.first?.credentialsReadOnly == true)
        #expect(detail.sections.first?.edit == .settings)
        await hub.assertConsumed()
    }

    @Test func unknownValuesStayExplicitAndMissingRequiredFieldsFail() throws {
        let decoder = JSONDecoder()
        let raw = Fixtures.catalog.replacingOccurrences(of: "installed_extension", with: "future_origin")
            .replacingOccurrences(of: "ambiguous_owner", with: "future_issue")
        let catalog = try decoder.decode(IntegrationCatalog.self, from: Data(raw.utf8))
        #expect(catalog.items.first?.origin == .unknown("future_origin"))
        #expect(catalog.items.first?.relationshipIssue == .unknown("future_issue"))
        #expect(throws: DecodingError.self) {
            try decoder.decode(IntegrationCatalog.self, from: Data(#"{"items":[],"availability":[]}"#.utf8))
        }
    }

    @Test func rejectsWrongScopeInsideDetailAndAvailability() async {
        let alias = Fixtures.ref(.connector, id: "team/calendar #1")
        let path = "/api/v1/assistant/integrations/connector/team%2Fcalendar%20%231"
        let wrongSection = Fixtures.detail.replacingOccurrences(
            of: #""manager":"assistant","kind":"connector""#, with: #""manager":"m-work","kind":"connector""#
        )
        let wrongAvailability = Fixtures.detail.replacingOccurrences(
            of: #""manager":"assistant","kind":"service""#, with: #""manager":"m-work","kind":"service""#
        )
        let hub = ScriptedHub([
            .init("GET", path, "assistant", body: wrongSection),
            .init("GET", path, "assistant", body: wrongAvailability),
            .init("GET", path, "assistant", body: Fixtures.detail, responseManager: "m-work"),
        ])
        let client = hub.client
        for _ in 0..<3 {
            await #expect(throws: IntegrationFailure.scopeMismatch) { try await client.detail(for: alias) }
        }
        await hub.assertConsumed()
    }

    @Test(arguments: [
        (#"{"id":"shared","manager":"m-work"}"#, IntegrationFailure.scopeMismatch),
        (#"{"id":"other","manager":"assistant"}"#, .scopeMismatch),
        (#"{"id":"shared","manager":3}"#, .invalidResponse),
        (#"{"manager":"assistant"}"#, .invalidResponse),
    ])
    func distinguishesSettingsOwnershipMismatchesFromMalformedResponses(_ body: String, _ failure: IntegrationFailure) async {
        let hub = ScriptedHub([.init("GET", "/api/v1/extensions/shared/-/?entry_lists=1", "assistant", body: body)])
        await #expect(throws: failure) { try await hub.client.settings(for: Fixtures.ref(.extension)) }
        await hub.assertConsumed()
    }

    @Test(arguments: [404, 503])
    func advertisedProjectionFailuresDoNotUseLegacyRoutes(_ status: Int) async {
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/assistant/integrations", "assistant", status: status, body: "Unavailable"),
        ])
        let client = hub.client
        await #expect(throws: IntegrationFailure.http(status: status, code: nil, message: nil)) {
            try await client.catalog(for: IntegrationManagerID("assistant"))
        }
        await hub.assertConsumed()
    }

    @Test func legacyOnlyReadsTheSelectedAssistantAndPreservesPartialFailure() async throws {
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/extensions", "m-work", body: #"{"extensions":[{"id":"shared","name":"Work Bridge","manager":"m-work"}]}"#),
            .init("GET", "/api/v1/channels", "m-work", body: #"{"channels":[{"id":"shared","manager":"assistant"}]}"#),
            .init("GET", "/api/v1/connectors", "m-work", body: #"{"connectors":[]}"#),
            .init("GET", "/api/v1/subscriptions", "m-work", status: 503, body: #"{"code":"assistant_offline"}"#),
        ])
        let manager = IntegrationManagerID("m-work")
        let source = try await hub.client.catalog(for: manager)
        guard case .legacy(let catalog) = source,
              case .loaded(let extensions) = catalog.collections[.extensions] else {
            Issue.record("Expected the scoped legacy collections")
            return
        }
        #expect(catalog.manager == manager)
        #expect(extensions.first?.fields["name"] == .string("Work Bridge"))
        #expect(catalog.collections[.channels] == .failed(.scopeMismatch))
        #expect(catalog.collections[.connectors] == .loaded([]))
        #expect(catalog.collections[.subscriptions] == .failed(.http(status: 503, code: "assistant_offline", message: nil)))
        await hub.assertConsumed()
    }

    @Test func legacyCatalogKeepsOnlyConnectorsWithoutAnInstalledOwner() async throws {
        let manager = IntegrationManagerID("m-work")
        let hub = ScriptedHub([
            .init("GET", "/api/v1/managers", nil, body: Fixtures.roster),
            .init("GET", "/api/v1/extensions", "m-work", body: #"""
            {"extensions":[{"id":"example-phone"},{"id":"old"},{"id":"empty"},{"id":"moved"}]}
            """#),
            .init("GET", "/api/v1/channels", "m-work", body: #"{"channels":[]}"#),
            .init("GET", "/api/v1/connectors", "m-work", body: #"""
            {"connectors":[
                {"id":"examplephone","extension_id":"example-phone"},
                {"id":"old"},
                {"id":"empty","extension_id":""},
                {"id":"github"},
                {"id":"moved","extension_id":"missing"}
            ]}
            """#),
            .init("GET", "/api/v1/subscriptions", "m-work", body: #"{"subscriptions":[]}"#),
        ])
        guard case .legacy(let catalog) = try await hub.client.catalog(for: manager),
              case .loaded(let extensions) = catalog.collections[.extensions],
              case .loaded(let connectors) = catalog.collections[.connectors] else {
            Issue.record("Expected the scoped legacy collections")
            return
        }
        #expect(extensions.map(\.id.rawValue) == ["example-phone", "old", "empty", "moved"])
        #expect(connectors.map(\.id.rawValue) == ["github", "moved"])
        #expect(connectors.map(\.extensionID) == [nil, "missing"])
        await hub.assertConsumed()
    }

    @Test func preRosterHubAllowsOnlyTheBuiltInAssistant() async throws {
        let rosterMissing = ScriptedHub.Exchange("GET", "/api/v1/managers", nil, status: 404, body: "404 page not found")
        let hub = ScriptedHub([rosterMissing, rosterMissing] + Fixtures.legacyCollections(manager: "assistant", extensionRoot: "plugins"))
        let client = hub.makeClient(usesExtensionRoutes: false)
        await #expect(throws: IntegrationFailure.unknownManager) {
            try await client.catalog(for: IntegrationManagerID("m-work"))
        }
        guard case .legacy(let catalog) = try await client.catalog(for: IntegrationManagerID("assistant")) else {
            Issue.record("Expected the built-in assistant's domain collections")
            return
        }
        guard case .loaded(let extensions) = catalog.collections[.extensions] else {
            Issue.record("Expected legacy plugin keys")
            return
        }
        #expect(extensions.first?.id == IntegrationResourceID("shared"))
        await hub.assertConsumed()
    }

    @Test func offlineAndMissingRosterEntriesFailBeforeDomainRequests() async {
        let roster = Fixtures.roster.replacingOccurrences(
            of: #""name":"Work","online":true"#, with: #""name":"Work","online":false"#
        )
        let response = ScriptedHub.Exchange("GET", "/api/v1/managers", nil, body: roster)
        let hub = ScriptedHub([response, response])
        let client = hub.client
        await #expect(throws: IntegrationFailure.offline) {
            try await client.catalog(for: IntegrationManagerID("m-work"))
        }
        await #expect(throws: IntegrationFailure.unknownManager) {
            try await client.catalog(for: IntegrationManagerID("m-missing"))
        }
        await hub.assertConsumed()
    }
}

extension Fixtures {
    static let catalog = """
    {
        "items":[{
            "ref":{"manager":"assistant","kind":"extension","id":"shared"},"name":"Bridge",
            "origin":"installed_extension","capabilities":["data","tools"],"availability":{"state":"available"},
            "capability_availability":[{"capability":"channels","availability":{"state":"unavailable","reason":"read_failed"}}],
            "relationship_issue":"ambiguous_owner","subscription_alert":{"count":2,"state":"failing","label":"Daily records"}
        }],
        "counts":{"all":1,"channels":0,"data":1,"tools":1},
        "availability":[{"source":"service","ref":{"manager":"assistant","kind":"service","id":"mail"},
                         "module_feature":"module.mail","availability":{"state":"module_off"}}]
    }
    """

    static let detail = """
    {
        "item":{"ref":{"manager":"assistant","kind":"extension","id":"shared"},"name":"Bridge",
                "origin":"installed_extension","capabilities":["data","tools"],"availability":{"state":"available"}},
        "sections":[{"kind":"connection","ref":{"manager":"assistant","kind":"connector","id":"team/calendar #1"},
                     "availability":{"state":"needs_setup"},"edit":"settings",
                     "configuration_groups":["connection"],"credentials_read_only":true}],
        "availability":[{"source":"service","ref":{"manager":"assistant","kind":"service","id":"mail"},
                         "availability":{"state":"available"}}]
    }
    """

    static func legacyCollections(manager: String, extensionRoot: String = "extensions") -> [ScriptedHub.Exchange] {
        [
            .init("GET", "/api/v1/\(extensionRoot)", manager, body: #"{"\#(extensionRoot)":[{"id":"shared"}]}"#),
            .init("GET", "/api/v1/channels", manager, body: #"{"channels":[{"id":"shared"}]}"#),
            .init("GET", "/api/v1/connectors", manager, body: #"{"connectors":[]}"#),
            .init("GET", "/api/v1/subscriptions", manager, body: #"{"subscriptions":[]}"#),
        ]
    }
}
