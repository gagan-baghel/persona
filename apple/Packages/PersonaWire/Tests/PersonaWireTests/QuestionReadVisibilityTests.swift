import Testing

import PersonaWire

@Suite struct QuestionReadVisibilityTests {
    private let viewport = QuestionReadVisibility.Bounds(top: 0, bottom: 800)

    // Include the Web rowOpened fixtures and the exact threshold on both sides of the viewport.
    @Test(arguments: [
        (700.0, 900.0, true), (700.5, 900.5, false), (-100.0, 100.0, true),
        (750.0, 950.0, false), (300.0, 3000.0, true), (500.0, 3000.0, false),
        (800.0, 1000.0, false), (900.0, 1000.0, false), (200.0, 200.0, false),
        (400.0, 1200.0, true), (400.5, 1200.5, false),
        (400.0, 3000.0, true), (400.5, 3000.0, false), (-2000.0, 400.0, true),
    ])
    func matchesWebVisibilityThreshold(top: Double, bottom: Double, expected: Bool) {
        let answer = QuestionReadVisibility.Bounds(top: top, bottom: bottom)
        #expect(QuestionReadVisibility.countsAsRead(.visible(answer: answer, viewport: viewport), isActive: true) == expected)
    }

    @Test func emptyViewportDoesNotCount() {
        let answer = QuestionReadVisibility.Bounds(top: 0, bottom: 100)
        let empty = QuestionReadVisibility.Bounds(top: 10, bottom: 10)
        #expect(!QuestionReadVisibility.countsAsRead(.visible(answer: answer, viewport: empty), isActive: true))
    }

    @Test func onlyAnActiveChatCountsVisibilityOrJumps() {
        #expect(QuestionReadVisibility.countsAsRead(.jump, isActive: true))
        #expect(!QuestionReadVisibility.countsAsRead(.jump, isActive: false))
        #expect(!QuestionReadVisibility.countsAsRead(.visible(answer: viewport, viewport: viewport), isActive: false))
    }
}
