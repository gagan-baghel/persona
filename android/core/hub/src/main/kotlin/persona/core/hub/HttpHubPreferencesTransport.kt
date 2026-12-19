package persona.core.hub

import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.HubPreferenceSet
import persona.core.contracts.api.HubPreferencesTransport
import persona.core.contracts.api.ReadSettings
import persona.core.contracts.api.AgentDisplayApi
import persona.core.contracts.api.AgentsDisplayGrouping
import persona.core.contracts.api.AgentsDisplayRowStyle
import persona.core.contracts.api.AgentsDisplaySettings
import persona.core.contracts.api.AgentsDisplaySort
import kotlinx.coroutines.CancellationException
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody

/**
 * Uses the existing GET/PUT preference contract and POST seen acknowledgement.
 * Requests follow the live connection's selected route and credentials, so HTTP 401 revokes it.
 */
class HttpHubPreferencesTransport(
    private val connection: OkHttpHubConnection,
    private val isCurrent: () -> Boolean = { true },
) : HubPreferencesTransport, AgentDisplayApi {
    private suspend fun request(method: String, segments: List<String>, body: String? = null): String {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val path = HttpUrl.Builder().scheme("https").host("example.com").apply {
            addPathSegment("api"); addPathSegment("v1"); segments.forEach(::addPathSegment)
        }.build().encodedPath
        return connection.request(path, method, body?.toRequestBody("application/json".toMediaType())).use {
            if (!isCurrent()) throw CancellationException("Pairing changed")
            it.body?.string().orEmpty()
        }
    }
    override suspend fun pins() = JsonCodec.decodeFromString<HubPreferenceSet>(request("GET", listOf("pins")))
    override suspend fun mutes() = JsonCodec.decodeFromString<HubPreferenceSet>(request("GET", listOf("mutes")))
    override suspend fun putPins(value: HubPreferenceSet) { request("PUT", listOf("pins"), JsonCodec.encodeToString(value)) }
    override suspend fun putMutes(value: HubPreferenceSet) { request("PUT", listOf("mutes"), JsonCodec.encodeToString(value)) }
    override suspend fun seen(session: SessionKey) {
        request("POST", listOf("sessions", session.machineId, session.sessionId, "seen"), "{}")
    }
    override suspend fun look(session: SessionKey): Boolean {
        val answer = request("POST", listOf("sessions", session.machineId, session.sessionId, "seen"), "{}")
        // `recorded` came with Manual mark as read (#7356); an older hub's answer has none: recorded
        val recorded = runCatching { JsonCodec.parseToJsonElement(answer).jsonObject["recorded"]?.jsonPrimitive?.booleanOrNull }.getOrNull()
        return recorded != false
    }
    override suspend fun markRead(session: SessionKey) {
        request("POST", listOf("sessions", session.machineId, session.sessionId, "seen"), """{"manual":true}""")
    }
    override suspend fun readSettings(): ReadSettings? = try {
        JsonCodec.decodeFromString<ReadSettings>(request("GET", listOf("read-settings")))
    } catch (failure: HubFailure) {
        // A hub from before Manual mark as read (#7356): off, and nothing to turn on.
        if (failure.status == 404) null else throw failure
    }
    override suspend fun putReadSettings(manual: Boolean) =
        JsonCodec.decodeFromString<ReadSettings>(request("PUT", listOf("read-settings"), """{"manual":$manual}"""))
    override suspend fun read() = JsonCodec.decodeFromString<AgentsDisplaySettings>(request("GET", displayPath))
    override suspend fun migrateHidden() = JsonCodec.decodeFromString<AgentsDisplaySettings>(
        request("PUT", displayPath, """{"show_botmux":false,"only_if_unset":true}"""))
    override suspend fun setUseHerdrTabName(enabled: Boolean) = JsonCodec.decodeFromString<AgentsDisplaySettings>(
        request("PUT", displayPath, """{"use_herdr_tab_name":$enabled}"""))
    override suspend fun setGrouping(grouping: AgentsDisplayGrouping) = putDisplayField("grouping", grouping.wire)
    override suspend fun setSort(sort: AgentsDisplaySort) = putDisplayField("sort", sort.wire)
    override suspend fun setSortByActivity(enabled: Boolean) = JsonCodec.decodeFromString<AgentsDisplaySettings>(
        request("PUT", displayPath, """{"sort_by_activity":$enabled}"""))
    override suspend fun setRowStyle(rowStyle: AgentsDisplayRowStyle) = putDisplayField("row_style", rowStyle.wire)
    override suspend fun setHideAgentIntroducedUnread(enabled: Boolean) = JsonCodec.decodeFromString<AgentsDisplaySettings>(
        request("PUT", displayPath, """{"hide_agent_introduced_unread":$enabled}"""))

    private suspend fun putDisplayField(key: String, value: String): AgentsDisplaySettings {
        val payload = buildJsonObject { put(key, value) }.toString()
        return JsonCodec.decodeFromString<AgentsDisplaySettings>(request("PUT", displayPath, payload))
    }

    private companion object { val displayPath = listOf("agents", "display-settings") }
}
