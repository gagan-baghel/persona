import PersonaWire
import SwiftUI

/// A task decision answered in the owner's own words (#24485; the web's `DecisionReply`, #23364): Other… on the
/// decision row unfolds a field in the card instead of opening the task. Kept here by round
/// (`DecisionAnswers.key`), not in the row, so a row the tray or the board draws again (folded and opened, scrolled
/// away and back) keeps what was typed and what became of it.
///
/// Where it goes is the web's `decisionReplyTarget`: the decision the to-do's view lists, through the asks route with
/// `text`; else the to-do's routed conversation with the round; else, while the hub lists `todo_asks`, the round's
/// own ask. With none of them, Other… opens the task as it did. An answer nobody can say reached the Agent is never
/// sent again from here: the to-do says next whether the round still waits.
@MainActor @Observable final class DecisionReplies {
    /// Where a decision's typed answer goes.
    enum Target: Equatable, Sendable {
        /// The to-do's ask, by the id its view lists (or the round's own, `todo:decision@<round>`).
        case ask(String)
        /// The to-do's routed conversation (`origin`).
        case conversation(String)
    }

    /// What became of a round's typed answer.
    enum State: Equatable, Sendable {
        case sending
        /// Taken (or the round was over): what the card says in the field's place.
        case done(String)
        /// Nobody can say it reached the Agent: never sent again from here.
        case unsure(String)
        /// Refused: why. The words stay, and Send works again.
        case failed(String)
    }

    static let shared = DecisionReplies()

    private(set) var drafts: [String: String] = [:]
    private(set) var states: [String: State] = [:]
    /// Rounds whose field was opened (Other…) and not put away again.
    private(set) var opened: Set<String> = []
    /// The round whose field Other… just opened: it takes the focus once, as it appears (not each time it is drawn again).
    @ObservationIgnored private var focusRequest: String?
    /// Sends the answer; true when it reached the Agent (false: recorded, and the to-do's supervisor passes it on).
    @ObservationIgnored private let send: @MainActor (_ todo: String, _ round: String, _ target: Target, _ text: String,
                                                      _ opID: UUID) async throws -> Bool
    /// After an answer was taken (or found already handled): the to-do's state changed on the hub.
    @ObservationIgnored private let taken: @MainActor () -> Void

    init(send: @escaping @MainActor (_ todo: String, _ round: String, _ target: Target, _ text: String,
                                     _ opID: UUID) async throws -> Bool = { todo, round, target, text, opID in
             try await TodoStore.shared.answerInWords(todo: todo, round: round, target, text: text, opID: opID)
         },
         taken: @escaping @MainActor () -> Void = { TasksStore.shared.reloadTodos() }) {
        self.send = send
        self.taken = taken
    }

    /// The web's `decisionReplyTarget`: `viewAsk` is the id the to-do's view lists for the round ("" when it lists none);
    /// `asks`, the hub lists `todo_asks`. A step's ask lifted onto its parent's row is not this decision's.
    nonisolated static func target(viewAsk: String, origin: String?, round: String, asks: Bool) -> Target? {
        if !viewAsk.isEmpty, !viewAsk.hasPrefix("step:") { return .ask(viewAsk) }
        if let origin, !origin.isEmpty { return .conversation(origin) }
        let round = round.trimmingCharacters(in: .whitespacesAndNewlines)
        if asks, !round.isEmpty { return .ask("todo:decision@\(round)") }
        return nil
    }

    func draft(_ key: String) -> String { drafts[key] ?? "" }

    func setDraft(_ text: String, for key: String) {
        drafts[key] = text.isEmpty ? nil : text
    }

    func state(_ key: String) -> State? { states[key] }

    /// The field shows: opened, or holding words or an outcome.
    func shows(_ key: String) -> Bool { opened.contains(key) || drafts[key] != nil || states[key] != nil }

    func open(_ key: String) {
        opened.insert(key)
        focusRequest = key
    }

    /// Whether the field of `key` should take the focus now: once, after Other… opened it.
    func takesFocus(_ key: String) -> Bool {
        guard focusRequest == key else { return false }
        focusRequest = nil
        return true
    }

    /// Put away again: only an empty field with nothing under way or said (anything typed stays, #23364).
    func close(_ key: String) {
        guard drafts[key] == nil, states[key] == nil else { return }
        opened.remove(key)
    }

    /// Whether Send can go: words typed, nothing under way, and the round not answered or left in doubt.
    func canSend(_ key: String) -> Bool {
        guard !draft(key).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        switch states[key] {
        case nil, .failed?: return true
        case .sending?, .done?, .unsure?: return false
        }
    }

