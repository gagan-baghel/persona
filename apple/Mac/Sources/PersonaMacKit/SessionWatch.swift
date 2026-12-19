import Foundation

/// The one session the open screen watches on the event socket. The hub sends a session's `items` (and `delta`) only
/// to a connection that subscribed to it (server/internal/hub/http.go `subscribe` / `unsubscribe`), as the web's chat
/// does (web/src/lib/message-send.ts, lib/store.ts). This works out the frames to send; HubSocket sends them.
public struct SessionWatch: Equatable, Sendable {
    public struct Key: Hashable, Sendable {
        public let machineID: String
        public let sessionID: String

        public init(machineID: String, sessionID: String) {
            self.machineID = machineID
            self.sessionID = sessionID
        }
    }

    public private(set) var current: Key?

    public init() {}

    /// Watch `key` instead of the current one (nil, or an empty id: none): unsubscribe the old one first, then subscribe
    /// the new one; the same key again sends nothing.
    public mutating func watch(_ key: Key?) -> [String] {
        let next = key.flatMap { $0.machineID.isEmpty || $0.sessionID.isEmpty ? nil : $0 }
        guard next != current else { return [] }
        var frames: [String] = []
        if let old = current { frames.append(Self.frame("unsubscribe", old)) }
        if let next { frames.append(Self.frame("subscribe", next)) }
        current = next
        return frames
    }

    /// A new connection has no subscriptions: subscribe the current session again.
    public func reconnected() -> [String] {
        current.map { [Self.frame("subscribe", $0)] } ?? []
    }

    /// Signed out or stopped: nothing is watched and nothing is sent (the connection is going away).
    public mutating func reset() { current = nil }

    /// One frame as the hub reads it. `lazy_images` and `fold_work` as the web asks, so the pushed items stay small;
    /// the screens read the transcript again over REST when they arrive.
    public static func frame(_ type: String, _ key: Key) -> String {
        var object: [String: Any] = ["type": type, "machine_id": key.machineID, "session_id": key.sessionID]
        if type == "subscribe" {
            object["lazy_images"] = true
            object["fold_work"] = true
        }
        let data = (try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])) ?? Data()
        return String(decoding: data, as: UTF8.self)
    }
}
