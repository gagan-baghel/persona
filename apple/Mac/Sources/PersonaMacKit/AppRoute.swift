import Foundation

/// A place in the app, named as the web client names its routes (web/src/lib/router.ts `Route.name`), so a link, a
/// notification or a deep link means the same page on both. `screen` is the Loom screen that draws it on the Mac; a route
/// the Mac does not draw yet opens the hub's web page at `path` (the parity file says which).
public struct AppRoute: Equatable, Hashable, Sendable {
    public var name: String
    public var params: [String: String]
    public var path: String

    public init(name: String, params: [String: String] = [:], path: String) {
        self.name = name
        self.params = params
        self.path = path
    }

    public static let persona = AppRoute(name: "persona", path: "/")

    /// The route of a web path and query, the same reading as the web router's `parse` for the routes the Mac draws.
    public static func parse(path rawPath: String, query: String = "") -> AppRoute {
        let p = rawPath.split(separator: "/").map { String($0).removingPercentEncoding ?? String($0) }
        let q = Dictionary(URLComponents(string: "?" + query)?.queryItems?.compactMap { item in item.value.map { (item.name, $0) } } ?? [],
                           uniquingKeysWith: { first, _ in first })
        let full = rawPath + (query.isEmpty ? "" : "?" + query)
        func route(_ name: String, _ params: [String: String] = [:]) -> AppRoute { AppRoute(name: name, params: params, path: full) }
        /// The given query items that are there and not empty, as params.
        func queried(_ keys: String...) -> [String: String] {
            Dictionary(uniqueKeysWithValues: keys.compactMap { key in q[key].flatMap { $0.isEmpty ? nil : (key, $0) } })
        }
        func with(_ base: [String: String], _ extra: [String: String]) -> [String: String] { base.merging(extra) { old, _ in old } }
        guard let head = p.first else { return route("persona") }
        switch head {
        case "s" where p.count >= 3: return route("session", with(["mid": p[1], "sid": p[2]], queried("view", "at", "work", "standalone")))
        case "t" where p.count >= 4: return route("tab", ["mid": p[1], "space": p[2], "slot": p[3]])
        case "persona", "j": // "j" is the legacy assistant path (web/src/lib/compatibility.ts `assistantPath`)
            if p.count == 2, p[1] == "new" { return route("persona-new") }
            let extra = queried("machine", "manager", "at")
            return p.count >= 2 ? route("persona", with(["sid": p[1]], extra)) : route("persona", extra)
        case "overview": return route("home")
        case "requests" where p.count >= 2: return route("request", ["id": p[1]])
        case "workspace-board": return route("workspace-board")
        case "history": return p.count >= 2 ? route("history", ["origin": p[1]]) : route("history")
        case "tracks" where p.count >= 2:
            if p[1] == "new" { return route("track-new") }
            return p.count >= 3 ? route("track", ["slug": p[1], "sid": p[2]]) : route("track", ["slug": p[1]])
        case "assistant": return route("profile")
        case "inbox": return route("inbox", with(p.count >= 2 ? ["id": p[1]] : [:], queried("manager", "view")))
        case "messages": return route("messages")
        case "starred": return route("starred")
        case "notifications": return route("inbox", with(["view": "history"], queried("manager")))
        case "routines": return route("routines")
        case "kb":
            var params: [String: String] = [:]
            if p.count >= 2 { params["kind"] = p[1] }
            if p.count >= 3 { params["id"] = p[2] }
            return route("kb", params)
        case "space" where p.count >= 3: return route("space", ["mid": p[1], "space": p[2]])
        case "machines":
            guard p.count >= 2 else { return route("machines") }
            var params = with(["mid": p[1]], queried("range", "path", "dir", "mode"))
            if p.count >= 3 { params["subview"] = p[2...].joined(separator: "/") }
            return route("machine", params)
        case "terminal": return p.count >= 3 ? route("terminal", ["mid": p[1], "id": p[2]]) : route("terminal")
        case "a": return p.count >= 2 ? route("agents", ["id": p[1]]) : route("agents")
        case "agents": return p.count >= 2 && p[1] == "archived" ? route("agent-archives") : route("agent-list")
        case "compare" where p.count == 2: return route("compare", ["id": p[1]])
        case "settings":
            var params = queried("tab")
            if p.count >= 2 { params["subpath"] = p[1...].joined(separator: "/") }
            return route("settings", params)
        case "subscriptions": return route("subscriptions")
        case "extension", "plugin":
            guard p.count >= 3 else { break }
            return route("extension", ["extension": p[1], "ui": p[2]])
        case "tasks": return (p.count >= 2 ? p[1] : q["id"]).map { route("tasks", ["id": $0]) } ?? route("tasks")
        case "todos":
            let id = (p.count >= 2 ? p[1] : q["id"]).flatMap { $0.isEmpty ? nil : $0 }
            return route("todos", with(id.map { ["id": $0] } ?? [:], queried("view", "direction", "manager")))
        case "lark-oauth": return route("lark-oauth")
        case "authorize-browser": return route("authorize-browser")
        default: break
        }
        return route("module", ["module": head])
    }

