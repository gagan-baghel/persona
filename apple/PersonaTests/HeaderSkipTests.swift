import Testing
@testable import Persona

/// The question's Skip that its card's title row draws (`HeaderSkip`, #12306) follows the card shown: the title row takes
/// a new Skip only when the value changes, so a later occurrence of the same card must be a change (#24527).
@MainActor
struct HeaderSkipTests {
    private func skip(_ occurrence: String?, sending: Bool = false) -> HeaderSkip {
        HeaderSkip(id: "ix_ask_long", occurrence: occurrence, sending: sending, skipping: false) {}
    }

    @Test func aLaterOccurrenceOfTheSameCardIsANewSkip() {
        #expect(skip("2026-12-10T04:04:24.545876Z") != skip("2026-12-10T04:05:24.781421Z"),
                "the title row would keep Skip for the card no longer shown")
    }

    @Test func theSameCardDrawnAgainIsTheSameSkip() {
        #expect(skip("2026-12-10T04:04:24.545876Z") == skip("2026-12-10T04:04:24.545876Z"))
        #expect(skip("2026-12-10T04:04:24.545876Z") != skip("2026-12-10T04:04:24.545876Z", sending: true), "its sending state still shows")
    }
}
