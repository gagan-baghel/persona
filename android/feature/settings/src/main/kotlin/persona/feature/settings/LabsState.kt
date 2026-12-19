package persona.feature.settings

import androidx.annotation.StringRes
import androidx.compose.runtime.Immutable
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.isAssistantConfigurationConflict

/**
 * Assistant-scoped Labs trials backed by `GET`/`PUT /api/v1/assistant` with optimistic-lock CAS (`expected_*`).
 * Order mirrors the Android Settings › Labs assistant section.
 */
internal enum class AssistantLabFlag(
    val wireKey: String,
    val defaultValue: Boolean,
    @param:StringRes val titleRes: Int,
    @param:StringRes val subtitleRes: Int,
) {
    TimelineHighlights(
        wireKey = "timeline_highlights",
        defaultValue = false,
        titleRes = R.string.settings_labs_timeline_highlights_title,
        subtitleRes = R.string.settings_labs_timeline_highlights_subtitle,
    ),
    AgentsHighlights(
        wireKey = "agents_highlights",
        defaultValue = false,
        titleRes = R.string.settings_labs_agents_highlights_title,
        subtitleRes = R.string.settings_labs_agents_highlights_subtitle,
    ),
    CollaborationRoles(
        wireKey = "collaboration_roles",
        defaultValue = false,
        titleRes = R.string.settings_roles_title,
        subtitleRes = R.string.settings_roles_labs_subtitle,
    ),
}

internal fun AssistantConfig.labValue(flag: AssistantLabFlag): Boolean? = when (flag) {
    AssistantLabFlag.TimelineHighlights -> timelineHighlights
    AssistantLabFlag.AgentsHighlights -> agentsHighlights
    AssistantLabFlag.CollaborationRoles -> collaborationRoles
}

internal fun labConfigUpdate(
    flag: AssistantLabFlag,
    nextValue: Boolean,
    expectedValue: Boolean,
): AssistantConfigUpdate = when (flag) {
    AssistantLabFlag.TimelineHighlights -> AssistantConfigUpdate(
        timelineHighlights = nextValue,
        expectedTimelineHighlights = expectedValue,
    )
    AssistantLabFlag.AgentsHighlights -> AssistantConfigUpdate(
        agentsHighlights = nextValue,
        expectedAgentsHighlights = expectedValue,
    )
    AssistantLabFlag.CollaborationRoles -> AssistantConfigUpdate(
        collaborationRoles = nextValue,
        expectedCollaborationRoles = expectedValue,
    )
}

/** Narrow Labs transport surface over [AssistantManagement] so state logic stays cleanly testable. */
internal interface LabsAssistantApi {
    suspend fun config(): AssistantConfig
    suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig
}

internal fun AssistantManagement.labsApi(): LabsAssistantApi = object : LabsAssistantApi {
    override suspend fun config(): AssistantConfig = this@labsApi.config()
    override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig = this@labsApi.updateConfig(update)
}

internal enum class LabsNoticeKind { Info, Error }

@Immutable
internal data class LabsNotice(
    val kind: LabsNoticeKind,
    @param:StringRes val messageRes: Int,
    val detail: String? = null,
)

@Immutable
internal data class LabsUiState(
    val loading: Boolean = false,
    val savingFlags: Set<AssistantLabFlag> = emptySet(),
    val config: AssistantConfig? = null,
    val configAuthoritative: Boolean = config != null,
    val loadError: String? = null,
    val notice: LabsNotice? = null,
) {
    fun valueOf(flag: AssistantLabFlag): Boolean? = config?.labValue(flag)
    fun isSaving(flag: AssistantLabFlag): Boolean = flag in savingFlags
}

/**
 * Manages loading and optimistic-lock (`expected_*`) updates for one selected assistant's Labs flags.
 * Older hubs omitting fields produce `null` values and never receive writes; 409 conflicts trigger an
 * immediate authoritative refresh and surface a non-silent notice.
 */
