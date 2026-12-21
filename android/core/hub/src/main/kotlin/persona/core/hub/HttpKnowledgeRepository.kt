package persona.core.hub

import persona.core.contracts.HubScope
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.*
import persona.core.contracts.generated.LarkCalendarGrant
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoin
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkUpcomingMeetings
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.longOrNull
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.util.Locale
import java.util.concurrent.TimeUnit

private const val MAX_RECORDING_AUDIO_CHUNK_BYTES = 10 * 1024 * 1024

/** Slightly above the hub's 45-second timeout (`larkMeetingJoinRequestTimeout`) for Feishu-backed meeting routes. */
internal const val LARK_MEETING_TIMEOUT_SECONDS = 50L

/** Matches Go `kb.SafeID` / Web `relationshipCanonicalId`: safe storage identity for source IDs. */
internal fun canonicalKnowledgeId(kind: KnowledgeKind, id: String): String {
    val lowered = if (kind == KnowledgeKind.Recordings) id.lowercase(Locale.ROOT) else id
    val safe = lowered.replace(Regex("""[^\p{L}\p{N}._@+-]+"""), "_").trim('.', '_')
    val out = StringBuilder()
    var bytes = 0
    for (ch in safe) {
        val charBytes = ch.toString().toByteArray(Charsets.UTF_8).size
        if (bytes + charBytes > 120) break
        bytes += charBytes
        out.append(ch)
    }
    return out.toString()
}

/** Formats recording audio offset in decimal seconds accepted by the hub's `audioAt` validator (digits and at most one `.`). */
internal fun formatAudioOffset(seconds: Double): String {
    if (seconds == 0.0) return "0"
    val formatted = String.format(Locale.US, "%.4f", seconds).trimEnd('0').trimEnd('.')
    return if (formatted.isEmpty()) "0" else formatted
}

