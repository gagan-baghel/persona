package persona.core.hub

import persona.core.contracts.JsonCodec
import persona.core.contracts.api.*
import java.io.IOException
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response

/** Settings › Model configuration over the pairing's connection (docs/assistant/model-config.md "API"); 404 and 409 mean different things here. */
class HttpModelConfiguration internal constructor(
    private val request: suspend (String, String, RequestBody?, Long?) -> Response,
) : ModelConfiguration {
    // A configuration scoped to an assistant (forManager) names it in the header as well as the query: the hub relays a
    // model write (Switch all models, its preview, Undo) only on the header (server/internal/hub/assistant_models.go),
    // and the Manager checks it there too. Both carry the same id, so routing is unchanged.
    constructor(connection: OkHttpHubConnection) : this({ path, method, body, timeout ->
        val named = kotlinx.coroutines.currentCoroutineContext()[persona.core.contracts.api.RequestManager]?.id?.takeIf { it.isNotBlank() }
        connection.request(path, method, body, headers = named?.let { mapOf(ManagerHeader to it) }.orEmpty(), readTimeoutSeconds = timeout)
    })

    override suspend fun catalog(): ModelCatalog = try {
        JsonCodec.decodeFromString<ModelCatalog>(call(path(), "GET")).withSwitchAllGate()
    } catch (failure: HubFailure) {
        throw if (failure.status == 404) ModelConfigurationUnsupported() else failure
    }

    override suspend fun inheritanceCatalog(): ModelCatalog = try {
        JsonCodec.decodeFromString<ModelCatalog>(call(path() + "?view=inheritance", "GET"))
    } catch (failure: HubFailure) {
        when (failure.status) {
            404 -> throw ModelConfigurationUnsupported()
            400, 405, 501 -> catalog()
            else -> throw failure
        }
    }

    /**
     * Only the inheritance catalog carries `switch_all` and `overrides_revision` (docs/assistant/model-config.md "Switch
     * all models"); the plain one this screen lists never does, so without this Switch all models never shows (#30205).
     * Take just those two fields from `?view=inheritance`, and keep it hidden when that read fails or an older hub
     * leaves them out: the rest of the catalog still loads.
     */
    private suspend fun ModelCatalog.withSwitchAllGate(): ModelCatalog {
        if (switchAll && !overridesRevision.isNullOrBlank()) return this
        val gate = try {
            JsonCodec.parseToJsonElement(call(path() + "?view=inheritance", "GET")) as? JsonObject
        } catch (_: HubFailure) {
            null
        } catch (_: IOException) {
            null
        } catch (_: SerializationException) {
            null
        } ?: return this
        val revision = (gate["overrides_revision"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotBlank() }
        val offered = (gate["switch_all"] as? JsonPrimitive)?.takeIf { !it.isString }?.content == "true"
        return copy(overridesRevision = revision ?: overridesRevision, switchAll = offered && revision != null)
    }

    override suspend fun purpose(id: String): ModelPurposeDetail = try {
        JsonCodec.decodeFromString(call(path(id), "GET"))
    } catch (failure: HubFailure) {
        throw missing(failure)
    }

    override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave = try {
        ModelPurposeSave.Saved(JsonCodec.decodeFromString(call(path(purpose.id), "PATCH", draft.patch(purpose))))
    } catch (failure: HubFailure) {
        if (failure.status == 409) ModelPurposeSave.Conflict else throw missing(failure)
    }

    // The hub gives the machine 70 s to start the launcher's CLI and answer (it keeps the list 10 minutes after).
    override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = try {
        val url = HttpUrl.Builder().scheme("https").host("example.com").addPathSegments("api/v1/model-config/providers")
            .addPathSegment(provider).addPathSegment("models").apply {
                if (refresh) addQueryParameter("refresh", "1")
                if (!machine.isNullOrBlank()) addQueryParameter("machine", machine)
            }.build()
        JsonCodec.decodeFromString(call(url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: ""), "GET", timeout = 75))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun profiles(): ModelProfilesView? = try {
        JsonCodec.decodeFromString(call(profilePath(), "GET"))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun applyProfile(id: String): ModelProfilesView =
        JsonCodec.decodeFromString(call(profilePath(id, "apply"), "POST", emptyBody = true))

    override suspend fun rollbackProfile(): ModelProfilesView =
        JsonCodec.decodeFromString(call(profilePath("rollback"), "POST", emptyBody = true))

    override suspend fun saveProfile(id: String, input: ModelProfileSaveInput): ModelProfileSave = try {
        ModelProfileSave.Saved(JsonCodec.decodeFromString(call(profilePath(id), "PUT", input.toJson())))
    } catch (failure: HubFailure) {
        if (failure.status == 409) ModelProfileSave.Conflict else throw failure
    }

    override suspend fun deactivateProfile(): ModelProfilesView =
        JsonCodec.decodeFromString(call(profilePath("deactivate"), "POST", emptyBody = true))

    override suspend fun deleteProfile(id: String, revision: Long?): ModelProfileSave = try {
        ModelProfileSave.Saved(JsonCodec.decodeFromString(call(profilePathWithRevision(revision, id), "DELETE")))
    } catch (failure: HubFailure) {
        if (failure.status == 409) ModelProfileSave.Conflict else throw failure
    }

    override suspend fun clearProfiles(revision: Long?): ModelProfileSave = try {
        ModelProfileSave.Saved(JsonCodec.decodeFromString(call(profilePathWithRevision(revision), "DELETE")))
    } catch (failure: HubFailure) {
        if (failure.status == 409) ModelProfileSave.Conflict else throw failure
    }

    override suspend fun switchSources(): persona.core.contracts.generated.ModelSwitchSources = try {
        JsonCodec.decodeFromString(call(path() + "/switch-sources", "GET"))
    } catch (failure: HubFailure) {
        throw if (failure.status == 404) ModelConfigurationUnsupported() else failure
    }

    override suspend fun switchAll(request: persona.core.contracts.generated.ModelSwitchAllRequest): ModelSwitchAllOutcome = try {
        val body = JsonCodec.encodeToJsonElement(persona.core.contracts.generated.ModelSwitchAllRequest.serializer(), request) as JsonObject
        ModelSwitchAllOutcome.Done(JsonCodec.decodeFromString(call(path() + "/switch-all", "POST", body)))
    } catch (failure: HubFailure) {
        when (failure.status) {
            409 -> ModelSwitchAllOutcome.Conflict
            404 -> throw ModelConfigurationUnsupported()
            else -> throw failure
        }
    }

    override suspend fun resetOverrides(
        request: persona.core.contracts.generated.ModelOverrideResetRequest,
    ): ModelOverrideResetOutcome = try {
        val body = JsonCodec.encodeToJsonElement(
            persona.core.contracts.generated.ModelOverrideResetRequest.serializer(),
            request,
        ) as JsonObject
        ModelOverrideResetOutcome.Done(JsonCodec.decodeFromString(call(path() + "/overrides/reset", "POST", body)))
    } catch (failure: HubFailure) {
        when (failure.status) {
            409 -> ModelOverrideResetOutcome.Conflict
            404 -> throw ModelConfigurationUnsupported()
            else -> throw failure
        }
    }

    override suspend fun restoreOverrides(receipt: persona.core.contracts.generated.ModelOverrideUndoReceipt): ModelRestoreOutcome = try {
        val body = JsonCodec.encodeToJsonElement(persona.core.contracts.generated.ModelOverrideRestoreRequest.serializer(),
            persona.core.contracts.generated.ModelOverrideRestoreRequest(receipt)) as JsonObject
        call(path() + "/overrides/restore", "POST", body)
        ModelRestoreOutcome.Restored
    } catch (failure: HubFailure) {
        when (failure.status) {
            409 -> ModelRestoreOutcome.Conflict
            410 -> ModelRestoreOutcome.Expired
            else -> throw failure
        }
    }

    override suspend fun directionPins(): persona.core.contracts.generated.ModelDirectionPins = try {
        JsonCodec.decodeFromString(call(path() + "/direction-pins", "GET"))
    } catch (failure: HubFailure) {
        throw if (failure.status == 404) ModelConfigurationUnsupported() else failure
    }

    override suspend fun putDirectionPin(direction: String, pin: persona.core.contracts.generated.ModelDirectionPinRequest):
        persona.core.contracts.generated.ModelDirectionPin {
        require(direction.isNotBlank())
        val body = JsonCodec.encodeToJsonElement(persona.core.contracts.generated.ModelDirectionPinRequest.serializer(), pin) as JsonObject
        return JsonCodec.decodeFromString(call(pinPath(direction), "PUT", body))
    }

    override suspend fun deleteDirectionPin(direction: String) {
        require(direction.isNotBlank())
        val _ = call(pinPath(direction), "DELETE")
    }

    override suspend fun conversationPicks(): persona.core.contracts.generated.ModelConversationPicks = try {
        JsonCodec.decodeFromString(call(path() + "/conversation-picks", "GET"))
    } catch (failure: HubFailure) {
        throw if (failure.status == 404) ModelConfigurationUnsupported() else failure
    }

    override suspend fun followAcrossAgents(): ModelFollowAcrossAgents? {
        val info = JsonCodec.parseToJsonElement(call(ASSISTANT, "GET")) as? JsonObject ?: return null
        val on = info.boolean(FOLLOW_ACROSS) ?: return null
        return ModelFollowAcrossAgents(on, segmentsOn())
    }

    override suspend fun setFollowAcrossAgents(on: Boolean): ModelFollowAcrossAgents {
        val body = JsonObject(mapOf(FOLLOW_ACROSS to JsonPrimitive(on)))
        val saved = JsonCodec.parseToJsonElement(call(ASSISTANT, "PUT", body)) as? JsonObject
        // Another assistant answering, or an older hub that ignores the field, did not save it.
        val named = kotlinx.coroutines.currentCoroutineContext()[RequestManager]?.id?.takeIf { it.isNotBlank() }
        val manager = (saved?.get("manager") as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotBlank() }
        if (saved?.boolean(FOLLOW_ACROSS) != on || (named != null && manager != null && manager != named)) throw ModelConfigurationUnsupported()
        return ModelFollowAcrossAgents(on, segmentsOn())
    }

    /** An unreadable answer says nothing about segments: no warning rather than a wrong one. */
    private suspend fun segmentsOn(): Boolean = try {
        (JsonCodec.parseToJsonElement(call("$ASSISTANT/segments", "GET")) as? JsonObject)?.boolean("enabled") != false
    } catch (cancelled: kotlinx.coroutines.CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        true
    }

    private fun JsonObject.boolean(key: String): Boolean? =
        (get(key) as? JsonPrimitive)?.takeIf { !it.isString }?.content?.toBooleanStrictOrNull()

    /** A hub without model configuration answers 404 from its router, without the JSON error of a missing purpose. */
    private fun missing(failure: HubFailure): Exception = when {
        failure.status != 404 -> failure
        failure.code == null && failure.message.startsWith("HTTP ") -> ModelConfigurationUnsupported()
        else -> ModelPurposeNotFound(failure.message)
    }

    private suspend fun call(path: String, method: String, body: JsonObject? = null, timeout: Long? = null, emptyBody: Boolean = false): String =
        request(path, method, body?.toString()?.toRequestBody(json) ?: if (emptyBody) ByteArray(0).toRequestBody(null) else null, timeout).use {
            if (!it.isSuccessful) throw HubFailure.from(it)
            it.body?.string().orEmpty()
        }

    private fun path(vararg purpose: String) = HttpUrl.Builder().scheme("https").host("example.com")
        .addPathSegments("api/v1/model-config").apply {
            purpose.forEach { addPathSegment("purposes").addPathSegment(it) }
        }.build().encodedPath

    private fun pinPath(direction: String) = HttpUrl.Builder().scheme("https").host("example.com")
        .addPathSegments("api/v1/model-config/direction-pins").addPathSegment(direction).build().encodedPath

    private fun profilePath(vararg segments: String) = HttpUrl.Builder().scheme("https").host("example.com")
        .addPathSegments("api/v1/model-profiles").apply {
            segments.forEach { addPathSegment(it) }
        }.build().encodedPath

    private fun profilePathWithRevision(revision: Long?, vararg segments: String): String {
        val url = HttpUrl.Builder().scheme("https").host("example.com")
            .addPathSegments("api/v1/model-profiles").apply {
                segments.forEach { addPathSegment(it) }
                revision?.let { addQueryParameter("revision", it.toString()) }
            }.build()
        return url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")
    }

    private companion object {
        val json = "application/json; charset=utf-8".toMediaType()
        const val ASSISTANT = "/api/v1/assistant"
        const val FOLLOW_ACROSS = "follow_defaults_across_agents"
    }
}