internal class LabsController(
    private val owner: String,
    private val api: LabsAssistantApi?,
    private val onSynced: suspend (config: AssistantConfig, fromWrite: Boolean) -> Unit = { _, _ -> },
    initialConfig: AssistantConfig? = null,
) {
    private val mutableState = MutableStateFlow(LabsUiState(config = initialConfig, configAuthoritative = false))
    val state: StateFlow<LabsUiState> = mutableState.asStateFlow()
    private var generation = 0L
    private var rolesGeneration = 0L

    private fun ownerMatches(config: AssistantConfig): Boolean =
        config.manager.isNullOrBlank() || config.manager == owner

    /** An assistant-settings refresh can arrive while this page has a read or write in flight. */
    fun syncCollaborationRoles(snapshot: AssistantConfig) {
        if (!ownerMatches(snapshot)) return
        rolesGeneration++
        if (state.value.config?.collaborationRoles == snapshot.collaborationRoles) return
        mutableState.update {
            it.copy(config = (it.config ?: snapshot).copy(collaborationRoles = snapshot.collaborationRoles))
        }
    }

    private fun AssistantConfig.withLatestRoles(atStart: Long): AssistantConfig =
        if (rolesGeneration == atStart) this else copy(collaborationRoles = state.value.config?.collaborationRoles)

    suspend fun load() {
        val client = api ?: return
        val loadGen = ++generation
        val rolesAtStart = rolesGeneration
        mutableState.update { it.copy(loading = true, loadError = null) }
        try {
            val loaded = client.config().withLatestRoles(rolesAtStart)
            if (loadGen != generation) return
            if (!ownerMatches(loaded)) {
                mutableState.update { it.copy(loading = false, loadError = "") }
                return
            }
            mutableState.update { it.copy(loading = false, config = loaded, configAuthoritative = true, loadError = null) }
            syncBestEffort(loaded, fromWrite = false)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (loadGen != generation) return
            mutableState.update {
                it.copy(
                    loading = false,
                    loadError = e.message.orEmpty(),
                )
            }
        }
    }

    suspend fun toggle(flag: AssistantLabFlag, nextValue: Boolean) {
        val client = api ?: return
        val currentConfig = mutableState.value.config ?: return
        val current = currentConfig.labValue(flag) ?: return
        if (current == nextValue || flag in mutableState.value.savingFlags) return

        val writeGen = generation
        val rolesAtStart = rolesGeneration
        mutableState.update { it.copy(savingFlags = it.savingFlags + flag, notice = null) }
        val confirmed = try {
            val response = client.updateConfig(labConfigUpdate(flag, nextValue = nextValue, expectedValue = current))
            if (writeGen != generation) return
            val updated = response.withLatestRoles(rolesAtStart)
            if (!ownerMatches(updated) || updated.labValue(flag) != nextValue) {
                refreshAfterMismatchOrConflict(client, writeGen, R.string.settings_labs_save_unconfirmed)
            } else {
                mutableState.update {
                    it.copy(
                        config = updated,
                        configAuthoritative = true,
                        notice = LabsNotice(LabsNoticeKind.Info, R.string.settings_labs_saved),
                    )
                }
                updated
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (writeGen != generation) return
            if (isAssistantConfigurationConflict(e)) {
                refreshAfterMismatchOrConflict(client, writeGen, R.string.settings_labs_conflict)
            } else {
                mutableState.update {
                    it.copy(
                        notice = LabsNotice(
                            kind = LabsNoticeKind.Error,
                            messageRes = R.string.settings_labs_save_failed,
                            detail = e.message?.takeIf(String::isNotBlank),
                        ),
                    )
                }
                null
            }
        } finally {
            mutableState.update { it.copy(savingFlags = it.savingFlags - flag) }
        }
        if (confirmed != null) syncBestEffort(confirmed, fromWrite = true)
    }

    fun dismissNotice() {
        mutableState.update { it.copy(notice = null) }
    }

    fun syncAuthoritativeConfig(config: AssistantConfig) {
        if (!ownerMatches(config)) return
        mutableState.update { it.copy(config = config, configAuthoritative = true) }
    }

    private suspend fun refreshAfterMismatchOrConflict(
        client: LabsAssistantApi,
        writeGen: Long,
        @StringRes messageRes: Int,
    ): AssistantConfig? {
        val rolesAtStart = rolesGeneration
        val refreshed = try {
            client.config().withLatestRoles(rolesAtStart).takeIf(::ownerMatches)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            null
        }
        if (writeGen != generation) return null
        mutableState.update {
            it.copy(
                config = refreshed ?: it.config,
                configAuthoritative = it.configAuthoritative || refreshed != null,
                notice = LabsNotice(LabsNoticeKind.Error, messageRes),
            )
        }
        return refreshed
    }

    private suspend fun syncBestEffort(config: AssistantConfig, fromWrite: Boolean) {
        try {
            onSynced(config, fromWrite)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            // The Labs page already holds the confirmed hub response; background refresh errors stay non-fatal.
        }
    }
}
