@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.EncodeDefault
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder

/**
 * Wire contracts for phone meeting recording sync and segmented hub audio upload
 * (`docs/protocol/protocol.md` "Recording sync", `docs/assistant/meeting-minutes.md` "Field contract" & "Phase 5: hub transcription").
 *
 * Headless core contract: no Android or Compose imports. All closed wire sets are typed enums with an explicit
 * [UNKNOWN] fallback so values from newer hubs never throw or silently collapse into a real case.
 */

/** Closed set of transcription modes (`server/internal/recordingwire/transcription.go`). */
@Serializable(with = RecordingTranscriptionModeSerializer::class)
enum class RecordingTranscriptionMode(val wire: String) {
    Hub("hub"),
    Device("device"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingTranscriptionMode? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingTranscriptionModeSerializer : KSerializer<RecordingTranscriptionMode> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingTranscriptionMode", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingTranscriptionMode) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingTranscriptionMode {
        val raw = decoder.decodeString().trim()
        return RecordingTranscriptionMode.entries.firstOrNull { it != RecordingTranscriptionMode.UNKNOWN && it.wire == raw }
            ?: RecordingTranscriptionMode.UNKNOWN
    }
}

/** Closed set of recording source devices (`apple/Shared/Recording/RecordingArtifacts.swift`). */
@Serializable(with = RecordingDeviceSerializer::class)
enum class RecordingDevice(val wire: String) {
    Phone("phone"),
    Watch("watch"),
    Computer("computer"),
    Lark("lark"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingDevice? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingDeviceSerializer : KSerializer<RecordingDevice> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingDevice", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingDevice) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingDevice {
        val raw = decoder.decodeString().trim()
        return RecordingDevice.entries.firstOrNull { it != RecordingDevice.UNKNOWN && it.wire == raw }
            ?: RecordingDevice.UNKNOWN
    }
}

/** Closed set of recording kinds (`server/internal/recordingwire/recordings.go`). */
@Serializable(with = RecordingKindSerializer::class)
enum class RecordingKind(val wire: String) {
    Note("note"),
    Meeting("meeting"),
    Day("day"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingKind? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingKindSerializer : KSerializer<RecordingKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingKind", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingKind) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingKind {
        val raw = decoder.decodeString().trim()
        return RecordingKind.entries.firstOrNull { it != RecordingKind.UNKNOWN && it.wire == raw }
            ?: RecordingKind.UNKNOWN
    }
}

/** Closed set of outcomes from `PUT /api/v1/recordings/{id}` and `POST /api/v1/recordings/{id}/segments`. */
@Serializable(with = RecordingPutStatusSerializer::class)
enum class RecordingPutStatus(val wire: String) {
    Stored("stored"),
    Stale("stale"),
    Expired("expired"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingPutStatus? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingPutStatusSerializer : KSerializer<RecordingPutStatus> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingPutStatus", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingPutStatus) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingPutStatus {
        val raw = decoder.decodeString().trim()
        return RecordingPutStatus.entries.firstOrNull { it != RecordingPutStatus.UNKNOWN && it.wire == raw }
            ?: RecordingPutStatus.UNKNOWN
    }
}

/** Closed set of stop states returned by `POST /api/v1/recordings/{id}/stop` (`CaptureStopState`). */
@Serializable(with = RecordingStopStateSerializer::class)
enum class RecordingStopState(val wire: String) {
    Stopping("stopping"),
    Ended("ended"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingStopState? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingStopStateSerializer : KSerializer<RecordingStopState> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingStopState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingStopState) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingStopState {
        val raw = decoder.decodeString().trim()
        return RecordingStopState.entries.firstOrNull { it != RecordingStopState.UNKNOWN && it.wire == raw }
            ?: RecordingStopState.UNKNOWN
    }
}

/** Closed set of minutes/recap lifecycle states (`server/internal/recordingwire/recordings.go`). */
@Serializable(with = RecordingMinutesStateSerializer::class)
enum class RecordingMinutesState(val wire: String) {
    Pending("pending"),
    Ready("ready"),
    Failed("failed"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingMinutesState? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingMinutesStateSerializer : KSerializer<RecordingMinutesState> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingMinutesState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingMinutesState) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingMinutesState {
        val raw = decoder.decodeString().trim()
        return RecordingMinutesState.entries.firstOrNull { it != RecordingMinutesState.UNKNOWN && it.wire == raw }
            ?: RecordingMinutesState.UNKNOWN
    }
}

