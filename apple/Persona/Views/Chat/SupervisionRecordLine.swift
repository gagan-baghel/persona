import SwiftUI

/// A quiet round keeps its full transcript, but occupies only one muted line until requested. With a `source` it is a
/// background round of the main conversation (docs/apple/ios.md "Background rounds"), headed by its source and outcome.
struct SupervisionRecordLine: View {
    var live: Bool
    var open: Bool
    var source: MessageSource? = nil
    var summary: String? = nil
    var toggle: () -> Void

    private var title: String {
        let role = MessageSource(kind: "supervision")
        if let summary { return (source ?? role).displayLabel + " · " + summary }
        guard let source else {
            return live ? String(localized: "Supervision record · running") : String(localized: "Supervision record")
        }
        let state = live ? String(localized: "Running in the background") : String(localized: "Background round")
        return source.displayLabel + " · " + state
    }

    var body: some View {
        ChatRecordDisclosure(title: title, open: open, identifier: source == nil ? "supervision-record" : "background-round", touchTarget: true, toggle: toggle)
    }
}

/// The compact disclosure shared by supervision and collaboration records.
struct ChatRecordDisclosure: View {
    var title: String
    var open: Bool
    var identifier: String
    var touchTarget = false
    var toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            Group {
                if touchTarget { label.tapTargetHeight(alignment: .leading) }
                else { label }
            }
            .frame(maxWidth: .infinity, alignment: .leading).contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(identifier)
        .accessibilityValue(open ? String(localized: "Expanded") : String(localized: "Collapsed"))
    }

    private var label: some View {
        HStack(spacing: Theme.Space.s) {
            DisclosureChevron(open: open)
                .accessibilityHidden(true)
            Text(verbatim: title)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .font(Theme.Font.caption)
        .foregroundStyle(.secondary)
        .padding(.vertical, Theme.Space.sm)
    }
}

/// Unlike an injected hint, the opened audit trail exposes the original model input verbatim.
struct SupervisionInputLine: View {
    var item: Item
    @Environment(\.loadFullText) private var loadFullText
    @State private var full: String?
    @State private var showFull = false

    /// What the round was asked, without the envelope written for the model (the head and the line that says this is
    /// Persona's own message, #24154): what a relayed message shows, by the same rule (`MessageSource.body`).
    private var asked: String {
        guard let full else { return MessageSource.body(item) }
        var whole = item
        whole.text = full
        whole.fullSize = nil
        whole.injected = nil
        return MessageSource.body(whole)
    }

    /// A digest's words, without the markers written for the model; a stored digest's summary as its excerpt, never its
    /// JSON (#29530). nil for any other input, which shows as `asked`.
    private var digest: SupervisionActivity.Words? {
        let words = SupervisionActivity.words(full ?? item.text ?? "")
        return words.title == nil && !words.stored ? nil : words
    }

    var body: some View {
        let digest = digest
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text("Supervision input")
                .font(Theme.Font.caption)
                .foregroundStyle(.secondary)
            Text(digest?.text ?? asked)
                .font(Theme.Font.secondary)
                .foregroundStyle(.primary)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            if digest?.stored == true {
                Text("Only the start of this long supervision message is shown here. The full message is kept on the Persona server. [Supervision Activity]")
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if item.fullSize != nil, full == nil {
                // The whole text opens in a sheet, as a card's long text does (`CardFold`; 3.10.1 `.full`, #23900).
                FoldToggle(open: false, prefix: "supervision-input") { showFull = true }
                    .sheet(isPresented: $showFull) { FullOutputSheet(itemID: item.id, load: loadFullText) }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .chatBoxed(Theme.ChatBox.persona)
        .accessibilityIdentifier("supervision-input")
        .task(id: item.id) {
            if item.fullSize != nil, let loadFullText { full = try? await loadFullText(item.id) }
        }
    }
}
