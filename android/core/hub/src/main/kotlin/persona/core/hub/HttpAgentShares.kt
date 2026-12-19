package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.serialization.KSerializer
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*

/** Deliberately opaque; neither credentials nor origins can enter a generated toString. */
class HubSharingFence internal constructor(internal val route: HubRoute, private val verify: () -> Unit) {
    fun requireCurrent() = verify()
}

/** Real active-connection adapter; each sheet gets one immutable authority, never a mutable default manager. */
class HttpAgentShares(
    private val connection: OkHttpHubConnection,
    private val isCurrent: () -> Boolean,
) : AgentSharesProvider {
    override fun forSession(session: SessionKey, manager: String): AgentShares =
        forSession(session, manager, ShareTargetKind.Agent)

    override fun forSession(session: SessionKey, manager: String, kind: ShareTargetKind): AgentShares {
        if (!isCurrent()) throw AgentShareFailure("authority_changed")
        require(manager.isNotBlank())
        return BoundShares(connection, connection.captureSharingFence(), session, manager, kind, isCurrent)
    }
}

/** Hub-scoped sharing address adapter for Settings › Hub › Sharing links (`GET`/`PUT /api/v1/sharing/site`). */
class HttpSharingSite(
    private val connection: OkHttpHubConnection,
    private val isCurrent: () -> Boolean,
) : SharingSiteApi {
    override val connectedHubUrl: String?
        get() = if (isCurrent()) connection.route.value?.endpoint?.url else null

    override suspend fun site(): SharingSite = requestSite(method = "GET", body = null)

    override suspend fun setSite(origin: String): SharingSite = requestSite(
        method = "PUT",
        body = sharingJson.encodeToString(SharingSiteUpdate.serializer(), SharingSiteUpdate(origin)),
    )

    private suspend fun requestSite(method: String, body: String?): SharingSite {
        if (!isCurrent()) throw AgentShareFailure("authority_changed")
        val fence = try {
            connection.captureSharingFence()
        } catch (safe: AgentShareFailure) {
            throw safe
        } catch (_: Exception) {
            throw AgentShareFailure("unavailable")
        }
        return executeHubSharingRequest(
            connection = connection,
            fence = fence,
            isCurrent = isCurrent,
            path = "/api/v1/sharing/site",
            result = SharingSite.serializer(),
            method = method,
            body = body,
        )
    }
}

private val sharingJson = AgentShareJson

