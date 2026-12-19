import SwiftUI

// Several groups of hubs on one device (docs/protocol/multi-hub.md): what the merged lists and the hub-level pages show of them.
// With one group none of this draws anything: every screen stays what it was.

/// The group filter of the merged lists (Agents, the ⋯ menu): "" every group, "=<group>" one of them (the default
/// group's id is "", hence the mark).
nonisolated enum HubFilter {
    static let key = "dev.hubFilter"
    static func value(_ group: String) -> String { "=" + group }
    static func matches(_ filter: String, _ group: String) -> Bool { filter.isEmpty || filter == "=" + group }
    static func group(_ filter: String) -> String? { filter.hasPrefix("=") ? String(filter.dropFirst()) : nil }

    /// What a list narrowed to one group shows (#11657): the current hub (`AppModel.hubGroup`), whichever group the
    /// stored filter names. The Agents list and the hub-level pages (Persona and its sidebar, the Inbox) then never show
    /// two different hubs: making another hub current anywhere moves the narrowed list with it, and picking one group in
    /// the list's menu makes it the current hub (`AgentsMenus`). Every group ("") stays every group; `current` nil (not
    /// paired) leaves the filter as it is.
    static func shown(_ filter: String, current: String?) -> String {
        guard !filter.isEmpty, let current else { return filter }
        return value(current)
    }

    /// The computer a list showing `filter` stays narrowed to (`dev.machineFilter`: a `MachineRef.path`, "" every
    /// computer): none when it is another group's. The list's group follows the current hub (`shown`), so a computer
    /// picked before another hub was made current can be the hub before's; kept, the list read that hub's agents (its
    /// `selectedHub` goes by the computer) and drew only this hub's on that computer: none (#11657).
    static func machine(_ machine: String, shown filter: String) -> String {
        machine.isEmpty || matches(filter, MachineRef(path: machine).group) ? machine : ""
    }
}

/// A list's computer filter kept to the group it shows (`HubFilter.machine`), when the list first shows as well as when
/// its group changes after (#11657): a hub made current while the list was not there (another page in front, the app not
/// running) or a filter stored before the list followed the current hub left it on a computer of the hub before.
struct MachineFilterFollowsHub: ViewModifier {
    /// The group the list shows (`HubFilter.shown`).
    let hubFilter: String
    @Binding var machineFilter: String

    func body(content: Content) -> some View {
        content.onChange(of: hubFilter, initial: true) { _, shown in
            let kept = HubFilter.machine(machineFilter, shown: shown)
            if kept != machineFilter { machineFilter = kept }
        }
    }
}

/// The group a hub-level page (Persona, Inbox, the hub's settings) shows, and the menu to pick another; nothing with
/// one group. Each group has its own Persona, inbox and settings: they are not merged (docs/archive/operations/plan-hub-mesh.md 2.6).
struct HubSwitcher: View {
    @Environment(AppModel.self) private var model
    /// Only the group's icon and name, for a bar; the full label elsewhere.
    var compact = false
    /// Let the name shrink and truncate to the parent's width instead of reserving its ideal width.
    var fitsWidth = false

    var body: some View {
        if model.isMultiHub, let current = model.hub?.group {
            Menu {
                Picker("hub", selection: Binding(get: { current }, set: { model.selectHub($0) })) {
                    ForEach(model.groupIDs, id: \.self) { g in
                        Label(model.groupName(g), systemImage: Theme.Icon.hubGroup).tag(g)
                    }
                }
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(Theme.Icon.hubGroup)
                    Text(model.groupName(current))
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .minimumScaleFactor(0.75)
                    ThemedIcon(Theme.Icon.expand).font(Theme.Font.labelHeavy)
                }
                .font(compact ? Theme.Font.label : Theme.Font.secondaryStrong)
                .foregroundStyle(Color.secondary)
                .fixedSize(horizontal: !fitsWidth, vertical: true)
            }
            .accessibilityIdentifier("hub.switcher")
            .accessibilityLabel("Current hub: \(model.groupName(current))")
        }
    }
}

/// A group's link to its hub as a dot: up, being opened, or down.
struct HubStatusDot: View {
    var live: LiveConnection

    var body: some View {
        Circle()
            .fill(color)
            .scaledFrame(width: Theme.Size.dotS, height: Theme.Size.dotS)
            .accessibilityHidden(true)
    }

    private var color: Color {
        if live.rejected || live.incompatible != .ok { return Theme.caution } // credential or version refused: not an ordinary outage
        if live.inGrace { return Theme.positive } // dropped a moment ago and coming back (a hub restart): nothing to say
        return switch live.state {
        case .connected: live.stalled ? Theme.caution : Theme.positive
        case .connecting: Theme.caution
        case .idle, .failed: Color.secondary
        }
    }
}
