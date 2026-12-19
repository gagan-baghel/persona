import SwiftUI
import PersonaWire
#if canImport(PersonaAgentSwitch)
import PersonaAgentSwitch
#endif

#if canImport(PersonaAgentSwitch)
/// Full-width engine-switch divider rendered in place of the generic context chip (#23393, Refs #5302).
/// Shows source/target engines, optional model, resumed/summary badge, and an expandable handoff panel.
struct EngineSwitchDividerView: View, Equatable {
    @Environment(AppModel.self) private var model
    let handoff: EngineHandoff
    let item: Item
    let sourceKey: SessionKey
    var manager: String?
    var allowsActions = false

    @State private var expanded = false
    @State private var loadedFullText: String? = nil
    @State private var loadingFullText = false
    @State private var fullTextFailed = false

    private struct HandoffScope: Hashable {
        let source: SessionKey
        let manager: String?
        let handoffID: String
    }

    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.handoff == b.handoff && a.item.id == b.item.id && a.item.fullSize == b.item.fullSize && a.sourceKey == b.sourceKey
            && a.item.sourceFingerprint == b.item.sourceFingerprint && a.manager == b.manager && a.allowsActions == b.allowsActions
    }

    private var fromName: String { AgentSwitchAdapter.engineDisplayName(handoff.from) }
    private var toName: String { AgentSwitchAdapter.engineDisplayName(handoff.to) }
    private var modelName: String? { handoff.model.flatMap { SessionModes.modelName($0) ?? $0 } }
    private var badgeText: String {
        handoff.resumed
            ? String(localized: "Session resumed [Engine Switch]")
            : String(localized: "Continued from summary [Engine Switch]")
    }
    private var hasSummary: Bool { handoff.compact != nil || !handoff.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    private var title: String {
        handoff.compact == nil ? String(localized: "Switched from \(fromName) to \(toName)") : String(localized: "Handoff [Chat Divider]")
    }

    private var rule: some View {
        Rectangle()
            .fill(Theme.cardStroke)
            .frame(height: Theme.Size.hairline)
            .frame(minWidth: Theme.Space.l, maxWidth: .infinity)
    }

    @ViewBuilder
    private func chipContent(compact: Bool) -> some View {
        HStack(spacing: Theme.Space.xs) {
            ThemedIcon(Theme.Icon.switchAgents)
                .scaledFrame(width: Theme.Size.iconXS, height: Theme.Size.iconXS)
            if handoff.compact != nil {
                Text(title)
                    .lineLimit(1)
            } else {
                if compact {
                    Text(verbatim: "\(fromName) → \(toName)")
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                } else {
                    Text(title)
                        .lineLimit(1)
                }
                if let modelName, !modelName.isEmpty {
                    Text(verbatim: "·")
                        .foregroundStyle(.tertiary)
                    Text(verbatim: modelName)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                Text(verbatim: "·")
                    .foregroundStyle(.tertiary)
                Text(badgeText)
                    .lineLimit(1)
                    .minimumScaleFactor(0.85)
            }
            if hasSummary {
                DisclosureChevron(open: expanded)
                    .font(Theme.Font.labelStrong)
            }
        }
        .font(Theme.Font.label)
        .foregroundStyle(.secondary)
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.xs)
        .background(Theme.pageBackground.opacity(Theme.Fade.dividerBackground), in: .capsule)
        .overlay(Capsule().strokeBorder(Theme.cardStroke, lineWidth: Theme.Size.hairline))
    }

    @ViewBuilder
    private func chipRow(compact: Bool) -> some View {
        HStack(spacing: Theme.Space.m) {
            rule
            if hasSummary {
                Button {
                    Haptics.tap()
                    withAnimation(Theme.Motion.reduced ? nil : Theme.Motion.state) {
                        expanded.toggle()
                    }
                } label: {
                    chipContent(compact: compact)
                        .contentShape(.capsule)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(title)
                .accessibilityHint(String(localized: "View handoff context"))
                .accessibilityValue(expanded ? String(localized: "Expanded") : String(localized: "Collapsed"))
                .accessibilityIdentifier("chat.engineSwitch.toggle")
            } else {
                chipContent(compact: compact)
            }
            rule
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            ViewThatFits(in: .horizontal) {
                MeasuredOnce { chipRow(compact: false) }
                MeasuredOnce { chipRow(compact: true) }
            }
            if expanded, hasSummary {
                handoffPanel
                    .transition(.opacity)
            }
        }
        .padding(.vertical, Theme.Space.s)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("chat.engineSwitch")
    }

    private var handoffPanel: some View {
        let shownText = loadedFullText ?? handoff.text
        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            if let reference = handoff.compact, let client = model.api(sourceKey.group)?.manager(manager) {
                CompactHandoffPanel(reference: reference, handoff: handoff, sourceKey: sourceKey, client: client,
                                    fallback: shownText, allowsActions: allowsActions,
                                    allowsRoles: model.collaborationRolesEnabled(for: sourceKey)) {
                    fullTextButton
                }
                .id(HandoffScope(source: sourceKey, manager: client.managerID, handoffID: reference.handoffID))
            } else {
                Text(handoff.compact == nil
                     ? String(localized: "Handoff summary sent to the new engine (not part of the chat transcript)")
                     : String(localized: "Handoff summary"))
                    .font(Theme.Font.labelMedium)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                Text(verbatim: shownText)
                    .font(Theme.Font.code)
                    .foregroundStyle(.primary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                fullTextButton
            }
        }
        .padding(Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Theme.Radius.card).strokeBorder(Theme.cardStroke, lineWidth: Theme.Size.hairline))
        .accessibilityIdentifier("chat.engineSwitch.handoff")
    }

    @ViewBuilder private var fullTextButton: some View {
        if item.fullSize != nil, loadedFullText == nil {
            Button {
                Task { await loadFullHandoff() }
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    if loadingFullText {
                        ProgressView().controlSize(.mini)
                    } else {
                        ThemedIcon(fullTextFailed ? Theme.Icon.retry : Theme.Icon.openDocument)
                            .font(Theme.Font.labelStrong)
                    }
                    Text(fullTextFailed
                         ? String(localized: "Couldn't load full handoff. Try again.")
                         : String(localized: "View full handoff"))
                        .font(Theme.Font.labelStrong)
                        .lineLimit(1)
                }
                .foregroundStyle(fullTextFailed ? Theme.danger : Theme.accent)
            }
            .buttonStyle(.plain)
            .disabled(loadingFullText)
            .accessibilityIdentifier("chat.engineSwitch.fullText")
        }
    }

    private func loadFullHandoff() async {
        guard !loadingFullText, let api = model.api(sourceKey.group) else { return }
        loadingFullText = true
        fullTextFailed = false
        defer { loadingFullText = false }
        do {
            let full = try await api.fullItem(sourceKey, id: item.id)
            if let fingerprint = item.sourceFingerprint, full.sourceFingerprint != fingerprint {
                fullTextFailed = true
                return
            }
            if let parsed = EngineHandoffExtract.handoff(in: full.text), !parsed.text.isEmpty {
                loadedFullText = parsed.text
            } else if let text = full.text, !text.isEmpty {
                loadedFullText = text
            } else {
                loadedFullText = handoff.text
            }
        } catch {
            fullTextFailed = true
        }
    }
}

