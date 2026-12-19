import Foundation

nonisolated struct WorkspaceRoute: Hashable, Sendable {
    enum Destination: Hashable, Sendable {
        case tab(String)
        case node(String)
    }

    let destination: Destination

    init?(_ raw: String) {
        guard Self.isValid(raw) else { return nil }
        let path = raw.prefix { $0 != "?" && $0 != "#" }
        guard let decoded = String(path).removingPercentEncoding else { return nil }
        let parts = decoded.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count >= 3, parts[0].isEmpty, parts[1] == "w", !parts[2].isEmpty else { return nil }
        let tab = String(parts[2])
        if parts.count == 3 {
            destination = .tab(tab)
        } else if tab == "tree" || tab == "session_trees", parts.dropFirst(3).allSatisfy({ !$0.isEmpty }) {
            destination = .node(parts.dropFirst(3).joined(separator: "/"))
        } else {
            return nil
        }
    }

    /// Mirrors the hub's notify validation before and after one path unescape.
    static func isValid(_ route: String) -> Bool {
        guard route.utf8.count <= 256, isLocalPath(route), let decoded = route.removingPercentEncoding else { return false }
        return isLocalPath(decoded)
    }

    static func isLocalPath(_ path: String) -> Bool {
        let bytes = path.utf8
        guard bytes.first == 0x2f else { return false }
        for (first, second) in zip(bytes, bytes.dropFirst()) where first == second {
            if first == 0x2f || first == 0x2e { return false } // "//" and "..", even beside combining marks.
        }
        return !path.unicodeScalars.contains { scalar in
            scalar == "\\" || scalar.value <= 0x1f || (0x7f...0x9f).contains(scalar.value) || scalar.properties.isWhitespace
        }
    }

    static func notification(_ info: [AnyHashable: Any]) -> Self? {
        (info["route"] as? String).flatMap(Self.init)
    }
}
