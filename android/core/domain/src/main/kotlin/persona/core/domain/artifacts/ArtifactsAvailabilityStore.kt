package persona.core.domain.artifacts

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.Hello
import persona.core.contracts.api.ArtifactsApi
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection

/**
 * Snapshot of whether Web Publishing (`GET /api/v1/artifacts/config`) is configured on the paired Hub.
 */
data class ArtifactsAvailabilityState(
    val loaded: Boolean = false,
    val enabled: Boolean = false,
    val publicOrigin: String = "",
    val config: ArtifactConfig? = null,
)

/**
 * Lightweight Hub availability probe mirroring `web/src/lib/artifacts-availability.ts`.
 *
 * Probes `GET /api/v1/artifacts/config` whenever the Hub connects or sends a fresh `hello`,
 * and degrades cleanly (`enabled = false`) on older Hubs returning `404`/`405` or when disabled.
 */
class ArtifactsAvailabilityStore(
    private val api: ArtifactsApi?,
    private val connection: HubConnection?,
    private val scope: CoroutineScope,
) {
    private val mutableState = MutableStateFlow(ArtifactsAvailabilityState(loaded = api == null))
    val state: StateFlow<ArtifactsAvailabilityState> = mutableState.asStateFlow()

    init {
        if (api != null) {
            if (connection == null) {
                scope.launch { refresh() }
            } else {
                scope.launch {
                    connection.state
                        .map { it == ConnectionState.Online || it == ConnectionState.Updating }
                        .distinctUntilChanged()
                        .collectLatest { online ->
                            if (online) refresh()
                        }
                }
                scope.launch {
                    connection.events.collect { event ->
                        if (event is Hello) refresh()
                    }
                }
            }
        }
    }

    suspend fun refresh() {
        val client = api ?: run {
            mutableState.value = ArtifactsAvailabilityState(loaded = true, enabled = false)
            return
        }
        try {
            val cfg = client.getConfig()
            val hasOrigin = ArtifactOriginSecurity.normalizeOrigin(cfg.publicOrigin) != null
            val active = cfg.enabled && hasOrigin
            mutableState.value = ArtifactsAvailabilityState(
                loaded = true,
                enabled = active,
                publicOrigin = if (active) cfg.publicOrigin.trim() else "",
                config = cfg,
            )
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Older Hubs (404/405), unapproved devices, or unreachable routes keep the sidebar entry cleanly hidden.
            mutableState.value = ArtifactsAvailabilityState(loaded = true, enabled = false)
        }
    }
}
