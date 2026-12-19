package persona.module.weeklyreview

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.ManagerHeader
import persona.core.hub.awaitResponse

/**
 * Hub routes for the weekly review module (`docs/assistant/weekly-review.md` "API").
 * When [manager] is non-blank (a non-default manager), requests forward `X-Persona-Manager`.
 */
interface WeeklyReviewApi {
    suspend fun listReviews(manager: String? = null): WeeklyReviewList
    suspend fun getReview(id: String, manager: String? = null): WeeklyReview
    suspend fun startReview(manager: String? = null): WeeklyReview
    suspend fun pickMeeting(id: String, pick: WeeklyReviewMeetingPick, manager: String? = null): WeeklyReview
    suspend fun getSettings(manager: String? = null): WeeklyReviewSettings
    suspend fun putSettings(settings: WeeklyReviewSettings, manager: String? = null): WeeklyReviewSettings
}

class HttpWeeklyReviewApi(
    baseUrl: String,
    private val token: String,
    client: OkHttpClient,
    private val isCurrent: () -> Boolean = { true },
    private val dispatcher: CoroutineDispatcher = Dispatchers.Default,
) : WeeklyReviewApi {
    private val base = baseUrl.toHttpUrl()
    private val http = client.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .retryOnConnectionFailure(false)
        .build()

    private fun checkScope() {
        if (!isCurrent()) throw CancellationException("Pairing changed")
    }

    private fun reviewUrl(id: String, vararg rest: String): HttpUrl {
        val clean = id.trim()
        require(clean.isNotEmpty() && clean != "." && clean != ".." && '/' !in clean && '\\' !in clean) {
            "Invalid weekly review id"
        }
        return base.newBuilder()
            .addPathSegments(REVIEWS_PATH)
            .addPathSegment(clean)
            .apply { rest.forEach(::addPathSegment) }
            .build()
    }

    private fun requestBuilder(url: HttpUrl, manager: String?): Request.Builder = Request.Builder()
        .url(url)
        .header("Authorization", "Bearer $token")
        .apply {
            manager?.trim()?.takeIf { it.isNotEmpty() }?.let { header(ManagerHeader, it) }
        }

    private suspend fun execute(request: Request): String = withContext(dispatcher) {
        checkScope()
        val body = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        checkScope()
        body
    }

    private inline fun <T> decode(block: () -> T): T = try {
        block()
    } catch (error: SerializationException) {
        throw HubFailure(HubError.Protocol, cause = error)
    } catch (error: IllegalArgumentException) {
        throw HubFailure(HubError.Protocol, cause = error)
    }

    override suspend fun listReviews(manager: String?): WeeklyReviewList {
        val url = base.newBuilder().addPathSegments(REVIEWS_PATH).build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { WeeklyReviewJson.decodeFromString(WeeklyReviewList.serializer(), body) }
    }

    override suspend fun getReview(id: String, manager: String?): WeeklyReview {
        val url = reviewUrl(id)
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { WeeklyReviewJson.decodeFromString(WeeklyReview.serializer(), body) }
    }

    override suspend fun startReview(manager: String?): WeeklyReview {
        val url = base.newBuilder().addPathSegments(REVIEWS_PATH).build()
        val body = execute(requestBuilder(url, manager).post("".toRequestBody(null)).build())
        return decode { WeeklyReviewJson.decodeFromString(WeeklyReview.serializer(), body) }
    }

    override suspend fun pickMeeting(id: String, pick: WeeklyReviewMeetingPick, manager: String?): WeeklyReview {
        val url = reviewUrl(id, "meeting")
        val payload = WeeklyReviewJson.encodeToString(WeeklyReviewMeetingPick.serializer(), pick)
        val body = execute(requestBuilder(url, manager).post(payload.toRequestBody(JsonMediaType)).build())
        return decode { WeeklyReviewJson.decodeFromString(WeeklyReview.serializer(), body) }
    }

    override suspend fun getSettings(manager: String?): WeeklyReviewSettings {
        val url = base.newBuilder().addPathSegments(SETTINGS_PATH).build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { WeeklyReviewJson.decodeFromString(WeeklyReviewSettings.serializer(), body) }
    }

    override suspend fun putSettings(settings: WeeklyReviewSettings, manager: String?): WeeklyReviewSettings {
        val url = base.newBuilder().addPathSegments(SETTINGS_PATH).build()
        val payload = WeeklyReviewJson.encodeToString(WeeklyReviewSettings.serializer(), settings)
        val body = execute(requestBuilder(url, manager).put(payload.toRequestBody(JsonMediaType)).build())
        return decode { WeeklyReviewJson.decodeFromString(WeeklyReviewSettings.serializer(), body) }
    }

    private companion object {
        const val REVIEWS_PATH = "api/v1/weekly-reviews"
        const val SETTINGS_PATH = "api/v1/weekly-review/settings"
        val JsonMediaType = "application/json; charset=utf-8".toMediaType()
    }
}