/** Closed set of recording attendance roles (`server/internal/recordingwire/live.go`). */
@Serializable(with = RecordingAttendanceSerializer::class)
enum class RecordingAttendance(val wire: String) {
    Off("off"),
    Notes("notes"),
    Listener("listener"),
    Participant("participant"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingAttendance? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingAttendanceSerializer : KSerializer<RecordingAttendance> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingAttendance", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingAttendance) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingAttendance {
        val raw = decoder.decodeString().trim()
        return RecordingAttendance.entries.firstOrNull { it != RecordingAttendance.UNKNOWN && it.wire == raw }
            ?: RecordingAttendance.UNKNOWN
    }
}

/** Closed set of upload attendance rejection reasons (`server/internal/recordingwire/live.go`). */
@Serializable(with = RecordingAttendanceProblemSerializer::class)
enum class RecordingAttendanceProblem(val wire: String) {
    UnknownRole("unknown_role"),
    NotMeeting("not_meeting"),
    BadSession("bad_session"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingAttendanceProblem? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingAttendanceProblemSerializer : KSerializer<RecordingAttendanceProblem> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingAttendanceProblem", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingAttendanceProblem) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingAttendanceProblem {
        val raw = decoder.decodeString().trim()
        return RecordingAttendanceProblem.entries.firstOrNull { it != RecordingAttendanceProblem.UNKNOWN && it.wire == raw }
            ?: RecordingAttendanceProblem.UNKNOWN
    }
}

/** Closed set of upload transcription rejection reasons (`server/internal/recordingwire/transcription.go`). */
@Serializable(with = RecordingTranscriptionProblemSerializer::class)
enum class RecordingTranscriptionProblem(val wire: String) {
    Unavailable("unavailable"),
    NotMeeting("not_meeting"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingTranscriptionProblem? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingTranscriptionProblemSerializer : KSerializer<RecordingTranscriptionProblem> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingTranscriptionProblem", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingTranscriptionProblem) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingTranscriptionProblem {
        val raw = decoder.decodeString().trim()
        return RecordingTranscriptionProblem.entries.firstOrNull { it != RecordingTranscriptionProblem.UNKNOWN && it.wire == raw }
            ?: RecordingTranscriptionProblem.UNKNOWN
    }
}

/** Recording name provenance (`server/internal/recordingwire/recordings.go`), with [UNKNOWN] for future sources. */
@Serializable(with = RecordingNameSourceSerializer::class)
enum class RecordingNameSource(val wire: String) {
    Renamed("renamed"),
    Title("title"),
    Calendar("calendar"),
    Model("model"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): RecordingNameSource? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object RecordingNameSourceSerializer : KSerializer<RecordingNameSource> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingNameSource", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: RecordingNameSource) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): RecordingNameSource {
        val raw = decoder.decodeString().trim()
        return RecordingNameSource.entries.firstOrNull { it != RecordingNameSource.UNKNOWN && it.wire == raw }
            ?: RecordingNameSource.UNKNOWN
    }
}

@Serializable
data class RecordingBookmarkWire(
    val at: Double,
    val label: String = "",
)

@Serializable
data class RecordingSegmentWire(
    val start: Double,
    val end: Double,
    val text: String,
    val echo: Boolean? = null,
)

@Serializable
data class RecordingCalendarHintWire(
    val title: String? = null,
    val attendees: List<String>? = null,
    val location: String? = null,
)

@Serializable
data class RecordingRoomUploadWire(
    val attendance: RecordingAttendance,
)

/**
 * Full-state body for `PUT /api/v1/recordings/{id}`.
 * Each upload replaces the recording's stored state when [revision] is monotonically increasing.
 */
@Serializable
data class RecordingUploadRequest(
    val revision: Long,
    @SerialName("started_at") val startedAt: String,
    @SerialName("ended_at") val endedAt: String? = null,
    val duration: Double,
    val language: String,
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val device: RecordingDevice = RecordingDevice.Phone,
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val title: String = "",
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val kind: RecordingKind = RecordingKind.Meeting,
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val bookmarks: List<RecordingBookmarkWire> = emptyList(),
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val segments: List<RecordingSegmentWire> = emptyList(),
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val complete: Boolean = false,
    val calendar: RecordingCalendarHintWire? = null,
    val room: RecordingRoomUploadWire? = null,
    @SerialName("private") val privateMark: Boolean? = null,
    val transcription: RecordingTranscriptionMode? = null,
)

/**
 * Authoritative response from `PUT /api/v1/recordings/{id}`.
 * [transcription] is null on older managers that do not advertise `meeting_transcription`.
 */
