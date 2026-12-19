package persona.feature.chat

import android.content.res.Resources
import persona.core.contracts.Session
import persona.core.contracts.api.QuietRelayDeliveryResult
import persona.core.designsystem.QueueRelayFeedback
import persona.core.designsystem.QueueRelayFeedbackTone
import persona.core.domain.sort.canSend
import persona.core.domain.sort.ownQueued

/** Delivery mode of a conversation relay in the hub's queued-relays projection. */
internal enum class QueuedRelayKind {
    /** Regular relay delivered automatically once this conversation becomes free. */
    Normal,
    /** Quiet relay (`wake: false`) held without waking an idle recipient. */
    Quiet,
    /** Deferred-wake relay (`wake_by`) held until the next owner message or scheduled deadline. */
    Deferred,
}

/** The sender, body, and delivery mode of a conversation relay as the hub writes it in the queue (`queuedRelays`). */
internal data class QueuedRelay(
    val source: String,
    val text: String,
    val noWake: Boolean,
    val deferred: Boolean = false,
) {
    val kind: QueuedRelayKind
        get() = when {
            deferred -> QueuedRelayKind.Deferred
            noWake -> QueuedRelayKind.Quiet
            else -> QueuedRelayKind.Normal
        }

    /** True when the relay is held quietly (quiet or deferred) and can be promoted by the owner via Deliver now. */
    val deliverableNow: Boolean get() = noWake || deferred

    companion object {
        private val chinesePrefix = Regex(
            """^来自「([^\n]*?)」(?:[（(](不唤醒|稍后唤醒|quiet|no[\s_-]?wake|deferred(?:[\s_-]?wake)?|wake[\s_-]?later|wake[\s_-]?by)[）)])?：""", // i18n-ignore: hub queue label
            RegexOption.IGNORE_CASE,
        )

        private val englishQuotedPrefix = Regex(
            """^From\s+[「"“]([^\n」"”]*?)[」"”](?:\s*[（(](quiet|no[\s_-]?wake|deferred(?:[\s_-]?wake)?|wake[\s_-]?later|wake[\s_-]?by|不唤醒|稍后唤醒)[）)])?\s*[:：]\s*""", // i18n-ignore: hub queue label
            RegexOption.IGNORE_CASE,
        )

        private val englishMarkedPrefix = Regex(
            """^From\s+([^\n:：()（）]+?)\s*[（(](quiet|no[\s_-]?wake|deferred(?:[\s_-]?wake)?|wake[\s_-]?later|wake[\s_-]?by|不唤醒|稍后唤醒)[）)]\s*[:：]\s*""", // i18n-ignore: hub queue label
            RegexOption.IGNORE_CASE,
        )

        fun parse(raw: String): QueuedRelay? {
            val match = chinesePrefix.find(raw)
                ?: englishQuotedPrefix.find(raw)
                ?: englishMarkedPrefix.find(raw)
                ?: return null
            val source = match.groupValues[1].trim()
            if (source.isEmpty()) return null
            val kind = classifyMarker(match.groups[2]?.value)
            return QueuedRelay(
                source = source,
                text = raw.substring(match.range.last + 1),
                noWake = kind != QueuedRelayKind.Normal,
                deferred = kind == QueuedRelayKind.Deferred,
            )
        }

        private fun classifyMarker(rawMarker: String?): QueuedRelayKind {
            val marker = rawMarker?.trim()?.lowercase() ?: return QueuedRelayKind.Normal
            return when {
                marker == "稍后唤醒" || marker.startsWith("deferred") || marker.startsWith("wake") -> // i18n-ignore: hub queue label
                    QueuedRelayKind.Deferred
                else -> QueuedRelayKind.Quiet
            }
        }
    }
}

internal data class QueuedRelayEntry(
    val raw: String,
    val parsed: QueuedRelay?,
)

/** Pure summary of the relayed tail (`queued.drop(ownQueued)`) for queue strip rendering and Deliver now gating. */
internal data class QueuedRelaysSummary(
    val entries: List<QueuedRelayEntry>,
    val quietCount: Int,
    val deferredCount: Int,
    val normalCount: Int,
) {
    val totalCount: Int get() = entries.size
    val deliverableCount: Int get() = quietCount + deferredCount
    val hasDeliverable: Boolean get() = deliverableCount > 0
    val mixedTiming: Boolean get() = deliverableCount > 0 && normalCount > 0

    companion object {
        fun fromSession(session: Session): QueuedRelaysSummary {
            val queued = session.queued.orEmpty()
            return fromRelayedSlice(queued.drop(session.ownQueued))
        }

        fun fromRelayedSlice(relayedRaw: List<String>): QueuedRelaysSummary {
            var quiet = 0
            var deferred = 0
            var normal = 0
            val entries = relayedRaw.map { raw ->
                val parsed = QueuedRelay.parse(raw)
                when (parsed?.kind) {
                    QueuedRelayKind.Quiet -> quiet++
                    QueuedRelayKind.Deferred -> deferred++
                    QueuedRelayKind.Normal, null -> normal++
                }
                QueuedRelayEntry(raw = raw, parsed = parsed)
            }
            return QueuedRelaysSummary(entries, quietCount = quiet, deferredCount = deferred, normalCount = normal)
        }
    }
}

/**
 * Owner-only eligibility for `POST /api/v1/assistant/conversations/{id}/relays/deliver`
 * (`docs/assistant/quiet-relay-delivery.md`).
 */
internal fun canDeliverQuietRelays(
    session: Session,
    summary: QueuedRelaysSummary,
    hasTransport: Boolean,
    readOnly: Boolean = false,
    online: Boolean = true,
): Boolean =
    hasTransport &&
        summary.hasDeliverable &&
        !readOnly &&
        online &&
        session.assistant &&
        session.canSend &&
        !session.archived &&
        !session.deleted &&
        !session.guest &&
        session.paneId.isNullOrBlank() &&
        session.origin != "aside" &&
        session.compaction?.running != true

internal fun quietRelayDeliveryFeedback(
    result: QuietRelayDeliveryResult,
    resources: Resources,
): QueueRelayFeedback = when (result) {
    is QuietRelayDeliveryResult.Admitted -> QueueRelayFeedback(
        text = resources.getQuantityString(R.plurals.chat_queue_deliver_queued, result.queuedCount, result.queuedCount),
        tone = QueueRelayFeedbackTone.Positive,
    )
    QuietRelayDeliveryResult.NoneWaiting -> QueueRelayFeedback(
        text = resources.getString(R.string.chat_queue_deliver_empty),
        tone = QueueRelayFeedbackTone.Neutral,
    )
    is QuietRelayDeliveryResult.AlreadyDelivering -> QueueRelayFeedback(
        text = resources.getString(R.string.chat_queue_deliver_already_in_flight),
        tone = QueueRelayFeedbackTone.Neutral,
    )
    is QuietRelayDeliveryResult.Forbidden -> QueueRelayFeedback(
        text = resources.getString(R.string.chat_queue_deliver_forbidden),
        tone = QueueRelayFeedbackTone.Danger,
    )
    QuietRelayDeliveryResult.Unsupported -> QueueRelayFeedback(
        text = resources.getString(R.string.chat_queue_deliver_unsupported),
        tone = QueueRelayFeedbackTone.Neutral,
    )
}

internal fun quietRelayDeliveryFailureFeedback(
    resources: Resources,
): QueueRelayFeedback = QueueRelayFeedback(
    text = resources.getString(R.string.chat_queue_deliver_failed),
    tone = QueueRelayFeedbackTone.Danger,
)
