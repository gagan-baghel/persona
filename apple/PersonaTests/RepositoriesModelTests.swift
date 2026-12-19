import Foundation
import Testing
@testable import Persona

@MainActor
struct RepositoriesModelTests {
    private static let path = "/api/v1/assistant/repositories"
    private static let remote = "https://code.example.com/team/project"
    private static let entry = #"""
    {"id":"repo_example","provider":"reference","instance_url":"https://code.example.com","path":"team/project",
    "canonical_url":"https://code.example.com/team/project","clone_url":"git@code.example.com:team/project.git",
    "aliases":["app"],"purpose":"Example","provider_name":"Example Code","task_workflow":"shared_branch",
    "agent_check_url":"https://code.example.com/evidence/project","verification_status":"unverified"}
    """#

    private static func catalog(manager: String, entries: String = "") -> String {
        #"{"manager":"\#(manager)","catalog_revision":42,"repositories":[\#(entries)],"supports_repository_references":true}"#
    }

    private static func requestBody(_ request: LocalRequest) throws -> [String: Any] {
        let data = try #require(request.body)
        return try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    @Test func catalogIncludesReferencesAndReadsAdvertisedProviderFields() async throws {
        let hub = FakeHub()
        hub.on("GET", Self.path, json: Self.catalog(manager: "work", entries: Self.entry))
        hub.on("GET", Self.path + "/providers", json: #"""
        {"manager":"work","providers":[
        {"id":"github","name":"GitHub","builtin":true,"hosts":["github.com"],"state":"available"},
        {"id":"node:example","name":"Example Code","builtin":false,"hosts":["code.example.com"],"state":"available",
        "link_kinds":[{"kind":"pull_request","label":"Merge request"}],"capabilities":["pr_status"],
        "source_kind":"node_adapter","machines":["computer"]},
        {"id":"ext:example/archive","name":"Archive","builtin":false,"hosts":null,"state":"off"}]}
        """#)
        let model = RepositoriesModel(deps: .init(api: { hub.client.showing("work") }))
        await model.load()
        let entry = try #require(model.repositories?.first)
        #expect(model.supportsReferences)
        #expect(entry.canonicalURL == Self.remote)
        #expect(entry.title == "team/project")
        #expect(entry.cloneURL == "git@code.example.com:team/project.git")
        #expect(entry.aliases == ["app"])
        #expect(entry.taskWorkflow == "shared_branch")
        #expect(entry.verificationStatus == "unverified" && entry.verifiedAt == nil)
        #expect(entry.agentCheckURL == "https://code.example.com/evidence/project")
        let providers = try await model.loadProviders()
        let custom = try #require(providers.first { $0.sourceKind == "node_adapter" })
        #expect(custom.linkKinds?.first?.label == "Merge request")
        #expect(custom.capabilities == ["pr_status"])
        #expect(custom.machines == ["computer"])
        #expect(providers.last?.hosts == nil)
        let catalog = try await hub.client.showing("work").repositoryCatalog(includeReferences: false)
        #expect(catalog.catalogRevision == 42)
        #expect(hub.sent("GET", Self.path).map(\.query) == [["include_references": "true"], [:]])
        #expect(hub.requests.map { $0.headers[APIClient.managerHeader] } == ["work", "work", "work"])
    }

    @Test func previewCreateEditRemoveAndRestoreUseTheCapturedAssistant() async throws {
        let hub = FakeHub()
        let idPath = Self.path + "/repo_example"
        let previewPath = Self.path + "/preview"
        let restorePath = idPath + "/restore"
        let editedEntry = Self.entry.replacingOccurrences(of: "\"purpose\":\"Example\"", with: "\"purpose\":\"Edited\"")
        hub.on("GET", Self.path, json: Self.catalog(manager: "work"))
        hub.on("POST", previewPath, json: #"""
        {"manager":"work","identity":{"provider":"reference","instance_url":"https://code.example.com",
        "path":"team/project","canonical_url":"https://code.example.com/team/project"},"name":"project",
        "provider_name":"Example Code","agent_check_url":"https://code.example.com/evidence/project"}
        """#)
        hub.on("POST", Self.path, json: #"{"manager":"work","repository":\#(Self.entry)}"#)
        hub.on("PUT", idPath, json: #"{"manager":"work","repository":\#(editedEntry)}"#)
        hub.on("DELETE", idPath, json: #"{"manager":"work","receipt":"undo-example"}"#)
        hub.on("POST", restorePath, json: #"{"manager":"work","repository":\#(editedEntry)}"#)

        var shown: String?
        let model = RepositoriesModel(deps: .init(api: { hub.client.showing(shown) }))
        await model.load()
        shown = "other"
        let input = RepositorySaveInput(url: Self.remote, aliases: ["app"], taskWorkflow: .sharedBranch, saveMode: .reference)
        let preview = try await model.preview(input)
        #expect(preview.identity.canonicalURL == Self.remote && preview.name == "project")
        #expect(preview.providerName == "Example Code")
        #expect(model.repositories == [])
        let created = try await model.create(input)
        #expect(model.repositories == [created])

        var edit = input
        edit.purpose = "Edited"
        let updated = try await model.update(id: created.id, input: edit)
        #expect(updated.purpose == "Edited")
        #expect(model.repositories == [updated])
        let removal = try await model.remove(id: updated.id)
        #expect(model.repositories == [])
        let restored = try await model.restore(id: updated.id, removal: removal)
        #expect(restored == updated && model.repositories == [restored])

        for path in [previewPath, Self.path] {
            let request = try #require(hub.sent("POST", path).first)
            let body = try Self.requestBody(request)
            #expect(Set(body.keys) == ["url", "aliases", "save_mode", "task_workflow"])
            #expect(body["save_mode"] as? String == "reference")
            #expect(body["task_workflow"] as? String == "shared_branch")
        }
        let put = try #require(hub.sent("PUT", idPath).first)
        #expect(try Self.requestBody(put)["purpose"] as? String == "Edited")
        let restore = try #require(hub.sent("POST", restorePath).first)
        #expect(try Self.requestBody(restore) as? [String: String] == ["receipt": "undo-example"])
        #expect(hub.requests.map { $0.headers[APIClient.managerHeader] } == [nil, "work", "work", "work", "work", "work"])
    }

    @Test func failedWriteAndMisdirectedRefreshKeepTheLastConfirmedRows() async throws {
        let hub = FakeHub()
        hub.on("GET", Self.path, json: Self.catalog(manager: "work", entries: Self.entry))
        let model = RepositoriesModel(deps: .init(api: { hub.client.showing("other").manager("work") }))
        await model.load()
        let row = try #require(model.repositories?.first)
        hub.onAsync("PUT", Self.path + "/" + row.id) { _ in
            #expect(model.isSaving)
            await model.load()
            throw APIError(status: 409, message: "Catalog changed", fields: ["code": "repository_conflict"])
        }
        do {
            try await model.update(id: row.id, input: .init(url: Self.remote))
            Issue.record("Expected the hub to reject the update")
        } catch let error as APIError {
            #expect(error.code == "repository_conflict")
        }
        #expect(hub.sent("GET", Self.path).count == 1)
        #expect(model.repositories == [row] && !model.isSaving)

        hub.on("GET", Self.path, json: Self.catalog(manager: "other"))
        await model.load()
        #expect(model.repositories == [row] && model.loadError != nil)
        #expect(hub.requests.allSatisfy { $0.headers[APIClient.managerHeader] == "work" })
    }

    @Test func olderCatalogCanOmitReferenceSupportAndVerificationMetadata() async throws {
        let hub = FakeHub()
        hub.on("GET", Self.path, json: #"""
        {"manager":"assistant","catalog_revision":12,"repositories":[
        {"id":"repo_example","provider":"github","instance_url":"https://github.com","path":"example/project",
        "canonical_url":"https://github.com/example/project","verified_at":"2026-12-07T01:02:03.456789Z"}]}
        """#)
        let model = RepositoriesModel(deps: .init(api: { hub.client }))
        await model.load()
        let rows = try #require(model.repositories)
        #expect(rows.count == 1 && !model.supportsReferences)
        #expect(rows.first?.verificationStatus == nil)
        #expect(rows.first?.verifiedAt != nil)
    }
}
