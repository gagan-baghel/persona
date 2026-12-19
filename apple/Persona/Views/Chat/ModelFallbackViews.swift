import SwiftUI

struct AgyQuotaNotice: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    let session: Session
    var pickAccount: ((AgyAccountChoice) -> Void)?
    @State private var handingOff = false
    @State private var newAgent = false

    private var assistant: Bool {
        Self.usesHandoff(session, main: model.assistantMain)
    }

    static func usesHandoff(_ session: Session, main: SessionKey?) -> Bool {
        AssistantModelChoice.isAssistantSession(isMain: session.key == main, sessionAssistant: session.assistant)
    }

    static func exhaustedAccount(_ session: Session) -> AgyAccountChoice? {
        guard session.turnErrorKind == "usage_limit", let launcher = session.launcher,
              AgyAccountChoice.matches(launcher) else { return nil }
        return AgyAccountChoice(machine: session.executionMachineRef, launcher: launcher)
    }

    private struct HandoffStatus: Decodable {
        var agyFallbackHandoffPending: Bool?

        enum CodingKeys: String, CodingKey {
            case agyFallbackHandoffPending = "agy_fallback_handoff_pending"
        }
    }

    static func applies(to session: Session) -> Bool {
        exhaustedAccount(session) != nil
    }

    var body: some View {
        let account = Self.exhaustedAccount(session)
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Label("Antigravity model usage limit reached", systemImage: Theme.Icon.error)
                .font(Theme.Font.secondaryStrong).foregroundStyle(Theme.caution)
            if handingOff {
                Text("Preparing a summary for the Antigravity account handoff.")
                    .font(Theme.Font.label).foregroundStyle(.secondary)
            } else if assistant, let pickAccount, let account {
                Button("Switch accounts to continue") { pickAccount(account) }
                    .themedButton().lineLimit(1)
            } else if !assistant, account != nil {
                Button("Start a new chat with another account") { newAgent = true }
                    .themedButton().lineLimit(1)
            }
        }
        .padding(Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(in: .rect(cornerRadius: Theme.Radius.card))
        .task(id: key) { await watchHandoff() }
        .sheet(isPresented: $newAgent) {
            if let account {
                NewChatView(projectFolder: AgentProjectFolder(machine: account.machine, cwd: session.cwd),
                            onlyGroup: account.machine.group, exhaustedAccount: account) { started in
                    newAgent = false
                    model.open(started.key)
                }
            }
        }
    }

    private func watchHandoff() async {
        guard assistant, let api = model.api(key.group)?.manager(session.manager) else { return }
        while !Task.isCancelled {
            let status = try? await api.get("/api/v1/assistant/conversations/\(key.sessionID)/segments",
                                           query: ["machine_id": key.machineID, "agy_fallback_status": "1"],
                                           as: HandoffStatus.self)
            guard !Task.isCancelled else { return }
            handingOff = status?.agyFallbackHandoffPending == true
            try? await Task.sleep(for: .seconds(5))
        }
    }
}

/// What an upstream refusal and its fallback say (#2528, #4489), as the web (`chat-refusal`): in every chat the refusal is
/// the chat's model divider with its reason (#24333, the web's #23233 and #24276), and the card above the composer while
/// the session still runs on the fallback model says one plain sentence, why, the way back, and under Details the plain
/// facts with the record under Original (docs/design/DESIGN_SYSTEM.md 3.10.1). Models by their short names only
/// (`SessionModes.modelName`; the raw id when it has none).
enum ModelFallbackText {
    /// `Session.turnErrorCode` when the turn failed because the fallback model is missing: Continue would go to it again.
    static let unavailableCode = "model_fallback_unavailable"

    static func model(_ id: String?) -> String { SessionModes.modelName(id) ?? id ?? "?" }

    // MARK: The refusal in the chat

    /// Why a refusal's fallback switched, in a few plain words and never "upstream" (one wording for every chat): the
    /// node's own recovery names its cause (#7824), any other record says the request was refused.
    static func reason(_ r: ModelRefusal) -> String {
        r.recoveryCategory?.phrase ?? String(localized: "Refused [Model Change]")
    }

