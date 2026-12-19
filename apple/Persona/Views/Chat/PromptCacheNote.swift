import PersonaWire
import SwiftUI

/// Over an Agent's composer once its prompt cache has most likely expired (#18249, `PromptCacheText`, the web's
/// `PromptCacheNotice`): about how much the next message rewrites and costs, Continue in a New Chat
/// (`AppModel.continueInNewChat`), Compact First (/compact on its own, when the composer can send) and × (this iPhone
/// only, until a later reply's cache expires). Sending is never blocked. Nothing shows before the expiry: a task sleeps
/// until then and shows it, as the web's timer does, and a later reply's expiry hides it again at once. (A
/// `TimelineView(.explicit([expiry]))` hands its content the expiry itself as the first date, so it showed the line
/// right after a reply.) The price is asked once, as the reply bar asks it; the line waits for that answer.
struct PromptCacheNote: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    let cache: PromptCache
    /// The session's model, for its catalog price; nil when the transcript did not say.
    let modelID: String?
    /// Sends /compact; nil while the composer cannot send.
    var compact: (() -> Bool)?
    /// Opens the new chat (the Agents chat switches to it in place).
    var opened: (SessionKey) -> Void
    var catalog: @MainActor ([String]) async throws -> [String: ModelPrice?]
    @StoredValue private var dismissed: String
    @State private var price: ModelPrice?
    @State private var priced = false
    /// The expiry the clock has reached; the line shows only while it is the cache's current expiry.
    @State private var reached: Date?
    @State private var starting = false

    init(key: SessionKey, cache: PromptCache, modelID: String?, compact: (() -> Bool)?, opened: @escaping (SessionKey) -> Void,
         catalog: @escaping @MainActor ([String]) async throws -> [String: ModelPrice?]) {
        self.key = key
        self.cache = cache
        self.modelID = modelID
        self.compact = compact
        self.opened = opened
        self.catalog = catalog
        _dismissed = StoredValue(wrappedValue: "", PromptCacheText.dismissedKey(key))
    }

    private var catalogID: String { modelID.map(bareModel) ?? "" }

    var body: some View {
        if let at = PromptCacheText.expiresAt(cache), dismissed != cache.expiresAt {
            ZStack {
                if reached == at, priced { card }
            }
            .task(id: at) { await reach(at) }
            .task(id: catalogID) { await loadPrice() }
        }
    }

    /// Marks `at` reached once the clock passes it: at once when it already has, else after sleeping until then.
    private func reach(_ at: Date) async {
        while Date.now < at {
            do { try await Task.sleep(for: .seconds(at.timeIntervalSinceNow)) } catch { return }
        }
        reached = at
    }

    private func loadPrice() async {
        guard !catalogID.isEmpty else {
            price = nil
            priced = true
            return
        }
        let found = try? await catalog([catalogID])
        if Task.isCancelled { return }
        price = found?[catalogID] ?? nil
        priced = true
    }

    private var card: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                ThemedIcon(Theme.Icon.time).font(Theme.Font.labelStrong).foregroundStyle(Theme.caution)
                    .accessibilityHidden(true)
                Text(PromptCacheText.line(cache, extra: PromptCacheText.extraUSD(cache, price: price)))
                    .font(Theme.Font.secondary).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("promptCache.line")
                Button { dismissed = cache.expiresAt } label: {
                    ThemedIcon(Theme.Icon.close)
                        .font(Theme.Font.labelStrong)
                        .foregroundStyle(.secondary)
                        .scaledFrame(width: Theme.Size.icon, height: Theme.Size.icon)
                        .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .disabled(starting)
                .accessibilityLabel(Text("Dismiss cache notice"))
                .accessibilityIdentifier("promptCache.dismiss")
            }
            HStack(spacing: Theme.Space.m) {
                action(String(localized: "Continue in a New Chat"), icon: Theme.Icon.compose, busy: starting, id: "promptCache.newChat") {
                    starting = true
                    Task {
                        defer { starting = false }
                        guard let next = await model.continueInNewChat(key) else { return }
                        dismissed = cache.expiresAt
                        opened(next)
                    }
                }
                if let compact {
                    action(String(localized: "Compact First"), icon: Theme.Icon.collapseAll, busy: false, id: "promptCache.compact") {
                        if compact() { dismissed = cache.expiresAt }
                    }
                }
            }
            .padding(.leading, Theme.Space.l)
        }
        .padding(.leading, Theme.Space.m)
        .padding(.trailing, Theme.Space.s)
        .padding(.vertical, Theme.Space.s)
        .surface(in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("promptCache.note")
    }

    private func action(_ title: String, icon: String, busy: Bool, id: String, run: @escaping () -> Void) -> some View {
        Button(action: run) {
            HStack(spacing: Theme.Space.xs) {
                if busy { ProgressView().controlSize(.mini) } else { ThemedIcon(icon) }
                Text(title)
            }
            .font(Theme.Font.secondaryStrong)
            .foregroundStyle(Theme.accent)
            .lineLimit(1)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(starting)
        .accessibilityIdentifier(id)
    }
}
