package persona.feature.settings

import android.content.Context
import android.content.SharedPreferences
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.HubChangelog
import persona.core.contracts.api.HubChangelogAutoPopupSetting
import persona.core.contracts.api.HubChangelogChange
import persona.core.contracts.api.HubChangelogManualReadSetting
import persona.core.contracts.api.HubChangelogTryIt
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubUpdates
import persona.core.navigation.HubLinks
import persona.core.navigation.HubPage
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute
import java.util.Locale

/** Last changelog head acknowledged on this device for a given hub (`open-whats-new.ts`). */
internal data class WhatsNewSeen(
    val head: String,
    val since: String? = null,
)

/** Per-hub persistence for acknowledged Hub changelog heads so automatic popups only appear once per upgrade. */
internal interface WhatsNewSeenStore {
    fun load(hubId: String): WhatsNewSeen?
    fun save(hubId: String, seen: WhatsNewSeen)

    /**
     * Records [result]'s head when it advances past [previous], matching Web `open-whats-new.ts#acknowledge`.
     * Returns `true` when a new entry was written.
     */
    fun acknowledge(hubId: String, result: HubChangelog, previous: WhatsNewSeen?): Boolean {
        val head = result.headSha.trim()
        if (head.isEmpty() || previous?.head == head || load(hubId)?.head != previous?.head) return false
        val next = WhatsNewSeen(
            head = head,
            since = if (result.hasUserFacingChanges) previous?.head else null,
        )
        save(hubId, next)
        return true
    }
}

/** SharedPreferences-backed per-hub seen store with in-memory fallback when storage is unavailable. */
internal class SharedPreferencesWhatsNewSeenStore(
    private val prefs: SharedPreferences?,
) : WhatsNewSeenStore {
    constructor(context: Context) : this(
        runCatching {
            context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        }.getOrNull(),
    )

    private val memory = mutableMapOf<String, WhatsNewSeen>()

    override fun load(hubId: String): WhatsNewSeen? {
        val key = keyOf(hubId)
        memory[key]?.let { return it }
        val raw = runCatching { prefs?.getString(key, null) }.getOrNull() ?: return null
        val obj = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return null
        val head = obj["head"]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        if (head.isEmpty()) return null
        val since = obj["since"]?.jsonPrimitive?.contentOrNull?.trim()?.takeIf { it.isNotEmpty() }
        return WhatsNewSeen(head = head, since = since)
    }

    override fun save(hubId: String, seen: WhatsNewSeen) {
        val key = keyOf(hubId)
        val encoded = buildJsonObject {
            put("head", seen.head)
            seen.since?.takeIf { it.isNotBlank() }?.let { put("since", it) }
        }.toString()
        val persisted = try {
            val store = prefs
            if (store != null) {
                store.edit().putString(key, encoded).apply()
                true
            } else {
                false
            }
        } catch (_: Exception) {
            false
        }
        if (persisted) {
            memory.remove(key)
        } else {
            memory[key] = seen
        }
    }

    private fun keyOf(hubId: String): String = "seen:${hubId.trim().ifEmpty { "default" }}"

    companion object {
        const val PREFS_NAME = "hub-whats-new"
    }
}

/** Fixed category order matching Web `WhatsNewDialog.tsx#changeGroups`. */
internal enum class HubChangelogCategory(val wire: String) {
    Feature("feature"),
    Fix("fix"),
    Performance("performance"),
    Improvement("improvement"),
    Other("other"),
}

internal data class HubChangelogGroup(
    val category: HubChangelogCategory,
    val entries: List<HubChangelogChange>,
)

/** Validation and safe route resolution aligned with Web `hub-changelog.ts`. */
internal object WhatsNewLinks {
    private val GitHubPrUrl = Regex(
        """^https://github\.com/[a-z0-9][a-z0-9-]*/[a-z0-9_.-]+/pull/([1-9]\d*)$""",
        RegexOption.IGNORE_CASE,
    )
    private val SettingsPathPattern = Regex("""^/settings/[a-z][a-z-]*(?:#[a-z][a-z0-9-]*)?$""")

    fun safePrUrl(prUrl: String?, prNumber: Int?): String? {
        if (prNumber == null || prNumber <= 0 || prUrl.isNullOrBlank()) return null
        val match = GitHubPrUrl.matchEntire(prUrl.trim()) ?: return null
        return if (match.groupValues[1].toIntOrNull() == prNumber) prUrl.trim() else null
    }

