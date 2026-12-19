import Foundation

/// The app's keyboard shortcuts: one table the menus, the shortcut help screen and the tests read, so a shortcut is defined
/// once. `route` opens a page; `action` is handled by the window (`AppAction`).
public struct Shortcut: Equatable, Sendable {
    public enum Target: Equatable, Sendable {
        case route(String)
        case action(AppAction)
    }

    public var key: String
    public var modifiers: Set<Modifier>
    public var target: Target
    public var titleKey: String

    public enum Modifier: String, Sendable, CaseIterable { case command, shift, option, control }

    public init(_ key: String, _ modifiers: Set<Modifier> = [.command], _ target: Target, title titleKey: String) {
        self.key = key
        self.modifiers = modifiers
        self.target = target
        self.titleKey = titleKey
    }
}

public enum AppAction: String, Sendable, CaseIterable {
    case newChat, search, refresh, toggleSidebar, openInBrowser, signOut, showMainWindow
}

public enum Shortcuts {
    public static let all: [Shortcut] = [
        Shortcut("1", [.command], .route("persona"), title: "Nav.Persona"),
        Shortcut("2", [.command], .route("agent-list"), title: "Nav.Agents"),
        Shortcut("3", [.command], .route("todos"), title: "Nav.Todos"),
        Shortcut("4", [.command], .route("inbox"), title: "Nav.Inbox"),
        Shortcut("5", [.command], .route("machines"), title: "Nav.Machines"),
        Shortcut("6", [.command], .route("kb"), title: "Nav.Knowledge"),
        Shortcut(",", [.command], .route("settings"), title: "Nav.Settings"),
        Shortcut("n", [.command], .action(.newChat), title: "Action.NewChat"),
        Shortcut("k", [.command], .action(.search), title: "Action.Search"),
        Shortcut("r", [.command], .action(.refresh), title: "Action.Refresh"),
        Shortcut("s", [.command, .control], .action(.toggleSidebar), title: "Action.ToggleSidebar"),
        Shortcut("o", [.command, .shift], .action(.openInBrowser), title: "Action.OpenInBrowser"),
    ]

    /// Two shortcuts on the same keys would make one of them dead; the tests call this.
    public static func conflicts(_ list: [Shortcut] = all) -> [String] {
        var seen: [String: String] = [:]
        var out: [String] = []
        for s in list {
            let id = s.modifiers.map(\.rawValue).sorted().joined(separator: "+") + "+" + s.key
            if let other = seen[id] { out.append("\(id): \(other) and \(s.titleKey)") } else { seen[id] = s.titleKey }
        }
        return out
    }
}
