import SwiftUI

/// What an In Progress row opens onto (#25668; the web's `RowStepsBody`), under its title's column: its subtasks (each
/// opens its task), else its Agent's checklist, then the Agent's own words marked as the original, then Open Task.
struct RowStepsView: View {
    var steps: RowSteps
    var onOpenTask: () -> Void
    var onOpenSubtask: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(steps.subtasks) { subtask($0) }
            ForEach(Array(steps.checklist.enumerated()), id: \.offset) { _, item in checklistItem(item) }
            if let original = steps.original {
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                    Text("Original [Row Steps]").foregroundStyle(.tertiary)
                    Text(original).foregroundStyle(.secondary).lineLimit(2)
                }
                .font(Theme.Font.caption)
                .padding(.vertical, Theme.Space.xxs)
                .padding(.leading, TrayOpenTaskButton.lead)
                .padding(.trailing, Theme.Space.m)
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("action-tray.original")
            }
            TrayOpenTaskButton(action: onOpenTask)
        }
    }

    private func subtask(_ s: RowSteps.Subtask) -> some View {
        let done = s.state == .done
        return Button { onOpenSubtask(s.id) } label: {
            HStack(spacing: Theme.Space.s) {
                Group {
                    if done {
                        ThemedIcon(Theme.Icon.successFilled).font(Theme.Font.caption).foregroundStyle(Theme.positive)
                    } else {
                        StatusDot(state: s.state.agentState, size: Theme.Size.dotS)
                    }
                }
                .scaledFrame(width: Theme.Size.markM)
                Text(s.title).font(Theme.Font.caption).lineLimit(1)
                    .strikethrough(done)
                    .foregroundStyle(done ? AnyShapeStyle(.secondary) : AnyShapeStyle(.primary))
                Spacer(minLength: Theme.Space.s)
                Text(s.state.label).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            .padding(.leading, TrayOpenTaskButton.lead - Theme.Size.markM - Theme.Space.s)
            .padding(.trailing, Theme.Space.m)
            .tapTargetHeight()
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(String(localized: "Open “\(s.title)”, \(s.state.label) [Row Steps]"))
        .accessibilityIdentifier("action-tray.step")
    }

    private func checklistItem(_ item: SessionChecklist.Item) -> some View {
        HStack(spacing: Theme.Space.s) {
            Group {
                switch item.status {
                case .done: ThemedIcon(Theme.Icon.successFilled).font(Theme.Font.caption).foregroundStyle(Theme.positive)
                case .inProgress: StatusDot(state: .working, size: Theme.Size.dotS)
                case .failed: ThemedIcon(Theme.Icon.errorFilled).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                case .skipped, .pending: StatusDot(state: .offline, size: Theme.Size.dotS)
                }
            }
            .scaledFrame(width: Theme.Size.markM)
            Text(item.text).font(Theme.Font.caption).lineLimit(1)
                .strikethrough(item.status == .done || item.status == .skipped)
                .foregroundStyle(item.status == .failed ? AnyShapeStyle(Theme.danger)
                    : item.status == .inProgress ? AnyShapeStyle(.primary) : AnyShapeStyle(.secondary))
            Spacer(minLength: Theme.Space.s)
            if item.status == .failed || item.status == .skipped {
                Text(item.status.word).font(Theme.Font.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
        .padding(.leading, TrayOpenTaskButton.lead - Theme.Size.markM - Theme.Space.s)
        .padding(.trailing, Theme.Space.m)
        .padding(.vertical, Theme.Space.xxs)
        .accessibilityElement(children: .combine)
        .accessibilityValue(item.status.word)
        .accessibilityIdentifier("action-tray.plan-step")
    }
}

/// Open Task under a row opened in place (Needs You's and In Progress'): a quiet word and its ›, under the row's words.
struct TrayOpenTaskButton: View {
    var action: () -> Void

    /// Where a row's words start: its inset, its mark's column and the gap after it.
    static let lead = Theme.Space.m + Theme.Size.markM + Theme.Space.s

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            Color.clear.scaledFrame(width: Theme.Size.markM, height: 0).accessibilityHidden(true)
            Button(action: action) {
                HStack(spacing: Theme.Space.xxs) {
                    Text("Open Task").lineLimit(1)
                    ThemedIcon(Theme.Icon.disclosure).font(Theme.Font.caption)
                }
                .font(Theme.Font.captionMedium).foregroundStyle(.secondary)
                .tapTargetHeight()
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("action-tray.open-task")
        }
        .padding(.horizontal, Theme.Space.m)
    }
}