    fun safeToggleKey(action: HubChangelogTryIt?): String? {
        if (action?.action != "toggle" || action.enabled == null) return null
        return when (action.settingKey) {
            HubChangelogManualReadSetting, HubChangelogAutoPopupSetting -> action.settingKey
            else -> null
        }
    }

    fun safeSettingsPath(action: HubChangelogTryIt?): String? {
        if (action?.action != "open_settings") return null
        val path = action.settingsPath.trim()
        return path.takeIf { SettingsPathPattern.matches(it) }
    }

    /**
     * Resolves a server-supplied Settings v2 `settings_path` (e.g. `/settings/automation#orchestration-policy`)
     * to a safe in-app [NavKey], delegating through [HubLinks.parse] for generic routes and returning `null`
     * for unknown or unsafe paths.
     */
    fun resolveSettingsRoute(action: HubChangelogTryIt?): NavKey? {
        val safePath = safeSettingsPath(action) ?: return null
        val basePath = safePath.substringBefore('#')
        val anchor = safePath.substringAfter('#', "")
        val direct = when (basePath) {
            "/settings/hub" -> when (anchor) {
                "read-group" -> SettingsPageRoute(SettingsPage.AgentSettings)
                "hub-version", "hub-update", "hub-channel", "hub-auto-update",
                "hub-hide-update-notice", "changelog-auto-popup" -> SettingsPageRoute(SettingsPage.HubUpdate)
                else -> SettingsPageRoute(SettingsPage.Hubs)
            }
            "/settings/automation" -> SettingsPageRoute(SettingsPage.Triage)
            "/settings/safety", "/settings/permissions" -> SettingsPageRoute(SettingsPage.StandingAuthorizations)
            "/settings/general" -> SettingsPageRoute(SettingsPage.General)
            "/settings/appearance" -> SettingsPageRoute(SettingsPage.Appearance)
            "/settings/advanced" -> SettingsPageRoute(SettingsPage.Advanced)
            "/settings/labs" -> SettingsPageRoute(SettingsPage.Labs)
            "/settings/notifications" -> SettingsPageRoute(SettingsPage.Notifications)
            "/settings/agents" -> SettingsPageRoute(SettingsPage.AgentSettings)
            "/settings/devices" -> SettingsPageRoute(SettingsPage.Devices)
            "/settings/managers" -> SettingsPageRoute(SettingsPage.Managers)
            "/settings/models" -> SettingsPageRoute(SettingsPage.ModelConfig)
            "/settings/knowledge" -> SettingsPageRoute(SettingsPage.KnowledgeSelection)
            "/settings/channels" -> SettingsPageRoute(SettingsPage.Channels)
            "/settings/connectors" -> SettingsPageRoute(SettingsPage.Connectors)
            "/settings/extensions" -> SettingsPageRoute(SettingsPage.Extensions)
            "/settings/integrations" -> SettingsPageRoute(SettingsPage.Integrations)
            "/settings/sent" -> SettingsPageRoute(SettingsPage.Sent)
            else -> null
        }
        if (direct != null) return direct
        val parsed = HubLinks.parse("persona://open$basePath", emptyList())
        return ((parsed as? HubLinks.Result.Page)?.page as? HubPage.Screen)?.key
    }

    fun groupChanges(changes: List<HubChangelogChange>): List<HubChangelogGroup> {
        val buckets = linkedMapOf<HubChangelogCategory, MutableList<HubChangelogChange>>()
        for (change in changes) {
            val category = when (change.kind.trim().lowercase(Locale.ROOT)) {
                "feature" -> HubChangelogCategory.Feature
                "fix" -> HubChangelogCategory.Fix
                "performance" -> HubChangelogCategory.Performance
                "improvement" -> HubChangelogCategory.Improvement
                else -> HubChangelogCategory.Other
            }
            buckets.getOrPut(category) { mutableListOf() }.add(change)
        }
        return HubChangelogCategory.entries.mapNotNull { category ->
            buckets[category]?.takeIf { it.isNotEmpty() }?.let { HubChangelogGroup(category, it) }
        }
    }

    /** Formats a short display tag for a hub version or commit SHA. */
    fun versionBadge(hubVersion: String?, headSha: String?): String? {
        val version = hubVersion?.trim().orEmpty()
        if (version.isNotEmpty()) return version
        val sha = headSha?.trim().orEmpty()
        return sha.takeIf { it.isNotEmpty() }?.take(12)
    }

