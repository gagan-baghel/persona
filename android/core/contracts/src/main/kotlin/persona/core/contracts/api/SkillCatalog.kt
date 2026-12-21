package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** One selectable skill entry returned by the hub's skill catalog (`assistantskills.Entry`). */
@Serializable
data class SkillCatalogEntry(
    val id: String,
    val name: String,
    val description: String? = null,
    val source: String = "",
)

/** Execution-environment skill catalog (`assistantskills.Catalog`). */
@Serializable
data class SkillCatalogResponse(
    @SerialName("catalog_version") val catalogVersion: Int = 0,
    val skills: List<SkillCatalogEntry> = emptyList(),
    val complete: Boolean = false,
) {
    val isSupportedVersion: Boolean get() = catalogVersion == SUPPORTED_VERSION

    companion object {
        const val SUPPORTED_VERSION = 1
    }
}

/**
 * Hub skill-catalog queries for the chat composer's `/` and `@` pickers.
 *
 * Returns `null` when an older hub does not expose the endpoint (HTTP 404/405/501) so callers degrade
 * silently without disrupting built-in `/` commands or `@` mentions.
 */
interface SkillCatalogApi {
    /** Agent session catalog: `GET /api/v1/sessions/{machineId}/{sessionId}/skills`. */
    suspend fun sessionSkills(machineId: String, sessionId: String): SkillCatalogResponse? = null

    /** Assistant catalog: `GET /api/v1/assistant/skills?machine_id=...&session_id=...&launcher=...` with `X-Persona-Manager`. */
    suspend fun assistantSkills(
        machineId: String,
        sessionId: String? = null,
        launcher: String? = null,
        manager: String? = null,
    ): SkillCatalogResponse? = null
}
