import PersonaModuleAPI
import SwiftUI

/// Every hit region of a worktree shares these commands and the exact host-owned creation target.
struct WorktreeSidebarMenu: View, Equatable {
    enum Command: CaseIterable, Hashable {
        case open, newSession, newChild, rename, copyPath, copyName, openParent, delete

        var placement: AgentWorktreePlacement {
            switch self {
            case .open: .open
            case .newSession: .newAgent
            case .newChild: .newChild
            case .rename: .rename
            case .copyPath: .copyPath
            case .copyName: .copyName
            case .openParent: .parent
            case .delete: .delete
            }
        }

        var section: Int {
            switch self {
            case .open, .newSession, .newChild, .rename: 0
            case .copyPath, .copyName, .openParent: 1
            case .delete: 2
            }
        }

        var title: LocalizedStringResource {
            switch self {
            case .open: "Open Tree [Agent Menu]"
            case .newSession: "New Session [Agent Menu]"
            case .newChild: "New Child Worktree"
            case .rename: "Rename Worktree"
            case .copyPath: "Copy Path"
            case .copyName: "Copy Name [Agent Menu]"
            case .openParent: "Open Parent [Agent Menu]"
            case .delete: "Delete Worktree [Agent Menu]"
            }
        }

        func label(_ symbol: String) -> some View {
            Label { Text(title) } icon: { Theme.Icon.image(symbol) }
                .lineLimit(1)
        }
    }

    @Environment(AppModel.self) private var model
    nonisolated let workspace: HostWorkspace
    nonisolated let parent: HostWorkspace?
    nonisolated let sessions: [Session]
    nonisolated let agent: Session?
    /// Worktrees sit under it: it is not deleted before them (the node refuses).
    nonisolated let hasChildren: Bool
    #if os(iOS)
    /// Each Agent's menu reads its own facts (`AgentActionMenuReader`): built here, they made the list observe the
    /// machines and links of every Agent in it (#10231).
    nonisolated let handlers: AgentMenuHandlers
    #else
    nonisolated let menus: [AgentRowMenu]
    #endif
    var open: (HostWorkspace) -> Void
    var newSession: (HostWorkspace) -> Void
    var newChild: (HostWorkspace) -> Void
    var rename: (HostWorkspace) -> Void = { _ in }
    /// Delete Worktree… (an Orca worktree, #17056); nil: not offered here.
    var delete: ((HostWorkspace) -> Void)? = nil

    /// Transcript pushes and workspace polling must not replace an open native menu.
    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.workspace.key == b.workspace.key && a.workspace.title == b.workspace.title && a.workspace.cwd == b.workspace.cwd
            && a.workspace.online == b.workspace.online && a.workspace.available == b.workspace.available
            && a.workspace.isMain == b.workspace.isMain && a.hasChildren == b.hasChildren
            && a.parent?.key == b.parent?.key && a.agent?.key == b.agent?.key && sameMenus(a, b)
            && a.sessions.map { [$0.key.path, $0.title] } == b.sessions.map { [$0.key.path, $0.title] }
    }

    #if os(iOS)
    nonisolated private static func sameMenus(_ a: Self, _ b: Self) -> Bool { a.handlers === b.handlers }
    #else
    nonisolated private static func sameMenus(_ a: Self, _ b: Self) -> Bool { a.menus == b.menus }
    #endif

    var body: some View {
        let layout = SecondaryLayout<AgentWorktreePlacement>(model.link(workspace.group))
        let offered = Command.allCases.filter { command in
            switch command {
            case .openParent: parent != nil
            case .delete: delete != nil && WorktreeDeletionTarget.offered(workspace)
            default: true
            }
        }
        let pinned = offered.filter { layout.choice($0.placement) == .pinned }
        let more = offered.filter { layout.choice($0.placement) == .more }
        if !pinned.isEmpty {
            Section { ForEach(pinned, id: \.self) { action($0) } }
        }
        ForEach([0, 1, 2], id: \.self) { section in
            let native = offered.filter { $0.section == section && layout.choice($0.placement) == nil }
            if !native.isEmpty {
                Section { ForEach(native, id: \.self) { action($0) } }
            }
        }
        if !more.isEmpty {
            Menu {
                ForEach(more, id: \.self) { action($0) }
            } label: { Label("More", systemImage: Theme.Icon.moreMenu) }
        }
        if let agent {
            Section { agentMenu(agent) }
        } else if !sessions.isEmpty {
            Section {
                ForEach(sessions) { session in
                    Menu { agentMenu(session) } label: {
                        Label { Text(session.title).lineLimit(1) } icon: {
                            AgentMark(session)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private func action(_ command: Command) -> some View {
        switch command {
        case .open:
            Button { open(workspace) } label: { command.label(Theme.Icon.openSpace) }
                .accessibilityIdentifier("worktree.open")
        case .newSession:
            Button { newSession(workspace) } label: { command.label(Theme.Icon.compose) }
                .disabled(!workspace.online || !workspace.available || workspace.cwd.isEmpty)
                .accessibilityIdentifier("workspace.newSession")
        case .newChild:
            Button { newChild(workspace) } label: { command.label(Theme.Icon.newWorktree) }
                .disabled(!workspace.online || !workspace.available)
                .accessibilityIdentifier("workspace.newChild")
        case .rename:
            Button { rename(workspace) } label: { command.label(Theme.Icon.edit) }
                .disabled(!workspace.online || !workspace.available)
                .accessibilityIdentifier("worktree.rename")
        case .copyPath:
            Button { UIPasteboard.general.string = workspace.cwd } label: { command.label(Theme.Icon.copy) }
                .disabled(workspace.cwd.isEmpty)
                .accessibilityIdentifier("worktree.copyPath")
        case .copyName:
            Button { UIPasteboard.general.string = workspace.title } label: { command.label(Theme.Icon.copy) }
                .accessibilityIdentifier("worktree.copyName")
        case .openParent:
            if let parent {
                Button { open(parent) } label: { command.label(Theme.Icon.parentFolder) }
                    .accessibilityIdentifier("worktree.openParent")
            }
        case .delete:
            if let delete {
                Button(role: .destructive) { delete(workspace) } label: { command.label(Theme.Icon.delete) }
                    .disabled(!WorktreeDeletionTarget.allowed(workspace, hasChildren: hasChildren))
                    .accessibilityIdentifier("worktree.delete")
            }
        }
    }

    @ViewBuilder private func agentMenu(_ session: Session) -> some View {
        #if os(iOS)
        AgentActionMenuReader(session: session, fromWorktreeSubmenu: agent == nil, handlers: handlers)
        #else
        if let menu = menus.first(where: { $0.key == session.key }) { menu.equatable() }
        #endif
    }

}
