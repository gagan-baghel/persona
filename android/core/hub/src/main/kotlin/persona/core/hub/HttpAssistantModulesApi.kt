package persona.core.hub

import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.api.AssistantModuleSettings
import persona.core.contracts.api.AssistantModulesApi
import persona.core.contracts.generated.TaskManagerID

class HttpAssistantModulesApi(connection: OkHttpHubConnection) : AssistantModulesApi {
    private val http = ManagerTaskHttp(connection)

    override suspend fun modules(manager: TaskManagerID): AssistantModuleSettings =
        http.request(manager, Path) { it.decodeTaskBody<AssistantModuleSettings>() }

    override suspend fun setModuleEnabled(manager: TaskManagerID, moduleId: String, enabled: Boolean): AssistantModuleSettings =
        http.request(manager, Path, "PUT", body = buildJsonObject {
            put("module", moduleId)
            put("state", if (enabled) "enabled" else "disabled")
        }) { it.decodeTaskBody<AssistantModuleSettings>() }

    private companion object {
        val Path = listOf("assistant", "modules")
    }
}