    /// A refusal whose record names no switch: one quiet line.
    static var refusedLine: String { String(localized: "This request was refused [Refusal]") }

    // MARK: The card above the composer

    /// One "label · value" line of the card's Details, in plain words.
    struct Fact: Equatable {
        var label: String
        var value: String
    }

    struct Card: Equatable {
        /// One plain sentence: who answers now, or that the next message goes back.
        var title: String
        /// Why, under the title; nil while going back is pending.
        var reason: String?
        /// A terminal session's way back in words (the /model step); nil elsewhere and once there is nothing to do.
        var step: String?
        /// The configured model answered a probe: the mark is a check, not a warning (#7824).
        var returning: Bool
        /// Details' plain facts: the original model, the one answering now, what happens.
        var facts: [Fact]
        /// The record under Details › Original: category, explanation, the refusal's words, the error since; "" none.
        var original: String
        /// Switch back is offered: a Persona conversation, not already going back or coming back by itself.
        var offersRestore: Bool
        /// The button's words: "Switch Back to <model>", or to the configured model when the record names none.
        var restoreTitle: String
        /// What ✕ remembers: the card's news. Dismissing the fallback does not hide that the model is back.
        var state: String
    }

    /// Nil unless the session still runs on a fallback model. `headless`: a Persona conversation, which can go back from
    /// here; a terminal session gets the /model step in words, never a button (the node does not type /model for the
    /// user: it may also become the default for new sessions, server/internal/node/model_restore.go).
    static func card(_ s: Session, headless: Bool) -> Card? {
        guard let f = s.modelFallback, f.isFallback else { return nil }
        let pending = s.modelRestore?.pending == true
        let original = f.originalModel.map { model($0) } ?? ""
        let now = model(f.fallbackModel)
        let returning = f.recoveryReturning && !original.isEmpty
        let back = pending ? model(s.modelRestore?.to ?? f.originalModel) : returning ? original : ""
        let title: String
        if back.isEmpty {
            title = String(localized: "\(now) is answering this conversation for now")
        } else if pending {
            title = String(localized: "Your next message goes back to \(back)")
        } else {
            title = String(localized: "\(back) is available again")
        }
        let reason: String?
        if pending {
            reason = nil
        } else if returning {
            reason = String(localized: "Your next message switches back to \(back) by itself.")
        } else if let cause = f.recoveryCategory?.phrase, !original.isEmpty {
            reason = String(localized: "It switched from \(original) to \(now) on its own: \(cause).")
        } else if !original.isEmpty {
            reason = String(localized: "\(original) refused the last request, so it switched to \(now) on its own.")
        } else {
            reason = String(localized: "The last request was refused, so it switched to \(now) on its own.")
        }
        var step: String?
        if !headless, !pending, !returning {
            step = original.isEmpty
                ? String(localized: "To switch back to the original model, type /model in Claude Code and choose it. This may also change the default model for new sessions.")
                : String(localized: "To switch back to \(original), type /model in Claude Code and choose it. This may also change the default model for new sessions.")
        }
        var facts: [Fact] = []
        if !original.isEmpty { facts.append(Fact(label: String(localized: "Original Model [Model Fallback Card]"), value: original)) }
        facts.append(Fact(label: String(localized: "Answering Now [Model Fallback Card]"), value: now))
        let effect = pending
            ? String(localized: "Which model actually runs is only known from this session's next reply.")
            : headless
                ? String(localized: "No message is resent; the same request may be refused again.")
                : String(localized: "Replies stay on \(now) until you switch back; the same request may be refused again after that.")
        facts.append(Fact(label: String(localized: "What Happens [Model Fallback Card]"), value: effect))
        var record: [String] = []
        if let c = f.category, !c.isEmpty { record.append(String(localized: "Category: \(c)")) }
        if let e = f.explanation, !e.isEmpty { record.append(e) }
        if let w = words(f) { record.append(w) }
        if let e = s.turnError, !e.isEmpty { record.append(String(localized: "Error since: \(e)")) }
        return Card(title: title, reason: reason, step: step, returning: returning && !pending, facts: facts,
                    original: record.joined(separator: "\n"), offersRestore: headless && !pending && !returning,
                    restoreTitle: original.isEmpty ? String(localized: "Switch Back [Model Fallback Card]") : String(localized: "Switch Back to \(original)"),
                    state: [f.originalModel ?? "", f.fallbackModel ?? "", pending ? "pending" : returning ? "returning" : "on"].joined(separator: ">"))
    }

