import PersonaWire

/// Blocks the native transcript can place within an exchange.
public enum MessageProcessBlock: String, CaseIterable, Sendable, Identifiable {
    // The unified non-user background-activity fold switch (#36137). It shares the process-blocks region for
    // governance but is a fold control rather than a rendered turn block; the conversation canvas binds it in a
    // later phase. It defaults to hidden and stays hideable.
    case backgroundActivity = "core/message.background-activity"
    case thinking = "core/message.thinking-block"
    case workSteps = "core/message.work-steps"
    case answer = "core/message.answer-body"
    case turnChanges = "core/message.turn-changes"

    public var id: UIPlacementID { UIPlacementID(rawValue) }
    public var canHide: Bool { self != .answer }

    public static func blocks(on scope: AppleUIPlacementScope) -> [Self] {
        // The macOS parity reader enumerates this explicit list, so the shared fold switch is declared there too.
        scope == .mac ? [.backgroundActivity, .answer] : allCases
    }

    public static let regionID = UIPlacementRegionID("core/message.process-blocks")

    public static func registration(on scope: AppleUIPlacementScope) -> UIPlacementRegion {
        let blocks = blocks(on: scope)
        return UIPlacementRegion(id: regionID, defaultOrder: blocks.map(\.id),
                                 protectedEntries: Set(blocks.filter { !$0.canHide }.map(\.id)))
    }
}

public struct MessageProcessLayout: Equatable, Sendable {
    public let order: [MessageProcessBlock]
    private let hidden: Set<MessageProcessBlock>

    public init(_ projection: UIPlacementProjection?, on scope: AppleUIPlacementScope) {
        let native = MessageProcessBlock.blocks(on: scope)
        let accepted = (projection?.entries ?? []).compactMap { entry -> (MessageProcessBlock, UIPlacementVisibility)? in
            guard let block = MessageProcessBlock(rawValue: entry.id.rawValue), native.contains(block) else { return nil }
            return (block, entry.visibility)
        }
        let selected = Set(accepted.map(\.0))
        var ranked = accepted.makeIterator()
        // Keep a native slot for anything the owner has yet to adopt.
        order = native.map { block in selected.contains(block) ? (ranked.next()?.0 ?? block) : block }
        hidden = Set(accepted.compactMap { block, visibility in block.canHide && visibility == .hidden ? block : nil })
    }

    public func shows(_ block: MessageProcessBlock) -> Bool { !hidden.contains(block) }
}