    func submit(key: String, todo: String, round: String, target: Target) async {
        guard canSend(key) else { return }
        let text = draft(key).trimmingCharacters(in: .whitespacesAndNewlines)
        states[key] = .sending
        do {
            let reached = try await send(todo, round, target, text, UUID())
            states[key] = .done(reached ? String(localized: "Answer recorded.")
                                        : String(localized: "Recorded. It couldn't reach the Agent, so the supervisor will pass it on"))
            drafts[key] = nil
            Haptics.success()
            taken()
        } catch let e as APIError where e.code == "ask_stale" {
            states[key] = .done(String(localized: "Already handled"))
            drafts[key] = nil
            taken()
        } catch let e as APIError where e.code == "send_in_doubt" {
            states[key] = .unsure(e.localizedDescription)
            taken()
        } catch where Self.unconfirmed(error) {
            states[key] = .unsure(String(localized: "Delivery is unconfirmed. Check this to-do for an update before sending again."))
            taken()
        } catch {
            Haptics.error()
            states[key] = .failed(String(localized: "Couldn't send your answer. \(error.localizedDescription)"))
        }
    }

    /// The web's `isTransient`: the connection failed, or a 502 / 503 / 504 that is no answer of the hub's own (no code,
    /// nothing said of delivery). Whether the words went out is then unknown.
    nonisolated static func unconfirmed(_ error: Error) -> Bool {
        if error is URLError { return true }
        guard let e = error as? APIError else { return false }
        return [502, 503, 504].contains(e.status) && (e.code ?? "").isEmpty && e.fields["delivered"] == nil
    }
}

/// The field a decision's Other… unfolds (#24485, the web's `DecisionReply`): the words and Send on one line, then
/// "Sending answer…" or why it did not go; once taken, what became of it in its place. It takes the focus as it
/// appears; an empty one goes away again as it loses the focus (a hardware keyboard's Escape too), and anything typed
/// stays.
struct DecisionReplyField: View {
    var key: String
    var todo: TodoItem
    var ask: TodoAsk
    var target: DecisionReplies.Target
    /// An answer of the row is out (an option, a fixed answer).
    var disabled = false
    var replies: DecisionReplies = .shared
    @FocusState private var focused: Bool

    private var state: DecisionReplies.State? { replies.state(key) }
    private var sending: Bool { state == .sending }

    var body: some View {
        if case .done(let text)? = state {
            Text(text)
                .font(Theme.Font.captionMedium)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .accessibilityIdentifier("decision.reply.done.\(todo.id)")
        } else {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(alignment: .bottom, spacing: Theme.Space.s) {
                    TextField(String(localized: "Type your own instruction…"),
                              text: Binding(get: { replies.draft(key) }, set: { replies.setDraft($0, for: key) }), axis: .vertical)
                        .font(Theme.Font.secondary)
                        .lineLimit(1...4)
                        .focused($focused)
                        .disabled(disabled || sending || isUnsure)
                        .padding(.horizontal, Theme.Space.m)
                        .padding(.vertical, Theme.Space.s)
                        .background(Theme.Fill.well, in: .rect(cornerRadius: Theme.Radius.control, style: .continuous))
                        .onKeyPress(.escape) {
                            escape()
                            return .handled
                        }
                        .accessibilityLabel(String(localized: "Answer \(todo.title) in your own words"))
                        .accessibilityIdentifier("decision.reply.field.\(todo.id)")
                    Button {
                        Task { await replies.submit(key: key, todo: todo.id, round: ask.askedAt, target: target) }
                    } label: {
                        Text("Send").lineLimit(1).buttonLabelHeight()
                            .opacity(sending ? 0 : 1)
                            .overlay { if sending { ProgressView().controlSize(.small) } }
                    }
                    .font(Theme.Font.captionStrong)
                    .themedButton(prominent: replies.canSend(key))
                    .fixedSize()
                    .disabled(disabled || !replies.canSend(key))
                    .accessibilityIdentifier("decision.reply.send.\(todo.id)")
                }
                if sending {
                    Text("Sending answer…").font(Theme.Font.caption).foregroundStyle(.secondary)
                        .accessibilityIdentifier("decision.reply.sending.\(todo.id)")
                }
                if let note {
                    Text(note).font(Theme.Font.caption).foregroundStyle(Theme.danger)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("decision.reply.error.\(todo.id)")
                }
            }
            // A hardware keyboard's Escape also as a key command: the field's text view (and an input method composing in
            // it) can take the key before `onKeyPress` sees it. Outside the field, so it is no second element of its.
            .background {
                Button(action: escape) { Color.clear.frame(width: Theme.Size.hairline, height: Theme.Size.hairline) }
                    .buttonStyle(.plain).keyboardShortcut(.cancelAction).accessibilityHidden(true)
            }
            .onAppear { if replies.takesFocus(key) { focused = true } }
            .onChange(of: focused) { _, now in if !now { replies.close(key) } }
        }
    }

    /// Escape: the field lets go of the focus, and goes away again when nothing was typed (#23364).
    private func escape() {
        focused = false
        replies.close(key)
    }

    private var isUnsure: Bool {
        if case .unsure? = state { return true }
        return false
    }

    /// Why the words did not go, or that nobody can say they did.
    private var note: String? {
        switch state {
        case .failed(let why)?, .unsure(let why)?: why
        case .sending?, .done?, nil: nil
        }
    }
}