    /// The refusal's words when it has any (shown as they are, under Original).
    static func words(_ r: ModelRefusal) -> String? {
        guard let t = r.text, !t.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        return t
    }

    /// The words an exhausted recovery chain adds to the last API error's card (#7824). Nil for any other session,
    /// including a runtime-written fallback record, so only the node's own exhausted marker changes the failure card.
    struct ExhaustedRecovery: Equatable {
        /// The cause in plain words, as a full line on the card.
        var causeLine: String
        /// When the configured model is available again, in the user's time zone; nil when the upstream named none.
        var resetLine: String?
        /// The models tried, shown only inside the folded details.
        var triedLine: String?
    }

    static func exhaustedRecovery(_ s: Session?, now: Date = Date(), calendar: Calendar = .current) -> ExhaustedRecovery? {
        guard let f = s?.modelFallback, f.recoveryExhausted, let cause = f.recoveryCategory?.phrase else { return nil }
        return ExhaustedRecovery(
            causeLine: String(localized: "Every model tried failed: \(cause)."),
            resetLine: f.recoveryReset.map {
                String(localized: "Available again: \(Session.usageLimitClock($0, now: now, calendar: calendar))")
            },
            triedLine: f.recoveryTried.map { String(localized: "Models tried: \($0)") }) // decoding drops an empty one
    }

    /// Whether the last API error's card offers Retry, before the chat's own checks (the last line, nothing working):
    /// the usual transient rule, or an exhausted recovery chain on a session that can send (#7824), whose Retry runs the
    /// request again even when the error text alone calls it final (a safeguards refusal, for example).
    static func offersRetry(transient: Bool?, session: Session?) -> Bool {
        transient != false || (session?.modelFallback?.recoveryExhausted == true && session?.canSend == true)
    }

    /// A refused going back, in words: the codes the hub documents, else its own words.
    static func restoreError(_ error: Error) -> String {
        switch (error as? APIError)?.code ?? "" {
        case "restore_busy": String(localized: "This conversation is working, so nothing was closed. Try again once it stops.")
        case "restore_unsupported": String(localized: "This session can't go back to the configured model from here. Use /model in its terminal.")
        case "restore_nothing": String(localized: "This session no longer runs on a fallback model.")
        case "restore_unknown": String(localized: "Persona can't tell right now which model this session uses or is configured with, so nothing was closed. Try again later.")
        case "node_outdated": String(localized: "personad on this computer is too old to go back to the configured model. Update it.")
        default: error.shown ?? String(localized: "Try again later.")
        }
    }
}

extension AppModel {
    /// Back to configured model on a Persona conversation's fallback card; a refusal is said in a toast. True when the
    /// hub took it (the card then waits for the session to say the next start is pending).
    func restoreConfiguredModel(_ key: SessionKey) async -> Bool {
        guard let api = api(key.group) else { return false }
        Haptics.tap()
        do {
            try await api.restoreModel(key)
            return true
        } catch {
            Haptics.error()
            toast = Toast(ModelFallbackText.restoreError(error), style: .error)
            return false
        }
    }
}

/// An upstream refusal in the transcript (#4489), said once and quietly in every chat (#24333): the chat's model divider
/// with its reason ("Opus 5.5 → Opus 5 · ⚠ Refused"), drawn only where the exchange's own divider does not say the switch
/// already (`ModelChanges.mark` leaves the line out then). The record itself is the fallback card's Original while the
/// fallback lasts. A refusal whose record names no switch is one quiet line.
struct RefusalNotice: View {
    var refusal: ModelRefusal

