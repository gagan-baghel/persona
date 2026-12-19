package persona.spacepro.state

import persona.core.contracts.Machine
import persona.core.contracts.api.ComputerOs
import persona.spacepro.remote.HubScreenPage
import persona.spacepro.remote.ScreenPhase

/** Connection details a Remote Screen window needs, recorded once when the workspace connects (live or demo). */
data class RemoteScreenCredentials(
    val hubUrl: String? = null,
    val bearerToken: String? = null,
    val hubFingerprint: String? = null,
    val systemTrusted: Boolean = false,
    val demoMode: Boolean = false,
) {
    override fun toString(): String =
        "RemoteScreenCredentials(hubUrl=$hubUrl, systemTrusted=$systemTrusted, demoMode=$demoMode, bearerToken=<redacted>)"
}

/**
 * Derives a Remote Screen target from the machine list instead of relying only on the map that
 * [SpatialAppController.openRemoteScreenWindow] fills. A window opened by a cold-start deep link (before the hub
 * reconnect delivers machines) or kept open across a reconnect (which rebuilds the state) recovers its target as soon
 * as the machine appears, and never switches to a different machine.
 */
object RemoteScreenTargets {
    /** An explicitly opened target wins; otherwise the target is hydrated from [SpatialUiState.machines]. */
    fun resolve(state: SpatialUiState, machineId: String): RemoteScreenTarget? {
        state.remoteScreenTargets[machineId]?.let { return it }
        val credentials = state.remoteScreenCredentials ?: return null
        val machine = state.machines.firstOrNull { it.id == machineId } ?: return null
        return RemoteScreenTarget(
            machineId = machine.id,
            machineName = machine.displayName,
            hubUrl = credentials.hubUrl,
            bearerToken = credentials.bearerToken,
            hubFingerprint = credentials.hubFingerprint,
            systemTrusted = credentials.systemTrusted,
            demoMode = credentials.demoMode,
            viewOnly = true,
            os = osOf(machine),
        )
    }

    /** [machine]'s system from what its node reported (the list's `os`, else its system details). */
    fun osOf(machine: Machine): ComputerOs? = ComputerOs.of(machine.os?.takeIf(String::isNotBlank) ?: machine.system?.os)

    /** Target for a window opened without a bound machine id: the active one, then any explicit one. */
    fun resolveUnbound(state: SpatialUiState): RemoteScreenTarget? =
        state.activeRemoteScreenMachineId?.let { resolve(state, it) }
            ?: state.remoteScreenTargets.values.firstOrNull()

    /**
     * Records the page's [phase] on [machineId]'s target. A machine this state cannot resolve (not opened, not listed)
     * gets nothing: a late message from a closed window never conjures a target.
     */
    fun withPhase(state: SpatialUiState, machineId: String, phase: ScreenPhase): SpatialUiState {
        val target = resolve(state, machineId) ?: return state
        if (target.phase == phase && state.remoteScreenTargets[machineId] == target) return state
        return state.copy(remoteScreenTargets = state.remoteScreenTargets + (machineId to target.copy(phase = phase)))
    }

    /**
     * The computer the toolbar's Remote Screen opens: an online one with Screen Sharing on, then any online one (a Linux
     * desktop has no Screen Sharing flag), then the first listed.
     */
    fun defaultMachine(machines: List<Machine>): Machine? =
        machines.firstOrNull { it.online && it.computer?.screenSharing == true }
            ?: machines.firstOrNull { it.online }
            ?: machines.firstOrNull()

    /**
     * The computer an "open Remote Screen" request shows. An explicit [requestedId] names it, and an unknown one never
     * falls back to another computer. Without one: the computer already chosen, then [defaultMachine].
     */
    fun machineForRequest(state: SpatialUiState, requestedId: String?): Machine? =
        if (requestedId != null) {
            state.machines.firstOrNull { it.id == requestedId }
        } else {
            state.activeRemoteScreenMachineId?.let { id -> state.machines.firstOrNull { it.id == id } }
                ?: defaultMachine(state.machines)
        }

    /** A hub without a pinned fingerprint, or reached on an origin the system trusts, needs no SPKI preflight. */
    fun systemTrusted(fingerprint: String?, liveUrl: String?, systemOrigins: Set<String>): Boolean =
        fingerprint == null || (liveUrl?.let(HubScreenPage::originKey)?.let { it in systemOrigins } == true)

    fun credentialsFor(
        hubUrl: String?,
        token: String?,
        fingerprint: String?,
        systemOrigins: Set<String>,
    ): RemoteScreenCredentials = RemoteScreenCredentials(
        hubUrl = hubUrl,
        bearerToken = token,
        hubFingerprint = fingerprint,
        systemTrusted = systemTrusted(fingerprint, hubUrl, systemOrigins),
        demoMode = false,
    )

    val demoCredentials: RemoteScreenCredentials = RemoteScreenCredentials(demoMode = true)
}
