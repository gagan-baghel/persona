import SwiftUI

/// Presentation of the manager's prepared settings proposal, shared by the permission card styles.
struct SettingsApprovalDiffView: View {
    let diff: SettingsApprovalPresentation

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            ForEach(diff.groups.indices, id: \.self) { index in
                let group = diff.groups[index]
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(verbatim: group.title).font(Theme.Font.secondaryStrong).accessibilityAddTraits(.isHeader)
                    if let candidates = group.candidates {
                        ForEach(candidates.indices, id: \.self) { candidate in
                            CandidateRow(row: candidates[candidate], labels: diff.labels)
                        }
                    }
                    if let fields = group.fields {
                        ForEach(fields.indices, id: \.self) { index in
                            let field = fields[index]
                            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                                Text(verbatim: field.label).foregroundStyle(.secondary)
                                Text(verbatim: field.after.map { field.before + " → " + $0 } ?? field.before)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .font(Theme.Font.caption)
                        }
                    }
                    if let note = group.note {
                        Text(verbatim: note).font(Theme.Font.caption).foregroundStyle(.secondary)
                    }
                    if let candidates = group.candidates {
                        ModelIDs(candidates: candidates, title: diff.labels.details)
                    }
                }
            }
            if let context = diff.context {
                Text(verbatim: context).font(Theme.Font.caption).foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private struct CandidateRow: View {
        let row: SettingsApprovalPresentation.Candidate
        let labels: SettingsApprovalPresentation.Labels

        var body: some View {
            HStack(spacing: Theme.Space.s) {
                Text(verbatim: "\(row.change.mark) \(row.order)")
                    .monospacedDigit()
                    .accessibilityLabel(Text(verbatim: "\(row.changeLabel) · \(labels.order) \(row.order)"))
                VStack(alignment: .leading) {
                    Text(verbatim: row.model).font(Theme.Font.secondaryStrong)
                    Text(verbatim: row.launcher).foregroundStyle(.secondary)
                    if let options = row.options { Text(verbatim: options).foregroundStyle(.secondary) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                VStack(alignment: .leading) {
                    Text(verbatim: "\(labels.effort) \(row.effort)")
                    Text(verbatim: "\(labels.permission) \(row.permission)")
                }
            }
            .font(Theme.Font.caption)
            .fixedSize(horizontal: false, vertical: true)
            .foregroundStyle(row.change == .unchanged ? Color.secondary : Color.primary)
            .padding(Theme.Space.xs)
            .background(fill)
        }

        private var fill: Color {
            switch row.change {
            case .added: Theme.Diff.addFill
            case .removed: Theme.Diff.delFill
            case .unchanged, .moved: .clear
            }
        }
    }

    private struct ModelIDs: View {
        let rows: [SettingsApprovalPresentation.Candidate]
        let title: String

        init(candidates: [SettingsApprovalPresentation.Candidate], title: String) {
            rows = candidates.filter { $0.modelId != nil && $0.modelId != $0.model }
            self.title = title
        }

        var body: some View {
            if !rows.isEmpty {
                // A header that names what it holds: the shared section fold (DESIGN_SYSTEM.md 3.10.1), as the web's.
                DisclosureSection {
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        ForEach(rows.indices, id: \.self) { index in
                            let row = rows[index]
                            Text(verbatim: "\(row.changeLabel) \(row.order) · \(row.modelId ?? "")")
                                .font(Theme.Font.caption.monospaced())
                                .textSelection(.enabled)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                } label: {
                    Text(verbatim: title).font(Theme.Font.caption).tapTargetOutset()
                }
            }
        }
    }
}

/// A settings approval's change in a pending card (#29904), folded as a command or a plan is (`CardCode`, `CardMarkdown`):
/// at most `lines` caption lines of it, fewer when the card is short (`CardBodyStack`), the last one fading, and Details
/// opening the whole change in a sheet where it scrolls. A change that fits is drawn whole, with nothing under it. It was
/// drawn whole in the card's scroll area, cut off at its bottom with no sign that more followed.
struct CardSettingsDiff: View {
    let diff: SettingsApprovalPresentation
    /// The sheet's title: the tool, as the command card's is.
    var title: String
    var lines = CardSettingsDiff.lines
    @State private var showsAll = false

    /// The change's lines before Details, when the card has the room: a command's and a plan's (#6605).
    static let lines = 8

    var body: some View {
        CardFold(lines: lines, font: Theme.Font.caption, box: .none, kind: .details, id: "settings-approval-diff",
                 open: { showsAll = true }) {
            SettingsApprovalDiffView(diff: diff)
        }
        .sheet(isPresented: $showsAll) { SettingsApprovalDiffSheet(diff: diff, title: title) { showsAll = false } }
        .givesCardRoom()
    }
}

/// The whole settings change, as the card's Details open it: the same rows, the model IDs' fold with them.
struct SettingsApprovalDiffSheet: View {
    let diff: SettingsApprovalPresentation
    var title: String
    var done: () -> Void

    var body: some View {
        NavigationStack {
            ScrollView {
                SettingsApprovalDiffView(diff: diff).padding()
            }
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose { done() } }
        }
    }
}
