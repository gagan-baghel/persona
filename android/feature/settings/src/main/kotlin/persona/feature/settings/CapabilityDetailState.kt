package persona.feature.settings

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.ClientLanguage
import persona.core.contracts.api.AssistantModulesApi
import persona.core.contracts.api.CapabilitiesCatalogApi
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubManagers
import persona.core.contracts.generated.CapabilityDetail
import persona.core.contracts.generated.CapabilityModuleLifecycle
import persona.core.contracts.generated.TaskManagerID

/**
 * Top-level coded failure emitted when `POST /api/v1/managers/{id}/restart` returns `ok = false`.
 * Kept top-level (not nested) so release shrinking retains its simple name without extra ProGuard rules.
 */
internal class ManagerRestartRejectedException(
    override val code: String = "restart_unsupported",
    override val status: Int? = null,
) : Exception(code), HubCodedFailure

internal enum class ModuleRestartPhase {
    Idle,
    Requesting,
    Restarting,
    Restarted,
    Timeout,
}

internal data class EffectiveModuleLifecycle(
    val moduleId: String,
    val enabled: Boolean,
    val loaded: Boolean,
    val compiled: Boolean,
    val hotReload: Boolean,
    val restartRequired: Boolean,
    val reason: String?,
)

internal enum class LiveToggleNotice {
    Enabled,
    Disabled,
}

internal data class CapabilityDetailUiState(
    val loading: Boolean = false,
    val loadedOnce: Boolean = false,
    val detail: CapabilityDetail? = null,
    val loadError: Throwable? = null,
    val savingToggle: Boolean = false,
    val toggleOverride: EffectiveModuleLifecycle? = null,
    val toggleError: Throwable? = null,
    val conflictNotice: Boolean = false,
    val liveToggleNotice: LiveToggleNotice? = null,
    val restartPhase: ModuleRestartPhase = ModuleRestartPhase.Idle,
    val restartError: Throwable? = null,
) {
    val effectiveLifecycle: EffectiveModuleLifecycle?
        get() {
            toggleOverride?.let { return it }
            val raw = detail?.item?.moduleLifecycle ?: return null
            return raw.toEffective()
        }

    val isRestarting: Boolean
        get() = restartPhase == ModuleRestartPhase.Requesting || restartPhase == ModuleRestartPhase.Restarting
}

internal fun CapabilityModuleLifecycle.toEffective(): EffectiveModuleLifecycle = EffectiveModuleLifecycle(
    moduleId = moduleId.raw,
    enabled = enabled,
    loaded = loaded,
    compiled = compiled,
    hotReload = hotReload,
    // Uncompiled modules must never report restart_required.
    restartRequired = compiled && restartRequired,
    reason = reason?.raw?.takeIf(String::isNotBlank),
)

