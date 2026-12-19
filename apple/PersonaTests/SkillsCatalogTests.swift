import Foundation
import Testing
@testable import Persona

@MainActor
struct SkillsCatalogTests {
    @Test func cliInventoryKeepsServerIDsAndCompletenessForTheSelectedLauncher() async throws {
        let hub = FakeHub()
        let path = "/api/v1/assistant/skills"
        hub.on("GET", path, json: #"""
        {"catalog_version":1,"complete":false,"skills":[
        {"id":"workspace-skill","name":"Review","source":"workspace"},
        {"id":"user-skill","name":"Review","description":"Review a change","source":"user"}]}
        """#)
        let model = CLISkillsModel(deps: .init(api: { hub.client.showing("work") }))
        await model.load(machineID: "computer", launcher: "codex")
        let catalog = try #require(model.catalog)
        #expect(catalog.version == 1 && !catalog.complete)
        #expect(catalog.skills.map(\.id) == ["workspace-skill", "user-skill"])
        let request = try #require(hub.sent("GET", path).first)
        #expect(request.headers[APIClient.managerHeader] == "work")
        #expect(request.query == ["machine_id": "computer", "launcher": "codex"])

        hub.on("GET", path, json: #"{"catalog_version":1,"complete":true,"skills":null}"#)
        await model.load(machineID: "computer", launcher: "claude")
        #expect(model.catalog?.complete == true && model.catalog?.skills.isEmpty == true)
    }

    @Test func aReplyForThePreviousLauncherCannotReplaceTheCurrentCatalog() async throws {
        let hub = FakeHub()
        let model = CLISkillsModel(deps: .init(api: { hub.client }))
        hub.onAsync("GET", "/api/v1/assistant/skills") { request in
            if request.query["launcher"] == "claude" {
                await model.load(machineID: "computer", launcher: "codex")
                return Data(#"{"catalog_version":1,"complete":false,"skills":[]}"#.utf8)
            }
            return Data(#"{"catalog_version":1,"complete":true,"skills":[]}"#.utf8)
        }
        await model.load(machineID: "computer", launcher: "claude")
        #expect(model.catalog?.complete == true)
        #expect(!model.isLoading && model.error == nil)
    }

    @Test func sharedInventoryAndImportUseExplicitAssistantScope() async throws {
        let hub = FakeHub()
        hub.on("GET", "/api/v1/skills", json: #"""
        {"machine_id":"computer","machine":"Example","skills":[{"name":"Review","source":"user"}]}
        """#)
        hub.on("POST", "/api/v1/skills/import", json: #"""
        {"machine":"Example","environment":"env-example","reference":"ref-example","status":"previewed",
        "expires_at":"2026-12-07T01:02:03Z"}
        """#)
        let api = hub.client.showing("other").manager("work")
        let inventory = try await api.sharedSkillsInventory()
        #expect(inventory.machineID == "computer")
        #expect(inventory.skills.first?.name == "Review")
        let preview = try await api.importSharedSkill(.init(op: .preview, archive: Data("sample".utf8)))
        #expect(preview.environment == "env-example" && preview.reference == "ref-example")
        #expect(preview.expiresAt != nil)
        let request = try #require(hub.sent("POST", "/api/v1/skills/import").first)
        let data = try #require(request.body)
        let body = try #require(JSONSerialization.jsonObject(with: data) as? [String: String])
        #expect(body == ["op": "preview", "archive": "c2FtcGxl"])
        #expect(hub.requests.map { $0.headers[APIClient.managerHeader] } == ["work", "work"])
    }
}
