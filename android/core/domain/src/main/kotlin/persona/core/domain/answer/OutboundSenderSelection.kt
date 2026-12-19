package persona.core.domain.answer

import persona.core.contracts.OutboundMention
import persona.core.contracts.SenderOption
import persona.core.contracts.api.LarkMention

/**
 * Resolved sender selection state mirroring web `useOutboundSenderSelection` (`web/src/views/chat/outbound-sender.tsx`).
 *
 * Strictly enforces **Non-Auto-Promotion**:
 * - When [defaultSender] is empty or does not match an option in [options], nothing is silently preselected.
 * - When [defaultSender] points to a disabled option, that disabled option remains selected (so its
 *   `unavailable_reason` is shown) and sending stays blocked until the user explicitly chooses an enabled option.
 * - Never auto-promotes to a personal (`identity == "user"`) or any other option.
 */
data class OutboundSenderState(
    val options: List<SenderOption> = emptyList(),
    val defaultKey: String = "",
    val selectedKey: String = "",
    val loading: Boolean = false,
) {
    val hasOptions: Boolean get() = options.isNotEmpty()
    val hasEnabled: Boolean get() = options.any { !it.disabled }

    /** Option matching [selectedKey] (may be disabled); null when no option is selected yet. */
    val selected: SenderOption?
        get() = selectedKey.takeIf { it.isNotEmpty() }?.let { key -> options.firstOrNull { it.key == key } }

    /** Selected option only when it is enabled and has a non-blank key. */
    val effectiveSelected: SenderOption?
        get() = selected?.takeIf { !it.disabled && it.key.isNotBlank() }

    /** Effective key that may be transmitted as `selected_sender`, or null if blocked. */
    val effectiveKey: String?
        get() = effectiveSelected?.key

    val isSelectedDisabled: Boolean get() = selected?.disabled == true
    val needsExplicitPick: Boolean get() = hasOptions && hasEnabled && selected == null
    val allUnavailable: Boolean get() = hasOptions && !hasEnabled

    /** Sending is enabled only when not loading and either there are no options or an enabled option is selected. */
    val canSend: Boolean get() = !loading && (!hasOptions || effectiveKey != null)

    /** True when the effective selected sender acts as the user's personal identity. */
    val isPersonalIdentity: Boolean get() = effectiveSelected?.isUserIdentity == true

    /** Server-provided explanation for a disabled selection, or first unavailable reason when all options are disabled. */
    val unavailableReason: String?
        get() = selected?.takeIf { it.disabled }?.unavailableReason?.trim()?.takeIf { it.isNotEmpty() }
            ?: if (allUnavailable) options.firstNotNullOfOrNull { it.unavailableReason?.trim()?.takeIf(String::isNotEmpty) }
            else null

    /** Optional server-provided hint for the currently effective selection. */
    val hintText: String?
        get() = effectiveSelected?.hint?.trim()?.takeIf { it.isNotEmpty() }

    companion object {
        fun resolve(
            options: List<SenderOption>?,
            defaultSender: String?,
            userChoice: String? = null,
            loading: Boolean = false,
        ): OutboundSenderState {
            val list = options.orEmpty()
            val defaultKey = defaultSender?.takeIf { key -> key.isNotEmpty() && list.any { it.key == key } }.orEmpty()
            val resolvedChoice = userChoice?.takeIf { key -> key.isNotEmpty() && list.any { it.key == key } }
            return OutboundSenderState(
                options = list,
                defaultKey = defaultKey,
                selectedKey = resolvedChoice ?: defaultKey,
                loading = loading,
            )
        }
    }
}

/** Shared helpers mirroring `web/src/views/inbox/outbound-senders.ts` and `server/internal/assistant/fleet_ix.go`. */
object OutboundSenderRules {
    private val SENDER_INVALIDATION_CODES = setOf(
        "invalid_sender_selection",
        "outbound_sender_changed",
        "inbox_bot_not_in_chat",
        "inbox_source_signed_out",
    )

    private val MESSAGING_INVALIDATION_EXTRA_CODES = setOf(
        "outbound_send_refused",
        "outbound_send_unavailable",
    )

    /** Error codes returned by `/suggestion` or `/reply` that mean cached sender options may be stale. */
    fun isSenderInvalidationCode(code: String?): Boolean =
        code != null && code in SENDER_INVALIDATION_CODES

    /**
     * True when an inbox `/suggestion` or `/reply` error means cached `/inbox/{id}/senders` options may be stale.
     * Never returns true when [delivered] is `"unknown"`, so an ambiguous delivery keeps its `client_id`.
     */
    fun shouldInvalidateInboxSenders(
        code: String?,
        delivered: String? = null,
        status: Int? = null,
        hadSenderSelection: Boolean = false,
    ): Boolean {
        if (delivered == "unknown") return false
        return isSenderInvalidationCode(code) || (status == 400 && hadSenderSelection)
    }

