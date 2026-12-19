import SwiftUI
import PersonaWire

/// Chooses the evidence presentation without changing the question or its answer controls.
enum QuestionEvidencePresentation: Equatable {
    case plainText(String)
    case compact(ExtensionView, summary: String)
    case inline(ExtensionView)

    init(_ context: InteractionContextView, density: VisualAnswersDensity) {
        guard let view = context.view, density != .textOnly else {
            self = .plainText(context.fallback)
            return
        }
        if density == .compact {
            self = ExtensionEvidenceView.displayView(view).sections.isEmpty
                ? .plainText(context.fallback) : .compact(view, summary: context.fallback)
        } else {
            self = .inline(view)
        }
    }
}

struct QuestionContextEvidence: View {
    let context: InteractionContextView
    @Environment(AppModel.self) private var app
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var expanded = false

    var body: some View {
        Group {
            switch QuestionEvidencePresentation(context, density: app.visualAnswersDensity) {
            case .plainText(let fallback):
                Text(verbatim: fallback)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            case .compact(let view, let summary):
                DisclosureSection(isExpanded: $expanded) {
                    if expanded { ExtensionEvidenceView(view: view) }
                } label: {
                    Text(verbatim: summary)
                        .font(Theme.Font.secondaryStrong)
                        .foregroundStyle(Theme.primaryText)
                        .lineLimit(2)
                        .tapTargetHeight(alignment: .leading)
                }
                .padding(.horizontal, Theme.Space.s)
                .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                .transaction { transaction in
                    if reduceMotion {
                        transaction.animation = nil
                        transaction.disablesAnimations = true
                    }
                }
            case .inline(let view):
                ExtensionEvidenceView(view: view)
            }
        }
        .accessibilityIdentifier("question-evidence")
    }
}
