import PersonaWire
import SwiftUI

/// Rich Markdown interaction card for `#1808` explicit independent reviews (`tool_name == "persona_session_review"`).
/// Renders kicker provenance, a collapsible/scrollable findings report, an advisory-only footer for `plan`/`decision`
/// reviews (never styled green/positive), and the two original answer buttons keyed by the full `q.question`.
struct SessionReviewCard: View {
    @Environment(AppModel.self) private var model
    @Environment(\.cardFormCap) private var formCap
    var interaction: Interaction

    @State private var expanded = false
    @State private var busyAction: (uid: String, label: String)?
    @State private var lastAttemptedLabel: String?
    @State private var reportNaturalHeight: CGFloat = 0
    @State private var contentHeight: CGFloat = 0
    @State private var footerHeight: CGFloat = 0
    @State private var failureHeight: CGFloat = 0

    private static let collapsedReportMaxHeight: CGFloat = 220

    private var question: Question? { interaction.questions?.first }
    private var options: [QuestionOption] { question?.options ?? [] }
    private var answerLocked: Bool { interaction.answerDeliveryState?.blocksAnswer == true }
    private var currentBusyLabel: String? { busyAction?.uid == interaction.uid ? busyAction?.label : nil }
    private var isSending: Bool { !answerLocked && (currentBusyLabel != nil || model.answerProgress(interaction.uid) == .sending) }
    private var failure: String? { answerLocked ? nil : model.answerFailure(interaction.uid) }
    private var reportNeedsCollapse: Bool { reportNaturalHeight > Self.collapsedReportMaxHeight }

    private var optionPair: (send: QuestionOption, dismiss: QuestionOption)? {
        guard let split = SessionReviewPresentation.optionSplit(actions: options.map(\.action)) else { return nil }
        return (options[split.sendIndex], options[split.dismissIndex])
    }

    private var kindLabel: String? {
        switch interaction.reviewKind {
        case .plan: String(localized: "Plan second opinion")
        case .decision: String(localized: "Decision second opinion")
        case .code, .unknown, nil: nil
        }
    }

    private var kicker: String {
        let findingsText = interaction.reviewCount.map { count in
            String(localized: "\(count) findings")
        }
        let blockingText = interaction.reviewBlockingCount.flatMap { count in
            count > 0 ? String(localized: "\(count) blocking") : nil
        }
        return SessionReviewPresentation.kicker(
            summary: interaction.summary,
            reviewKind: interaction.reviewKind,
            reviewCount: interaction.reviewCount,
            blockingCount: interaction.reviewBlockingCount,
            reviewerLauncher: interaction.reviewerLauncher,
            reviewerModel: interaction.reviewerModel,
            kindLabel: kindLabel,
            findingsText: findingsText,
            blockingText: blockingText,
            fallback: question?.header ?? String(localized: "Independent Review")
        )
    }

    private var titleText: String {
        guard let question else { return String(localized: "Independent Review") }
        return SessionReviewPresentation.titleLine(
            question: question.question,
            header: question.header,
            fallback: String(localized: "Independent Review")
        )
    }

    private var reportText: String {
        (interaction.reviewReport ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var contentCap: CGFloat? {
        guard formCap > 0, formCap.isFinite else { return nil }
        let fixed = (footerHeight > 0 ? footerHeight + Theme.Space.m : 0) + (failure != nil ? failureHeight + Theme.Space.m : 0)
        let available = max(formCap - fixed, Theme.Size.tapTarget)
        return min(contentHeight == 0 ? available : contentHeight, available)
    }

    var body: some View {
        if let q = question, let pair = optionPair {
            VStack(alignment: .leading, spacing: Theme.Space.m) {
                ScrollView {
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        kickerRow
                        Text(titleText)
                            .font(Theme.Font.secondaryStrong)
                            .foregroundStyle(.primary)
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("session-review-card.title")

                        if !reportText.isEmpty {
                            reportBox
                        }

                        if SessionReviewPresentation.isAdvisoryOnly(reviewKind: interaction.reviewKind) {
                            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                                ThemedIcon(Theme.Icon.info)
                                    .font(Theme.Font.label)
                                    .foregroundStyle(.secondary)
                                Text("Advisory only — never auto-approves")
                                    .font(Theme.Font.label)
                                    .foregroundStyle(.secondary)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .accessibilityIdentifier("session-review-card.advisory")
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { contentHeight = $0 }
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(height: contentCap)

                if let failure, !isSending {
                    AnswerFailureRow(message: failure) {
                        if let label = lastAttemptedLabel ?? optionPair?.send.label {
                            submit(question: q, label: label)
                        }
                    }
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { failureHeight = $0 }
                }

                footer(question: q, sendOption: pair.send, dismissOption: pair.dismiss)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { footerHeight = $0 }
            }
            .accessibilityIdentifier("session-review-card")
        } else {
            QuestionForm(interaction: interaction)
        }
    }

    private var kickerRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
            ThemedIcon(Theme.Icon.reviewChanges)
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
            Text(kicker)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityIdentifier("session-review-card.kicker")
    }

    private var reportBox: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            InteractionMarkdown(text: reportText)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { reportNaturalHeight = $0 }
                .frame(
                    maxWidth: .infinity,
                    maxHeight: (!expanded && reportNeedsCollapse) ? Self.collapsedReportMaxHeight : nil,
                    alignment: .topLeading
                )
                .clipped()
                .contentShape(.rect)
                .padding(Theme.Space.m)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                .accessibilityIdentifier("session-review-card.report")

            // The report past its first lines folds with the app's one fold (3.10.1: Show Full Text / Show Less).
            if reportNeedsCollapse || expanded {
                DisclosureButton(kind: .full, open: expanded, identifier: "session-review-card.toggle") {
                    Haptics.tap()
                    withAnimation(Theme.Motion.standard) { expanded.toggle() }
                }
            }
        }
    }

    private func footer(question: Question, sendOption: QuestionOption, dismissOption: QuestionOption) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Theme.Space.s) {
                actionButton(question: question, option: dismissOption, prominent: false)
                actionButton(question: question, option: sendOption, prominent: true)
            }
            VStack(spacing: Theme.Space.s) {
                actionButton(question: question, option: sendOption, prominent: true)
                actionButton(question: question, option: dismissOption, prominent: false)
            }
        }
        .disabled(isSending || answerLocked)
    }

    private func actionButton(question: Question, option: QuestionOption, prominent: Bool) -> some View {
        let spinning = currentBusyLabel == option.label
        return Button {
            submit(question: question, label: option.label)
        } label: {
            Text(option.label)
                .lineLimit(1)
                .frame(maxWidth: .infinity)
                .opacity(spinning ? 0 : 1)
                .overlay {
                    if spinning { ProgressView().controlSize(.small) }
                }
        }
        .font(Theme.Font.captionStrong)
        .themedButton(prominent: prominent)
        .accessibilityIdentifier(prominent ? "session-review-card.send" : "session-review-card.dismiss")
    }

    private func submit(question: Question, label: String) {
        guard !isSending, !answerLocked else { return }
        Haptics.tap()
        let uid = interaction.uid
        busyAction = (uid: uid, label: label)
        lastAttemptedLabel = label
        Task {
            defer {
                if busyAction?.uid == uid { busyAction = nil }
            }
            await model.resolve(interaction, Resolution(answers: [question.question: label]))
        }
    }
}
