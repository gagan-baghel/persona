#if os(iOS)
import PersonaWire
import SwiftUI

// The hub's speech setup offer (#23457, docs/extensions/volcengine-speech.md "Recommending it"), shown where meetings or
// calls are started without the speech service they need: the words, steps and what the button does are the hub's.

/// The offer's steps, as a sheet: the service, why, each step with its console page, and one button. With a key to ask
/// for, the button first shows the key field and the hub's note on where the audio goes; `setUp` posts the capability's
/// setup route (the key, or nil) and throws the hub's words.
struct SpeechSetupSheet: View {
    var offer: SpeechSetupOffer
    var setUp: (String?) async throws -> Void
    var done: () -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var asking = false
    @State private var key = ""
    @State private var busy = false
    @State private var failure: String?

    private var asksKey: Bool { offer.asksKey == true }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: Theme.Space.l) {
                    heading
                    if !offer.steps.isEmpty { steps }
                    if asking { keyEntry }
                    if !asksKey, let note = offer.note { noteText(note) }
                }
                .padding(.horizontal, Theme.Space.page)
                .padding(.vertical, Theme.Space.l)
                .frame(maxWidth: Theme.Size.readable, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
            .themedGroupedPage()
            .safeAreaInset(edge: .bottom, spacing: 0) { footer }
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { SheetClose(id: "speech-setup-close", disabled: busy) { dismiss() } }
        }
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
        #if DEBUG
        .onAppear { if UserDefaults.standard.string(forKey: "openSpeechSetup")?.hasSuffix("key") == true, asksKey { asking = true } }
        #endif
        .accessibilityIdentifier("speech-setup")
    }

    private var heading: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            IconTile(Theme.Icon.meetingTranscription, tint: Theme.accent)
                .accessibilityHidden(true)
            Text(offer.title).font(Theme.Font.title)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityAddTraits(.isHeader)
            Text(offer.summary).font(Theme.Font.secondary).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private var steps: some View {
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            ForEach(Array(offer.steps.enumerated()), id: \.offset) { i, step in
                if i > 0 { Divider().padding(.leading, Theme.Size.icon + Theme.Space.m) }
                stepRow(i + 1, step)
            }
        }
        .card()
    }

    private func stepRow(_ n: Int, _ step: SpeechSetupStep) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.m) {
            Text(n, format: .number).font(Theme.Font.captionStrong).monospacedDigit().foregroundStyle(Theme.accent)
                .scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                .background(Theme.accentTint, in: .circle)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(step.title).font(Theme.Font.bodyStrong)
                if let description = step.description {
                    Text(description).font(Theme.Font.secondary).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let raw = step.url, let url = URL(string: raw), url.scheme == "https" {
                    Button { openURL(url) } label: {
                        Label { Text(step.linkLabel ?? raw).lineLimit(1) } icon: { ThemedIcon(Theme.Icon.openExternal) }
                            .font(Theme.Font.secondaryStrong)
                    }
                    .buttonStyle(.borderless)
                    .padding(.top, Theme.Space.xxs)
                    .accessibilityIdentifier("speech-setup-link")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, Theme.Space.m)
        .accessibilityElement(children: .contain)
    }

    private var keyEntry: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Text(offer.keyTitle ?? offer.name).font(Theme.Font.captionStrong).foregroundStyle(.secondary)
            SecretField(String(localized: "Paste the API key"), text: $key, identifier: "speech-setup-key")
                .onSubmit { save() }
                .padding(.horizontal, Theme.Space.m)
                .scaledFrame(minHeight: Theme.Size.tapTarget)
                .card(padding: Theme.Space.flush)
                .disabled(busy)
            if let failure {
                Label { Text(failure).fixedSize(horizontal: false, vertical: true) } icon: { ThemedIcon(Theme.Icon.error) }
                    .font(Theme.Font.caption).foregroundStyle(Theme.danger)
                    .accessibilityIdentifier("speech-setup-failure")
            }
            if let note = offer.note { noteText(note) }
        }
    }

    private func noteText(_ note: String) -> some View {
        Text(note).font(Theme.Font.caption).foregroundStyle(.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }

    private var footer: some View {
        Button { asksKey && !asking ? ask() : save() } label: {
            HStack(spacing: Theme.Space.s) {
                Text(asking ? String(localized: "Save") : offer.action).lineLimit(1)
                if busy { ProgressView() }
            }
            .font(Theme.Font.heading)
            .foregroundStyle(Theme.onSolid)
            .scaledFrame(maxWidth: .infinity, minHeight: Theme.Size.tapTarget)
        }
        .themedButton(prominent: true)
        .disabled(busy || asking && key.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        .padding(.horizontal, Theme.Space.page)
        .padding(.vertical, Theme.Space.s)
        .background { Theme.groupedPage.ignoresSafeArea(edges: .bottom) }
        .accessibilityIdentifier("speech-setup-action")
    }

    private func ask() {
        Haptics.tap()
        withAnimation(Theme.Motion.standard) { asking = true }
    }

    private func save() {
        let typed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !busy, !(asksKey && typed.isEmpty) else { return }
        busy = true
        failure = nil
        Task {
            do {
                try await setUp(asksKey ? typed : nil)
                key = ""
                Haptics.success()
                done()
                dismiss()
            } catch {
                Haptics.error()
                failure = (error as? APIError)?.message ?? error.localizedDescription
            }
            busy = false
        }
    }
}
#endif
