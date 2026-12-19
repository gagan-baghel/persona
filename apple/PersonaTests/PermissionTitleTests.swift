import Foundation
import Testing
@testable import Persona

/// A permission card's title in the owner's words (#23884): `PermissionTitle` replays every case of the table the
/// clients share, spec/fixtures/permission-title (the web's `permission-title.test.ts` replays the same one), and has
/// words for every key it picks.
struct PermissionTitleTests {
    private static let repo = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent()

    private struct Fixture: Decodable {
        struct Case: Decodable {
            struct Input: Decodable {
                var tool_name: String?
                var command: String?
            }

            struct Expected: Decodable {
                var key: String
                var values: [String: String]?
            }

            var name: String
            var input: Input
            var expected: Expected
        }

        var version: Int
        var cases: [Case]
    }

    private static func fixture() throws -> Fixture {
        let data = try Data(contentsOf: repo.appending(path: "spec/fixtures/permission-title/cases.json"))
        return try JSONDecoder().decode(Fixture.self, from: data)
    }

    @Test func replaysTheSharedTable() throws {
        let fixture = try Self.fixture()
        #expect(fixture.version == 1)
        #expect(fixture.cases.count >= 16)
        for c in fixture.cases {
            let pick = PermissionTitle.pick(toolName: c.input.tool_name, command: c.input.command)
            #expect(pick.key == c.expected.key, "\(c.name)")
            #expect(pick.what == c.expected.values?["what"], "\(c.name)")
        }
    }

    /// Every key the table picks has words here; nothing to go by has none, so the card keeps its own title.
    @Test func everyKeyHasWords() throws {
        for c in try Self.fixture().cases {
            let pick = PermissionTitle.pick(toolName: c.input.tool_name, command: c.input.command)
            let text = PermissionTitle.text(pick)
            if pick.key.isEmpty {
                #expect(text == nil, "\(c.name)")
            } else {
                #expect(!(text ?? "").isEmpty, "\(c.name)")
                if let what = pick.what { #expect(text?.contains(what) == true, "\(c.name)") }
            }
        }
    }
}
