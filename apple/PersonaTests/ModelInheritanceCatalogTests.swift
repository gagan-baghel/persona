import Foundation
import PersonaWire
import Testing
@testable import Persona

@MainActor struct ModelInheritanceCatalogTests {
    private static func fixture() throws -> [String: Any] {
        let file = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appending(path: "spec/fixtures/model-inheritance/catalogs.json")
        return try #require(JSONSerialization.jsonObject(with: Data(contentsOf: file)) as? [String: Any])
    }

    @Test func legacyCatalogAndAdditiveDetailKeepCategoriesAndRedirects() async throws {
        let fixture = try Self.fixture()
        let legacy = try #require(fixture["legacy"] as? [String: Any])
        let legacyData = try JSONSerialization.data(withJSONObject: legacy)
        let optedIn = try JSON.decoder.decode(ModelConfiguration.self,
                                             from: JSONSerialization.data(withJSONObject: try #require(fixture["inheritance"])))
        let decoded = try JSON.decoder.decode(ModelConfiguration.self, from: legacyData)
        #expect(Array(optedIn.purposes.prefix(decoded.purposes.count)) == decoded.purposes)

        let hub = FakeHub()
        hub.on("GET", "/api/v1/model-config", json: String(decoding: legacyData, as: UTF8.self))
        let page = ModelConfigurationModel(deps: .init(api: { hub.client }))
        await page.load()
        #expect(page.error == nil)
        #expect(page.purposes.map(\.id) == decoded.purposes.map(\.id))
        #expect(Array(page.categories.prefix(6).map(\.id)) == ["assistant", "agent.new", "kb", "inbox.triage", "agent.delegate", "translate"])
        #expect(page.independentPurposes.map(\.id) == [
            "inbox.agent", "lark.agent", "larkx.guest", "assistant.supervise", "meeting.room", "meeting.minutes", "assistant.main", "extension.stored-example"
        ])
        #expect(hub.sent("GET", "/api/v1/model-config/purposes/assistant.supervise").isEmpty)

        let detail = try JSONSerialization.data(withJSONObject: try #require(fixture["detail"]))
        hub.on("GET", "/api/v1/model-config/purposes/inbox.judge", json: String(decoding: detail, as: UTF8.self))
        let rows = try #require(legacy["purposes"] as? [[String: Any]])
        let category = try #require(rows.first { $0["id"] as? String == "inbox.triage" })
        let categoryData = try JSONSerialization.data(withJSONObject: ["purpose": category, "providers": try #require(legacy["providers"])])
        hub.on("GET", "/api/v1/model-config/purposes/inbox.triage", json: String(decoding: categoryData, as: UTF8.self))
        await page.load(purposeID: "inbox.judge")
        #expect(page.error == nil && page.purpose?.id == "inbox.triage")
        #expect(hub.sent("GET", "/api/v1/model-config/purposes/inbox.triage").count == 1)
    }

    @Test func generatedResetKeepsTheUnknownCompatibilityKey() throws {
        let fixture = try Self.fixture()
        let view = try #require(fixture["inheritance"] as? [String: Any])
        let metadata = try JSONDecoder().decode(ModelInheritanceCatalog.self,
                                                from: JSONSerialization.data(withJSONObject: view))
        #expect(metadata.layoutVersion == 1 && metadata.counts.plugins == 1)
        let rows = try #require(view["purposes"] as? [[String: Any]])
        for (id, expected) in [("inbox.agent", nil as Bool?), ("meeting.room", false), ("translate", true)] {
            let row = try #require(rows.first { $0["id"] as? String == id })
            let raw = try #require(row["inheritance"])
            let data = try JSONSerialization.data(withJSONObject: raw, options: [.sortedKeys])
            let decoded = try JSONDecoder().decode(ModelPurposeInheritance.self, from: data)
            let reset = try #require(decoded.reset)
            #expect(reset.compatible == expected)
            let encoder = JSONEncoder()
            encoder.outputFormatting = [.sortedKeys]
            #expect(try encoder.encode(decoded) == data)
        }
    }
}
