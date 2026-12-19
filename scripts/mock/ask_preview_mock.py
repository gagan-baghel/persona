"""An Agent's question whose options show previews (Claude Code's AskUserQuestion `preview`, options[].preview).

MOCK_ASK_PREVIEW=1: the network tests' question (ix_tests) shows what each option would look like: a test in each
framework, and one long enough to fold. The card draws each preview under its option, monospace, its lines kept.
"""
import os

HELP = "MOCK_ASK_PREVIEW=1  The network tests' question shows a preview under each option (options[].preview)"

SWIFT_TESTING = """@Test("Decodes a forecast", arguments: ["sunny", "rain"])
func decodes(kind: String) async throws {
    let forecast = try await client.forecast(kind)
    #expect(forecast.kind == kind)
}"""

XCTEST = """final class ForecastTests: XCTestCase {
    func testDecodesSunny() async throws {
        let forecast = try await client.forecast("sunny")
        XCTAssertEqual(forecast.kind, "sunny")
    }
}"""

LONG = "\n".join(["┌ 网络层测试计划 ─────────────────┐"] +
                 [f"│ {i:02d}  Forecast case {i:<2}   Swift Testing │" for i in range(1, 19)] +
                 ["└────────────────────────────────┘"])


def register(d):
    d.help(HELP)
    if os.environ.get("MOCK_ASK_PREVIEW") != "1":
        return
    for ix in d.hub.INTERACTIONS:
        if ix["id"] != "ix_tests":
            continue
        options = ix["questions"][0]["options"]
        previews = ["```swift\n" + SWIFT_TESTING + "\n```", XCTEST, LONG]
        for option, preview in zip(options, previews):
            option["preview"] = preview
        if len(options) < 3:
            options.append({"label": "两个都用", "description": "新用例用 Swift Testing，旧用例原样保留", "preview": LONG})
