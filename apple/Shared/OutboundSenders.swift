import CryptoKit
import Foundation
import Observation
import PersonaWire

// Shared outbound sender selection, canonical draft hashing, approval draft rules, error localization, and `/senders` cache.
// Mirrors `web/src/lib/sha256.ts`, `web/src/views/chat/outbound-sender.tsx`, `web/src/views/chat/PermissionCard.tsx`,
// `web/src/views/chat/permission-text.tsx`, and `web/src/views/inbox/outbound-senders.ts` while remaining pure
// Foundation + CryptoKit + Observation + PersonaWire so iOS, visionOS, watchOS, Share extensions, and unit tests all compile against it.

/// Canonical LF-normalized UTF-8 SHA-256 matching `server/internal/proto.DraftSHA256` and `web/src/lib/sha256.ts`.
nonisolated enum OutboundDraftHash {
    /// Normalizes CRLF (`\r\n`) and bare CR (`\r`) to LF (`\n`) using literal code-unit replacement.
    static func normalizeLineEndings(_ text: String) -> String {
        text
            .replacingOccurrences(of: "\r\n", with: "\n", options: .literal)
            .replacingOccurrences(of: "\r", with: "\n", options: .literal)
    }

    /// Returns the canonical 64-character lowercase hexadecimal SHA-256 digest of `text` after LF normalization.
    static func sha256Hex(_ text: String) -> String {
        let normalized = normalizeLineEndings(text)
        let digest = SHA256.hash(data: Data(normalized.utf8))
        let hexDigits: [UInt8] = Array("0123456789abcdef".utf8)
        var bytes: [UInt8] = []
        bytes.reserveCapacity(64)
        for byte in digest {
            bytes.append(hexDigits[Int(byte >> 4)])
            bytes.append(hexDigits[Int(byte & 0x0F)])
        }
        return String(decoding: bytes, as: UTF8.self)
    }
}

/// Response payload for `GET /api/v1/inbox/{id}/senders` and
/// `GET /api/v1/messaging/{source}/conversations/{id}/senders`.
nonisolated struct OutboundSendersResponse: Codable, Hashable, Sendable {
    var options: [SenderOption]
    var defaultSender: String?

    init(options: [SenderOption] = [], defaultSender: String? = nil) {
        self.options = options
        self.defaultSender = defaultSender
    }

    enum CodingKeys: String, CodingKey {
        case options
        case defaultSender = "default_sender"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        options = try c.decodeIfPresent([SenderOption].self, forKey: .options) ?? []
        defaultSender = try c.decodeIfPresent(String.self, forKey: .defaultSender)
    }
}

