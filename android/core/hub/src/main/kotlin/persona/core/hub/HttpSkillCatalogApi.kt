package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl
import okhttp3.Response
import persona.core.contracts.GroupKeys
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SkillCatalogApi
import persona.core.contracts.api.SkillCatalogResponse

private const val SKILL_CATALOG_TIMEOUT_SECONDS = 20L

/**
 * Production HTTP transport for chat composer skill catalogs:
 * - Agent sessions: `GET /api/v1/sessions/{machineId}/{sessionId}/skills`
 * - Assistant chats: `GET /api/v1/assistant/skills?machine_id=...&session_id=...&launcher=...` with `X-Persona-Manager`
 *
 * Strips multi-hub group prefixes (`GroupKeys.raw`), validates `catalog_version == 1`, and returns `null` when an
 * older hub does not expose the route (404 / 405 / 501) so built-in `/` commands and `@` mentions continue uninterrupted.
 */
class HttpSkillCatalogApi internal constructor(
    private val execute: suspend (
        path: String,
        headers: Map<String, String>,
        readTimeoutSeconds: Long?,
    ) -> Response,
    private val isCurrent: () -> Boolean = { true },
) : SkillCatalogApi {
    constructor(
        connection: OkHttpHubConnection,
        isCurrent: () -> Boolean = { true },
    ) : this(
        execute = { path, headers, readTimeoutSeconds ->
            connection.request(
                path = path,
                method = "GET",
                body = null,
                headers = headers,
                readTimeoutSeconds = readTimeoutSeconds,
            )
        },
        isCurrent = isCurrent,
    )

    override suspend fun sessionSkills(machineId: String, sessionId: String): SkillCatalogResponse? {
        checkCurrent()
        val rawMachine = GroupKeys.raw(machineId).trim()
        val cleanSession = sessionId.trim()
        if (rawMachine.isEmpty() || cleanSession.isEmpty()) return null
        return fetch(sessionSkillsPath(rawMachine, cleanSession), headers = emptyMap())
    }

    override suspend fun assistantSkills(
        machineId: String,
        sessionId: String?,
        launcher: String?,
        manager: String?,
    ): SkillCatalogResponse? = withContext(RequestManager("")) {
        checkCurrent()
        val rawMachine = GroupKeys.raw(machineId).trim()
        if (rawMachine.isEmpty()) return@withContext null
        val path = assistantSkillsPath(rawMachine, sessionId, launcher)
        val headers = manager?.trim()?.takeIf(String::isNotEmpty)
            ?.let { mapOf(ManagerHeader to it) }
            ?: emptyMap()
        fetch(path, headers = headers)
    }

    private suspend fun fetch(path: String, headers: Map<String, String>): SkillCatalogResponse? {
        val raw = execute(path, headers, SKILL_CATALOG_TIMEOUT_SECONDS).use { response ->
            checkCurrent()
            if (response.code == 404 || response.code == 405 || response.code == 501) return null
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string().orEmpty()
        }
        val catalog = try {
            JsonCodec.decodeFromString(SkillCatalogResponse.serializer(), raw)
        } catch (_: Exception) {
            throw HubFailure(HubError.Protocol, "Invalid skill catalog payload", retryable = false)
        }
        if (!catalog.isSupportedVersion) {
            throw HubFailure(
                HubError.Protocol,
                "Unsupported skill catalog version: ${catalog.catalogVersion}",
                retryable = false,
            )
        }
        return catalog
    }

    private fun checkCurrent() {
        if (!isCurrent()) throw CancellationException("Pairing changed")
    }

    private fun sessionSkillsPath(rawMachine: String, sessionId: String): String {
        val built = HttpUrl.Builder()
            .scheme("https")
            .host("example.com")
            .addPathSegments("api/v1/sessions")
            .addPathSegment(rawMachine)
            .addPathSegment(sessionId)
            .addPathSegment("skills")
            .build()
        return built.encodedPath
    }

    private fun assistantSkillsPath(rawMachine: String, sessionId: String?, launcher: String?): String {
        val built = HttpUrl.Builder()
            .scheme("https")
            .host("example.com")
            .addPathSegments("api/v1/assistant/skills")
            .addQueryParameter("machine_id", rawMachine)
            .apply {
                sessionId?.trim()?.takeIf(String::isNotEmpty)?.let { addQueryParameter("session_id", it) }
                launcher?.trim()?.takeIf(String::isNotEmpty)?.let { addQueryParameter("launcher", it) }
            }
            .build()
        return buildString {
            append(built.encodedPath)
            built.encodedQuery?.let { append('?'); append(it) }
        }
    }
}