class HttpKnowledgeRepository(
    override val scope: HubScope,
    baseUrl: String,
    private val token: String,
    client: OkHttpClient,
    private val isCurrent: () -> Boolean,
    private val dispatcher: CoroutineDispatcher = Dispatchers.Default,
) : KnowledgeRepository {
    private val base = baseUrl.toHttpUrl().also {
        // A path prefix is a hub behind a reverse proxy at a sub-path; the segments below are added under it.
        require(it.username.isEmpty() && it.password.isEmpty() && it.query == null && it.fragment == null)
    }
    private val http = client.newBuilder().followRedirects(false).followSslRedirects(false)
        .retryOnConnectionFailure(false).build()
    private val larkMeetingHttp = http.newBuilder()
        .readTimeout(LARK_MEETING_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        .build()

    private fun url(vararg parts: String): HttpUrl = base.newBuilder()
        .addPathSegment("api").addPathSegment("v1").apply { parts.forEach(::addPathSegment) }.build()

    private fun checkScope() {
        if (!isCurrent()) throw CancellationException("Pairing changed")
    }

    // The knowledge base is the current assistant's (the hub client names it), unless the calling page pinned its own
    // (an entry's page keeps the assistant it was opened for, docs/assistant/managers.md "Clients"): put on the URL here.
    private suspend inline fun <reified T> get(url: HttpUrl, client: OkHttpClient = http): T {
        checkScope()
        val request = Request.Builder().url(url.withRequestManager()).header("Authorization", "Bearer $token").build()
        val body = client.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString<T>(body) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList = get(
        url("kb", kind.wire).newBuilder().apply {
            tag?.takeIf { it.isNotBlank() }?.let { addQueryParameter("tag", it) }
        }.build(),
    )

    override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail = entry(kind, id).detail

    override suspend fun entry(kind: KnowledgeKind, id: String): KnowledgeDetailResponse =
        entryWithQuery(kind, id, null)

    override suspend fun entryWithQuery(kind: KnowledgeKind, id: String, query: String?): KnowledgeDetailResponse {
        require(id.isNotBlank() && id != "." && id != "..")
        val target = url("kb", kind.wire, id).newBuilder().apply {
            query?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("q", it) }
        }.build()
        val response = get<KnowledgeDetailResponse>(target)
        val expectedCanonical = canonicalKnowledgeId(kind, id)
        if (response.detail.kind != kind.wire || (response.detail.id != id && response.detail.id != expectedCanonical)) {
            throw HubFailure(HubError.Protocol)
        }
        // The hub lists live, non-assistant sessions; keep that promise even if an older hub sends more.
        return response.copy(agents = response.agents?.filter { !it.assistant && it.isLive })
    }

    override suspend fun update(kind: KnowledgeKind, id: String, update: KnowledgeUpdate) {
        updateEntry(kind, id, update)
    }

    override suspend fun updateEntry(kind: KnowledgeKind, id: String, update: KnowledgeUpdate): KnowledgeUpdateResponse {
        require(id.isNotBlank() && id != "." && id != "..")
        checkScope()
        val body = JsonCodec.encodeToString(KnowledgeUpdate.serializer(), update)
        val request = Request.Builder().url(url("kb", kind.wire, id).withRequestManager()).header("Authorization", "Bearer $token")
            .put(body.toRequestBody("application/json".toMediaType())).build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string().orEmpty()
        }
        if (answer.isBlank()) return KnowledgeUpdateResponse(id = id)
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(KnowledgeUpdateResponse.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    override suspend fun projectLessons(projectId: String): ProjectLessonsList {
        require(projectId.isNotBlank() && projectId != "." && projectId != "..")
        return get(url("kb", KnowledgeKind.Projects.wire, projectId, "lessons"))
    }

    override suspend fun editProjectLesson(projectId: String, lessonId: String, text: String): ProjectLessonMutationResult {
        require(projectId.isNotBlank() && projectId != "." && projectId != "..")
        require(lessonId.isNotBlank() && lessonId != "." && lessonId != "..")
        checkScope()
        val body = buildJsonObject { put("text", JsonPrimitive(text)) }.toString()
        val request = Request.Builder()
            .url(url("kb", KnowledgeKind.Projects.wire, projectId, "lessons", lessonId).withRequestManager())
            .header("Authorization", "Bearer $token")
            .put(body.toRequestBody("application/json".toMediaType()))
            .build()
        return mutateProjectLesson(request)
    }

    override suspend fun deleteProjectLesson(projectId: String, lessonId: String): ProjectLessonMutationResult {
        require(projectId.isNotBlank() && projectId != "." && projectId != "..")
        require(lessonId.isNotBlank() && lessonId != "." && lessonId != "..")
        checkScope()
        val request = Request.Builder()
            .url(url("kb", KnowledgeKind.Projects.wire, projectId, "lessons", lessonId).withRequestManager())
            .header("Authorization", "Bearer $token")
            .delete()
            .build()
        return mutateProjectLesson(request)
    }

    private suspend fun mutateProjectLesson(request: Request): ProjectLessonMutationResult {
        val (status, answer) = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (response.isSuccessful) {
                response.code to (response.body?.string() ?: throw HubFailure(HubError.Protocol))
            } else if (response.code == 409) {
                val failure = HubFailure.from(response)
                val raw = response.body?.string().orEmpty()
                val parsed = runCatching { JsonCodec.decodeFromString(JsonObject.serializer(), raw) }.getOrNull()
                val code = (parsed?.get("code") as? JsonPrimitive)?.contentOrNull
                if (code == "lesson_changed" && parsed["lessons"] is JsonArray) {
                    response.code to raw
                } else {
                    throw failure
                }
            } else {
                throw HubFailure.from(response)
            }
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(ProjectLessonsList.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return if (status == 409) ProjectLessonMutationResult.ChangedElsewhere(decoded)
        else ProjectLessonMutationResult.Updated(decoded)
    }

    override suspend fun makeMinutes(id: String) = post(url("recordings", recording(id), "minutes"), null)

    override suspend fun addMinutesTodos(id: String, version: Int, actions: List<String>) {
        require(actions.isNotEmpty())
        post(url("recordings", recording(id), "minutes", "todos"), buildJsonObject {
            put("version", JsonPrimitive(version))
            put("actions", JsonArray(actions.map(::JsonPrimitive)))
        })
    }

    override suspend fun handOff(id: String, request: MeetingHandoffRequest): MeetingHandoff {
        val body = buildJsonObject {
            put("machine_id", JsonPrimitive(request.machineId))
            put("session_id", JsonPrimitive(request.sessionId))
            put("title", JsonPrimitive(request.title))
            put("text", JsonPrimitive(request.text))
            put("transcript", JsonPrimitive(request.transcript))
        }
        val answer = postResult<JsonObject>(url("recordings", recording(id), "handoff"), body)
        val handoff = answer["handoff"] ?: throw HubFailure(HubError.Protocol)
        return withContext(dispatcher) {
            try {
                JsonCodec.decodeFromString(MeetingHandoff.serializer(), handoff.toString()).also {
                    if (it.state != "sent" && it.state != "failed") throw HubFailure(HubError.Protocol)
                }
            } catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
    }

    private fun recording(id: String) = id.also { require(it.isNotBlank() && it != "." && it != "..") }

    /** A write to the knowledge base's recordings: its answer isn't needed, the page reads the recording back. */
    private suspend fun post(url: HttpUrl, body: JsonObject?) {
        checkScope()
        val request = Request.Builder().url(url.withRequestManager()).header("Authorization", "Bearer $token")
            .post((body?.toString() ?: "{}").toRequestBody("application/json".toMediaType())).build()
        http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
        }
    }

    /** A recording write whose answer is the authoritative result the page shows at once. */
    private suspend inline fun <reified T> postResult(
        url: HttpUrl,
        body: JsonObject,
        client: OkHttpClient = http,
    ): T {
        checkScope()
        val request = Request.Builder().url(url.withRequestManager()).header("Authorization", "Bearer $token")
            .post(body.toString().toRequestBody("application/json".toMediaType())).build()
        val answer = client.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString<T>(answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    override suspend fun search(query: String): List<KnowledgeHit> {
        if (query.isBlank()) return emptyList()
        return get<KnowledgeSearch>(url("kb-search").newBuilder()
            .addQueryParameter("q", query.trim()).build()).hits
    }

    override suspend fun topicsCurationEnabled(): Boolean {
        val response = get<JsonObject>(url("assistant"))
        return response["kb_topics"]?.let { (it as? JsonPrimitive)?.booleanOrNull } ?: true
    }

    override suspend fun setTopicsCurationEnabled(enabled: Boolean): Boolean {
        checkScope()
        val body = buildJsonObject { put("kb_topics", JsonPrimitive(enabled)) }
        val request = Request.Builder().url(url("assistant").withRequestManager()).header("Authorization", "Bearer $token")
            .put(body.toString().toRequestBody("application/json".toMediaType())).build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString<JsonObject>(answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded["kb_topics"]?.let { (it as? JsonPrimitive)?.booleanOrNull } ?: enabled
    }

    override suspend fun liveMeetingRoom(id: String): MeetingLiveRoomState {
        val raw = get<JsonObject>(
            url("recordings", recording(id), "live").newBuilder()
                .addQueryParameter("parts", "room")
                .build(),
        )
        return decodeMeetingLiveRoomState(raw)
    }

    override suspend fun setMeetingAttendance(id: String, role: MeetingAttendanceRole): MeetingLiveRoomState {
        checkScope()
        val body = JsonCodec.encodeToString(MeetingAttendanceRequest.serializer(), MeetingAttendanceRequest(role.wire))
        val request = Request.Builder()
            .url(url("recordings", recording(id), "attendance").withRequestManager())
            .header("Authorization", "Bearer $token")
            .put(body.toRequestBody("application/json".toMediaType()))
            .build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString<JsonObject>(answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decodeMeetingLiveRoomState(decoded)
    }

    override suspend fun putRecording(id: String, upload: RecordingUploadRequest): RecordingPutResponse {
        checkScope()
        val body = JsonCodec.encodeToString(RecordingUploadRequest.serializer(), upload)
        val request = Request.Builder()
            .url(url("recordings", recording(id)).withRequestManager())
            .header("Authorization", "Bearer $token")
            .put(body.toRequestBody("application/json".toMediaType()))
            .build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(RecordingPutResponse.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    override suspend fun putRecordingAudio(id: String, atSeconds: Double, pcm16Bytes: ByteArray): RecordingAudioPutResponse {
        require(atSeconds.isFinite() && atSeconds >= 0.0) { "Audio offset must be finite and non-negative" }
        require(pcm16Bytes.size % 2 == 0) { "PCM16 audio payload must contain whole 16-bit samples" }
        require(pcm16Bytes.size <= MAX_RECORDING_AUDIO_CHUNK_BYTES) { "Audio chunk exceeds 10 MiB hub limit" }
        checkScope()
        val formattedAt = formatAudioOffset(atSeconds)
        val request = Request.Builder()
            .url(
                url("recordings", recording(id), "audio").newBuilder()
                    .addQueryParameter("at", formattedAt)
                    .build()
                    .withRequestManager(),
            )
            .header("Authorization", "Bearer $token")
            .put(pcm16Bytes.toRequestBody("application/octet-stream".toMediaType()))
            .build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(RecordingAudioPutResponse.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    override suspend fun appendRecordingSegments(
        id: String,
        append: RecordingSegmentsAppendRequest,
    ): RecordingSegmentsAppendResponse {
        checkScope()
        val body = JsonCodec.encodeToString(RecordingSegmentsAppendRequest.serializer(), append)
        val request = Request.Builder()
            .url(url("recordings", recording(id), "segments").withRequestManager())
            .header("Authorization", "Bearer $token")
            .post(body.toRequestBody("application/json".toMediaType()))
            .build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(RecordingSegmentsAppendResponse.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    override suspend fun recordingStates(): RecordingSyncStateResponse = get(url("recordings"))

    override suspend fun deleteRecording(id: String): Boolean {
        checkScope()
        val request = Request.Builder()
            .url(url("recordings", recording(id)).withRequestManager())
            .header("Authorization", "Bearer $token")
            .delete()
            .build()
        val answer = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(RecordingDeleteResponse.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded.deleted
    }

    override suspend fun stopRecording(id: String): RecordingStopResponse {
        val answer = postResult<RecordingStopResponse>(url("recordings", recording(id), "stop"), buildJsonObject {})
        return answer
    }

    override suspend fun recordingsNow(): RecordingsNowResponse =
        get(url("recordings").newBuilder().addQueryParameter("now", "1").build())

    override suspend fun larkUpcomingMeetings(): LarkUpcomingMeetings =
        get(url("meetings", "lark", "upcoming"), client = larkMeetingHttp)

    override suspend fun larkCalendarGrant(): LarkCalendarGrant =
        postResult(url("meetings", "lark", "calendar-grant"), buildJsonObject {}, client = larkMeetingHttp)

    override suspend fun joinLarkMeeting(request: LarkMeetingJoinRequest): LarkMeetingJoin {
        val body = buildJsonObject {
            put("meeting_no", JsonPrimitive(request.meetingNo))
            request.password?.let { put("password", JsonPrimitive(it)) }
            request.eventId?.let { put("event_id", JsonPrimitive(it.raw)) }
        }
        return postResult(url("meetings", "lark", "join"), body, client = larkMeetingHttp)
    }

    override suspend fun larkMeetingJoinStatus(recordingId: LarkJoinRecordingID): LarkMeetingJoin =
        get(url("meetings", "lark", "join", recording(recordingId.raw)))

    override suspend fun configureFeishuMeetingPermissions(): FeishuMeetingConfigureResponse {
        checkScope()
        val longHttp = http.newBuilder().readTimeout(40L, TimeUnit.SECONDS).build()
        val request = Request.Builder()
            .url(url("bots", "feishu", "meetings", "configure").withRequestManager())
            .header("Authorization", "Bearer $token")
            .post("{}".toRequestBody("application/json".toMediaType()))
            .build()
        val answer = longHttp.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        val decoded = withContext(dispatcher) {
            try { JsonCodec.decodeFromString(FeishuMeetingConfigureResponse.serializer(), answer) }
            catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }
        }
        checkScope()
        return decoded
    }

    private fun decodeMeetingLiveRoomState(raw: JsonObject): MeetingLiveRoomState {
        val attendance = (raw["attendance"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        val canSpeak = (raw["can_speak"] as? JsonPrimitive)?.takeUnless { it.isString }?.booleanOrNull
        val speakUnavailable = (raw["speak_unavailable"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        val room = (raw["room"] as? JsonObject)?.let { obj ->
            MeetingLiveRoom(
                state = (obj["state"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull,
                machineId = (obj["machine_id"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull,
                sessionId = (obj["session_id"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull,
            )
        }
        val revs = (raw["revs"] as? JsonObject)?.entries?.mapNotNull { (key, value) ->
            val primitive = (value as? JsonPrimitive)?.takeUnless { it.isString } ?: return@mapNotNull null
            val rev = primitive.longOrNull ?: primitive.doubleOrNull?.takeIf { it.isFinite() }?.toLong() ?: return@mapNotNull null
            key to rev
        }?.toMap()
        return MeetingLiveRoomState(
            attendance = attendance,
            canSpeak = canSpeak,
            speakUnavailable = speakUnavailable,
            room = room,
            revs = revs,
        )
    }
}
