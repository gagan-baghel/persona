package persona.feature.chat

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ConnectionState

/**
 * Process-local last-known `interject_background` preference scoped per [AssistantManagement] instance
 * and manager so opening a busy chat avoids flashing an outdated state before `GET /api/v1/assistant`
 * completes, while never leaking across pairings or test fixtures.
 * `null` means the hub omitted `interject_background` (older hub).
 */
internal object FollowUpPreferenceCache {
    private val byApi = java.util.WeakHashMap<AssistantManagement, HashMap<String, Boolean?>>()

    @Synchronized fun get(api: AssistantManagement, managerKey: String): Pair<Boolean, Boolean?> {
        val map = byApi[api] ?: return false to null
        return (managerKey in map) to map[managerKey]
    }

    @Synchronized fun put(api: AssistantManagement, managerKey: String, value: Boolean?) {
        byApi.getOrPut(api) { HashMap() }[managerKey] = value
    }

    @Synchronized fun clear() {
        byApi.clear()
    }
}

/**
 * Owns reading the unified `interject_background` preference from `GET /api/v1/assistant`
 * for both Assistant and coding Agent chats (#32511).
 */
@Stable
internal class FollowUpModeState(
    private val managerKey: String,
    private val api: AssistantManagement?,
    initialAvailable: Boolean,
    initialSteer: Boolean,
) {
    var available by mutableStateOf(initialAvailable)
        private set
    var steer by mutableStateOf(initialSteer)
        private set
    private var expectedManager: String? = managerKey.takeIf(String::isNotBlank)

    fun applyConfig(manager: String?, interjectBackground: Boolean?) {
        if (manager != null && expectedManager != null && manager != expectedManager) return
        if (manager != null && expectedManager == null) expectedManager = manager
        if (interjectBackground == null) {
            available = false
            steer = false
            api?.let { FollowUpPreferenceCache.put(it, managerKey, null) }
        } else {
            available = true
            steer = interjectBackground
            api?.let { FollowUpPreferenceCache.put(it, managerKey, interjectBackground) }
        }
    }
}

@Composable
internal fun rememberFollowUpModeState(
    assistantManagement: AssistantManagement?,
    connection: ConnectionState?,
    managerId: String?,
): FollowUpModeState {
    val managerKey = managerId.orEmpty()
    val state = remember(assistantManagement, managerKey) {
        val (known, cached) = if (assistantManagement != null) {
            FollowUpPreferenceCache.get(assistantManagement, managerKey)
        } else false to null
        FollowUpModeState(
            managerKey = managerKey,
            api = assistantManagement,
            initialAvailable = known && cached != null,
            initialSteer = cached == true,
        )
    }
    LaunchedEffect(assistantManagement, connection, managerKey) {
        if (assistantManagement == null) return@LaunchedEffect
        if (connection != null && connection != ConnectionState.Online) return@LaunchedEffect
        try {
            val config = assistantManagement.config()
            state.applyConfig(config.manager, config.interjectBackground)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Unread: keep last known preference, or stay unavailable until confirmed by the hub.
        }
    }
    return state
}