    var body: some View {
        if refusal.isFallback, let to = refusal.fallbackModel {
            ModelChangeDivider(names: (refusal.originalModel.map(replyModelName) ?? "", replyModelName(to)),
                               rawFrom: refusal.originalModel ?? "", rawTo: to, reason: ModelFallbackText.reason(refusal),
                               identifier: "refusal-notice")
        } else {
            HStack(spacing: Theme.Space.m) {
                ModelChangeDivider.rule
                HStack(spacing: Theme.Space.sm) {
                    ThemedIcon(Theme.Icon.error).scaledFrame(width: Theme.Size.iconXS, height: Theme.Size.iconXS)
                    Text(ModelFallbackText.refusedLine).lineLimit(1)
                }
                .font(Theme.Font.label)
                .foregroundStyle(Theme.cautionText)
                .fixedSize()
                ModelChangeDivider.rule
            }
            .padding(.vertical, Theme.Space.s)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(ModelFallbackText.refusedLine)
            .accessibilityIdentifier("refusal-notice")
        }
    }
}

/// What ✕ put away, per chat, until the card has news (the web's `persona.dismissedFallbacks`).
enum DismissedFallbacks {
    private static let key = "modelFallback.dismissed"

    static func closed(_ chat: String) -> String? {
        (UserDefaults.standard.dictionary(forKey: key) as? [String: String])?[chat]
    }

    static func close(_ chat: String, _ state: String) {
        var all = UserDefaults.standard.dictionary(forKey: key) as? [String: String] ?? [:]
        all[chat] = state
        UserDefaults.standard.set(all, forKey: key)
    }
}

/// Over the composer while the session still runs on a fallback model (#4489, #24333; the web's `ModelFallbackCard`): a
/// quiet card with an orange mark (a check once the model is back), one plain sentence, why, the way back, and Details:
/// the plain facts, then the record under Original, folded, with Copy (3.10.1). A Persona conversation goes back with
/// Switch Back to <model> (and New Main Chat on the main conversation where the hub has it); a terminal session has the
/// /model step in words. While going back is pending the card says only that the next message goes back. ✕ puts it away
/// on this device until it has news; the chat's divider keeps the record.
struct ModelFallbackCard: View {
    @Environment(AppModel.self) private var model
    let key: SessionKey
    var session: Session
    /// The conversation is answering: going back waits until it stops (the hub would refuse, `restore_busy`).
    var working: Bool
    @State private var busy = false
    @State private var open = false
    @State private var rawOpen = false
    @State private var closed: String?

    init(key: SessionKey, session: Session, working: Bool) {
        self.key = key
        self.session = session
        self.working = working
        _closed = State(initialValue: DismissedFallbacks.closed(Self.chat(key)))
        #if DEBUG
        // `-showFallbackDetails 1|2`: the card starts with Details (1) or Details and Original (2) open, for screenshots.
        let shown = UserDefaults.standard.integer(forKey: "showFallbackDetails")
        _open = State(initialValue: shown >= 1)
        _rawOpen = State(initialValue: shown >= 2)
        #endif
    }

    private static func chat(_ key: SessionKey) -> String { key.machineID + "/" + key.sessionID }

    var body: some View {
        if let card = ModelFallbackText.card(session, headless: session.assistant == true), closed != card.state {
            content(card)
        }
    }