private suspend fun <T> executeHubSharingRequest(
    connection: OkHttpHubConnection,
    fence: HubSharingFence,
    isCurrent: () -> Boolean,
    path: String,
    result: KSerializer<T>,
    method: String = "GET",
    body: String? = null,
): T {
    fun checkCurrent() {
        if (!isCurrent()) throw AgentShareFailure("authority_changed")
        fence.requireCurrent()
    }
    checkCurrent()
    if (body != null && body.toByteArray().size > 64 * 1024) throw AgentShareFailure("request_limit", 400)
    try {
        connection.request(
            path,
            method,
            body?.toRequestBody("application/json".toMediaType()),
            headers = mapOf("Cache-Control" to "no-store"),
            buffered = false,
            expectedRoute = fence.route,
            sharingFence = fence,
        ).use { response ->
            val source = response.body?.source() ?: throw AgentShareFailure("invalid_response")
            source.request(512L * 1024 + 1)
            val bytes = source.buffer.readByteArray()
            if (bytes.size > 512 * 1024) throw AgentShareFailure("response_limit")
            checkCurrent()
            val value = sharingJson.decodeFromString(result, bytes.toString(Charsets.UTF_8))
            checkCurrent()
            return value
        }
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (safe: AgentShareFailure) {
        throw safe
    } catch (error: HubFailure) {
        val code = error.code ?: when (error.status) {
            404 -> "route_not_found"
            405 -> "method_not_allowed"
            501 -> "not_implemented"
            else -> "request_failed"
        }
        throw AgentShareFailure(code, error.status)
    } catch (_: Exception) {
        throw AgentShareFailure("request_failed")
    }
}

/** Preserve only bounded structural errors, never generic bodies, receipts or capability-bearing messages. */
internal fun sharingFailure(response: okhttp3.Response): HubFailure {
    val code = runCatching {
        val source = response.body?.source() ?: return@runCatching null
        source.request(64L * 1024 + 1)
        if (source.buffer.size > 64 * 1024) return@runCatching null
        val value = sharingJson.parseToJsonElement(source.buffer.readUtf8()) as? kotlinx.serialization.json.JsonObject
        (value?.get("code") as? kotlinx.serialization.json.JsonPrimitive)?.content
            ?.takeIf { it.matches(Regex("[a-z][a-z0-9_]{0,63}")) }
    }.getOrNull()
    val kind = when {
        response.code == 401 || response.code == 403 && code == null -> HubError.PairingExpired
        response.code == 429 -> HubError.RateLimited
        else -> HubError.Server
    }
    return HubFailure(kind, status = response.code, code = code, retryable = false)
}

private class BoundShares(
    private val connection: OkHttpHubConnection,
    private val fence: HubSharingFence,
    private val session: SessionKey,
    private val manager: String,
    private val kind: ShareTargetKind,
    private val isCurrent: () -> Boolean,
) : AgentShares {
    override val targetKind: ShareTargetKind get() = kind
    override val connectedHubUrl: String? get() = fence.route.endpoint.url
    override fun requireCurrent() {
        if (!isCurrent()) throw AgentShareFailure("authority_changed")
        fence.requireCurrent()
    }
    private val sharesSegment: String get() = if (kind == ShareTargetKind.Assistant) "assistant-shares" else "agent-shares"
    private fun sessionPath(vararg suffix: String): String = when (kind) {
        ShareTargetKind.Assistant -> path("assistant-shares", "conversations", session.machineId, session.sessionId, *suffix)
        ShareTargetKind.Agent -> path("sessions", session.machineId, session.sessionId, *suffix)
    }
    private fun path(vararg segments: String): String = HttpUrl.Builder().scheme("https").host("example.test")
        .addPathSegments("api/v1").apply { segments.forEach(::addPathSegment) }.build().encodedPath
    private fun page(path: String, cursor: String?, snapshot: String? = null): String = HttpUrl.Builder()
        .scheme("https").host("example.test").encodedPath(path).addQueryParameter("limit", "100")
        .apply { cursor?.let { addQueryParameter("cursor", it) }; snapshot?.let { addQueryParameter("snapshot_id", it) } }
        .build().let { it.encodedPath + "?" + it.encodedQuery }

    private suspend fun <T> request(path: String, result: KSerializer<T>, method: String = "GET", body: String? = null): T {
        requireCurrent()
        if (body != null && body.toByteArray().size > 64 * 1024) throw AgentShareFailure("request_limit", 400)
        try {
            connection.request(path, method, body?.toRequestBody("application/json".toMediaType()),
                headers = mapOf(ManagerHeader to manager, "Cache-Control" to "no-store"),
                buffered = false, expectedRoute = fence.route, sharingFence = fence).use { response ->
                val source = response.body?.source() ?: throw AgentShareFailure("invalid_response")
                // Bound before decoding; never buffer an unbounded share or capability-bearing response.
                source.request(512L * 1024 + 1)
                val bytes = source.buffer.readByteArray()
                if (bytes.size > 512 * 1024) throw AgentShareFailure("response_limit")
                requireCurrent()
                val value = sharingJson.decodeFromString(result, bytes.toString(Charsets.UTF_8))
                requireCurrent()
                return value
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (safe: AgentShareFailure) { throw safe }
        catch (error: HubFailure) { throw AgentShareFailure(error.code ?: "request_failed", error.status) }
        catch (_: Exception) { throw AgentShareFailure("request_failed") }
    }
    override suspend fun catalog(snapshotId: String?, cursor: String?) = request(
        page(sessionPath("share-catalog"), cursor, snapshotId), ShareCatalog.serializer())
    override suspend fun preview(request: SharePreviewRequest): SharePreview {
        if (request.operation == "update" &&
            (request.shareId.isNullOrBlank() || request.expectedRevision == null || request.expectedContentVersion == null)
        ) {
            throw AgentShareFailure("invalid_request", 400)
        }
        return request(
            sessionPath("share-preview"),
            SharePreview.serializer(),
            "POST",
            sharingJson.encodeToString(SharePreviewRequest.serializer(), request),
        )
    }
    override suspend fun previewPage(previewId: String, cursor: String) = request(
        page(sessionPath("share-preview", previewId), cursor), SharePreview.serializer())
    override suspend fun create(request: ShareCreateRequest): ShareCreated {
        if (request.machine != session.machineId || request.sessionId != session.sessionId) throw AgentShareFailure("session_conflict", 400)
        return request(path(sharesSegment), ShareCreated.serializer(), "POST", sharingJson.encodeToString(ShareCreateRequest.serializer(), request))
    }
    override suspend fun list(): ShareList {
        val url = HttpUrl.Builder().scheme("https").host("example.test").encodedPath(path(sharesSegment))
            .addQueryParameter("machine", session.machineId).addQueryParameter("session_id", session.sessionId).build()
        return request(url.encodedPath + "?" + url.encodedQuery, ShareList.serializer())
    }
    override suspend fun get(shareId: String) = request(path(sharesSegment, shareId), ShareDetail.serializer())
    override suspend fun messages(shareId: String, cursor: String?) = request(page(path(sharesSegment, shareId, "messages"), cursor), ShareMessages.serializer())
    override suspend fun update(shareId: String, request: ShareUpdateRequest) = request(path(sharesSegment, shareId), ShareResult.serializer(),
        "PATCH", sharingJson.encodeToString(ShareUpdateRequest.serializer(), request))
    override suspend fun revoke(shareId: String, expectedRevision: Long) = request(path(sharesSegment, shareId), ShareRevoked.serializer(),
        "DELETE", sharingJson.encodeToString(ShareRevokeRequest.serializer(), ShareRevokeRequest(expectedRevision)))
    override suspend fun claimConfirm(): ShareOwnershipClaim {
        if (kind != ShareTargetKind.Agent) throw AgentShareFailure("source_unsupported", 409)
        return request(sessionPath("ownership-claim"), ShareOwnershipClaim.serializer(), "POST", """{"confirmed":true}""")
    }
    override suspend fun issueLink(shareId: String): ShareCreated =
        request(path(sharesSegment, shareId, "link"), ShareCreated.serializer(), "POST", "{}")

    override suspend fun site(): SharingSite? = try {
        executeHubSharingRequest(
            connection = connection,
            fence = fence,
            isCurrent = isCurrent,
            path = path("sharing", "site"),
            result = SharingSite.serializer(),
            method = "GET",
            body = null,
        )
    } catch (failure: AgentShareFailure) {
        if (failure.status in setOf(404, 405, 501) || failure.code in setOf("route_not_found", "method_not_allowed", "not_implemented")) {
            null
        } else {
            throw failure
        }
    }

    override suspend fun setSite(origin: String): SharingSite = executeHubSharingRequest(
        connection = connection,
        fence = fence,
        isCurrent = isCurrent,
        path = path("sharing", "site"),
        result = SharingSite.serializer(),
        method = "PUT",
        body = sharingJson.encodeToString(SharingSiteUpdate.serializer(), SharingSiteUpdate(origin)),
    )
}
