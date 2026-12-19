import PersonaWire
import SwiftUI

/// Localized display copy for deterministic outbound voice-lint auto-fixes and owner edit reasons.
nonisolated enum VoiceLintCopy {
    static func autoFixLabel(_ code: VoiceAutoFixCode) -> String {
        switch code {
        case .cjkLatinSpace:
            String(localized: "Removed extra spacing between Chinese and Latin text")
        case .trailingPeriod:
            String(localized: "Trimmed trailing period on a short reply")
        case .unknown(let raw):
            raw
        }
    }

    static func editReasonLabel(_ reason: VoiceLintEditReason) -> String {
        switch reason {
        case .tooLong:
            String(localized: "Too long")
        case .tone:
            String(localized: "Tone")
        case .factError:
            String(localized: "Fact error")
        case .overstepped:
            String(localized: "Overstepped")
        case .other:
            String(localized: "Other [Voice Lint]")
        case .unknown(let raw):
            raw
        }
    }
}

/// Deterministic outbound voice-gate diagnostics on an approval card: prominent top red alert for
/// `hard_blocks` (with side-by-side source vs draft clauses and explicit acknowledgement toggle),
/// plus a collapsed secondary disclosure for non-blocking style notes and pre-card auto-fixes.
struct VoiceLintBannerView: View {
    var report: VoiceLintReport?
    @Binding var acked: Bool
    var edited: Bool
    var disabled: Bool = false

    private var hardBlocks: [VoiceLintHardBlock] { report?.hardBlocks ?? [] }
    private var softHints: [VoiceLintSoftHint] { report?.softHints ?? [] }
    private var autoFixes: [VoiceAutoFixCode] { report?.autoFixes ?? [] }
    private var hasAnyDiagnostics: Bool {
        !hardBlocks.isEmpty || !softHints.isEmpty || !autoFixes.isEmpty
    }

    var body: some View {
        if hasAnyDiagnostics {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                if !hardBlocks.isEmpty {
                    VoiceLintHardBlocksSection(
                        hardBlocks: hardBlocks,
                        acked: $acked,
                        edited: edited,
                        disabled: disabled
                    )
                }
                if !softHints.isEmpty || !autoFixes.isEmpty {
                    VoiceLintSoftDetailsSection(
                        softHints: softHints,
                        autoFixes: autoFixes
                    )
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("voice-lint.banner")
        }
    }
}

private struct VoiceLintHardBlocksSection: View {
    var hardBlocks: [VoiceLintHardBlock]
    @Binding var acked: Bool
    var edited: Bool
    var disabled: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(spacing: Theme.Space.xs) {
                ThemedIcon(Theme.Icon.errorFilled)
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(Theme.danger)
                Text(String(localized: "Check before sending (\(hardBlocks.count))"))
                    .font(Theme.Font.captionStrong)
                    .foregroundStyle(Theme.danger)
                    .fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                ForEach(Array(hardBlocks.enumerated()), id: \.offset) { _, block in
                    VoiceLintHardBlockRow(block: block)
                }
            }
            ackToggle
            if edited {
                Text(String(localized: "Your edited message will be checked again before sending."))
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("voice-lint.edit-note")
            }
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.s)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            Theme.softTint(Theme.danger),
            in: .rect(cornerRadius: Theme.Radius.control, style: .continuous)
        )
        .overlay {
            RoundedRectangle(cornerRadius: Theme.Radius.control, style: .continuous)
                .strokeBorder(Theme.danger.opacity(0.3), lineWidth: Theme.Size.line)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("voice-lint.hard-blocks")
    }

    private var ackToggle: some View {
        Button {
            guard !disabled else { return }
            Haptics.tap()
            acked.toggle()
        } label: {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                ThemedIcon(acked ? Theme.Icon.checkedBox : Theme.Icon.uncheckedBox)
                    .font(Theme.Font.secondary)
                    .foregroundStyle(acked ? Theme.danger : .secondary)
                    .padding(.top, Theme.Space.xxs)
                Text(String(localized: "I reviewed the warnings above and still want to send this"))
                    .font(Theme.Font.captionMedium)
                    .foregroundStyle(.primary)
                    .multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Theme.Space.s)
            .padding(.vertical, Theme.Space.xs)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.badge, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .accessibilityAddTraits(acked ? .isSelected : [])
        .accessibilityIdentifier("voice-lint.ack")
    }
}

private struct VoiceLintHardBlockRow: View {
    var block: VoiceLintHardBlock

    private var summaryText: String {
        let trimmed = block.msg.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? block.code.rawValue : trimmed
    }

    private var sourceClause: String? {
        let trimmed = block.sourceClause?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? nil : trimmed
    }

