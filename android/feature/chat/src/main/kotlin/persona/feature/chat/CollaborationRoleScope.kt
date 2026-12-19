package persona.feature.chat

import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot

/** A chat can use this Assistant's roles only after its owner and the pinned request agree. */
fun AssistantSnapshot.collaborationRolesForChat(
    chat: SessionKey,
    sessionManager: String?,
    machineManager: String?,
    requestManager: String?,
): Boolean {
    if (!collaborationRolesEnabled || requestManager != managerId) return false
    val sessionOwner = sessionManager?.takeIf(String::isNotBlank)
    val machineOwner = machineManager?.takeIf(String::isNotBlank)
    if (sessionOwner != null && machineOwner != null && sessionOwner != machineOwner) return false
    val owner = sessionOwner ?: machineOwner
    return if (owner == null) chat == mainSession || conversations.any { it.key == chat }
    else owner == managerId
}
