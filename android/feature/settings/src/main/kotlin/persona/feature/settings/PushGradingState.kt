package persona.feature.settings

import androidx.compose.runtime.Immutable
import java.time.Clock
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AttentionMode
import persona.core.contracts.api.AttentionStatusResponse
import persona.core.contracts.api.AttentionUpdateRequest
import persona.core.contracts.api.DeviceSettings
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.api.ResolvedTodosV2AttentionPrefs
import persona.core.contracts.api.TodosV2AttentionPrefsPolicy
import persona.core.contracts.api.UrgentCallRingStatus
import persona.core.domain.tasks.HeldPushGroups
import persona.core.domain.tasks.heldPushGroups

sealed interface PushGradingSwitchState {
    data object Loading : PushGradingSwitchState
    data object Unsupported : PushGradingSwitchState
    data class Error(val detail: String? = null) : PushGradingSwitchState
    data class Ready(val enabled: Boolean) : PushGradingSwitchState
}

sealed interface AttentionModeUiState {
    data object Loading : AttentionModeUiState
    data object Unsupported : AttentionModeUiState
    data class Error(val detail: String? = null) : AttentionModeUiState
    data class Ready(val status: AttentionStatusResponse) : AttentionModeUiState
}

@Immutable
data class HeldPushesUiState(
    val groups: HeldPushGroups = HeldPushGroups(),
    val loading: Boolean = false,
    val failed: Boolean = false,
    val unsupported: Boolean = false,
    val knownTodoIds: Set<String> = emptySet(),
)

@Immutable
data class PushGradingSettingsUiState(
    val switchState: PushGradingSwitchState = PushGradingSwitchState.Loading,
    val switchBusy: Boolean = false,
    val switchError: SettingsUiText? = null,
    val attentionState: AttentionModeUiState = AttentionModeUiState.Unsupported,
    val attentionBusy: Boolean = false,
    val attentionError: SettingsUiText? = null,
    val urgentCallRing: UrgentCallRingStatus? = null,
    val urgentCallBusy: Boolean = false,
    val urgentCallError: SettingsUiText? = null,
    val heldPushes: HeldPushesUiState = HeldPushesUiState(),
) {
    val pushGradingEnabled: Boolean
        get() = (switchState as? PushGradingSwitchState.Ready)?.enabled == true

    val attentionActive: Boolean
        get() = (attentionState as? AttentionModeUiState.Ready)?.status?.attention?.isActive == true

    /** Held pushes can accumulate whenever hub push grading OR a temporary attention mode is active. */
    val showHeldEntry: Boolean
        get() = pushGradingEnabled || attentionActive
}

/**
 * Coordinates hub push grading (`/api/v1/push/ln-mode`), held pushes (`/api/v1/push/intercepts`),
 * per-manager attention mode (`/api/v1/assistant/attention`), and urgent-call computer ringing
 * (`/api/v1/assistant/urgent-call`).
 *
 * Uses monotonic sequence counters per resource so stale in-flight reads never clobber user toggles
 * or responses from a newer assistant manager / hub session.
 */
