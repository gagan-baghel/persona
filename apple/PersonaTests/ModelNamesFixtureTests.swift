import Foundation
import Testing
@testable import Persona

/// Pins Apple's shared model name formatter and identity comparison (`ModelNames`, `SessionModes.modelName`,
/// `replyModelName`) against the authoritative cross-client fixture `spec/fixtures/model-names/names.json` (#26534).
struct ModelNamesFixtureTests {
    private static let repo = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent()
        .deletingLastPathComponent()
        .deletingLastPathComponent()

    private struct Fixture: Decodable {
        let version: Int
        let display: [[String]]
        let same: [SameCase]

        struct SameCase: Decodable {
            let picked: String
            let answered: String
            let expected: Bool

            init(from decoder: Decoder) throws {
                var c = try decoder.unkeyedContainer()
                picked = try c.decode(String.self)
                answered = try c.decode(String.self)
                expected = try c.decode(Bool.self)
            }
        }
    }

    private static func loadFixture() throws -> Fixture {
        let url = repo.appending(path: "spec/fixtures/model-names/names.json")
        let data = try Data(contentsOf: url)
        return try JSONDecoder().decode(Fixture.self, from: data)
    }

    @Test func displayAndContextMatchEveryFixtureCase() throws {
        let fixture = try Self.loadFixture()
        #expect(fixture.display.count >= 40)
        for row in fixture.display {
            #expect(row.count == 3)
            let id = row[0]
            let expectedName = row[1]
            let expectedContext = row[2]
            #expect(ModelNames.displayName(id) == expectedName, "displayName(\(id))")
            #expect(ModelNames.contextSize(id) == expectedContext, "contextSize(\(id))")
            #expect(SessionModes.modelName(id) == (expectedName.isEmpty ? nil : expectedName), "SessionModes.modelName(\(id))")
        }
    }

    @Test func sameModelIdMatchesEveryFixtureCase() throws {
        let fixture = try Self.loadFixture()
        #expect(fixture.same.count >= 20)
        for c in fixture.same {
            #expect(ModelNames.same(c.picked, c.answered) == c.expected,
                    "same(\(c.picked), \(c.answered)) expected \(c.expected)")
        }
    }

    @Test func neverKeepsARouteOrWindowMarker() {
        for id in ["a/b/c-d[1m]", "x/y", "route/seed-lite[200k]", "/", "a/"] {
            let name = ModelNames.displayName(id)
            #expect(!name.contains("/"), "displayName(\(id)) kept slash: \(name)")
            #expect(name.range(of: #"\[\d+[km]\]"#, options: [.regularExpression, .caseInsensitive]) == nil,
                    "displayName(\(id)) kept window marker: \(name)")
        }
    }

    @Test func withoutContextQualifierPreservesNonSizeQualifiers() {
        let sized = ModelNames.withoutContextQualifier("Opus 5.5 (1M context)")
        #expect(sized.name == "Opus 5.5" && sized.size == "1M")
        let bracket = ModelNames.withoutContextQualifier("Opus [1m]")
        #expect(bracket.name == "Opus" && bracket.size == "1M")
        let cjk = ModelNames.withoutContextQualifier("Opus 5.5（200K 上下文）") // i18n-ignore: fixture test data
        #expect(cjk.name == "Opus 5.5" && cjk.size == "200K")
        let kept = ModelNames.withoutContextQualifier("Default (recommended)")
        #expect(kept.name == "Default (recommended)" && kept.size.isEmpty)
    }

    @Test func agyVariantAndEffectiveRequestedModelMatchWeb() {
        #expect(ModelNames.resolveAgyEffortVariant("gemini-test-neon-medium", effort: "xhigh") == "gemini-test-neon-xhigh")
        #expect(ModelNames.resolveAgyEffortVariant("gemini-test-neon-medium[1m]", effort: "xhigh") == "gemini-test-neon-xhigh[1m]")
        #expect(ModelNames.resolveAgyEffortVariant("gemini-pro-orchestrator-neon", effort: "xhigh") == nil)
        #expect(ModelNames.resolveAgyEffortVariant("gemini-test-neon-medium", effort: "auto") == nil)
        #expect(ModelNames.isOrchestrator("gemini-pro-orchestrator-neon"))
        #expect(!ModelNames.isOrchestrator("gemini-4-neon-high"))

        // Legacy misaligned agy pick (medium + xhigh) resolves to xhigh.
        #expect(ModelNames.effectiveRequestedModel(
            agent: "agy", launcher: "agy", model: "gemini-test-neon-xhigh",
            requestedModel: "gemini-test-neon-medium",
            modelPick: ModelPick(launcher: "agy", model: "gemini-test-neon-medium", effort: "xhigh")
        ) == "gemini-test-neon-xhigh")

        // Real downgrade (asked xhigh via pick.effort, answered medium) still resolves to xhigh so mismatch warns.
        #expect(ModelNames.effectiveRequestedModel(
            agent: "agy", launcher: "agy", model: "gemini-test-neon-medium",
            requestedModel: "gemini-test-neon-medium",
            modelPick: ModelPick(launcher: "agy", model: "gemini-test-neon-medium", effort: "xhigh")
        ) == "gemini-test-neon-xhigh")

        // Pick changed for next turn does not rewrite prior requested_model.
        #expect(ModelNames.effectiveRequestedModel(
            agent: "agy", launcher: "agy", model: "gemini-test-carbon-high",
            requestedModel: "gemini-test-carbon-high",
            modelPick: ModelPick(launcher: "agy", model: "gemini-test-neon-medium", effort: "xhigh")
        ) == "gemini-test-carbon-high")

        // Folded canonical base pick resolves for suffixed actual model.
        #expect(ModelNames.effectiveRequestedModel(
            agent: "claude", launcher: "", model: "gemini-test-neon-xhigh",
            requestedModel: "gemini-test-neon",
            modelPick: ModelPick(launcher: "", model: "gemini-test-neon", effort: "xhigh", runtime: "claude", channel: "gw")
        ) == "gemini-test-neon-xhigh")
    }
}