    private var outClause: String? {
        let trimmed = block.outClause?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? nil : trimmed
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(summaryText)
                .font(Theme.Font.caption)
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
            if sourceClause != nil || outClause != nil {
                VoiceLintClauseComparison(sourceClause: sourceClause, outClause: outClause)
            }
        }
        .accessibilityIdentifier("voice-lint.hard-block.\(block.code.rawValue)")
    }
}

private struct VoiceLintClauseComparison: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    var sourceClause: String?
    var outClause: String?

    var body: some View {
        // The interface caps Dynamic Type at xxxLarge (`RootView`); stack clauses vertically at xxLarge and up.
        if dynamicTypeSize >= .xxLarge {
            VStack(alignment: .leading, spacing: Theme.Space.sm) {
                clauses
            }
        } else {
            HStack(alignment: .top, spacing: Theme.Space.xs) {
                clauses
            }
        }
    }

    @ViewBuilder private var clauses: some View {
        if let sourceClause {
            clauseBox(
                title: String(localized: "Source [Voice Lint]"),
                titleColor: .secondary,
                clause: sourceClause,
                identifier: "voice-lint.source-clause"
            )
        }
        if let outClause {
            clauseBox(
                title: String(localized: "Draft [Voice Lint]"),
                titleColor: Theme.danger,
                clause: outClause,
                identifier: "voice-lint.out-clause"
            )
        }
    }

    private func clauseBox(title: String, titleColor: Color, clause: String, identifier: String) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            Text(title)
                .font(Theme.Font.labelMedium)
                .foregroundStyle(titleColor)
            Text(clause)
                .font(Theme.Font.label)
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, Theme.Space.s)
        .padding(.vertical, Theme.Space.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.badge, style: .continuous))
        .accessibilityIdentifier(identifier)
    }
}

private struct VoiceLintSoftDetailsSection: View {
    var softHints: [VoiceLintSoftHint]
    var autoFixes: [VoiceAutoFixCode]
    @State private var expanded = false

    private var headerTitle: String {
        if !softHints.isEmpty {
            return String(localized: "Style notes (\(softHints.count))")
        }
        return String(localized: "Auto-formatted before review")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Button {
                withAnimation(Theme.Motion.standard) {
                    expanded.toggle()
                }
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(expanded ? Theme.Icon.expand : Theme.Icon.disclosure)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.secondary)
                    Text(headerTitle)
                        .font(Theme.Font.labelMedium)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("voice-lint.soft-hints.toggle")

            if expanded {
                softDetailsBody
            }
        }
        .padding(.horizontal, Theme.Space.s)
        .padding(.vertical, Theme.Space.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
        .accessibilityIdentifier("voice-lint.soft-hints")
    }

    private var softDetailsBody: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if !softHints.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    ForEach(Array(softHints.enumerated()), id: \.offset) { _, hint in
                        let trimmed = hint.msg.trimmingCharacters(in: .whitespacesAndNewlines)
                        let line = trimmed.isEmpty ? hint.code.rawValue : trimmed
                        Text(verbatim: "• \(line)")
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            if !autoFixes.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    if !softHints.isEmpty {
                        Text(String(localized: "Auto-formatted before review"))
                            .font(Theme.Font.labelMedium)
                            .foregroundStyle(.secondary)
                    }
                    ForEach(Array(autoFixes.enumerated()), id: \.offset) { _, fix in
                        Text(verbatim: "• \(VoiceLintCopy.autoFixLabel(fix))")
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .accessibilityIdentifier("voice-lint.auto-fixes")
            }
        }
        .padding(.top, Theme.Space.xxs)
    }
}

/// Optional owner-selected reason chips rendered when editing outbound text or composing a deny note.
struct VoiceLintEditReasonChipsView: View {
    @Binding var selected: VoiceLintEditReason?
    var disabled: Bool = false

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(String(localized: "Why did you change or decline this? (optional)"))
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            FlowLayoutRow(spacing: Theme.Space.xs) {
                ForEach(VoiceLintEditReason.all, id: \.rawValue) { reason in
                    reasonChip(reason)
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("voice-lint.edit-reasons")
    }

    private func reasonChip(_ reason: VoiceLintEditReason) -> some View {
        let isSelected = selected == reason
        return Button {
            guard !disabled else { return }
            Haptics.tap()
            selected = isSelected ? nil : reason
        } label: {
            Text(VoiceLintCopy.editReasonLabel(reason))
                .font(Theme.Font.labelMedium)
                .lineLimit(1)
                .foregroundStyle(isSelected ? Theme.accent : .primary)
                .padding(.horizontal, Theme.Space.s)
                .padding(.vertical, Theme.Space.xs)
                .background(isSelected ? Theme.accentTint : Theme.Fill.chip, in: .capsule)
                .overlay {
                    if isSelected {
                        Capsule().strokeBorder(Theme.accent.opacity(0.45), lineWidth: Theme.Size.line)
                    }
                }
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
        .accessibilityIdentifier("voice-lint.edit-reason.\(reason.rawValue)")
    }
}