internal class PushGradingSettingsController(
    private val api: PushGradingApi?,
    private val fallbackDeviceSettings: DeviceSettings? = null,
    private val clock: Clock = Clock.systemDefaultZone(),
) {
    private val mutable = MutableStateFlow(PushGradingSettingsUiState())
    val state: StateFlow<PushGradingSettingsUiState> = mutable.asStateFlow()

    private val switchSeq = AtomicLong(0L)
    private val attentionSeq = AtomicLong(0L)
    private val urgentSeq = AtomicLong(0L)
    private val heldSeq = AtomicLong(0L)

    suspend fun loadSwitch() {
        val seq = switchSeq.incrementAndGet()
        mutable.update { it.copy(switchState = PushGradingSwitchState.Loading, switchBusy = false, switchError = null) }
        try {
            val enabled = when {
                api != null -> api.pushGradingEnabled()
                fallbackDeviceSettings != null -> fallbackDeviceSettings.lowDistraction()
                else -> null
            }
            if (seq != switchSeq.get()) return
            val next = if (enabled == null) PushGradingSwitchState.Unsupported else PushGradingSwitchState.Ready(enabled)
            mutable.update { it.copy(switchState = next, switchError = null) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (seq != switchSeq.get()) return
            mutable.update {
                it.copy(switchState = PushGradingSwitchState.Error(error.message?.takeIf(String::isNotBlank)))
            }
        }
    }

    suspend fun toggleSwitch(on: Boolean) {
        val current = (mutable.value.switchState as? PushGradingSwitchState.Ready)?.enabled ?: return
        if (mutable.value.switchBusy || current == on) return
        val seq = switchSeq.incrementAndGet()
        mutable.update {
            it.copy(
                switchState = PushGradingSwitchState.Ready(on),
                switchBusy = true,
                switchError = null,
            )
        }
        try {
            val confirmed = when {
                api != null -> api.setPushGradingEnabled(on)
                fallbackDeviceSettings != null -> fallbackDeviceSettings.saveLowDistraction(on)
                else -> throw UnsupportedOperationException("ln-mode")
            }
            if (seq != switchSeq.get()) return
            mutable.update {
                it.copy(
                    switchState = PushGradingSwitchState.Ready(confirmed),
                    switchBusy = false,
                    switchError = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != switchSeq.get()) return
            mutable.update {
                it.copy(
                    switchState = PushGradingSwitchState.Ready(current),
                    switchBusy = false,
                    switchError = SettingsUiText.Res(R.string.settings_notify_low_distraction_save_failed),
                )
            }
        }
    }

    /**
     * Reads `/api/v1/assistant/attention` using [requestManager] (`choice.manager`: null omits
     * `X-Persona-Manager` for the default manager; non-blank selects a secondary manager).
     */
    suspend fun loadAttention(requestManager: String?) {
        val client = api ?: run {
            mutable.update { it.copy(attentionState = AttentionModeUiState.Unsupported, attentionError = null) }
            return
        }
        val seq = attentionSeq.incrementAndGet()
        mutable.update { it.copy(attentionState = AttentionModeUiState.Loading, attentionBusy = false, attentionError = null) }
        try {
            val status = client.attentionMode(manager = requestManager)
            if (seq != attentionSeq.get()) return
            val next = if (status == null) AttentionModeUiState.Unsupported else AttentionModeUiState.Ready(status)
            mutable.update { it.copy(attentionState = next, attentionError = null) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (seq != attentionSeq.get()) return
            mutable.update {
                it.copy(attentionState = AttentionModeUiState.Error(error.message?.takeIf(String::isNotBlank)))
            }
        }
    }

    suspend fun setAttentionMode(mode: String, minutes: Int?, requestManager: String?) {
        val client = api ?: return
        val current = (mutable.value.attentionState as? AttentionModeUiState.Ready)?.status ?: return
        if (!current.canWrite || mutable.value.attentionBusy) return
        val effectiveMinutes = if (mode == AttentionMode.NORMAL) {
            null
        } else {
            val cap = current.maxMinutes.coerceAtLeast(1)
            (minutes ?: DEFAULT_ATTENTION_MINUTES).coerceIn(1, cap)
        }
        val seq = attentionSeq.incrementAndGet()
        mutable.update { it.copy(attentionBusy = true, attentionError = null) }
        try {
            val updated = client.setAttentionMode(
                request = AttentionUpdateRequest(mode = mode, minutes = effectiveMinutes),
                manager = requestManager,
            )
            if (seq != attentionSeq.get()) return
            mutable.update {
                it.copy(
                    attentionState = AttentionModeUiState.Ready(updated),
                    attentionBusy = false,
                    attentionError = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != attentionSeq.get()) return
            mutable.update {
                it.copy(
                    attentionBusy = false,
                    attentionError = SettingsUiText.Res(R.string.settings_push_grading_attention_save_failed),
                )
            }
        }
    }

    suspend fun loadUrgentCallRing(requestManager: String?) {
        val client = api ?: run {
            mutable.update { it.copy(urgentCallRing = null, urgentCallError = null) }
            return
        }
        val seq = urgentSeq.incrementAndGet()
        mutable.update { it.copy(urgentCallBusy = false, urgentCallError = null) }
        try {
            val status = client.urgentCallRing(manager = requestManager)
            if (seq != urgentSeq.get()) return
            mutable.update { it.copy(urgentCallRing = status, urgentCallError = null) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != urgentSeq.get()) return
            // Matches Web UrgentCallRingSettings.tsx: stay hidden if the manager has no urgent calls.
            mutable.update { it.copy(urgentCallRing = null, urgentCallError = null) }
        }
    }

    suspend fun toggleUrgentCallRing(ringComputers: Boolean, requestManager: String?) {
        val client = api ?: return
        val current = mutable.value.urgentCallRing ?: return
        if (!current.canWrite || mutable.value.urgentCallBusy || current.ringComputers == ringComputers) return
        val seq = urgentSeq.incrementAndGet()
        mutable.update {
            it.copy(
                urgentCallRing = current.copy(ringComputers = ringComputers),
                urgentCallBusy = true,
                urgentCallError = null,
            )
        }
        try {
            val updated = client.setUrgentCallRingComputers(current, ringComputers, manager = requestManager)
            if (seq != urgentSeq.get()) return
            mutable.update {
                it.copy(
                    urgentCallRing = updated,
                    urgentCallBusy = false,
                    urgentCallError = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != urgentSeq.get()) return
            mutable.update {
                it.copy(
                    urgentCallRing = current,
                    urgentCallBusy = false,
                    urgentCallError = SettingsUiText.Res(R.string.settings_push_grading_urgent_save_failed),
                )
            }
        }
    }

    suspend fun loadHeldPushes() {
        val client = api ?: run {
            mutable.update {
                it.copy(heldPushes = HeldPushesUiState(unsupported = true))
            }
            return
        }
        val seq = heldSeq.incrementAndGet()
        mutable.update {
            it.copy(heldPushes = it.heldPushes.copy(loading = true, failed = false, unsupported = false))
        }
        try {
            val response = client.heldPushes()
            if (seq != heldSeq.get()) return
            if (response == null) {
                mutable.update {
                    it.copy(
                        heldPushes = HeldPushesUiState(
                            groups = HeldPushGroups(),
                            loading = false,
                            failed = false,
                            unsupported = true,
                        ),
                    )
                }
                return
            }
            val groups = heldPushGroups(response.intercepts, clock)
            mutable.update {
                it.copy(
                    heldPushes = HeldPushesUiState(
                        groups = groups,
                        loading = false,
                        failed = false,
                        unsupported = false,
                        knownTodoIds = client.knownTodoIds(),
                    ),
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            if (seq != heldSeq.get()) return
            mutable.update {
                it.copy(heldPushes = it.heldPushes.copy(loading = false, failed = true))
            }
        }
    }

    fun cancelHeldPushes() {
        val _ = heldSeq.incrementAndGet()
        mutable.update { it.copy(heldPushes = it.heldPushes.copy(loading = false)) }
    }

    companion object {
        const val DEFAULT_ATTENTION_MINUTES = 60
        val ATTENTION_DURATION_PRESETS = listOf(30, 60, 120, 240, 480)
    }
}

@Immutable
data class TodosV2AttentionPrefsUiState(
    val prefs: ResolvedTodosV2AttentionPrefs = TodosV2AttentionPrefsPolicy.DEFAULT,
    val loaded: Boolean = false,
    val loading: Boolean = false,
    val loadError: SettingsUiText? = null,
    val saving: Boolean = false,
    val saved: Boolean = false,
    val error: SettingsUiText? = null,
    val quietValidationError: Boolean = false,
)

/**
 * Manages task attention & display preferences (`TodosV2AttentionPrefs.tsx`) scoped to one assistant:
 * - Local UI map/cache is keyed by [shownManagerId] (`assistant.id` / `choice.shown`).
 * - `X-Persona-Manager` HTTP header uses [requestManager] (`choice.manager`: null for default manager).
 */
internal class TodosV2AttentionPrefsController(
    val shownManagerId: String,
    private val requestManager: String?,
    private val assistantApi: LabsAssistantApi?,
    private val pushGradingApi: PushGradingApi? = null,
    private val onConfigSaved: (AssistantConfig) -> Unit = {},
    initialConfig: AssistantConfig? = null,
) {
    private val mutable = MutableStateFlow(
        TodosV2AttentionPrefsUiState(
            prefs = TodosV2AttentionPrefsPolicy.resolve(initialConfig),
            loaded = initialConfig != null,
            loading = initialConfig == null && assistantApi != null,
        ),
    )
    val state: StateFlow<TodosV2AttentionPrefsUiState> = mutable.asStateFlow()

    private val loadSeq = AtomicLong(0L)
    private val configVersion = AtomicLong(0L)
    private var latestConfig: AssistantConfig? = initialConfig
    private var workspaceDigestMinutes: Int? = null

    fun syncConfig(config: AssistantConfig?) {
        if (config == null) return
        val _ = configVersion.incrementAndGet()
        latestConfig = config
        mutable.update {
            it.copy(
                prefs = TodosV2AttentionPrefsPolicy.resolve(config, workspaceDigestMinutes),
                loaded = true,
                loadError = null,
            )
        }
    }

    suspend fun load(configHint: AssistantConfig? = null) {
        val seq = loadSeq.incrementAndGet()
        val startVersion = configVersion.get()
        mutable.update { it.copy(loading = true, loadError = null, error = null) }
        try {
            val loadedConfig = if (configHint != null) {
                configHint
            } else {
                val api = assistantApi
                if (api == null) {
                    if (latestConfig == null) {
                        if (seq == loadSeq.get()) {
                            mutable.update {
                                it.copy(
                                    loading = false,
                                    loaded = false,
                                    loadError = SettingsUiText.Res(R.string.settings_push_grading_task_prefs_load_failed),
                                )
                            }
                        }
                        return
                    }
                    latestConfig
                } else {
                    try {
                        api.config()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        if (seq != loadSeq.get()) return
                        val message = error.message?.takeIf(String::isNotBlank)?.let(SettingsUiText::Raw)
                            ?: SettingsUiText.Res(R.string.settings_push_grading_task_prefs_load_failed)
                        mutable.update {
                            if (latestConfig == null) {
                                it.copy(loading = false, loaded = false, loadError = message)
                            } else {
                                it.copy(loading = false, error = message)
                            }
                        }
                        return
                    }
                }
            }
            val workspace = try {
                pushGradingApi?.workspaceAttentionPrefs(manager = requestManager)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
            if (seq != loadSeq.get()) return
            val effectiveConfig = if (configVersion.get() != startVersion && latestConfig != null) {
                latestConfig
            } else {
                latestConfig = loadedConfig
                loadedConfig
            }
            workspaceDigestMinutes = workspace?.digestWindowMinutes
                ?.takeIf { it in TodosV2AttentionPrefsPolicy.DIGEST_WINDOW_OPTIONS }
            mutable.update {
                it.copy(
                    prefs = TodosV2AttentionPrefsPolicy.resolve(effectiveConfig, workspaceDigestMinutes),
                    loaded = effectiveConfig != null,
                    loading = false,
                    loadError = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (seq != loadSeq.get()) return
            val message = error.message?.takeIf(String::isNotBlank)?.let(SettingsUiText::Raw)
                ?: SettingsUiText.Res(R.string.settings_push_grading_task_prefs_load_failed)
            mutable.update {
                if (latestConfig == null) {
                    it.copy(loading = false, loaded = false, loadError = message)
                } else {
                    it.copy(loading = false, error = message)
                }
            }
        }
    }

    suspend fun saveAutoSeen(value: String) {
        if (value !in TodosV2AttentionPrefsPolicy.AUTO_SEEN_OPTIONS || value == mutable.value.prefs.autoSeen) return
        commitAssistantPatch(AssistantConfigUpdate(todosV2AutoSeen = value)) { it.copy(autoSeen = value) }
    }

    suspend fun savePendingReviewSla(hours: Int) {
        if (hours !in TodosV2AttentionPrefsPolicy.PENDING_REVIEW_SLA_OPTIONS ||
            hours == mutable.value.prefs.pendingReviewSlaHours
        ) return
        commitAssistantPatch(AssistantConfigUpdate(todosV2PendingReviewSlaHours = hours)) {
            it.copy(pendingReviewSlaHours = hours)
        }
    }

    suspend fun saveCanWaitSla(hours: Int) {
        if (hours !in TodosV2AttentionPrefsPolicy.CAN_WAIT_SLA_OPTIONS ||
            hours == mutable.value.prefs.canWaitSlaHours
        ) return
        commitAssistantPatch(AssistantConfigUpdate(todosV2CanWaitSlaHours = hours)) {
            it.copy(canWaitSlaHours = hours)
        }
    }

    suspend fun saveFoldChildren(fold: Boolean) {
        if (fold == mutable.value.prefs.foldChildren) return
        commitAssistantPatch(AssistantConfigUpdate(todosV2FoldChildren = fold)) {
            it.copy(foldChildren = fold)
        }
    }

    suspend fun saveQuietHours(start: String, end: String) {
        val cleanStart = start.trim()
        val cleanEnd = end.trim()
        if (cleanStart.isEmpty() && cleanEnd.isEmpty()) {
            mutable.update { it.copy(quietValidationError = false) }
            if (mutable.value.prefs.quietHours.isNotEmpty()) {
                commitAssistantPatch(AssistantConfigUpdate(todosV2QuietHours = "")) { it.copy(quietHours = "") }
            }
            return
        }
        val candidate = "$cleanStart-$cleanEnd"
        if (!TodosV2AttentionPrefsPolicy.isValidQuietHours(candidate)) {
            mutable.update { it.copy(quietValidationError = true, saved = false) }
            return
        }
        mutable.update { it.copy(quietValidationError = false) }
        if (candidate != mutable.value.prefs.quietHours) {
            commitAssistantPatch(AssistantConfigUpdate(todosV2QuietHours = candidate)) {
                it.copy(quietHours = candidate)
            }
        }
    }

    suspend fun clearQuietHours() {
        mutable.update { it.copy(quietValidationError = false) }
        if (mutable.value.prefs.quietHours.isEmpty()) return
        commitAssistantPatch(AssistantConfigUpdate(todosV2QuietHours = "")) { it.copy(quietHours = "") }
    }

    suspend fun saveDigestWindow(minutes: Int) {
        if (!mutable.value.loaded) return
        if (minutes !in TodosV2AttentionPrefsPolicy.DIGEST_WINDOW_OPTIONS ||
            minutes == mutable.value.prefs.digestWindowMinutes
        ) return
        if (mutable.value.saving) return
        mutable.update { it.copy(saving = true, saved = false, error = null) }
        try {
            val workspaceSaved = pushGradingApi?.saveWorkspaceDigestWindow(minutes, manager = requestManager)
            if (workspaceSaved != null) {
                val confirmed = workspaceSaved.digestWindowMinutes
                    ?.takeIf { it in TodosV2AttentionPrefsPolicy.DIGEST_WINDOW_OPTIONS } ?: minutes
                workspaceDigestMinutes = confirmed
                mutable.update {
                    it.copy(
                        prefs = it.prefs.copy(digestWindowMinutes = confirmed),
                        saving = false,
                        saved = true,
                        error = null,
                    )
                }
                return
            }
            val api = assistantApi ?: throw UnsupportedOperationException("assistant")
            val updated = api.updateConfig(AssistantConfigUpdate(todosV2DigestWindowMinutes = minutes))
            val _ = configVersion.incrementAndGet()
            latestConfig = updated
            workspaceDigestMinutes = null
            onConfigSaved(updated)
            mutable.update {
                it.copy(
                    prefs = TodosV2AttentionPrefsPolicy.resolve(updated),
                    saving = false,
                    saved = true,
                    error = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update {
                it.copy(
                    saving = false,
                    saved = false,
                    error = error.message?.takeIf(String::isNotBlank)?.let(SettingsUiText::Raw)
                        ?: SettingsUiText.Res(R.string.settings_push_grading_task_prefs_save_failed),
                )
            }
        }
    }

    fun clearQuietValidationError() {
        if (mutable.value.quietValidationError) {
            mutable.update { it.copy(quietValidationError = false) }
        }
    }

    private suspend fun commitAssistantPatch(
        update: AssistantConfigUpdate,
        optimistic: (ResolvedTodosV2AttentionPrefs) -> ResolvedTodosV2AttentionPrefs,
    ) {
        val api = assistantApi ?: return
        if (!mutable.value.loaded || mutable.value.saving) return
        mutable.update { it.copy(saving = true, saved = false, error = null) }
        try {
            val updated = api.updateConfig(update)
            val _ = configVersion.incrementAndGet()
            latestConfig = updated
            onConfigSaved(updated)
            val resolved = TodosV2AttentionPrefsPolicy.resolve(updated, workspaceDigestMinutes)
            mutable.update {
                it.copy(
                    prefs = optimistic(resolved),
                    saving = false,
                    saved = true,
                    error = null,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update {
                it.copy(
                    saving = false,
                    saved = false,
                    error = error.message?.takeIf(String::isNotBlank)?.let(SettingsUiText::Raw)
                        ?: SettingsUiText.Res(R.string.settings_push_grading_task_prefs_save_failed),
                )
            }
        }
    }
}
