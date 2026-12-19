import PersonaWire
import SwiftUI

// How a supervised task stands (#3124, docs/assistant/unified-entry.md ("Supervision")) and what its agent reported (#5112): a chip and
// the count of criteria met on its card and its rows, the checklist on its page, a line in the conversation for each
// review and each report. The words and the logic are in Shared/Supervision.swift; web: views/assistant/Supervision.tsx.

/// The review's chip, with the criteria met ("Rework round 1 · 1/2"); nothing for a task that is not supervised.
/// `compact`: a step quieter, without the mark, for a list row's status line (the to-do lists).
struct ReviewChip: View {
    var todo: TodoItem
    var compact = false

    var body: some View {
        if let badge = todo.reviewBadge {
            Chip(text: badge.text, symbol: compact ? nil : Theme.Icon.supervised, look: .review(badge.tone), compact: compact)
        }
    }
}

/// The task's criteria on its page, each as its latest review found it, and what the supervisor said last.
struct ReviewChecklist: View {
    var todo: TodoItem

    var body: some View {
        if let sup = todo.supervision {
            let list = sup.checklist
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                HStack(spacing: Theme.Space.s) {
                    Text("Done when")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    ReviewChip(todo: todo)
                    Spacer(minLength: Theme.Space.s)
                    if let m = sup.expectMinutes, m > 0 {
                        Text("About \(m) min")
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .fixedSize()
                    }
                }
                if let recheck = sup.acceptanceRecheck {
                    AcceptanceRecheckBanner(recheck: recheck, todoID: todo.id)
                }
                if list.isEmpty {
                    Text("No criteria were given")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                } else {
                    VStack(alignment: .leading, spacing: Theme.Space.sm) {
                        ForEach(list, id: \.criterion) { CriterionRow(item: $0) }
                    }
                }
                if let note = sup.latestReview?.note?.trimmingCharacters(in: .whitespacesAndNewlines), !note.isEmpty {
                    Text("Supervisor: \(note)")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
                let autoReviewRunning = AutoReviewPresentation.isRunning(sup.autoReview, flag: sup.autoReviewRunning)
                if let autoReview = sup.autoReview {
                    AutoReviewSection(review: autoReview, running: autoReviewRunning)
                } else if autoReviewRunning {
                    AutoReviewRunningBadge()
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityIdentifier("review-checklist")
        }
    }
}

/// Inline supervisor recheck status shown on To Verify cards, Brief acceptance rows, and task details.
struct AcceptanceRecheckBanner: View {
    var recheck: TaskSupervision.AcceptanceRecheck?
    var todoID: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.time)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(Theme.cautionText)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(recheck?.headline ?? TaskSupervision.AcceptanceRecheck.loadingHeadline)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
                if let recheck {
                    Text(recheck.queueDetail)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.s)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("acceptance.recheck.\(todoID)")
    }
}

/// Contextual inline Pass error displayed inside the card above its footer instead of overlaying chat content.
struct InlineAcceptanceErrorBanner: View {
    var message: String
    var todoID: String
    var dismiss: () -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            ThemedIcon(Theme.Icon.errorFilled)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(Theme.danger)
            Text(message)
                .font(Theme.Font.caption)
                .foregroundStyle(Theme.danger)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            Button(action: dismiss) {
                ThemedIcon(Theme.Icon.close)
                    .font(Theme.Font.labelStrong)
                    .foregroundStyle(.secondary)
                    .frame(minWidth: Theme.Size.tapTarget, minHeight: Theme.Size.tapTarget)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(String(localized: "Dismiss"))
            .accessibilityIdentifier("acceptance.error.dismiss.\(todoID)")
        }
        .padding(.leading, Theme.Space.m)
        .padding(.trailing, Theme.Space.xs)
        .padding(.vertical, Theme.Space.xs)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("acceptance.error.\(todoID)")
    }
}

/// Live in-progress badge shown in task detail when only `auto_review_running == true` is present without details.
private struct AutoReviewRunningBadge: View {
    var body: some View {
        HStack(spacing: Theme.Space.xs) {
            ProgressView().controlSize(.small)
            Text("Independent review")
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.primary)
            Text("In progress")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
        }
        .padding(.horizontal, Theme.Space.s)
        .padding(.vertical, Theme.Space.xs)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("auto-review.running")
    }
}

/// Collapsible `#2173` AutoReview detail card mounted in `ReviewChecklist`: outcome badge, rework round,
/// turns/tool_calls budget stats, launcher/model, dedup_joined indicator, and Markdown findings/error.
struct AutoReviewSection: View {
    var review: AutoReview
    var running: Bool
    @State private var expanded = false

    private var outcome: AutoReviewOutcome? { AutoReviewPresentation.effectiveOutcome(for: review) }

    private var outcomeLook: Chip.Look {
        if running { return .neutral }
        guard let outcome else { return .neutral }
        switch AutoReviewPresentation.semanticLevel(for: outcome) {
        case .positive: return .tint(Theme.positive)
        case .danger: return .tint(Theme.danger)
        case .caution: return .tint(Theme.caution.opacity(0.14), text: Theme.cautionText)
        case .neutral: return .neutral
        }
    }

    private var outcomeLabel: String {
        if running { return String(localized: "In progress") }
        guard let outcome else { return String(localized: "In progress") }
        return Self.label(for: outcome)
    }

