package persona.feature.assistant.settings

import persona.core.contracts.api.AssistantConfigUpdate

/** Sparse write and optimistic rollback for the command-watch switch, kept out of the governance action class. */
internal suspend fun AssistantSettingsState.setParkWatchAutoApprove(on: Boolean): Boolean {
    val before = state.value.config ?: return false
    val was = before.parkWatchAutoApprove ?: return false
    if (was == on || state.value.busy) return false
    return updateGovernanceConfig(
        optimistic = { it.copy(parkWatchAutoApprove = on) },
        rollback = { it.copy(parkWatchAutoApprove = was) },
        update = AssistantConfigUpdate(parkWatchAutoApprove = on),
        verify = { it.parkWatchAutoApprove == on },
    )
}