    /** Normalized BCP-47 language tag passed as `lang` query parameter to `/api/v1/hub/changelog`. */
    fun languageTag(locale: Locale = Locale.getDefault()): String =
        locale.toLanguageTag().takeIf { it.isNotBlank() && it != "und" } ?: "en"
}

/** Load state of the Hub changelog auto-popup preference in Settings › Hub version. */
internal enum class HubChangelogPreferenceStatus {
    Loading,
    Ready,
    Unavailable,
    Failed,
}

/** UI state for [WhatsNewSheet]. */
internal data class HubWhatsNewState(
    val loading: Boolean = true,
    val data: HubChangelog? = null,
    val unavailable: Boolean = false,
    val failed: Boolean = false,
    val polling: Boolean = false,
    val autoPopupEnabled: Boolean? = null,
    val savingAutoPopup: Boolean = false,
    val autoPopupDisabledNotice: Boolean = false,
    val saveFailedNotice: Boolean = false,
    val workingToggleKey: String? = null,
    val workingToggleEnabling: Boolean = false,
    val undoableToggles: Map<String, Boolean> = emptyMap(),
) {
    val highlights get() = data?.cachedHighlights.orEmpty()
    val changes get() = data?.changes.orEmpty()
    val isEmpty: Boolean
        get() = !loading && !failed && (unavailable || (data != null && highlights.isEmpty() && changes.isEmpty()))
    val showOptOut: Boolean
        get() = (autoPopupEnabled ?: data?.autoPopupEnabled) == true || savingAutoPopup
}

/**
 * State controller for [WhatsNewSheet]: loads `GET /api/v1/hub/changelog`, polls while `summary_pending` is true,
 * handles allowlisted Try-it toggles with undo, and persists auto-popup opt-out.
 */
