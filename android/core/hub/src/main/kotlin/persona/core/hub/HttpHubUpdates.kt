package persona.core.hub

import persona.core.contracts.JsonCodec
import persona.core.contracts.api.HubChangelog
import persona.core.contracts.api.HubChangelogPreference
import persona.core.contracts.api.HubUpdateActionUnsupportedException
import persona.core.contracts.api.HubUpdateConflictException
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.HubUpdatesUnsupported
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import kotlinx.coroutines.delay
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response

/** Settings › Hub version over the pairing's connection (docs/operations/hub-update.md "In the app", `/api/v1/hub/update*`). */
class HttpHubUpdates internal constructor(
    private val request: suspend (path: String, method: String, body: RequestBody?) -> Response,
) : HubUpdates {
    constructor(connection: OkHttpHubConnection) : this({ path, method, body -> connection.request(path, method, body) })

    override suspend fun status(): HubUpdateStatus = try { read(call(Base, "GET"), HubUpdateStatus.serializer()) }
    catch (failure: HubFailure) {
        // A hub from before updates in the app has no such route: its mux answers 404.
        if (failure.status == 404) throw HubUpdatesUnsupported()
        throw failure
    }

    // OkHttp sends no POST without a body: an empty object.
    override suspend fun check() = check(preview = false)

    override suspend fun check(preview: Boolean): HubUpdateStatus {
        val body = buildJsonObject { if (preview) put("preview", true) }
        val response = read(call("$Base/check?async=1", "POST", body), JsonObject.serializer())
        // Older Hubs ignore the opt-in and send the final status in this response.
        val id = checkId(response) ?: return checkStatus(response)
        if (!CheckId.matches(id)) throw HubFailure(HubError.Protocol)
        return withTimeoutOrNull(CheckWaitMillis) { awaitCheck(id) } ?: throw HubFailure(HubError.Timeout)
    }

    private suspend fun awaitCheck(id: String): HubUpdateStatus {
        while (true) {
            delay(CheckPollMillis)
            val response = read(call("$Base/check/${encodeQuery(id)}", "GET"), JsonObject.serializer())
            val pending = checkId(response) ?: return checkStatus(response)
            if (pending != id) throw HubFailure(HubError.Protocol)
        }
    }

    private fun checkId(response: JsonObject): String? = decode { response["check_id"]?.jsonPrimitive?.contentOrNull }

    private fun checkStatus(response: JsonObject): HubUpdateStatus =
        decode { JsonCodec.decodeFromJsonElement(HubUpdateStatus.serializer(), response) }

    override suspend fun start(now: Boolean): HubUpdateStatus = start(now, confirmClientCompat = null)

    override suspend fun start(now: Boolean, confirmClientCompat: String?): HubUpdateStatus = try {
        read(
            call(
                Base,
                "POST",
                buildJsonObject {
                    if (now) put("now", true)
                    confirmClientCompat?.takeIf { it.isNotBlank() }?.let { put("confirm_client_compat", it) }
                },
            ),
            HubUpdateStatus.serializer(),
        )
    } catch (failure: HubFailure) {
        if (failure.status == 409) {
            decodeConflictStatus(failure.body)?.let { throw HubUpdateConflictException(it) }
        }
        throw failure
    }

    private fun decodeConflictStatus(raw: String?): HubUpdateStatus? {
        if (raw.isNullOrBlank()) return null
        val obj = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return null
        if ("upgrade" !in obj && "confirm_client_compat" !in obj && "can_update" !in obj) return null
        return runCatching { JsonCodec.decodeFromJsonElement(HubUpdateStatus.serializer(), obj) }.getOrNull()
    }

    override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) =
        settings(auto, noticeSeen, hideUpdateNotice = null, source = null)

    override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?, hideUpdateNotice: Boolean?) =
        settings(auto, noticeSeen, hideUpdateNotice, source = null)

    override suspend fun settings(
        auto: Boolean?,
        noticeSeen: Boolean?,
        hideUpdateNotice: Boolean?,
        source: String?,
    ): HubUpdateStatus = try {
        read(
            call(
                "$Base/settings",
                "PUT",
                buildJsonObject {
                    auto?.let { put("auto", it) }
                    noticeSeen?.let { put("auto_notice_seen", it) }
                    hideUpdateNotice?.let { put("hide_update_notice", it) }
                    source?.let { put("source", it) }
                },
            ),
            HubUpdateStatus.serializer(),
        )
    } catch (failure: HubFailure) {
        if (failure.status in UnsupportedStatuses) throw HubUpdateActionUnsupportedException()
        throw failure
    }

    override suspend fun cancel(): HubUpdateStatus = try {
        read(call("$Base/cancel", "POST", JsonObject(emptyMap())), HubUpdateStatus.serializer())
    } catch (failure: HubFailure) {
        if (failure.status in UnsupportedStatuses) throw HubUpdateActionUnsupportedException()
        throw failure
    }

    override suspend fun history(): List<HubUpdateRecord> {
        val list = read(call("$Base/history", "GET"), JsonObject.serializer())["history"]
        return if (list == null || list is JsonNull) emptyList() else decode { JsonCodec.decodeFromJsonElement(ListSerializer(HubUpdateRecord.serializer()), list) }
    }

    override suspend fun changelog(since: String?, lang: String?): HubChangelog? = try {
        val params = buildList {
            since?.trim()?.takeIf { it.isNotEmpty() }?.let { add("since=${encodeQuery(it)}") }
            lang?.trim()?.takeIf { it.isNotEmpty() }?.let { add("lang=${encodeQuery(it)}") }
        }
        val path = if (params.isEmpty()) ChangelogBase else "$ChangelogBase?${params.joinToString("&")}"
        read(call(path, "GET"), HubChangelog.serializer())
    } catch (failure: HubFailure) {
        if (failure.status in UnsupportedStatuses) null else throw failure
    }

    override suspend fun changelogSettings(): HubChangelogPreference? = try {
        read(call("$ChangelogBase/settings", "GET"), HubChangelogPreference.serializer())
    } catch (failure: HubFailure) {
        if (failure.status in UnsupportedStatuses) null else throw failure
    }

    override suspend fun setChangelogAutoPopup(enabled: Boolean): HubChangelogPreference = try {
        read(
            call(
                "$ChangelogBase/settings",
                "PUT",
                buildJsonObject { put("auto_popup_enabled", enabled) },
            ),
            HubChangelogPreference.serializer(),
        )
    } catch (failure: HubFailure) {
        if (failure.status in UnsupportedStatuses) throw HubUpdateActionUnsupportedException()
        throw failure
    }

    private fun encodeQuery(value: String): String =
        URLEncoder.encode(value, StandardCharsets.UTF_8.name()).replace("+", "%20")

    private fun <T> read(body: String, serializer: KSerializer<T>): T = decode { JsonCodec.decodeFromString(serializer, body) }

    /** Decoding errors are the hub's protocol, not the network's. */
    private inline fun <T> decode(block: () -> T): T = try { block() }
    catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
    catch (error: IllegalArgumentException) { throw HubFailure(HubError.Protocol, cause = error) }

    // The pairing's connection throws a HubFailure for a status that is not 2xx; a bare request returns it.
    private suspend fun call(path: String, method: String, body: JsonObject? = null): String =
        request(path, method, body?.toString()?.toRequestBody(Json)).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string().orEmpty()
        }

    private companion object {
        const val Base = "/api/v1/hub/update"
        val CheckId = Regex("[0-9a-f]{32}")
        const val CheckPollMillis = 2_000L
        const val CheckWaitMillis = 13 * 60_000L
        const val ChangelogBase = "/api/v1/hub/changelog"
        val Json = "application/json; charset=utf-8".toMediaType()
        val UnsupportedStatuses = setOf(404, 405, 501)
    }
}
