import XCTest

/// The work line at the oldest end of the chat (#7237): the list scrolled to its start (`-showOldest`), and the mock puts
/// the work line first. Its header must not move when it opens or folds. A class of its own because its mock is not
/// `UnfoldTests`' (there the work line is in the last turn, at the newest end, where the header rises by design):
///   Agents chat:  PORT=… MOCK_LONG_HISTORY=oldest MOCK_AGENTS=1 python3 scripts/mock/mock_hub.py  (PERSONA_MOCK_HUB)
final class UnfoldOldestTests: UnfoldTestCase {
    @MainActor func testWorkLineAtTheOldestEnd() throws {
        try launch(chat: Self.widget, extra: ["-showOldest", "YES"])
        let work = app.buttons["work-head"].firstMatch
        measure("oldest", work)
        measure("oldest", work)
    }
}
