import Foundation

/// The sender and body of a conversation relay as the hub writes it in the queue (queuedRelays).
public nonisolated struct QueuedRelay: Equatable, Sendable {
    /// How the hub holds a relayed message before delivering it to the conversation.
    public enum Delivery: Equatable, Sendable {
        /// Ordinary relay: wakes an idle recipient or arrives when the active turn ends.
        case normal
        /// Quiet (`wake: false`) relay: held without waking until the next message or owner delivery.
        case quiet
        /// Deferred (`wake_by`) relay: held quietly until its deadline, the next message, or owner delivery.
        case deferred
    }

    public let source: String
    public let text: String
    public let delivery: Delivery

    /// True when the relay is held without waking immediately (either quiet or deferred).
    public var noWake: Bool { delivery != .normal }
    /// True when the relay carries a deferred-wake (`wake_by`) marker.
    public var deferred: Bool { delivery == .deferred }

    private static let prefix = try! NSRegularExpression(pattern: #"^来自「([^\n]*?)」(（(?:不唤醒|稍后唤醒)）)?："#) // i18n-ignore: hub queue label
    private static let deferredMarker = "（稍后唤醒）" // i18n-ignore: hub queue label

    public init?(_ raw: String) {
        let rawText = raw as NSString
        guard let match = Self.prefix.firstMatch(in: raw, range: NSRange(location: 0, length: rawText.length)) else { return nil }
        let title = rawText.substring(with: match.range(at: 1)).trimmingCharacters(in: .whitespacesAndNewlines)
        guard !title.isEmpty else { return nil }
        source = title
        text = rawText.substring(from: NSMaxRange(match.range))
        let markerRange = match.range(at: 2)
        if markerRange.location == NSNotFound {
            delivery = .normal
        } else if rawText.substring(with: markerRange) == Self.deferredMarker {
            delivery = .deferred
        } else {
            delivery = .quiet
        }
    }
}
