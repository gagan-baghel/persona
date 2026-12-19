package persona.feature.assistant.watches

import android.content.res.Resources
import persona.core.contracts.ExternalWatch
import persona.core.contracts.ExternalWatchAction
import persona.core.contracts.ExternalWatchCounts
import persona.core.contracts.ExternalWatchStatus
import persona.core.contracts.parseTime
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.feature.assistant.R
import persona.feature.assistant.proactive.ProactiveText
import java.time.Instant
import java.time.ZoneId

/**
 * Plain-language formatting for Watching for you (#22694, #21594).
 *
 * Always prefers hub-supplied localized labels (`source_label`, `match_summary`, `on_match_label`,
 * `lifecycle_label`, `status_label`, `space_label`). Local string resources stand in only when an
 * answer omits a label. Never exposes `external_ref`, bindings, `pre_filter`, raw provider slugs, or ids.
 */
internal object AssistantWatchesText {
    fun sourceLabel(watch: ExternalWatch, res: Resources): String {
        if (watch.sourceLabel.isNotBlank()) return watch.sourceLabel
        return when (watch.source) {
            "mail" -> res.getString(R.string.assistant_watches_source_mail)
            "lark" -> res.getString(R.string.assistant_watches_source_lark)
            "github" -> res.getString(R.string.assistant_watches_source_github)
            "subscription" -> res.getString(R.string.assistant_watches_source_subscription)
            else -> ""
        }
    }

    fun matchSummary(watch: ExternalWatch, res: Resources): String {
        if (watch.matchSummary.isNotBlank()) return watch.matchSummary
        val sep = res.getString(R.string.assistant_watches_list_separator)
        val parts = mutableListOf<String>()
        sourceLabel(watch, res).takeIf(String::isNotBlank)?.let(parts::add)
        val hasFilters = watch.senders.isNotEmpty() || watch.keywords.isNotEmpty() || watch.mentions.isNotEmpty()
        if (watch.senders.isNotEmpty()) {
            parts += res.getString(R.string.assistant_watches_match_from, watch.senders.joinToString(sep))
        }
        if (watch.keywords.isNotEmpty()) {
            parts += res.getString(R.string.assistant_watches_match_keywords, watch.keywords.joinToString(sep))
        }
        if (watch.mentions.isNotEmpty()) {
            val formatted = watch.mentions.map { if (it.startsWith("@")) it else "@$it" }
            parts += res.getString(R.string.assistant_watches_match_mentions, formatted.joinToString(sep))
        }
        if (!hasFilters) {
            parts += res.getString(R.string.assistant_watches_match_any)
        }
        return parts.joinToString(" · ")
    }

    fun onMatchLabel(watch: ExternalWatch, res: Resources): String {
        if (watch.onMatchLabel.isNotBlank()) return watch.onMatchLabel
        return res.getString(
            if (watch.onMatch == ExternalWatchAction.Wake) R.string.assistant_watches_action_wake
            else R.string.assistant_watches_action_notify,
        )
    }

    fun lifecycleLabel(watch: ExternalWatch, res: Resources): String {
        if (watch.lifecycleLabel.isNotBlank()) return watch.lifecycleLabel
        return res.getString(
            if (watch.oneShot) R.string.assistant_watches_lifecycle_once
            else R.string.assistant_watches_lifecycle_standing,
        )
    }

    fun statusLabel(watch: ExternalWatch, res: Resources): String {
        if (watch.statusLabel.isNotBlank()) return watch.statusLabel
        return res.getString(
            when (watch.status) {
                ExternalWatchStatus.Paused -> R.string.assistant_watches_status_paused
                ExternalWatchStatus.Completed -> R.string.assistant_watches_status_completed
                ExternalWatchStatus.Active, is ExternalWatchStatus.Other -> R.string.assistant_watches_status_active
            },
        )
    }

    fun lastMatchedLine(
        watch: ExternalWatch,
        say: ProactiveText,
        now: Instant,
        zone: ZoneId,
        res: Resources,
    ): String {
        val at = parseTime(watch.lastTriggeredAt) ?: return res.getString(R.string.assistant_watches_never_matched)
        val whenText = res.getString(R.string.assistant_watches_last_matched, say.moment(at, now, zone))
        return if (watch.triggerCount > 1) {
            val countText = res.getQuantityString(R.plurals.assistant_watches_match_count, watch.triggerCount, watch.triggerCount)
            "$whenText · $countText"
        } else {
            whenText
        }
    }

    /** "2 active · 1 paused", or null when neither count is positive. */
    fun countsLine(counts: ExternalWatchCounts?, res: Resources): String? {
        if (counts == null) return null
        val parts = buildList {
            if (counts.active > 0) {
                add(res.getQuantityString(R.plurals.assistant_watches_active_count, counts.active, counts.active))
            }
            if (counts.paused > 0) {
                add(res.getQuantityString(R.plurals.assistant_watches_paused_count, counts.paused, counts.paused))
            }
        }
        return parts.takeIf(List<String>::isNotEmpty)?.joinToString(" · ")
    }

    fun sourceIcon(source: String): PhIcon = when (source) {
        "mail" -> PersonaIcons.mail
        "lark" -> PersonaIcons.feishuChats
        "github" -> PersonaIcons.pullRequest
        "subscription" -> PersonaIcons.notifications
        else -> PersonaIcons.view
    }

    fun switchActionLabel(watch: ExternalWatch, res: Resources): String = res.getString(
        when (watch.status) {
            ExternalWatchStatus.Active -> R.string.assistant_watches_pause
            ExternalWatchStatus.Completed -> R.string.assistant_watches_watch_again
            ExternalWatchStatus.Paused, is ExternalWatchStatus.Other -> R.string.assistant_watches_resume
        },
    )

    fun switchContentDescription(watch: ExternalWatch, res: Resources): String = res.getString(
        when (watch.status) {
            ExternalWatchStatus.Active -> R.string.assistant_watches_pause_label
            ExternalWatchStatus.Completed -> R.string.assistant_watches_watch_again_label
            ExternalWatchStatus.Paused, is ExternalWatchStatus.Other -> R.string.assistant_watches_resume_label
        },
        watch.title,
    )
}