/// Inline status row shown for an unavailable or failed earlier `engine_history` leg.
struct EngineHistoryNoticeRow: View {
    let kind: EngineHistoryNoticeKind
    var onRetry: (() -> Void)? = nil

    var body: some View {
        switch kind {
        case .unavailable(let engine):
            let name = AgentSwitchAdapter.engineDisplayName(engine)
            HStack(spacing: Theme.Space.xs) {
                ThemedIcon(Theme.Icon.info)
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                Text("Earlier history from \(name) isn't available on this computer.")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .frame(maxWidth: .infinity)
            .accessibilityIdentifier("chat.engineHistory.unavailable")
        case .failed(_, _, let error):
            VStack(spacing: Theme.Space.s) {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(Theme.Icon.error)
                        .font(Theme.Font.label)
                        .foregroundStyle(Theme.danger)
                    Text(error.map { String(localized: "Couldn't load earlier history: \($0)") }
                         ?? String(localized: "Couldn't load earlier conversation history."))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let onRetry {
                    Button(action: onRetry) {
                        Label {
                            Text("Retry")
                                .font(Theme.Font.captionStrong)
                                .lineLimit(1)
                        } icon: {
                            ThemedIcon(Theme.Icon.retry)
                        }
                    }
                    .themedButton()
                    .accessibilityIdentifier("chat.engineHistory.retry")
                }
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .frame(maxWidth: .infinity)
            .accessibilityIdentifier("chat.engineHistory.failed")
        }
    }
}
#endif
