package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withContext
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.SecondOpinionErrorBody
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SecondOpinionResponse
import persona.core.contracts.SecondOpinionStatus
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.SessionReviewStartResponse
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.ReviewApi
import persona.core.contracts.api.SecondOpinionApiException

private const val SESSION_REVIEW_START_TIMEOUT_SECONDS = 60L
private const val SECOND_OPINION_REVIEW_TIMEOUT_SECONDS = 120L

private val ReviewJsonMediaType = "application/json; charset=utf-8".toMediaType()

/**
 * Sole production HTTP transport for independent session reviews (`/api/v1/sessions/{mid}/{sid}/review`)
 * and plan/decision second opinions (`/api/v1/modules/second-opinion/{status,review}`).
 *
 * Multi-manager routing for second-opinion calls strictly honors the explicit [manager] parameter:
 * `manager == null` (or blank) runs under `RequestManager("")` with no `X-Persona-Manager` header so it always
 * targets the default manager, never inheriting an ambient secondary manager choice.
 */
class HttpReviewApi internal constructor(
    private val execute: suspend (
        path: String,
        method: String,
        body: RequestBody?,
        headers: Map<String, String>,
        readTimeoutSeconds: Long?,
    ) -> Response,
    private val isCurrent: () -> Boolean = { true },
) : ReviewApi {

    constructor(
        connection: OkHttpHubConnection,
        isCurrent: () -> Boolean = { true },
    ) : this(
        execute = { path, method, body, headers, readTimeoutSeconds ->
            connection.request(
                path = path,
                method = method,
                body = body,
                headers = headers,
                readTimeoutSeconds = readTimeoutSeconds,
            )
        },
        isCurrent = isCurrent,
    )

    override suspend fun getSessionReviewState(machine: String, session: String): SessionReviewStateResponse {
        checkCurrent()
        val path = sessionReviewPath(machine, session)
        val raw = runRequest(path, method = "GET")
        if (raw.isBlank()) return SessionReviewStateResponse()
        return JsonCodec.decodeFromString(SessionReviewStateResponse.serializer(), raw)
    }

    override suspend fun startSessionReview(
        machine: String,
        session: String,
        request: SessionReviewRequest,
    ): SessionReviewStartResponse {
        checkCurrent()
        val path = sessionReviewPath(machine, session)
        val body = if (request.isEmpty) {
            "".toRequestBody(null)
        } else {
            JsonCodec.encodeToString(SessionReviewRequest.serializer(), request).toRequestBody(ReviewJsonMediaType)
        }
        val raw = runRequest(
            path = path,
            method = "POST",
            body = body,
            readTimeoutSeconds = SESSION_REVIEW_START_TIMEOUT_SECONDS,
        )
        if (raw.isBlank()) return SessionReviewStartResponse(running = true)
        return JsonCodec.decodeFromString(SessionReviewStartResponse.serializer(), raw)
    }

    override suspend fun getSecondOpinionStatus(manager: String?): SecondOpinionStatus =
        withContext(RequestManager("")) {
            checkCurrent()
            val raw = runSecondOpinionRequest(
                path = SECOND_OPINION_STATUS_PATH,
                method = "GET",
                headers = managerHeaders(manager),
            )
            if (raw.isBlank()) return@withContext SecondOpinionStatus()
            JsonCodec.decodeFromString(SecondOpinionStatus.serializer(), raw)
        }

    override suspend fun requestSecondOpinion(
        request: SecondOpinionRequest,
        manager: String?,
    ): SecondOpinionResponse = withContext(RequestManager("")) {
        checkCurrent()
        val payload = JsonCodec.encodeToString(SecondOpinionRequest.serializer(), request)
            .toRequestBody(ReviewJsonMediaType)
        val raw = runSecondOpinionRequest(
            path = SECOND_OPINION_REVIEW_PATH,
            method = "POST",
            body = payload,
            headers = managerHeaders(manager),
            readTimeoutSeconds = SECOND_OPINION_REVIEW_TIMEOUT_SECONDS,
        )
        JsonCodec.decodeFromString(SecondOpinionResponse.serializer(), raw)
    }

    private suspend fun runRequest(
        path: String,
        method: String,
        body: RequestBody? = null,
        headers: Map<String, String> = emptyMap(),
        readTimeoutSeconds: Long? = null,
    ): String {
        checkCurrent()
        return execute(path, method, body, headers, readTimeoutSeconds).use { response ->
            checkCurrent()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string().orEmpty()
        }
    }

    private suspend fun runSecondOpinionRequest(
        path: String,
        method: String,
        body: RequestBody? = null,
        headers: Map<String, String> = emptyMap(),
        readTimeoutSeconds: Long? = null,
    ): String {
        return try {
            runRequest(path, method, body, headers, readTimeoutSeconds)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            throw toSecondOpinionFailure(failure)
        }
    }

    private fun toSecondOpinionFailure(failure: HubFailure): Throwable {
        val raw = failure.body
        val parsed = raw?.let { runCatching { JsonCodec.decodeFromString<SecondOpinionErrorBody>(it) }.getOrNull() }
        val code = parsed?.code?.trim()?.takeIf(String::isNotEmpty) ?: failure.code?.trim()?.takeIf(String::isNotEmpty)
        val serverMessage = parsed?.error?.trim()?.takeIf(String::isNotEmpty)
            ?: failure.message.takeIf(String::isNotBlank)
        // Always preserve pairing revocation so auth recovery runs even when the 401 carries a JSON error code.
        if (failure.kind == HubError.PairingExpired) return failure
        if (parsed != null && (code != null || parsed.error != null || parsed.quota != null)) {
            return SecondOpinionApiException(
                code = code,
                serverMessage = serverMessage,
                httpStatus = failure.status ?: 0,
                quota = parsed.quota,
                cause = failure,
            )
        }
        return failure
    }

    private fun checkCurrent() {
        if (!isCurrent()) throw CancellationException("Pairing changed")
    }

    private fun managerHeaders(manager: String?): Map<String, String> {
        val clean = manager?.trim().orEmpty()
        return if (clean.isEmpty()) emptyMap() else mapOf(ManagerHeader to clean)
    }

    private fun sessionReviewPath(machine: String, session: String): String {
        val built = HttpUrl.Builder()
            .scheme("https")
            .host("example.com")
            .addPathSegments("api/v1/sessions")
            .addPathSegment(machine)
            .addPathSegment(session)
            .addPathSegment("review")
            .build()
        return built.encodedPath
    }

    companion object {
        internal const val SECOND_OPINION_STATUS_PATH = "/api/v1/modules/second-opinion/status"
        internal const val SECOND_OPINION_REVIEW_PATH = "/api/v1/modules/second-opinion/review"
    }
}
