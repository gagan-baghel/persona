import SwiftUI

/// In-context Unread control for Agent-introduced sessions (#19545).
struct AgentIntroducedUnreadSection: View {
    @Environment(AppModel.self) private var model
    let count: Int, hiddenCount: Int
    @Binding var showing: Bool
    let selectedHub: String?, compact: Bool, floating: Bool
    @StoredValue("agents.agentIntroducedUnreadHintDismissed") private var hintDismissed = false
    private var activeStore: AgentsDisplayStore? { model.isDemo ? nil : selectedHub.flatMap { g in model.links.first { $0.group == g }?.agentsDisplay } ?? model.hub?.agentsDisplay }

    var body: some View {
        let font = compact ? CompactList.meta : Theme.Font.caption, strong = compact ? CompactList.metaStrong : Theme.Font.captionMedium
        if hiddenCount > 0 {
            wrap { HStack(spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.filter).font(font).foregroundStyle(.secondary)
                Text(showing ? String(localized: "Showing \(hiddenCount) agent-introduced") : String(localized: "\(hiddenCount) agent-introduced hidden")).font(font).foregroundStyle(.secondary).lineLimit(1)
                Spacer()
                Button(showing ? String(localized: "Hide") : String(localized: "Show")) { Haptics.tap(); withAnimation(Theme.Motion.standard) { showing.toggle() } }.font(strong).buttonStyle(.plain).foregroundStyle(Theme.accent).accessibilityIdentifier("agents.unreadAgentIntroducedFilter")
            } }
        } else if count > 0, let store = activeStore, store.hideAgentIntroducedUnread == false, !hintDismissed {
            wrap { VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(alignment: .top, spacing: Theme.Space.s) {
                    Text(count == 1 ? String(localized: "1 unread session was started by an Agent.") : String(localized: "\(count) unread sessions were started by Agents.")).font(font).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: Theme.Space.xs)
                    Button { Haptics.tap(); withAnimation(Theme.Motion.standard) { hintDismissed = true } } label: { ThemedIcon(Theme.Icon.close).font(Theme.Font.caption).foregroundStyle(.tertiary) }.buttonStyle(.plain).accessibilityLabel(String(localized: "Dismiss tip")).accessibilityIdentifier("agents.unreadAgentIntroducedDismiss")
                }
                Button { Haptics.tap(); Task { await store.setHideAgentIntroducedUnread(true) } } label: { Text(String(localized: "Quiet in Unread")).font(strong) }.buttonStyle(.plain).foregroundStyle(Theme.accent).disabled(store.savingHideAgentIntroducedUnread).accessibilityIdentifier("agents.unreadAgentIntroducedEnable")
            } }
        }
    }

    @ViewBuilder private func wrap<C: View>(@ViewBuilder _ content: () -> C) -> some View {
        Section { if floating { content().padding(Theme.Space.m).card(padding: 0) } else { content() } }
            .listRowInsets(compact ? CompactList.rowInsets : floating ? EdgeInsets(top: Theme.Space.xs, leading: Theme.Space.page, bottom: Theme.Space.xs, trailing: Theme.Space.page) : nil)
            .listRowBackground(floating ? Color.clear : nil).listRowSeparator(floating ? .hidden : .automatic)
    }
}
