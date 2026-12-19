import XCTest

extension XCUIElement {
    /// Waits until the element stands still: there, and its frame the same at two looks in a row. Asked while something
    /// still moves it, `isHittable` and a tap go wrong: a sheet that a swipe at its top dragged down, settling back, left
    /// XCTest no activation point for a button on screen (#26719); an alert that typing raised, still sliding up, took a
    /// tap meant for its button as a tap beside it (docs/lessons/testing.md). Only `frame` is read here, which never fails
    /// while the element moves. Whether it stood still in `timeout` seconds.
    @MainActor @discardableResult
    func waitUntilStill(timeout: TimeInterval = 5) -> Bool {
        var last: CGRect?
        let still = NSPredicate { _, _ in
            guard self.exists else { last = nil; return false }
            let frame = self.frame
            defer { last = frame }
            return frame == last
        }
        return XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: still, object: nil)], timeout: timeout) == .completed
    }
}