/// Pure sender-picker selection state enforcing Non-Auto-Promotion:
/// when `defaultSender` is empty or points to a disabled option, no alternate or personal identity is silently promoted.
nonisolated struct OutboundSenderSelectionState: Equatable, Sendable {
    var scopeKey: String
    var options: [SenderOption]
    var defaultSender: String?
    var loading: Bool
    var explicitKey: String?

    init(scopeKey: String = "", options: [SenderOption] = [], defaultSender: String? = nil, loading: Bool = false) {
        self.scopeKey = scopeKey
        self.options = options
        self.defaultSender = defaultSender
        self.loading = loading
        self.explicitKey = nil
    }

    private static func optionsSignature(_ options: [SenderOption]) -> String {
        options.map { "\($0.key)|\($0.isDisabled)|\($0.unavailableReason ?? "")" }.joined(separator: "\u{001F}")
    }

    /// Reconciles freshly loaded options with any local explicit pick. Clears stale picks whenever scope, default, or
    /// option availability changes so a disabled/replaced choice never sticks.
    mutating func update(scopeKey: String, options: [SenderOption], defaultSender: String?, loading: Bool) {
        let scopeChanged = self.scopeKey != scopeKey
        let defaultChanged = self.defaultSender != defaultSender
        let optionsChanged = Self.optionsSignature(self.options) != Self.optionsSignature(options)
        self.scopeKey = scopeKey
        self.options = options
        self.defaultSender = defaultSender
        self.loading = loading
        if scopeChanged || defaultChanged || optionsChanged {
            explicitKey = nil
        }
    }

    /// Explicitly chooses an available sender option. Disabled or unknown keys are ignored.
    mutating func select(_ key: String) {
        guard let option = options.first(where: { $0.key == key }), option.isAvailable else { return }
        explicitKey = option.key
    }

    var hasOptions: Bool { !options.isEmpty }

    /// The server default key if it still appears in `options` (including when disabled so the picker highlights why
    /// it cannot send without silently promoting another identity).
    var defaultKey: String {
        guard let defaultSender, !defaultSender.isEmpty, options.contains(where: { $0.key == defaultSender }) else { return "" }
        return defaultSender
    }

    /// Effective selected key (explicit user pick, else server default, else empty).
    var selectedKey: String {
        if let explicitKey, options.contains(where: { $0.key == explicitKey }) { return explicitKey }
        return defaultKey
    }

    var selected: SenderOption? {
        guard !selectedKey.isEmpty else { return nil }
        return options.first { $0.key == selectedKey }
    }

    var allDisabled: Bool { hasOptions && options.allSatisfy(\.isDisabled) }
    var isSelectedDisabled: Bool { selected?.isDisabled == true }
    var needsExplicitPick: Bool { hasOptions && !allDisabled && (selected == nil || isSelectedDisabled) }

    /// Whether submitting is allowed right now. False while loading, or when options exist without an available selection.
    var canSend: Bool {
        if loading { return false }
        if !hasOptions { return true }
        guard let selected else { return false }
        return selected.isAvailable
    }

    /// The sender key to put in the wire payload (`selected_sender`), or nil when no options apply / send is blocked.
    var effectiveSelected: String? {
        guard hasOptions, canSend else { return nil }
        return selected?.key
    }

    /// True when the active available selection will send using the owner's personal identity.
    var showsPersonalSendCue: Bool {
        selected?.isAvailable == true && selected?.isUserIdentity == true
    }

    /// Localized explanation when submission is blocked by sender availability or Non-Auto-Promotion.
    func blockingHint(forApproval: Bool) -> String? {
        if allDisabled {
            return forApproval
                ? String(localized: "No sender is currently available. You can deny this request.")
                : String(localized: "No sender is currently available right now.")
        }
        if isSelectedDisabled {
            return forApproval
                ? String(localized: "Choose another available sender to allow.")
                : String(localized: "Choose another available sender to send.")
        }
        if needsExplicitPick {
            return forApproval
                ? String(localized: "Choose an available sender before allowing.")
                : String(localized: "Choose an available sender before sending.")
        }
        return nil
    }
}

