import XCTest

/// Where a UI test finds its mock hub (#24082). Each class reads one environment variable (`PERSONA_MOCK_HUB` unless it
/// names its own, as older classes do) for `scripts/mock/mock_hub.py` started with the `MOCK_*` flags it needs. Without
/// it the test is skipped, and the reason names the variable and the flags, so a run with the wrong variable reads as
/// skipped, not as passed. Under `PERSONA_UI_STRICT=1` (a run that must not pass on skips, such as a nightly run) the
/// missing hub fails the test instead. `scripts/ci/apple_ui_result.py` refuses a run's skips the same way.
enum UITestHub {
    struct Missing: Error, CustomStringConvertible {
        let description: String
    }

    /// The hub's URL from `variable`; `flags` are the mock flags the class needs, for the reason it skips with.
    static func url(_ variable: String = "PERSONA_MOCK_HUB", flags: String = "") throws -> String {
        let env = ProcessInfo.processInfo.environment
        if let value = env[variable]?.trimmingCharacters(in: .whitespaces), !value.isEmpty { return value }
        let reason = "needs \(variable): scripts/mock/mock_hub.py" + (flags.isEmpty ? "" : " with \(flags)")
        if env["PERSONA_UI_STRICT"] == "1" { throw Missing(description: "PERSONA_UI_STRICT=1: " + reason) }
        throw XCTSkip(reason)
    }
}
