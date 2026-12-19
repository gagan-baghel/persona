package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import persona.core.contracts.generated.ExtensionPlatform
import persona.core.designsystem.JNotice
import persona.core.designsystem.JTag
import persona.core.designsystem.Tokens
import java.util.Locale

/**
 * Presentation state for an extension's declared client platforms (`manifest.clients`).
 * Undeclared (`null` or empty) extensions support every client and show neither badges nor a notice.
 * Mirrors `web/src/views/settings/ExtensionClientSupport.tsx` and
 * `apple/Persona/Views/Settings/ExtensionClientSupport.swift`.
 */
internal data class ExtensionClientSupportPresentation(
    /** Known declared platforms in canonical [ExtensionPlatform.ALL] order (`ios`, `mac`, `android`, `web`). */
    val platforms: List<String>,
    /** Whether [currentPlatform] is supported by the declaration (always `true` when undeclared). */
    val isSupported: Boolean,
    /** Localized badge labels (`"<Platform> only"` for a single known platform, or canonical platform names). */
    val badgeLabels: List<String>,
    /** Localized single-string summary matching Web/iOS (`"<Platform> only"` or locale-separated platform list). */
    val badgeText: String?,
    /** Localized guidance shown on detail/preview views when the declaration excludes the current client. */
    val unsupportedNotice: String?,
) {
    val hasContent: Boolean get() = badgeLabels.isNotEmpty() || unsupportedNotice != null

    companion object {
        const val CURRENT_PLATFORM: String = ExtensionPlatform.ANDROID

        /** Canonical known platforms in [ExtensionPlatform.ALL] order, omitting blank, duplicate, and unknown entries. */
        fun canonicalPlatforms(clients: List<String>?): List<String> {
            val declared = normalizeDeclared(clients)
            if (declared.isEmpty()) return emptyList()
            return ExtensionPlatform.ALL.filter { it in declared }
        }

        /** Localized display name for a canonical [ExtensionPlatform] identifier. */
        fun platformName(res: Resources, platform: String): String? = when (platform) {
            ExtensionPlatform.IOS -> res.getString(R.string.settings_ext_client_ios)
            ExtensionPlatform.MAC -> res.getString(R.string.settings_ext_client_mac)
            ExtensionPlatform.ANDROID -> res.getString(R.string.settings_ext_client_android)
            ExtensionPlatform.WEB -> res.getString(R.string.settings_ext_client_web)
            else -> null
        }

        fun of(
            res: Resources,
            clients: List<String>?,
            currentPlatform: String = CURRENT_PLATFORM,
        ): ExtensionClientSupportPresentation {
            val declared = normalizeDeclared(clients)
            if (declared.isEmpty()) {
                return ExtensionClientSupportPresentation(
                    platforms = emptyList(),
                    isSupported = true,
                    badgeLabels = emptyList(),
                    badgeText = null,
                    unsupportedNotice = null,
                )
            }

            val canonical = ExtensionPlatform.ALL.filter { it in declared }
            val names = canonical.mapNotNull { platformName(res, it) }
            val normalizedCurrent = currentPlatform.trim().lowercase(Locale.ROOT)
            val supported = normalizedCurrent in declared

            val badgeLabels: List<String>
            val badgeText: String?
            if (names.size == 1 && declared.size == 1) {
                val only = res.getString(R.string.settings_ext_client_only, names[0])
                badgeLabels = listOf(only)
                badgeText = only
            } else if (names.isNotEmpty()) {
                badgeLabels = names
                badgeText = names.joinToString(res.getString(R.string.settings_ext_list_separator))
            } else {
                badgeLabels = emptyList()
                badgeText = null
            }

            return ExtensionClientSupportPresentation(
                platforms = canonical,
                isSupported = supported,
                badgeLabels = badgeLabels,
                badgeText = badgeText,
                unsupportedNotice = if (supported) null else res.getString(R.string.settings_ext_client_unavailable),
            )
        }

        private fun normalizeDeclared(clients: List<String>?): Set<String> {
            if (clients.isNullOrEmpty()) return emptySet()
            val out = LinkedHashSet<String>(clients.size)
            for (raw in clients) {
                val trimmed = raw.trim().lowercase(Locale.ROOT)
                if (trimmed.isNotEmpty()) out.add(trimmed)
            }
            return out
        }
    }
}

/** Compact localized platform badges wrapping naturally across narrow screens. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ExtensionClientSupportBadges(
    presentation: ExtensionClientSupportPresentation,
    modifier: Modifier = Modifier,
) {
    if (presentation.badgeLabels.isEmpty()) return
    FlowRow(
        modifier = modifier.testTag("extension-client-support-badges"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        presentation.badgeLabels.forEach { label ->
            JTag(label)
        }
    }
}

/** Full client-platform support block for detail and install-preview views: badges plus unsupported-device notice. */
@Composable
internal fun ExtensionClientSupportBlock(
    presentation: ExtensionClientSupportPresentation,
    modifier: Modifier = Modifier,
    badgePadding: PaddingValues = PaddingValues(Tokens.Space.flush),
) {
    if (!presentation.hasContent) return
    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        ExtensionClientSupportBadges(presentation, Modifier.padding(badgePadding))
        presentation.unsupportedNotice?.let { notice ->
            JNotice(
                text = notice,
                modifier = Modifier.fillMaxWidth().testTag("extension-client-support-notice"),
            )
        }
    }
}