/// Pure approval-card draft state for interactive `IxPermission` cards (`sender_options`, `editable_text`,
/// `lint_report`, `draft_sha256`, deny reason, and optional `edit_reason`).
nonisolated struct PermissionApprovalDraft: Equatable, Sendable {
    var interactionID: String
    var createdAtWire: String?
    var originalEditableText: String?
    var editedText: String {
        didSet {
            if editedText != oldValue {
                ackHardBlocks = false
                if !showsEditReasonChips {
                    editReason = nil
                }
            }
        }
    }
    var editingText: Bool
    var denyReason: String {
        didSet {
            if !showsEditReasonChips {
                editReason = nil
            }
        }
    }
    var showingDenyReason: Bool {
        didSet {
            if !showsEditReasonChips {
                editReason = nil
            }
        }
    }
    var senderSelection: OutboundSenderSelectionState
    var lintReport: VoiceLintReport?
    var draftSHA256: String?
    var ackHardBlocks: Bool
    var editReason: VoiceLintEditReason?

    init(interaction: Interaction) {
        self.interactionID = interaction.id
        self.createdAtWire = interaction.createdAtWire
        self.originalEditableText = interaction.editableText
        self.editedText = interaction.editableText ?? ""
        self.editingText = false
        self.denyReason = ""
        self.showingDenyReason = false
        self.senderSelection = OutboundSenderSelectionState(
            scopeKey: interaction.uid,
            options: interaction.senderOptions ?? [],
            defaultSender: interaction.defaultSender,
            loading: false
        )
        self.lintReport = interaction.lintReport
        self.draftSHA256 = interaction.draftSHA256
        self.ackHardBlocks = false
        self.editReason = nil
    }

    var hasEditableText: Bool { originalEditableText != nil }

    var hasVoiceLintHardBlocks: Bool { !(lintReport?.hardBlocks ?? []).isEmpty }

    var textChanged: Bool {
        guard let original = originalEditableText else { return false }
        return OutboundDraftHash.normalizeLineEndings(editedText) != OutboundDraftHash.normalizeLineEndings(original)
    }

    var editedTextEmpty: Bool {
        textChanged && editedText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var trimmedDenyReason: String {
        denyReason.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var hasDenyReason: Bool { !trimmedDenyReason.isEmpty }

    /// Optional owner edit/decline reason chips appear only when editing text or composing a deny note.
    var showsEditReasonChips: Bool {
        textChanged || showingDenyReason || hasDenyReason
    }

    /// Hard blocks require either an explicit acknowledgement or editing the draft before Allow unlocks.
    var hardBlockSatisfied: Bool {
        !hasVoiceLintHardBlocks || textChanged || ackHardBlocks
    }

    /// Mirrors Web `PermissionCard.tsx`: Allow is blocked when hard blocks are unacknowledged on an unedited draft,
    /// sender selection is incomplete, edited text is blank, or the user has typed a deny reason.
    var canAllow: Bool {
        hardBlockSatisfied && senderSelection.canSend && !editedTextEmpty && !hasDenyReason
    }

    /// `Always` is never offered when `sender_options` is non-empty, when voice-lint hard blocks are present,
    /// when message text was edited, or when a deny note is active.
    func offersAlways(for interaction: Interaction, baseOffersAlways: Bool) -> Bool {
        guard !interaction.hasSenderOptions, !interaction.hasVoiceLintHardBlocks, !hasVoiceLintHardBlocks,
              !textChanged, !hasDenyReason else { return false }
        return baseOffersAlways
    }

    /// Exact-phrase approval is disabled when Allow is blocked, when voice-lint hard blocks are present
    /// (exact-phrase replies carry no `ack_hard_blocks` payload), when message text was edited,
    /// or when the user picked a sender other than a valid available server default.
    func canUseOwnerApprovalPhrase(for interaction: Interaction) -> Bool {
        guard canAllow, !hasVoiceLintHardBlocks, !interaction.hasVoiceLintHardBlocks, !textChanged,
              interaction.ownerApprovalPhrase != nil else { return false }
        if interaction.hasSenderOptions {
            guard let defaultSender = interaction.defaultSender, !defaultSender.isEmpty else { return false }
            return senderSelection.selectedKey == defaultSender
        }
        return true
    }

    /// Synchronizes server-updated interaction fields while preserving local edits and resetting hard-block
    /// acknowledgement whenever the occurrence, server lint report, or draft hash changes.
    mutating func sync(with updated: Interaction) {
        if updated.id != interactionID || updated.createdAtWire != createdAtWire {
            self = PermissionApprovalDraft(interaction: updated)
            return
        }
        senderSelection.update(
            scopeKey: updated.uid,
            options: updated.senderOptions ?? [],
            defaultSender: updated.defaultSender,
            loading: false
        )
        let lintChanged = lintReport != updated.lintReport || draftSHA256 != updated.draftSHA256
        lintReport = updated.lintReport
        draftSHA256 = updated.draftSHA256
        if lintChanged {
            ackHardBlocks = false
        }
        let wasTextChanged = textChanged
        if originalEditableText != updated.editableText {
            originalEditableText = updated.editableText
            if !wasTextChanged {
                editedText = updated.editableText ?? ""
            } else {
                ackHardBlocks = false
            }
        }
        if !showsEditReasonChips {
            editReason = nil
        }
    }

    /// Builds an Allow resolution obeying every protocol invariant, or nil if currently blocked.
    func allowResolution(always: Bool = false, for interaction: Interaction, baseOffersAlways: Bool = false) -> Resolution? {
        guard canAllow else { return nil }
        if always {
            guard offersAlways(for: interaction, baseOffersAlways: baseOffersAlways) else { return nil }
            return Resolution.permissionAllow(always: true)
        }
        let effectiveDraftSHA = draftSHA256?.trimmingCharacters(in: .whitespacesAndNewlines)
        let interactionDraftSHA = interaction.draftSHA256?.trimmingCharacters(in: .whitespacesAndNewlines)
        let fallbackSHA = (effectiveDraftSHA?.isEmpty == false ? effectiveDraftSHA : nil)
            ?? (interactionDraftSHA?.isEmpty == false ? interactionDraftSHA : nil)
        let hasVoiceGateMetadata = fallbackSHA != nil || lintReport != nil || interaction.lintReport != nil
        let approvedSHA: String?
        if hasVoiceGateMetadata {
            let effectiveText = textChanged ? editedText : (originalEditableText ?? interaction.editableText ?? "")
            approvedSHA = !effectiveText.isEmpty ? OutboundDraftHash.sha256Hex(effectiveText) : fallbackSHA
        } else {
            approvedSHA = nil
        }
        return Resolution.permissionAllow(
            always: false,
            selectedSender: senderSelection.effectiveSelected,
            editedText: textChanged ? editedText : nil,
            ackHardBlocks: (hasVoiceLintHardBlocks && ackHardBlocks) ? true : nil,
            approvedTextSHA256: approvedSHA,
            editReason: textChanged ? editReason : nil
        )
    }

    /// Builds a Deny resolution. Never carries `selected_sender`, `edited_text`, `ack_hard_blocks`, or `approved_text_sha256`.
    func denyResolution() -> Resolution {
        Resolution.permissionDeny(
            message: hasDenyReason ? trimmedDenyReason : nil,
            editReason: showsEditReasonChips ? editReason : nil
        )
    }
}

/// Structured mention accepted by `POST /api/v1/messaging/{source}/conversations/{id}/outbound`.
nonisolated struct MessagingOutboundMention: Codable, Hashable, Sendable {
    var ref: String
    var name: String
}

/// Shared eligibility and routing helpers for Inbox and Messaging `/senders`.
nonisolated enum OutboundSenderRules {
    /// Mirrors server `extractInboxOutboundSpec` and Web `isEligibleInboxSenderItem`:
    /// only open Feishu / Lark CLI inbox items with a replyable target request `/api/v1/inbox/{id}/senders`.
    static func isEligibleInboxItem(_ item: InboxItem) -> Bool {
        guard !item.isDone, item.mail == nil, item.doc == nil, item.moment == nil else { return false }
        switch item.source {
        case "lark":
            guard item.connector == nil else { return false }
            return !(item.lark?.feedID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        case "larkcli":
            guard item.connector?.canReply == true else { return false }
            return !(item.connector?.thread.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        default:
            return false
        }
    }

    /// Fallback source eligibility when an assistant message draft card does not have a hydrated `InboxItem`.
    static func isEligibleSenderSource(_ source: String?) -> Bool {
        source == "lark" || source == "larkcli"
    }

    /// Mirrors Web `isAlternateMessagingSender` (`web/src/views/inbox/outbound-senders.ts`):
    /// true when the active sender switches away from the conversation's native default channel
    /// (requiring `POST /api/v1/messaging/{source}/conversations/{id}/outbound` and blocking native-only attachments).
    static func isAlternateMessagingSender(_ selection: OutboundSenderSelectionState, currentSource: String) -> Bool {
        guard selection.hasOptions, let selected = selection.selected else { return false }
        if selection.defaultKey.isEmpty { return true }
        if selected.key != selection.defaultKey || selected.connector != currentSource { return true }
        return selection.options.contains { $0.connector == currentSource && $0.identity != selected.identity }
    }

    /// Sanitizes and deduplicates mentions for `POST /api/v1/messaging/{source}/conversations/{id}/outbound`,
    /// mirroring Web `toMessagingOutboundMentions` and `server/internal/extmgr/messaging_outbound.go`.
    static func sanitizeOutboundMentions(_ raw: [(ref: String, name: String)]) -> [MessagingOutboundMention] {
        var out: [MessagingOutboundMention] = []
        var seenRefs: Set<String> = []
        var seenNames: Set<String> = []
        for entry in raw {
            let ref = entry.ref.trimmingCharacters(in: .whitespacesAndNewlines)
            let name = entry.name.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !ref.isEmpty, ref.rangeOfCharacter(from: .whitespacesAndNewlines) == nil,
                  !name.isEmpty, !name.contains("@") else { continue }
            let dedupeRef = ref.lowercased() == "all" ? "all" : ref
            guard !seenRefs.contains(dedupeRef), !seenNames.contains(name) else { continue }
            seenRefs.insert(dedupeRef)
            seenNames.insert(name)
            out.append(MessagingOutboundMention(ref: ref, name: name))
        }
        return out
    }

    /// Localized scope chip label for a sender option's `chat_scope`.
    static func chatScopeLabel(_ scope: String?) -> String? {
        switch scope {
        case "owner_dm": String(localized: "Personal DM")
        case "bot_dm": String(localized: "Bot DM")
        case "group": String(localized: "Group chat")
        default: nil
        }
    }
}

/// Error classification and friendly localized copy for outbound sender and editable-text 400 rejections.
nonisolated enum OutboundSenderError: LocalizedError, Equatable, Sendable {
    case needsInAppConfirmation

    var errorDescription: String? {
        switch self {
        case .needsInAppConfirmation:
            String(localized: "Open Persona to choose a sender and review before allowing.")
        }
    }

    /// Error codes that indicate cached `/senders` options are stale and must be invalidated + reloaded.
    static let invalidationCodes: Set<String> = [
        "invalid_sender_selection",
        "outbound_sender_changed",
        "inbox_bot_not_in_chat",
        "inbox_source_signed_out",
        "outbound_send_refused",
        "outbound_send_unavailable",
    ]

    static func isSenderInvalidationCode(_ code: String?) -> Bool {
        guard let code else { return false }
        return invalidationCodes.contains(code)
    }

    static func isSenderInvalidationError(status: Int, code: String?, message: String) -> Bool {
        if isSenderInvalidationCode(code) { return true }
        if status == 400 && message.lowercased().contains("selected_sender") { return true }
        return false
    }

    /// Maps known sender / editable-text / voice-gate server errors onto friendly localized guidance instead of raw English text.
    static func localizedMessage(status: Int, code: String?, message: String) -> String? {
        switch code {
        case "voice_lint_ack_required":
            return String(localized: "Confirm the warnings above or edit the message before sending.")
        case "approved_text_mismatch":
            return String(localized: "The message changed before approval completed. Review the latest draft and try again.")
        case "invalid_edit_reason":
            return String(localized: "The selected reason does not apply to this action.")
        case "invalid_sender_selection":
            return String(localized: "That sender is no longer available. Choose an available sender and try again.")
        case "outbound_sender_changed":
            return String(localized: "Available senders changed. Choose an available sender and try again.")
        case "inbox_bot_not_in_chat":
            return String(localized: "The bot isn't in this chat, so it can't send here. Choose another available sender.")
        case "inbox_source_signed_out":
            return String(localized: "This sender account is signed out. Sign in again or choose another available sender.")
        case "outbound_send_refused":
            return String(localized: "This sender can't send to this chat. Choose another available sender.")
        case "outbound_send_unavailable":
            return String(localized: "This sender is unavailable right now. Choose another available sender or try again later.")
        default:
            break
        }
        let lower = message.lowercased()
        if status == 409, lower.contains("approved_text_mismatch") {
            return String(localized: "The message changed before approval completed. Review the latest draft and try again.")
        }
        guard status == 400 else { return nil }
        if lower.contains("voice_lint_ack_required") {
            return String(localized: "Confirm the warnings above or edit the message before sending.")
        }
        if lower.contains("invalid_edit_reason") {
            return String(localized: "The selected reason does not apply to this action.")
        }
        if lower.contains("selected_sender") {
            return String(localized: "That sender is no longer available. Choose an available sender and try again.")
        }
        if lower.contains("edited_text") {
            return String(localized: "The edited message couldn't be accepted. Check the text and try allowing again.")
        }
        return nil
    }

    static func localizedMessage(for error: Error) -> String? {
        if let senderError = error as? OutboundSenderError { return senderError.errorDescription }
        guard let api = error as? APIError else { return nil }
        return localizedMessage(status: api.status, code: api.code, message: api.message)
    }

    static func isSenderInvalidationError(_ error: Error) -> Bool {
        guard let api = error as? APIError else { return false }
        return isSenderInvalidationError(status: api.status, code: api.code, message: api.message)
    }
}

/// 30-second TTL cache + in-flight request deduplication for Inbox and Messaging `/senders` queries.
/// Mirrors `web/src/views/inbox/outbound-senders.ts`.
@MainActor @Observable
final class OutboundSendersCache {
    static let shared = OutboundSendersCache()

    static let ttl: TimeInterval = 30
    static let maxEntries = 100

    /// Bumped on invalidation or reset so open pickers re-fetch fresh sender options automatically.
    private(set) var revision: Int = 0

    private struct Entry {
        var response: OutboundSendersResponse
        var fetchedAt: Date
    }

    @ObservationIgnored private var entries: [String: Entry] = [:]
    @ObservationIgnored private var inFlight: [String: Task<OutboundSendersResponse, Error>] = [:]
    @ObservationIgnored private let now: () -> Date

    init(now: @escaping () -> Date = Date.init) {
        self.now = now
    }

    static func inboxKey(scope: String, itemID: String, version: Int?) -> String {
        let ver = version.map(String.init) ?? ""
        return "inbox\u{0000}\(scope)\u{0000}\(itemID)\u{0000}\(ver)"
    }

    static func inboxPrefix(scope: String, itemID: String) -> String {
        "inbox\u{0000}\(scope)\u{0000}\(itemID)\u{0000}"
    }

    static func messagingKey(scope: String, source: String, conversationID: String, account: String?, replyTo: String?, thread: Bool) -> String {
        let normalizedReplyTo = replyTo?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let effectiveThread = !normalizedReplyTo.isEmpty && thread
        return "messaging\u{0000}\(scope)\u{0000}\(source)\u{0000}\(conversationID)\u{0000}\(account ?? "")\u{0000}\(normalizedReplyTo)\u{0000}\(effectiveThread ? "1" : "0")"
    }

    static func messagingPrefix(scope: String, source: String, conversationID: String) -> String {
        "messaging\u{0000}\(scope)\u{0000}\(source)\u{0000}\(conversationID)\u{0000}"
    }

    func cached(for key: String) -> OutboundSendersResponse? {
        guard let entry = entries[key] else { return nil }
        if now().timeIntervalSince(entry.fetchedAt) >= Self.ttl {
            entries.removeValue(forKey: key)
            return nil
        }
        return entry.response
    }

    /// Returns a fresh cached response, joins an existing in-flight request, or fetches once and caches for 30 seconds.
    func load(key: String, force: Bool = false, fetch: @escaping @MainActor () async throws -> OutboundSendersResponse) async throws -> OutboundSendersResponse {
        if !force, let hit = cached(for: key) { return hit }
        if !force, let pending = inFlight[key] { return try await pending.value }
        let generation = revision
        let task = Task<OutboundSendersResponse, Error> {
            try await fetch()
        }
        inFlight[key] = task
        do {
            let value = try await task.value
            if inFlight[key] == task { inFlight.removeValue(forKey: key) }
            // Do not repopulate a cache slot invalidated while this fetch was in flight.
            if revision == generation {
                store(value, for: key)
            }
            return value
        } catch {
            if inFlight[key] == task { inFlight.removeValue(forKey: key) }
            throw error
        }
    }

    private func store(_ response: OutboundSendersResponse, for key: String) {
        if entries.count >= Self.maxEntries, entries[key] == nil,
           let oldest = entries.min(by: { $0.value.fetchedAt < $1.value.fetchedAt })?.key {
            entries.removeValue(forKey: oldest)
        }
        entries[key] = Entry(response: response, fetchedAt: now())
    }

    func invalidate(prefix: String) {
        for key in Array(entries.keys) where key.hasPrefix(prefix) { entries.removeValue(forKey: key) }
        for key in Array(inFlight.keys) where key.hasPrefix(prefix) { inFlight.removeValue(forKey: key) }
        revision &+= 1
    }

    func invalidateInbox(scope: String, itemID: String) {
        invalidate(prefix: Self.inboxPrefix(scope: scope, itemID: itemID))
    }

    func invalidateMessaging(scope: String, source: String, conversationID: String) {
        invalidate(prefix: Self.messagingPrefix(scope: scope, source: source, conversationID: conversationID))
    }

    func reset() {
        entries.removeAll()
        for task in inFlight.values { task.cancel() }
        inFlight.removeAll()
        revision &+= 1
    }
}
