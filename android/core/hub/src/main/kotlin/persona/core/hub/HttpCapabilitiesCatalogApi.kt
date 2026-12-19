package persona.core.hub

import persona.core.contracts.api.CapabilitiesCatalogApi
import persona.core.contracts.api.verifyAndNormalizeCapabilityCatalog
import persona.core.contracts.api.verifyAndNormalizeCapabilityDetail
import persona.core.contracts.generated.CapabilityCatalog
import persona.core.contracts.generated.CapabilityDetail
import persona.core.contracts.generated.TaskManagerID

/**
 * Scoped HTTP reader for `GET /api/v1/assistant/capabilities` and
 * `GET /api/v1/assistant/capabilities/{kind}/{id}`. Always targets the explicit [manager]
 * via `X-Persona-Manager` and `?manager=`, passes `lang`, and rejects foreign-manager payloads.
 */
class HttpCapabilitiesCatalogApi(connection: OkHttpHubConnection) : CapabilitiesCatalogApi {
    private val http = ManagerTaskHttp(connection)

    override suspend fun catalog(manager: TaskManagerID, lang: String): CapabilityCatalog {
        val raw = http.request(
            manager = manager,
            path = Path,
            query = langQuery(lang),
        ) { it.decodeTaskBody<CapabilityCatalog>() }
        return verifyAndNormalizeCapabilityCatalog(raw, manager.raw)
    }

    override suspend fun detail(
        manager: TaskManagerID,
        kind: String,
        id: String,
        lang: String,
    ): CapabilityDetail {
        require(kind.isNotBlank() && id.isNotBlank()) { "Capability kind and id are required" }
        val raw = http.request(
            manager = manager,
            path = Path + listOf(kind, id),
            query = langQuery(lang),
        ) { it.decodeTaskBody<CapabilityDetail>() }
        return verifyAndNormalizeCapabilityDetail(raw, manager.raw, kind, id)
    }

    private companion object {
        val Path = listOf("assistant", "capabilities")

        fun langQuery(lang: String): Map<String, String> =
            lang.trim().takeIf(String::isNotEmpty)?.let { mapOf("lang" to it) } ?: emptyMap()
    }
}