    /**
     * True when a messaging `/outbound` error means cached `/senders` options should be invalidated and refreshed.
     * Never returns true when [delivered] is `"unknown"`, and never treats arbitrary `delivered == "none"` errors
     * (such as `503 inbox_send_unrecorded`) as sender invalidation.
     */
    fun shouldInvalidateMessagingSenders(
        code: String?,
        delivered: String? = null,
        status: Int? = null,
        hadSenderSelection: Boolean = false,
    ): Boolean {
        if (delivered == "unknown") return false
        return isSenderInvalidationCode(code) ||
            (code != null && code in MESSAGING_INVALIDATION_EXTRA_CODES) ||
            (status == 400 && hadSenderSelection)
    }

    /**
     * Whether the active sender switches away from the conversation's native default channel
     * (requiring `POST /api/v1/messaging/{source}/conversations/{id}/outbound`).
     */
    fun isAlternateMessagingSender(state: OutboundSenderState, source: String): Boolean {
        val selected = state.effectiveSelected ?: return false
        if (!state.hasOptions) return false
        if (state.defaultKey.isEmpty()) return true
        if (selected.key != state.defaultKey || selected.connector != source) return true
        return state.options.any { it.connector == source && it.identity != selected.identity }
    }

    /** Maps composer mention picks into structured `{ ref, name }` entries for `/outbound`, dropping blank/conflicting entries. */
    fun toOutboundMentions(mentions: List<LarkMention>): List<OutboundMention> {
        if (mentions.isEmpty()) return emptyList()
        val out = mutableListOf<OutboundMention>()
        val seenRefs = mutableSetOf<String>()
        val seenNames = mutableSetOf<String>()
        for (mention in mentions) {
            val ref = mention.userId.trim()
            val name = mention.name.trim()
            if (ref.isEmpty() || ref.any(Char::isWhitespace) || name.isEmpty() || '@' in name) continue
            val dedupeRef = if (ref.equals("all", ignoreCase = true)) "all" else ref
            if (dedupeRef in seenRefs || name in seenNames) continue
            seenRefs.add(dedupeRef)
            seenNames.add(name)
            out += OutboundMention(ref = ref, name = name)
        }
        return out
    }

    /** Detects HTTP 400 sender-selection refusals from the hub (server/internal/assistant/fleet_ix.go). */
    fun isPermissionSenderError(status: Int?, code: String?, message: String?): Boolean {
        if (isSenderInvalidationCode(code)) return true
        if (status != 400) return false
        val lowered = message?.lowercase().orEmpty()
        return "selected_sender" in lowered || "sender_options" in lowered || "sender" in lowered && "unavailable" in lowered
    }

    /** Detects HTTP 400 edited-text refusals from the hub (server/internal/assistant/fleet_ix.go). */
    fun isPermissionEditedTextError(status: Int?, code: String?, message: String?): Boolean {
        if (code == "invalid_edited_text") return true
        if (status != 400) return false
        val lowered = message?.lowercase().orEmpty()
        return "edited_text" in lowered
    }

    /**
     * Detects voice-lint hard-block acknowledgement refusals (`voice_lint_ack_required`).
     * Matches by [code] before any status guard.
     */
    fun isVoiceLintAckRequiredError(status: Int?, code: String?, message: String?): Boolean {
        if (code == "voice_lint_ack_required") return true
        if (status != 400) return false
        val lowered = message?.lowercase().orEmpty()
        return "voice_lint_ack_required" in lowered || "ack_hard_blocks" in lowered
    }

    /**
     * Detects HTTP 409 draft-hash mismatch refusals (`approved_text_mismatch`).
     * Matches by [code] before any status guard so HTTP 409 matches cleanly.
     */
    fun isApprovedTextMismatchError(status: Int?, code: String?, message: String?): Boolean {
        if (code == "approved_text_mismatch") return true
        if (status != 409) return false
        val lowered = message?.lowercase().orEmpty()
        return "approved_text_mismatch" in lowered || "approved_text_sha256" in lowered
    }

    /**
     * Detects invalid `edit_reason` refusals (`invalid_edit_reason`).
     * Matches by [code] before any status guard.
     */
    fun isInvalidEditReasonError(status: Int?, code: String?, message: String?): Boolean {
        if (code == "invalid_edit_reason") return true
        if (status != 400) return false
        val lowered = message?.lowercase().orEmpty()
        return "invalid_edit_reason" in lowered || "edit_reason" in lowered
    }

    /** True when a hub refusal originates from any outbound voice-gate check (HTTP 400 or 409). */
    fun isVoiceGateError(status: Int?, code: String?, message: String?): Boolean =
        isVoiceLintAckRequiredError(status, code, message) ||
            isApprovedTextMismatchError(status, code, message) ||
            isInvalidEditReasonError(status, code, message)
}
