package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.generated.TaskManagerID

/** One assistant's saved module switches and the module set it is currently running. */
interface AssistantModulesApi {
    suspend fun modules(manager: TaskManagerID): AssistantModuleSettings
    suspend fun setModuleEnabled(manager: TaskManagerID, moduleId: String, enabled: Boolean): AssistantModuleSettings
}

@Serializable
data class AssistantModuleSettings(
    val enabled: Set<String> = emptySet(),
    val disabled: Set<String> = emptySet(),
    @SerialName("opt_in") val optIn: Set<String> = emptySet(),
    val loaded: Set<String> = emptySet(),
    @SerialName("restart_required") val restartRequired: Boolean = false,
) {
    fun isOn(moduleId: String): Boolean = moduleId !in disabled && (moduleId in enabled || moduleId in loaded)
}
