/// The vertical visibility rule used by the Web question rail.
public nonisolated enum QuestionReadVisibility {
    public struct Bounds: Sendable {
        public let top: Double
        public let bottom: Double

        public init(top: Double, bottom: Double) {
            self.top = top
            self.bottom = bottom
        }
    }

    public enum Observation: Sendable {
        case visible(answer: Bounds, viewport: Bounds)
        case jump
    }

    /// The bounds share a coordinate space. A jump counts immediately for its target when the chat is active.
    public static func countsAsRead(_ observation: Observation, isActive: Bool) -> Bool {
        guard isActive else { return false }
        switch observation {
        case .jump:
            return true
        case .visible(let answer, let viewport):
            let shown = min(answer.bottom, viewport.bottom) - max(answer.top, viewport.top)
            let height = min(answer.bottom - answer.top, viewport.bottom - viewport.top)
            return shown > 0 && shown >= height * 0.5
        }
    }
}