    private var metadataLine: String? {
        var parts: [String] = []
        if let count = review.count, count > 0 || outcome == .clean || outcome == .blocking || outcome == .reworkCapReached {
            parts.append(String(localized: "\(count) findings"))
        }
        if let blocking = review.blocking, blocking > 0 {
            parts.append(String(localized: "\(blocking) blocking"))
        }
        if let round = review.reworkRound, round > 0 {
            parts.append(ReviewText.rework(round: round))
        }
        if let turns = review.turns, turns > 0 {
            parts.append(String(localized: "\(turns) turns"))
        }
        if let toolCalls = review.toolCalls, toolCalls > 0 {
            parts.append(String(localized: "\(toolCalls) tool calls"))
        }
        if let reviewer = AutoReviewPresentation.reviewerLabel(for: review) {
            parts.append(reviewer)
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private var findingsText: String {
        (review.findings ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var errorText: String {
        (review.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        DisclosureSection(isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                if !findingsText.isEmpty {
                    InteractionMarkdown(text: findingsText)
                        .textSelection(.enabled)
                        .padding(Theme.Space.s)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                        .accessibilityIdentifier("auto-review.findings")
                }
                if !errorText.isEmpty {
                    HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                        ThemedIcon(Theme.Icon.error)
                            .font(Theme.Font.labelStrong)
                            .foregroundStyle(Theme.cautionText)
                        Text(errorText)
                            .font(Theme.Font.caption)
                            .foregroundStyle(Theme.cautionText)
                            .fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                    }
                    .padding(Theme.Space.s)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Theme.caution.opacity(0.14), in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                    .accessibilityIdentifier("auto-review.error")
                }
                if findingsText.isEmpty && errorText.isEmpty {
                    Text(running ? String(localized: "Independent review is running…") : String(localized: "No detailed review notes"))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .padding(.top, Theme.Space.xs)
        } label: {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                FlowLayoutRow(spacing: Theme.Space.xs) {
                    if running {
                        ProgressView().controlSize(.small)
                    }
                    Text("Independent review")
                        .font(Theme.Font.captionStrong)
                        .foregroundStyle(.primary)
                        .accessibilityIdentifier("auto-review.section")
                    Chip(text: outcomeLabel, look: outcomeLook, compact: true)
                    if review.dedupJoined == true {
                        Chip(text: String(localized: "Shared review"), look: .neutral, compact: true)
                            .accessibilityIdentifier("auto-review.dedup")
                    }
                }
                if let metadataLine {
                    Text(metadataLine)
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.top, Theme.Space.xs)
    }

    static func label(for outcome: AutoReviewOutcome) -> String {
        switch outcome {
        case .clean: String(localized: "Nothing blocking")
        case .blocking: String(localized: "Blocking issues")
        case .reworkCapReached: String(localized: "Rework cap reached")
        case .timedOut: String(localized: "Timed out")
        case .budgetExceeded: String(localized: "Budget exceeded")
        case .permissionBlocked: String(localized: "Permission blocked")
        case .unavailable: String(localized: "Reviewer unavailable")
        case .skipped: String(localized: "Skipped")
        case .failed: String(localized: "Didn't finish")
        case .cancelled: String(localized: "Canceled")
        case .unknown(let raw): raw.isEmpty ? String(localized: "Review") : raw
        }
    }
}

/// One criterion: met (a check), missing (a cross), not reviewed yet (a clock) or added after a standing acceptance and
/// not checked (a dash), with its evidence or gap below.
private struct CriterionRow: View {
    var item: ReviewCheckItem

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            ThemedIcon(symbol)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(color)
                .scaledFrame(width: Theme.Size.markM)
                .accessibilityLabel(markLabel)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(item.criterion)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.primary)
                    .fixedSize(horizontal: false, vertical: true)
                if let e = item.evidence {
                    Text(e)
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var symbol: String {
        switch item.mark {
        case .met: Theme.Icon.done
        case .missing: Theme.Icon.unmet
        case .open: Theme.Icon.time
        case .unchecked: Theme.Icon.notChecked
        }
    }

    private var color: Color {
        switch item.mark {
        case .met: Theme.positive
        case .missing: Theme.danger
        case .open, .unchecked: .secondary
        }
    }

    private var markLabel: String {
        switch item.mark {
        case .met: String(localized: "Met")
        case .missing: String(localized: "Missing")
        case .open: String(localized: "Not reviewed yet")
        case .unchecked: String(localized: "Not checked")
        }
    }
}

/// "Nobody is working on this · closed after an error" (#3618, docs/assistant/todos.md "Nobody is working on this"): an
/// open task every agent of which is gone, with nothing set to bring one back. Drawn where the task's supervision
/// state is (its to-do row, its page; the task board says it in its subtitle), in the caution color with the warning
/// mark; not while the task waits for the user, which is not waiting on an agent. The native Mac app is frozen and does
/// not draw it.
struct OrphanedLine: View {
    var todo: TodoItem
    var state: TaskState

    var body: some View {
        if state != .needsYou, let line = todo.orphanedLine {
            // Not a `Label`: in a list row its icon takes the row's icon column, far from the words.
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                ThemedIcon(Theme.Icon.error).font(Theme.Font.labelStrong)
                Text(line).lineLimit(2)
            }
            .font(Theme.Font.caption)
            .foregroundStyle(Theme.cautionText)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("task-orphaned-line")
        }
    }
}