internal class HubWhatsNewModel(
    private val api: HubUpdates,
    private val readSettings: HubPreferences? = null,
    private val initial: HubChangelog? = null,
    private val since: String? = null,
    private val lang: String? = null,
    initialAutoPopupEnabled: Boolean? = null,
    private val pollDelaysMs: List<Long> = DefaultPollDelaysMs,
    private val onAutoPopupChanged: (Boolean) -> Unit = {},
) {
    private val mutable = MutableStateFlow(
        HubWhatsNewState(
            loading = initial == null,
            data = initial,
            polling = initial?.summaryPending == true,
            autoPopupEnabled = initialAutoPopupEnabled ?: initial?.autoPopupEnabled,
        ),
    )
    val state = mutable.asStateFlow()

    suspend fun load() {
        val current = initial
        if (current != null) {
            mutable.update {
                it.copy(
                    loading = false,
                    data = current,
                    unavailable = false,
                    failed = false,
                    autoPopupEnabled = it.autoPopupEnabled ?: current.autoPopupEnabled,
                )
            }
            if (current.summaryPending) pollPendingSummary(current)
            return
        }
        mutable.update { it.copy(loading = true, failed = false, unavailable = false, polling = false) }
        try {
            val loaded = api.changelog(since = since, lang = lang)
            if (loaded == null) {
                mutable.update { it.copy(loading = false, data = null, unavailable = true, polling = false) }
                return
            }
            mutable.update {
                it.copy(
                    loading = false,
                    data = loaded,
                    unavailable = false,
                    failed = false,
                    polling = loaded.summaryPending,
                    autoPopupEnabled = if (it.savingAutoPopup) it.autoPopupEnabled else loaded.autoPopupEnabled,
                )
            }
            if (!state.value.savingAutoPopup) onAutoPopupChanged(loaded.autoPopupEnabled)
            if (loaded.summaryPending) pollPendingSummary(loaded)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(loading = false, failed = true, polling = false) }
        }
    }

    private suspend fun pollPendingSummary(start: HubChangelog) {
        var current = start
        for (delayMs in pollDelaysMs) {
            if (!current.summaryPending) break
            mutable.update { it.copy(polling = true) }
            delay(delayMs)
            val next = try {
                api.changelog(since = since, lang = lang)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            } ?: continue
            if (next.headSha != current.headSha || next.sinceSha != current.sinceSha || next.locale != current.locale) {
                mutable.update { it.copy(polling = false) }
                return
            }
            current = next
            mutable.update {
                it.copy(
                    data = next,
                    polling = next.summaryPending,
                    autoPopupEnabled = if (it.savingAutoPopup) it.autoPopupEnabled else next.autoPopupEnabled,
                )
            }
            if (!next.summaryPending) return
        }
        mutable.update { it.copy(polling = false) }
    }

    suspend fun disableAutoPopup(): Boolean {
        if (state.value.savingAutoPopup) return false
        val previous = state.value.autoPopupEnabled
        mutable.update { it.copy(savingAutoPopup = true, saveFailedNotice = false, autoPopupDisabledNotice = false) }
        return try {
            val saved = api.setChangelogAutoPopup(false)
            mutable.update {
                it.copy(
                    autoPopupEnabled = saved.autoPopupEnabled,
                    autoPopupDisabledNotice = !saved.autoPopupEnabled,
                    saveFailedNotice = false,
                )
            }
            onAutoPopupChanged(saved.autoPopupEnabled)
            !saved.autoPopupEnabled
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(autoPopupEnabled = previous, saveFailedNotice = true) }
            false
        } finally {
            mutable.update { it.copy(savingAutoPopup = false) }
        }
    }

    suspend fun toggleSetting(key: String, enable: Boolean) {
        val current = state.value
        if (current.workingToggleKey != null) return
        if (key == HubChangelogAutoPopupSetting && current.savingAutoPopup) return
        mutable.update {
            it.copy(
                workingToggleKey = key,
                workingToggleEnabling = enable,
                saveFailedNotice = false,
                autoPopupDisabledNotice = false,
            )
        }
        try {
            when (key) {
                HubChangelogAutoPopupSetting -> {
                    val saved = api.setChangelogAutoPopup(enable)
                    mutable.update {
                        it.copy(
                            autoPopupEnabled = saved.autoPopupEnabled,
                            undoableToggles = it.undoableToggles + (key to saved.autoPopupEnabled),
                        )
                    }
                    onAutoPopupChanged(saved.autoPopupEnabled)
                    if (saved.autoPopupEnabled != enable) {
                        mutable.update { it.copy(saveFailedNotice = true) }
                    }
                }
                HubChangelogManualReadSetting -> {
                    val prefs = readSettings ?: throw IllegalStateException("Read settings unavailable")
                    prefs.setManualRead(enable)
                    val confirmed = prefs.readSettings.first()
                    if (confirmed.manual != enable) {
                        throw IllegalStateException("Hub did not confirm read preference")
                    }
                    mutable.update { it.copy(undoableToggles = it.undoableToggles + (key to enable)) }
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            mutable.update { it.copy(saveFailedNotice = true) }
        } finally {
            mutable.update { it.copy(workingToggleKey = null) }
        }
    }

    companion object {
        val DefaultPollDelaysMs = listOf(1_000L, 2_000L, 3_000L, 4_000L)
    }
}

/**
 * Result of checking for an automatic post-upgrade What's New popup (`open-whats-new.ts#checkForWhatsNew`).
 */
internal sealed interface WhatsNewAutoCheckResult {
    data object None : WhatsNewAutoCheckResult
    data class Show(val changelog: HubChangelog, val previous: WhatsNewSeen) : WhatsNewAutoCheckResult
}

/**
 * Runs the startup/reconnect check: records the first seen head quietly on a fresh device, and returns
 * [WhatsNewAutoCheckResult.Show] only when the hub moved to a newer head with user-facing changes and
 * `auto_popup_enabled == true`.
 */
internal suspend fun checkForAutoWhatsNew(
    api: HubUpdates,
    seenStore: WhatsNewSeenStore,
    hubId: String,
    lang: String,
): WhatsNewAutoCheckResult {
    val previous = seenStore.load(hubId)
    val data = try {
        api.changelog(since = previous?.head, lang = lang)
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        return WhatsNewAutoCheckResult.None
    } ?: return WhatsNewAutoCheckResult.None
    if (seenStore.load(hubId)?.head != previous?.head) return WhatsNewAutoCheckResult.None
    val head = data.headSha.trim()
    if (head.isEmpty() || head == previous?.head) return WhatsNewAutoCheckResult.None
    if (previous != null && data.autoPopupEnabled && data.hasUserFacingChanges) {
        return WhatsNewAutoCheckResult.Show(changelog = data, previous = previous)
    }
    seenStore.acknowledge(hubId, data, previous)
    return WhatsNewAutoCheckResult.None
}