internal class CapabilityDetailModel(
    private val capabilitiesApi: CapabilitiesCatalogApi?,
    private val modulesApi: AssistantModulesApi?,
    private val managersApi: HubManagers?,
    val managerId: String,
    val kind: String,
    val id: String,
    private val restartPollDelayMs: Long = 1_500L,
    private val restartMaxPolls: Int = 20,
) {
    private val mutable = MutableStateFlow(CapabilityDetailUiState())
    val state = mutable.asStateFlow()

    suspend fun load(lang: String = ClientLanguage.tag) {
        val api = capabilitiesApi
        if (api == null) {
            mutable.update { it.copy(loading = false, loadedOnce = true) }
            return
        }
        mutable.update { it.copy(loading = true, loadError = null) }
        try {
            val detail = api.detail(TaskManagerID(managerId), kind, id, lang)
            mutable.update { prev ->
                prev.copy(
                    loading = false,
                    loadedOnce = true,
                    detail = detail,
                    loadError = null,
                    toggleOverride = null,
                )
            }
        } catch (e: CancellationException) {
            mutable.update { it.copy(loading = false) }
            throw e
        } catch (error: Throwable) {
            mutable.update { prev ->
                prev.copy(
                    loading = false,
                    loadedOnce = true,
                    detail = null,
                    loadError = error,
                    toggleOverride = null,
                )
            }
        }
    }

    suspend fun toggleModule(nextEnabled: Boolean, lang: String = ClientLanguage.tag) {
        val api = modulesApi ?: return
        val current = state.value
        val lifecycle = current.effectiveLifecycle ?: return
        if (!lifecycle.compiled || current.savingToggle || current.isRestarting) return
        val optimistic = lifecycle.copy(
            enabled = nextEnabled,
            restartRequired = !lifecycle.hotReload && nextEnabled != lifecycle.loaded,
        )
        mutable.update {
            it.copy(
                savingToggle = true,
                toggleOverride = optimistic,
                toggleError = null,
                conflictNotice = false,
                liveToggleNotice = null,
                restartPhase = ModuleRestartPhase.Idle,
                restartError = null,
            )
        }
        try {
            val receipt = api.setModuleEnabled(TaskManagerID(managerId), lifecycle.moduleId, nextEnabled)
            val loadedNow = lifecycle.moduleId in receipt.loaded
            val needsRestart = !lifecycle.hotReload && nextEnabled != loadedNow && receipt.restartRequired
            val reconciled = lifecycle.copy(
                enabled = nextEnabled,
                loaded = loadedNow,
                restartRequired = needsRestart,
            )
            val liveNotice = if (!needsRestart && loadedNow == nextEnabled) {
                if (nextEnabled) LiveToggleNotice.Enabled else LiveToggleNotice.Disabled
            } else null
            mutable.update {
                it.copy(
                    savingToggle = false,
                    toggleOverride = reconciled,
                    liveToggleNotice = liveNotice,
                )
            }
            CapabilityChanges.notify(managerId)
            // Refresh detail from server in place; keep the reconciled receipt if refresh fails transiently.
            capabilitiesApi?.let { cap ->
                runCatching { cap.detail(TaskManagerID(managerId), kind, id, lang) }
                    .onSuccess { refreshed ->
                        mutable.update { prev ->
                            prev.copy(detail = refreshed, toggleOverride = null)
                        }
                    }
            }
        } catch (e: CancellationException) {
            mutable.update { it.copy(savingToggle = false, toggleOverride = null) }
            throw e
        } catch (error: Throwable) {
            val isConflict = (error as? HubCodedFailure)?.status == 409
            mutable.update {
                it.copy(
                    savingToggle = false,
                    toggleOverride = null,
                    conflictNotice = isConflict,
                    toggleError = if (isConflict) null else error,
                )
            }
            if (isConflict) {
                load(lang)
            }
        }
    }

    suspend fun restartManager(lang: String = ClientLanguage.tag) {
        val api = managersApi ?: return
        if (state.value.isRestarting) return
        val beforeSince = runCatching { api.roster().manager(managerId)?.since }.getOrNull()
        mutable.update {
            it.copy(
                restartPhase = ModuleRestartPhase.Requesting,
                restartError = null,
                toggleError = null,
                conflictNotice = false,
            )
        }
        try {
            val result = api.restart(managerId)
            if (!result.ok) {
                mutable.update {
                    it.copy(
                        restartPhase = ModuleRestartPhase.Idle,
                        restartError = ManagerRestartRejectedException(),
                    )
                }
                return
            }
            mutable.update { it.copy(restartPhase = ModuleRestartPhase.Restarting) }
            var sawOffline = false
            var reconnected = false
            for (attempt in 0 until restartMaxPolls) {
                if (attempt > 0 && restartPollDelayMs > 0) delay(restartPollDelayMs)
                val record = runCatching { api.roster().manager(managerId) }.getOrNull()
                if (record?.online == false) sawOffline = true
                if (record?.online == true) {
                    val sinceChanged = !beforeSince.isNullOrBlank() && !record.since.isNullOrBlank() && record.since != beforeSince
                    if (sawOffline || sinceChanged) {
                        reconnected = true
                        break
                    }
                }
            }
            // Refresh detail once reconnected (or after polling budget to check if restart already settled).
            val refreshed = capabilitiesApi?.let { cap ->
                runCatching { cap.detail(TaskManagerID(managerId), kind, id, lang) }.getOrNull()
            }
            val stillPending = refreshed?.item?.moduleLifecycle?.let { it.compiled && it.restartRequired } == true
            if (reconnected || (refreshed != null && !stillPending)) {
                mutable.update { prev ->
                    prev.copy(
                        detail = refreshed ?: prev.detail,
                        toggleOverride = null,
                        restartPhase = ModuleRestartPhase.Restarted,
                        restartError = null,
                    )
                }
                CapabilityChanges.notify(managerId)
            } else {
                mutable.update { prev ->
                    prev.copy(
                        detail = refreshed ?: prev.detail,
                        restartPhase = ModuleRestartPhase.Timeout,
                    )
                }
            }
        } catch (e: CancellationException) {
            mutable.update { it.copy(restartPhase = ModuleRestartPhase.Idle) }
            throw e
        } catch (error: Throwable) {
            mutable.update {
                it.copy(
                    restartPhase = ModuleRestartPhase.Idle,
                    restartError = error,
                )
            }
        }
    }
}
