import PersonaWire

/// A pending card's secondary actions (#24224; `spec/fixtures/card-actions`, DESIGN_SYSTEM 4.8): putting it aside
/// (Later, Don't handle), answering it another way (Ask in main chat, an answer of one's own), declining a question
/// (Skip) and answering it on the computer (Hand back). The hub declares them on each card (`PendingCard`, #24198); the
/// app draws what it declares. A card without the declaration (a hub before it, a card kept from before it), or with a
/// class or an action this build does not know, keeps the rules the app had before, so no hub can make a card lose an
/// action it had; a card's own answers (its options, Allow and Deny, Send) never depend on any of this.
///
/// Where each one is drawn is the app's (the decided table in `spec/fixtures/card-actions/README.md`): a question's
/// Skip in its ⋯ and its hand back in its header, the other cards' hand back under their body; a task decision's Later
/// and Don't handle only in the Needs You tray, under **Put it aside** in its ⋯, and Ask in main chat under **Answer
/// another way**; a reply draft's and a write-back's in their ⋯, under **Put it aside** too (#24536).
nonisolated enum CardActions {
    /// One action as drawn: `disabled` drawn but not usable, for a reason the hub knows (a decision with no review round
    /// to dismiss). The app's own reasons (a request under way) apply on top.
    struct Drawn: Equatable, Sendable {
        var disabled = false
    }

    /// The hub's actions, in its order, when it declared them in a way this build understands; nil keeps the app's own
    /// rules. Declared: a card with a class or a list (a verification's has no class). A class or a key this build does
    /// not know, or a card in a shape it cannot read (decoded to nil before here), is not understood.
    static func declared(_ card: PendingCard?) -> [PendingCardAction]? {
        guard let card, card.cardClass != nil || card.actions != nil else { return nil }
        if case .unknown? = card.cardClass { return nil }
        let actions = card.actions ?? []
        for action in actions {
            if case .unknown = action.key { return nil }
        }
        return actions
    }

    private static func find(_ key: PendingCardActionKey, in actions: [PendingCardAction]) -> Drawn? {
        actions.first { $0.key == key }.map { Drawn(disabled: $0.disabled == true) }
    }

    // MARK: An Agent's cards

    /// An Agent's card's (an `Interaction`'s) actions as this app draws them.
    struct AgentCard: Equatable, Sendable {
        /// Skip, in the card's ⋯: a question that can be taken back.
        var skip: Drawn?
        /// Hand back to the computer: in a question's header, under any other card's body.
        var handBack: Drawn?
        /// The question's own answer row ("Other answer…").
        var writeOther: Drawn?
    }

    /// `localOnly`: a stopped Agent's work card (`cardLocalOnly`, #6839): nothing it sends may reach the Agent, so it has
    /// no Skip and no answer of one's own, whatever the hub declares (a reason of this device's).
    static func agentCard(_ ix: Interaction, localOnly: Bool) -> AgentCard {
        // A card its task's supervisor holds is read-only here: no way to answer it, also not on the computer.
        let held = ix.supervisorHeld
        guard let actions = declared(ix.card) else {
            let question = ix.kind == .question
            return AgentCard(
                skip: question && ix.canCancel == true && !localOnly ? Drawn() : nil,
                // Persona's own question (`ask_user`) has no terminal to go back to.
                handBack: Supervision.tool(ix.toolName, input: ix.toolInput) != "ask_user" && ix.noHandBack != true && !held ? Drawn() : nil,
                // The tool-loop check takes only its options and Skip: a typed answer is refused there.
                writeOther: question && !localOnly && ix.toolName != Self.toolLoop ? Drawn() : nil)
        }
        return AgentCard(skip: localOnly ? nil : find(.skip, in: actions),
                         handBack: held ? nil : find(.handBack, in: actions),
                         writeOther: localOnly ? nil : find(.writeOther, in: actions))
    }

    /// The manager's check on an Agent that keeps calling one tool (`persona_tool_loop`).
    static let toolLoop = "persona_tool_loop"

    // MARK: Task decisions

    /// A task decision's actions as this app draws them.
    struct Decision: Equatable, Sendable {
        /// Later: this device puts the round aside, so it is always usable.
        var later: Drawn?
        /// Don't handle: the hub keeps the round dismissed.
        var dismiss: Drawn?
        /// Ask in main chat: talk it over with Persona there first.
        var askInMain: Drawn?
        /// Other…: an answer of one's own.
        var writeOther: Drawn?
    }

    /// `tray`: drawn in the Needs You tray, the only place Later and Don't handle are. `offeredBefore`: whether the
    /// app's own rule put them aside there (a decision, or a review that needs the owner; the row's own state). `options`:
    /// a decision answered on its row (at least two options), the only one with Ask in main chat and Other….
    static func decision(_ card: PendingCard?, todo: TodoItem, tray: Bool, offeredBefore: Bool = true, options: Bool) -> Decision {
        guard let actions = declared(card) else {
            let aside = tray && offeredBefore
            return Decision(later: aside ? Drawn() : nil,
                            // The hub's dismiss route takes only the round a decision review waits on.
                            dismiss: aside ? Drawn(disabled: todo.decisionReview == nil) : nil,
                            askInMain: nil,
                            writeOther: options ? Drawn() : nil)
        }
        return Decision(later: tray ? find(.later, in: actions).map { _ in Drawn() } : nil,
                        dismiss: tray ? find(.dismiss, in: actions) : nil,
                        askInMain: options ? find(.askInMain, in: actions) : nil,
                        writeOther: options ? find(.writeOther, in: actions) : nil)
    }

    // MARK: Reply drafts

    /// A waiting reply draft's Later and Don't handle, in its ⋯.
    struct ReplyDraft: Equatable, Sendable {
        var later: Drawn?
        var dismiss: Drawn?
    }

    static func replyDraft(_ card: PendingCard?) -> ReplyDraft {
        guard let actions = declared(card) else { return ReplyDraft(later: Drawn(), dismiss: Drawn()) }
        return ReplyDraft(later: find(.later, in: actions), dismiss: find(.dismiss, in: actions))
    }
}