@Serializable
data class RecordingPutResponse(
    val id: String = "",
    val revision: Long = 0,
    val status: RecordingPutStatus = RecordingPutStatus.UNKNOWN,
    val attendance: RecordingAttendance? = null,
    @SerialName("attendance_problem") val attendanceProblem: RecordingAttendanceProblem? = null,
    val name: String? = null,
    @SerialName("name_source") val nameSource: RecordingNameSource? = null,
    val transcription: RecordingTranscriptionMode? = null,
    @SerialName("transcription_problem") val transcriptionProblem: RecordingTranscriptionProblem? = null,
    val stop: Boolean = false,
)

/** Response from `PUT /api/v1/recordings/{id}/audio?at=<seconds>`: remaining missing `[from, to]` second spans. */
@Serializable
data class RecordingAudioPutResponse(
    val gaps: List<List<Double>> = emptyList(),
)

/** Request body for `POST /api/v1/recordings/{id}/segments` (incremental segment append). */
@Serializable
data class RecordingSegmentsAppendRequest(
    val base: Long,
    val revision: Long,
    val from: Int,
    val segments: List<RecordingSegmentWire>,
    val duration: Double? = null,
    @SerialName("ended_at") val endedAt: String? = null,
    @EncodeDefault(EncodeDefault.Mode.ALWAYS) val complete: Boolean = false,
)

/** Response from `POST /api/v1/recordings/{id}/segments`. */
@Serializable
data class RecordingSegmentsAppendResponse(
    val id: String = "",
    val revision: Long = 0,
    val next: Int = 0,
    val status: RecordingPutStatus = RecordingPutStatus.UNKNOWN,
)

/** One stored recording entry returned by `GET /api/v1/recordings` reconciliation. */
@Serializable
data class RecordingRemoteState(
    val id: String = "",
    val revision: Long = 0,
    val complete: Boolean = false,
    @SerialName("started_at") val startedAt: String = "",
    @SerialName("minutes_state") val minutesState: RecordingMinutesState? = null,
    @SerialName("trimmed_at") val trimmedAt: String? = null,
    val name: String? = null,
    @SerialName("name_source") val nameSource: RecordingNameSource? = null,
    val kind: RecordingKind? = null,
    val space: String? = null,
)

/** Reconciliation snapshot returned by `GET /api/v1/recordings`. */
@Serializable
data class RecordingSyncStateResponse(
    val days: Int = 14,
    @SerialName("audio_days") val audioDays: Int? = null,
    @SerialName("text_days") val textDays: Int? = null,
    val recordings: List<RecordingRemoteState> = emptyList(),
    val deleted: List<String> = emptyList(),
) {
    /** Exact audio retention window in days (`0` means forever), falling back to legacy [days]. */
    val effectiveAudioDays: Int get() = audioDays ?: days

    /** Exact transcript text retention window in days (`0` means forever), falling back to legacy [days]. */
    val effectiveTextDays: Int get() = textDays ?: days
}

/** Response from `DELETE /api/v1/recordings/{id}`. */
@Serializable
data class RecordingDeleteResponse(
    val deleted: Boolean = false,
)

/** Response from `POST /api/v1/recordings/{id}/stop`. */
@Serializable
data class RecordingStopResponse(
    val state: RecordingStopState = RecordingStopState.UNKNOWN,
)

/** Hub hello feature flag advertised while the Feishu meeting bot can join an owner-picked meeting (#32149). */
const val LARK_MEETING_JOIN_FEATURE = "lark_meeting_join"

/** One meeting currently being recorded on another device or by the Feishu meeting bot (`GET /api/v1/recordings?now=1`). */
@Serializable
data class RecordingNowWire(
    val id: String = "",
    val name: String = "",
    val device: RecordingDevice = RecordingDevice.UNKNOWN,
    @SerialName("started_at") val startedAt: String = "",
)

/** Response from `GET /api/v1/recordings?now=1`. Older hubs omit `now` and decode cleanly as an empty list. */
@Serializable
data class RecordingsNowResponse(
    val now: List<RecordingNowWire> = emptyList(),
)

/** Response from `POST /api/v1/bots/feishu/meetings/configure` (`docs/extensions/bots.md`). */
@Serializable
data class FeishuMeetingConfigureResponse(
    val ok: Boolean = false,
    val configured: Boolean = false,
    val published: Boolean = false,
    val skipped: Boolean = false,
    @SerialName("version_id") val versionId: String? = null,
    val issue: String? = null,
    val reason: String? = null,
    @SerialName("apply_url") val applyUrl: String? = null,
    @SerialName("material_apply_url") val materialApplyUrl: String? = null,
    @SerialName("console_url") val consoleUrl: String? = null,
)