    private func content(_ card: ModelFallbackText.Card) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                ThemedIcon(card.returning ? Theme.Icon.done : Theme.Icon.error)
                    .font(Theme.Font.secondaryStrong)
                    .foregroundStyle(card.returning ? Theme.positive : Theme.caution)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(card.title).font(Theme.Font.secondaryStrong).foregroundStyle(Color.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let reason = card.reason {
                        Text(reason).font(Theme.Font.secondary).foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if let step = card.step {
                        Text(step).font(Theme.Font.secondary).foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("model-fallback-step")
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Button {
                    DismissedFallbacks.close(Self.chat(key), card.state)
                    withAnimation(Theme.Motion.state) { closed = card.state }
                } label: {
                    ThemedIcon(Theme.Icon.close).font(Theme.Font.label).foregroundStyle(.secondary)
                }
                .buttonStyle(.plain)
                .tapTargetOutset()
                .accessibilityLabel(Text("Dismiss"))
                .accessibilityIdentifier("model-fallback-dismiss")
            }
            buttons(card).padding(.leading, Theme.Space.l)
            if open { details(card).padding(.leading, Theme.Space.l).transition(.opacity) }
        }
        .padding(Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .surface(in: .rect(cornerRadius: Theme.Radius.card, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("model-fallback-card")
    }

    /// Switch Back and New Main Chat when there are any (one under another when they don't fit), and Details at the
    /// trailing end, as `ReadinessCard` lays out its buttons and Details.
    private func buttons(_ card: ModelFallbackText.Card) -> some View {
        let restore = card.offersRestore
        let newMain = session.assistant == true && model.canStartNewMain(key)
        return HStack(alignment: .center, spacing: Theme.Space.m) {
            if restore || newMain {
                StackingButtonRow(spacing: Theme.Space.s) {
                    if restore {
                        Button { go() } label: {
                            Text(card.restoreTitle).font(Theme.Font.secondaryStrong).buttonLabelLine()
                                .opacity(busy ? 0 : 1)
                                .overlay { if busy { ProgressView().controlSize(.small) } }
                        }
                        .themedButton()
                        .disabled(working || busy)
                        .accessibilityIdentifier("model-fallback-restore")
                    }
                    if newMain {
                        Button { model.newMainAsked = true } label: {
                            Text("New Main Chat [Model Fallback Card]").font(Theme.Font.secondaryStrong).buttonLabelLine()
                        }
                        .themedButton()
                    }
                }
                .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
            DisclosureButton(kind: .details, open: open, identifier: "model-fallback-details") {
                withAnimation(Theme.Motion.state) { open.toggle() }
            }
            .fixedSize()
        }
    }

    /// The plain facts, then the record under its own Original fold with Copy.
    private func details(_ card: ModelFallbackText.Card) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            // Labels in a column as wide as the widest one, each on one line; the values wrap beside them.
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: Theme.Space.m, verticalSpacing: Theme.Space.xs) {
                ForEach(card.facts, id: \.label) { fact in
                    GridRow {
                        Text(fact.label).font(Theme.Font.caption).foregroundStyle(.secondary).fixedSize()
                        Text(fact.value).font(Theme.Font.label).foregroundStyle(Color.primary)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .accessibilityElement(children: .combine)
                }
            }
            if !card.original.isEmpty {
                DisclosureButton(kind: .raw, open: rawOpen, identifier: "model-fallback-original") {
                    withAnimation(Theme.Motion.state) { rawOpen.toggle() }
                }
                if rawOpen {
                    ZStack(alignment: .topTrailing) {
                        Text(card.original)
                            .font(Theme.Font.code)
                            .lineHeight(.code)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(Theme.Space.s)
                            .padding(.trailing, Theme.Space.xl)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(Theme.codeBackground, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                            .accessibilityIdentifier("model-fallback-original-text")
                        Button {
                            UIPasteboard.general.string = card.original
                            Haptics.success()
                        } label: {
                            ThemedIcon(Theme.Icon.copy).font(Theme.Font.caption).foregroundStyle(.secondary)
                                .padding(Theme.Space.s)
                        }
                        .buttonStyle(.borderless)
                        .tapTargetOutset()
                        .accessibilityLabel(Text("Copy [Readiness Views d37380]"))
                        .accessibilityIdentifier("model-fallback-copy")
                    }
                    .transition(.opacity)
                }
            }
        }
    }

    private func go() {
        busy = true
        Task {
            _ = await model.restoreConfiguredModel(key)
            busy = false
        }
    }
}
