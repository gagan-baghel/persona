package persona.core.hub

import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionMarketSettings
import persona.core.contracts.api.HubBackupEntriesResponse
import persona.core.contracts.api.HubBackupScopeResponse
import persona.core.contracts.api.HubOpsApi
import persona.core.contracts.api.HubUpdateBackup
import persona.core.contracts.api.HubUpdateStatus

/**
 * Hub HTTP client for:
 * - Development backups & read-only backup explorer (`/api/v1/hub/update/backups*`, `/api/v1/hub/update/backup-scope`, `/api/v1/hub/update/settings`)
 * - Per-assistant extension download mirrors (`/api/v1/extensions/-/market-settings`)
 *
 * Enforces [isCurrent] scope checks before/after HTTP calls and decoding, and serializes per-manager
 * extension market mirror writes so subsequent reads always observe settled writes.
 */
class HttpHubOpsRepository private constructor(
    private val execute: suspend (path: String, method: String, body: RequestBody?, headers: Map<String, String>) -> Response,
    private val isCurrent: () -> Boolean,
    private val dispatcher: CoroutineDispatcher,
    private val managerWriteLocks: ConcurrentHashMap<String, Mutex>,
) : HubOpsApi {

    constructor(
        connection: OkHttpHubConnection,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
    ) : this(
        execute = { path, method, body, headers ->
            connection.request(path, method, body, headers)
        },
        isCurrent = isCurrent,
        dispatcher = dispatcher,
        managerWriteLocks = ConcurrentHashMap(),
    )

    constructor(
        baseUrl: String,
        token: String,
        client: OkHttpClient,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
    ) : this(
        execute = fixedExecutor(baseUrl, token, client),
        isCurrent = isCurrent,
        dispatcher = dispatcher,
        managerWriteLocks = ConcurrentHashMap(),
    )

    override suspend fun listBackups(): List<HubUpdateBackup> {
        val obj = readObject(call("$UpdateBase/backups", "GET"))
        val raw = obj["backups"]
        if (raw == null || raw is JsonNull) return emptyList()
        return decode { JsonCodec.decodeFromJsonElement(ListSerializer(HubUpdateBackup.serializer()), raw) }
    }

    override suspend fun backupScope(path: String?): HubBackupScopeResponse {
        val query = path?.takeIf { it.isNotEmpty() }?.let { "?path=${encodeQuery(it)}" }.orEmpty()
        return read(call("$UpdateBase/backup-scope$query", "GET"), HubBackupScopeResponse.serializer())
    }

    override suspend fun backupEntries(id: String, path: String?): HubBackupEntriesResponse {
        val query = path?.takeIf { it.isNotEmpty() }?.let { "?path=${encodeQuery(it)}" }.orEmpty()
        return read(
            call("$UpdateBase/backups/${encodeSegment(id)}/entries$query", "GET"),
            HubBackupEntriesResponse.serializer(),
        )
    }

    override suspend fun applyBackup(id: String): HubUpdateStatus =
        read(
            call("$UpdateBase/backups/${encodeSegment(id)}/apply", "POST", JsonObject(emptyMap())),
            HubUpdateStatus.serializer(),
        )

    override suspend fun saveBackupSettings(directory: String?, retain: Int?): HubUpdateStatus =
        read(
            call(
                "$UpdateBase/settings",
                "PUT",
                buildJsonObject {
                    if (directory != null) put("development_backup_directory", directory)
                    if (retain != null) put("development_backup_retain", retain)
                },
            ),
            HubUpdateStatus.serializer(),
        )

    override suspend fun getExtensionMarketSettings(manager: String): ExtensionMarketSettings {
        val lock = managerWriteLocks.computeIfAbsent(manager) { Mutex() }
        // Wait for any in-flight write for this manager to settle before reading, matching Web's writes map.
        lock.withLock { checkScope() }
        val body = call(
            path = marketSettingsPath(manager),
            method = "GET",
            headers = managerHeaders(manager),
        )
        return parseStrictMarketSettings(body)
    }

    override suspend fun setExtensionMarketSettings(
        manager: String,
        settings: ExtensionMarketSettings,
    ): ExtensionMarketSettings {
        val lock = managerWriteLocks.computeIfAbsent(manager) { Mutex() }
        return lock.withLock {
            val payload = buildJsonObject {
                put("registry_mirror", settings.registryMirror)
                put("catalog_mirror", settings.catalogMirror)
            }
            val body = call(
                path = marketSettingsPath(manager),
                method = "PUT",
                body = payload,
                headers = managerHeaders(manager),
            )
            parseStrictMarketSettings(body)
        }
    }

    /**
     * Strictly validates that the response is a JSON object with string `registry_mirror` and
     * `catalog_mirror` fields so malformed reads never silently appear empty and overwrite unknown values.
     */
    private fun parseStrictMarketSettings(body: String): ExtensionMarketSettings {
        checkScope()
        val obj = readObject(body)
        val reg = obj["registry_mirror"] as? JsonPrimitive
        val cat = obj["catalog_mirror"] as? JsonPrimitive
        if (reg == null || !reg.isString || cat == null || !cat.isString) {
            throw HubFailure(HubError.Protocol, retryable = false)
        }
        return ExtensionMarketSettings(
            registryMirror = reg.content,
            catalogMirror = cat.content,
        )
    }

    private fun readObject(body: String): JsonObject = read(body, JsonObject.serializer())

    private fun <T> read(body: String, serializer: KSerializer<T>): T = decode {
        JsonCodec.decodeFromString(serializer, body)
    }

    private inline fun <T> decode(block: () -> T): T {
        checkScope()
        return try {
            val result = block()
            checkScope()
            result
        } catch (error: SerializationException) {
            throw HubFailure(HubError.Protocol, cause = error)
        } catch (error: IllegalArgumentException) {
            throw HubFailure(HubError.Protocol, cause = error)
        }
    }

    private suspend fun call(
        path: String,
        method: String,
        body: JsonObject? = null,
        headers: Map<String, String> = emptyMap(),
    ): String {
        checkScope()
        return withContext(dispatcher) {
            checkScope()
            val requestBody = body?.toString()?.toRequestBody(JsonMediaType)
            execute(path, method, requestBody, headers).use { response ->
                checkScope()
                if (!response.isSuccessful) throw HubFailure.from(response)
                response.body?.string().orEmpty()
            }
        }
    }

    private fun checkScope() {
        if (!isCurrent()) {
            throw CancellationException("HubOps scope retired")
        }
    }

    private fun marketSettingsPath(manager: String): String =
        "$MarketSettingsBase?manager=${encodeQuery(manager)}"

    private fun managerHeaders(manager: String): Map<String, String> =
        if (manager.isEmpty()) emptyMap() else mapOf("X-Persona-Manager" to manager)

    private fun encodeQuery(value: String): String =
        URLEncoder.encode(value, StandardCharsets.UTF_8.name()).replace("+", "%20")

    private fun encodeSegment(value: String): String =
        URLEncoder.encode(value, StandardCharsets.UTF_8.name()).replace("+", "%20")

    private companion object {
        const val UpdateBase = "/api/v1/hub/update"
        const val MarketSettingsBase = "/api/v1/extensions/-/market-settings"
        val JsonMediaType = "application/json; charset=utf-8".toMediaType()

        fun fixedExecutor(
            baseUrl: String,
            token: String,
            client: OkHttpClient,
        ): suspend (String, String, RequestBody?, Map<String, String>) -> Response = { path, method, body, headers ->
            val root = baseUrl.trimEnd('/').toHttpUrl()
            val target = root.resolve(path)
                ?: throw HubFailure(HubError.Protocol, retryable = false)
            val builder = Request.Builder()
                .url(target)
                .header("Authorization", "Bearer $token")
            for ((key, value) in headers) builder.header(key, value)
            builder.method(method, body)
            client.newCall(builder.build()).execute()
        }
    }
}