    /// One path segment, escaped so that a `/`, a space, `?` or `#` in an id stays inside it.
    public static func segment(_ text: String) -> String {
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        return text.addingPercentEncoding(withAllowedCharacters: unreserved) ?? text
    }

    /// The web path of one session, each id one escaped segment.
    public static func sessionPath(machineID: String, sessionID: String) -> String {
        "/s/\(segment(machineID))/\(segment(sessionID))"
    }

    /// The params each native screen reads (a screen's `params` state); a route that carries any other one (an item, a
    /// sub-page, a view, another manager, a message to land on) is a page only the web draws.
    static let nativeParams: [String: Set<String>] = [
        "persona": ["sid"], "session": ["mid", "sid"], "terminal": ["mid", "id"], "machine": ["mid"], "kb": ["kind"],
        "home": [], "agent-list": [], "todos": [], "inbox": [], "machines": [], "starred": [], "routines": [], "settings": [],
    ]

    /// Params a native screen cannot work without.
    static let requiredParams: [String: Set<String>] = ["session": ["mid", "sid"], "terminal": ["mid", "id"], "machine": ["mid"]]

    /// The knowledge kinds the native screen has a tab for (kb.loom `kinds`); another one opens on the web.
    static let nativeKBKinds: Set<String> = ["projects", "topics", "people", "docs", "meetings", "events"]

    /// Whether the Mac draws this route itself (a screen in `screens` that reads everything the route carries), or the
    /// hub's web page at `path` must open it (an item page, a sub-page, a view or a query the native screen ignores).
    public func opensNatively(screens: Set<String>) -> Bool {
        guard screens.contains(name), let accepted = Self.nativeParams[name] else { return false }
        let given = Set(params.filter { !$0.value.isEmpty }.keys)
        guard given.isSubset(of: accepted), (Self.requiredParams[name] ?? []).isSubset(of: given) else { return false }
        if name == "kb", let kind = params["kind"], !Self.nativeKBKinds.contains(kind) { return false }
        return true
    }

    /// A `persona://open…` link (docs/protocol/deep-links.md): `persona://open<path>`, `persona://open?route=<path>` or
    /// `persona://open?machine=<m>&session=<s>`. Nil for anything else (pairing links go to `PairLink`).
    public static func deepLink(_ url: URL) -> AppRoute? {
        guard url.scheme?.lowercased() == "persona", url.host?.lowercased() == "open",
              let comps = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
        let items = comps.queryItems ?? []
        func value(_ name: String) -> String? { items.first { $0.name == name }?.value }
        if let route = value("route"), !route.isEmpty {
            let parts = route.split(separator: "?", maxSplits: 1).map(String.init)
            return parse(path: parts[0], query: parts.count > 1 ? parts[1] : "")
        }
        if let machine = value("machine"), let session = value("session") {
            return AppRoute(name: "session", params: ["mid": machine, "sid": session], path: sessionPath(machineID: machine, sessionID: session))
        }
        // parse splits on "/" and then decodes each segment, so an escaped slash stays inside its id (a%2Fb)
        return parse(path: comps.percentEncodedPath, query: comps.percentEncodedQuery ?? "")
    }
}
