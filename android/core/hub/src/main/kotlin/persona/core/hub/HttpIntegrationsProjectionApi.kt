package persona.core.hub

import persona.core.contracts.api.IntegrationsProjectionApi
import persona.core.contracts.api.verifyAndNormalizeIntegrationCatalog
import persona.core.contracts.api.verifyAndNormalizeIntegrationDetail
import persona.core.contracts.generated.IntegrationCatalog
import persona.core.contracts.generated.IntegrationDetail
import persona.core.contracts.generated.IntegrationKind
import persona.core.contracts.generated.TaskManagerID

/**
 * Scoped HTTP reader for `GET /api/v1/assistant/integrations` and
 * `GET /api/v1/assistant/integrations/{kind}/{id}`. Targets the explicit [manager]
 * via `X-Persona-Manager` and `?manager=` and rejects foreign-manager payloads.
 */
class HttpIntegrationsProjectionApi(connection: OkHttpHubConnection) : IntegrationsProjectionApi {
    private val http = ManagerTaskHttp(connection)

    override suspend fun catalog(manager: TaskManagerID): IntegrationCatalog {
        val raw = http.request(
            manager = manager,
            path = Path,
        ) { it.decodeTaskBody<IntegrationCatalog>() }
        return verifyAndNormalizeIntegrationCatalog(raw, manager.raw)
    }

    override suspend fun detail(
        manager: TaskManagerID,
        kind: IntegrationKind,
        id: String,
    ): IntegrationDetail {
        require(kind.raw.isNotBlank() && id.isNotBlank()) { "Integration kind and id are required" }
        val raw = http.request(
            manager = manager,
            path = Path + listOf(kind.raw, id),
        ) { it.decodeTaskBody<IntegrationDetail>() }
        return verifyAndNormalizeIntegrationDetail(raw, manager.raw, kind, id)
    }

    private companion object {
        val Path = listOf("assistant", "integrations")
    }
}
