import SwiftUI

/// Auxiliary views and lifecycle observers for the experimental Agents Highlights tab (#18803, #18885).
/// Kept in its own file so `AgentsList` stays small on the main-thread stack (`MainPagesStackTests`) and
/// zero observers attach while Highlights is off or unselected (P5).

/// Observes invalidation signals while Highlights is active and forwards them to `AgentHighlightsStore`.
struct AgentHighlightsWatcher: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var scenePhase
    let store: AgentHighlightsStore

    private var scopeKey: String {
        AgentHighlightsStore.scopeIdentifier(group: model.hub?.group, manager: model.assistantManagerID)
    }

    var body: some View {
        Color.clear
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .task(id: scopeKey) {
                store.configure(group: model.hub?.group, manager: model.assistantManagerID)
                await store.refresh(force: true)
            }
            .onChange(of: model.highlightsInvalidationRevision) {
                store.invalidate(force: false)
            }
            .onChange(of: model.hubHellos) {
                store.configure(group: model.hub?.group, manager: model.assistantManagerID, resetUnsupported: true)
                store.invalidate(force: true)
            }
            .onChange(of: scenePhase) { _, phase in
                if phase == .active {
                    store.invalidate(force: false)
                }
            }
    }
}

/// Resets per-hub 404 unsupported state if the user switches hub/assistant or reconnects to an upgraded hub.
struct AgentHighlightsScopeResetWatch: View {
    @Environment(AppModel.self) private var model
    let store: AgentHighlightsStore

    private var scopeKey: String {
        AgentHighlightsStore.scopeIdentifier(group: model.hub?.group, manager: model.assistantManagerID)
    }

    var body: some View {
        Color.clear
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onChange(of: scopeKey, initial: true) {
                store.configure(group: model.hub?.group, manager: model.assistantManagerID)
            }
            .onChange(of: model.hubHellos) {
                store.configure(group: model.hub?.group, manager: model.assistantManagerID, resetUnsupported: true)
            }
    }
}

/// Neutral offline notice shown above cached highlights when the hub is unreachable or a refresh failed.
struct AgentHighlightsOfflineRow: View {
    var body: some View {
        NoticeBanner(
            text: String(localized: "Offline · showing last saved highlights [Agent Highlights]"),
            tone: .neutral
        )
        .accessibilityIdentifier("agents.highlights.offline")
    }
}

/// Lightweight loading row shown on first visit before any cached highlights exist.
struct AgentHighlightsLoadingRow: View {
    var body: some View {
        HStack(spacing: Theme.Space.s) {
            ProgressView()
            Text("Loading…")
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
        }
        .padding(.vertical, Theme.Space.xs)
        .accessibilityIdentifier("agents.highlights.loading")
    }
}

/// Empty-pool state when the user has sessions, none currently qualify for Highlights.
struct AgentHighlightsEmptyView: View {
    var onViewAll: () -> Void

    var body: some View {
        EmptyStateView(
            symbol: Theme.Icon.agents,
            title: String(localized: "No highlighted Agents right now [Agent Highlights]"),
            message: String(localized: "Sessions waiting on you, pinned, running, or recently opened will appear here. [Agent Highlights]"),
            action: (String(localized: "View all Agents [Agent Highlights]"), onViewAll)
        )
        .accessibilityIdentifier("agents.highlights.empty")
    }
}

/// First-load error state when no cached highlights are available yet.
struct AgentHighlightsErrorView: View {
    var message: String
    var onRetry: () -> Void
    var onViewAll: () -> Void

    var body: some View {
        VStack(spacing: Theme.Space.m) {
            EmptyStateView(
                symbol: Theme.Icon.error,
                title: String(localized: "Couldn't load Highlights [Agent Highlights]"),
                message: message,
                action: (String(localized: "Retry"), onRetry)
            )
            Button(action: onViewAll) {
                Text(String(localized: "View all Agents [Agent Highlights]"))
                    .font(Theme.Font.secondaryMedium)
                    .lineLimit(1)
            }
            .buttonStyle(.borderless)
            .accessibilityIdentifier("agents.highlights.viewAll")
        }
        .accessibilityIdentifier("agents.highlights.error")
    }
}

/// Expand / collapse footer row for the Focused tier when it holds more than 10 sessions.
struct AgentHighlightsShowMoreRow: View {
    var expanded: Bool
    var hiddenCount: Int
    /// Every Focused session: Show All N counts these (3.10.1 `.all`, #23900).
    var total: Int
    var compact: Bool
    var floating: Bool
    var action: () -> Void

    var body: some View {
        Button {
            Haptics.tap()
            action()
        } label: {
            HStack(spacing: compact ? CompactList.gap : Theme.Space.s) {
                DisclosureLabel(kind: .all(total), open: expanded)
                Spacer(minLength: Theme.Space.xs)
            }
            .padding(.vertical, Theme.Space.xs)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityValue(expanded ? String(localized: "Expanded") : String(localized: "Collapsed [Readiness Card ee6046]"))
        .accessibilityIdentifier("agents.highlights.expand")
    }
}
