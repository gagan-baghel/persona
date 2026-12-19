import SwiftUI

/// A message Claude Code held on the computer, as its own card (#25971; the web's `HeldMessageCard`, #25941): under the
/// panel's "Waiting for Your Review" (`HeldMessage.kicker`), who sent it and that the Claude on the computer held it,
/// the sender and its runtime, the message folded to six lines with Show Full Text opening all of it, and why the session
/// held it. The answers are the dialog's own two: Deliver and Don't Deliver, sent as their keys; with either key unknown
/// a line sends the owner to the computer. Never a typed answer, never "always deliver": the hub reads only those two.
/// Hand back to the computer is the panel's, under the body, as on every card. In both of the app's styles.
struct HeldMessageForm: View {
    @Environment(AppModel.self) private var model
    var interaction: Interaction
    var held: HeldMessage
    /// The key whose answer is out.
    @State private var sending: String?
    @State private var showsAll = false

    var body: some View {
        CardForm {
            Text(held.title).font(Theme.Font.heading).fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("held-title")
            if let sender = held.sender {
                from(sender)
            }
            if !held.text.isEmpty {
                CardFold(lines: Self.lines, font: Theme.Font.body, level: .body, box: .well, kind: .full, id: "held-text",
                         open: { showsAll = true }) {
                    Text(held.text).font(Theme.Font.body).accessibilityIdentifier("held-text")
                }
                .givesCardRoom() // a short card folds it to fewer lines, so the answers stay in view
            }
            if let why = held.why {
                Label { Text(why) } icon: { ThemedIcon(Theme.Icon.info) }
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("held-why")
            }
        } answers: {
            if held.pressable, let deliver = held.held.deliver, let deny = held.held.deny {
                HStack {
                    Button { send(deny) } label: {
                        label(String(localized: "Don't Deliver [Held Message]"), sending: sending == deny)
                    }
                    .themedButton()
                    .accessibilityIdentifier("held-deny")
                    Button { send(deliver) } label: {
                        label(String(localized: "Deliver [Held Message]"), sending: sending == deliver)
                    }
                    .themedButton(prominent: true)
                    .accessibilityIdentifier("held-deliver")
                }
                .controlSize(.large)
                .disabled(sending != nil)
            } else {
                Text("Persona can't press this dialog's keys from here: deliver or deny it on the computer.")
                    .font(Theme.Font.label)
                    .foregroundStyle(Theme.caution)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("held-no-keys")
            }
        }
        .sheet(isPresented: $showsAll) { HeldMessageSheet(text: held.text) { showsAll = false } }
    }

    /// The message folds past this many lines, as the web's card does.
    static let lines = 6

    /// "From" and the sender in a chip: the Agent's mark, its name and its runtime.
    private func from(_ sender: String) -> some View {
        HStack(spacing: Theme.Space.xs) {
            Text("From [Held Message]").foregroundStyle(.secondary)
            HStack(spacing: Theme.Space.xxs) {
                ThemedIcon(Theme.Icon.agents).foregroundStyle(.secondary)
                Text(sender).lineLimit(1)
                if let runtime = held.runtime {
                    Text(verbatim: "· \(runtime)").foregroundStyle(.secondary).lineLimit(1).fixedSize()
                }
            }
            .padding(.horizontal, Theme.Space.sm)
            .padding(.vertical, Theme.Space.xxs)
            .background(Theme.Fill.chip, in: .capsule)
        }
        .font(Theme.Font.label)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("held-from")
    }

    private func label(_ title: String, sending: Bool) -> some View {
        ZStack {
            Text(title).lineLimit(1).minimumScaleFactor(0.8).opacity(sending ? 0 : 1)
            if sending { ProgressView().controlSize(.small) }
        }
        .frame(maxWidth: .infinity)
    }

    /// The option by its key: the hub read the dialog, and checks the screen before pressing it.
    private func send(_ key: String) {
        Haptics.tap()
        sending = key
        Task {
            await model.resolve(interaction, Resolution(option: key))
            sending = nil
        }
    }
}

/// The whole message, from the card's Show Full Text: it scrolls here, and can be selected.
private struct HeldMessageSheet: View {
    var text: String
    var done: () -> Void

    var body: some View {
        NavigationStack {
            ScrollView {
                Text(text).font(Theme.Font.body).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading).padding()
            }
            .navigationTitle(String(localized: "Message [Held Message]"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose { done() } }
        }
    }
}
