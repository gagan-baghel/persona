package persona.core.contracts.api

import persona.core.contracts.CoreText.Key
import persona.core.contracts.CoreText
import persona.core.contracts.HubScope
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.generated.LarkCalendarGrant
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoin
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkUpcomingMeetings
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Transient
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonObject

/** The kinds of the knowledge base, in the order the list offers them (docs/assistant/knowledge.md). */
@Serializable
enum class KnowledgeKind(val title: CoreText) {
    @SerialName("projects") Projects(CoreText.of(Key.KnowledgeProjects)),
    @SerialName("chats") Chats(CoreText.of(Key.KnowledgeChats)),
    @SerialName("people") People(CoreText.of(Key.KnowledgePeople)),
    @SerialName("docs") Docs(CoreText.of(Key.KnowledgeDocs)),
    @SerialName("meetings") Meetings(CoreText.of(Key.KnowledgeMeetings)),
    @SerialName("events") Events(CoreText.of(Key.KnowledgeEvents)),
    @SerialName("recordings") Recordings(CoreText.of(Key.KnowledgeRecordings)),
    @SerialName("topics") Topics(CoreText.of(Key.KnowledgeTopics));

    val wire: String get() = name.lowercase()
    companion object {
        fun fromWire(value: String): KnowledgeKind? = entries.firstOrNull { it.wire == value }
    }
}

@Serializable
data class KnowledgeEntry(
    val kind: String,
    val id: String,
    val name: String,
    @SerialName("one_line") val oneLine: String? = null,
    val importance: String? = null,
    val relevance: Int = 0,
    val tags: List<String>? = null,
    val updated: String? = null,
    val extra: String? = null,
    /** A document's, meeting's or event's connector; null on other kinds and from an older hub. */
    val source: String? = null,
    /** A recording's imported meeting, as the meetings list has its id; null before a match and from an older hub. */
    @SerialName("meeting_id") val meetingId: String? = null,
    /** A recording whose in-flight state nothing can settle, and why ([RecordingPaused]); null when it is not paused. */
    val paused: RecordingPaused? = null,
    /** Client-only: the imported meeting this recording stands for in the merged Meetings list. */
    @Transient val imported: KnowledgeEntry? = null,
    /** A project's parent as it shows (#12927); null at the top level and from an older hub. Read only on Android. */
    val parent: String? = null,
    /** A project's milestone flags (#12927); null without any and from an older hub. Read only on Android. */
    val milestones: List<KnowledgeMilestone>? = null,
) {
    val key: String get() = "$kind/$id"
}

@Serializable
data class KnowledgeList(val items: List<KnowledgeEntry> = emptyList(), val tags: List<String>? = null)

@Serializable
data class KnowledgeDetail(
    val kind: String,
    val id: String,
    val path: String,
    val meta: JsonObject? = null,
    val summary: String? = null,
    val log: List<String>? = null,
    val recent: String? = null,
    val links: List<KnowledgeEntry>? = null,
    /** Links the user removed by hand (`meta.excluded`), named as [links] are: Persona leaves them out until allowed again. */
    val removed: List<KnowledgeEntry>? = null,
    /** A recording's transcript (recordings only); the same text as [recent], kept apart line by line. */
    val segments: List<KnowledgeSegment>? = null,
    /** A recording's meeting minutes, once the hub wrote them (#2738, docs/assistant/meeting-minutes.md); `meta.minutes_state` says where newer ones stand. */
    val minutes: RecordingMinutes? = null,
    /** A topic's knowledge points (topics only, docs/assistant/knowledge.md "Topics"). */
    val points: List<TopicPoint>? = null,
    /** A recording whose in-flight state nothing can settle, and why ([RecordingPaused]); null when it is not paused. */
    val paused: RecordingPaused? = null,
    /** Persona's attendance role when carried directly on a recording detail; `meta.attendance` is the primary wire home. */
    val attendance: String? = null,
)

/**
 * Why a recording's in-flight state (an upload not complete, minutes or a day recap pending, a transcription on the
 * hub) is not moving: the hub's `paused` on a recording's list entry and detail, derived when read and never stored
 * (#13407). A closed set: a reason this app does not know reads as [Unknown], never as one it does.
 */
@Serializable(with = RecordingPausedSerializer::class)
enum class RecordingPaused(val wire: String) {
    /** `module_off`: the recording module is off on this hub, so nothing takes the recording up until it is back. */
    ModuleOff("module_off"),
    /** A reason a newer hub names; the page says nothing it cannot stand behind and behaves as before. */
    Unknown("unknown");

    companion object {
        fun fromWire(value: String): RecordingPaused = entries.firstOrNull { it != Unknown && it.wire == value } ?: Unknown
    }
}

object RecordingPausedSerializer : KSerializer<RecordingPaused> {
    override val descriptor = PrimitiveSerialDescriptor("persona.core.contracts.api.RecordingPaused", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): RecordingPaused = RecordingPaused.fromWire(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: RecordingPaused) = encoder.encodeString(value.wire)
}

/** A source a knowledge point was said in; [day] is YYYY-MM-DD. */
@Serializable
data class TopicSource(val kind: String = "", val id: String = "", val day: String? = null)

/**
 * One knowledge point of a topic. [path] is the subtopics below the topic, outermost first (0 to 2); [kind] is concept,
 * decision, practice, pitfall, fact or question, and the hub may add more; [why] is a decision's reason or a pitfall's
 * cause; [confirmed] is the day it was last confirmed (YYYY-MM-DD).
 */
@Serializable
data class TopicPoint(
    val id: String = "",
    val path: List<String>? = null,
    val kind: String = "",
    val text: String = "",
    val why: String? = null,
    val sources: List<TopicSource>? = null,
    @SerialName("when") val confirmed: String? = null,
)

/**
 * A recording's minutes as the hub wrote them (docs/assistant/meeting-minutes.md "Field contract"). Every item's [MinutesItem.at]
 * is seconds from the recording's start, the clock of [KnowledgeSegment.start]. Sections with nothing in them are empty.
 */
@Serializable
data class RecordingMinutes(
    /** Increases each time they are rewritten; sent back when confirming to-dos. */
    val version: Int = 0,
    /** The recording revision they were made from: below `meta.revision` while newer ones are being written. */
    val revision: Int = 0,
    val title: String? = null,
    /** "2026-11-10 14:00–15:10", in the user's time zone: shown only when [start] / [end] are missing (an older hub). */
    @SerialName("when") val time: String? = null,
    /** RFC 3339 with the user's offset (#4713); the app formats them itself. */
    val start: String? = null,
    val end: String? = null,
    val where: String? = null,
    val attendees: List<String> = emptyList(),
    val points: List<MinutesItem> = emptyList(),
    val decisions: List<MinutesItem> = emptyList(),
    val actions: List<MinutesAction> = emptyList(),
    val open: List<MinutesItem> = emptyList(),
    /** The transcript was too long and its end wasn't read. */
    val partial: Boolean = false,
    /** The same minutes as Markdown: what Copy sends. */
    val markdown: String = "",
) {
    val isEmpty: Boolean get() = points.isEmpty() && decisions.isEmpty() && actions.isEmpty() && open.isEmpty()
}

/** A key point, decision or open question; [who] only when the transcript or the calendar supports it. */
@Serializable
data class MinutesItem(val text: String = "", val at: Double? = null, val who: String? = null)

/** An action item: a suggested to-do until the user confirms it, then [todoId]. [by] is the deadline as spoken; [dueDate] only when it resolves to one date. */
@Serializable
data class MinutesAction(
    val id: String = "",
    val who: String? = null,
    val what: String = "",
    val by: String? = null,
    @SerialName("due_date") val dueDate: String? = null,
    val at: Double? = null,
    @SerialName("todo_id") val todoId: String? = null,
) {
    val added: Boolean get() = !todoId.isNullOrBlank()
}

/**
 * One line of a recording's transcript: [start] and [end] are seconds from the recording's `started_at`. [echo]: the line
 * is Persona's own answer as the meeting's microphone heard it (#5905, docs/assistant/meeting-minutes.md "Persona's echo"),
 * kept on the hub but not what the meeting said.
 */
@Serializable
data class KnowledgeSegment(val start: Double = 0.0, val end: Double = 0.0, val text: String = "", val echo: Boolean = false)

/** [agents]: the live, non-assistant sessions working in a project's code directories (projects only). */
@Serializable
data class KnowledgeDetailResponse(
    val detail: KnowledgeDetail,
    val agents: List<Session>? = null,
    /** A project's place in the project tree (#12927); null from an older hub. */
    val tree: KnowledgeProjectTree? = null,
    /** Places in the entry matching `?q=` when opened from a search; null when no query was sent. */
    val matches: List<KnowledgeMatch>? = null,
    /** A chat's Inbox items (`GET /api/v1/kb/chats/{id}`, #15356); null when none or on non-chat kinds. */
    val inbox: List<KnowledgeChatInboxItem>? = null,
)

/** One place in an entry matching `?q=` on `GET /api/v1/kb/{kind}/{id}?q=`. */
@Serializable
data class KnowledgeMatch(
    val path: String = "",
    val n: Int = 0,
    val line: String = "",
    val day: String? = null,
    val before: List<String>? = null,
    val after: List<String>? = null,
)

/** One row of a chat's recent messages held by an Inbox item (`KBChatInboxLine`). */
@Serializable
data class KnowledgeChatInboxLine(
    val day: String = "",
    val line: String = "",
)

/** The Inbox section an open chat Inbox item sits in (`KBChatInboxStatus`); unknown future values decode to [Unknown]. */
@Serializable(with = KnowledgeChatInboxStatusSerializer::class)
enum class KnowledgeChatInboxStatus(val wire: String) {
    Action("action"),
    Working("working"),
    Fyi("fyi"),
    Noise("noise"),
    Unknown("unknown");

    companion object {
        fun fromWire(value: String): KnowledgeChatInboxStatus =
            entries.firstOrNull { it != Unknown && it.wire == value.trim().lowercase() } ?: Unknown
    }
}

object KnowledgeChatInboxStatusSerializer : KSerializer<KnowledgeChatInboxStatus> {
    override val descriptor = PrimitiveSerialDescriptor("persona.core.contracts.api.KnowledgeChatInboxStatus", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): KnowledgeChatInboxStatus = KnowledgeChatInboxStatus.fromWire(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: KnowledgeChatInboxStatus) = encoder.encodeString(value.wire)
}

/** An Inbox item's tier on a chat knowledge page (`KBChatInboxItem.tier`); unknown future values decode to [Unknown]. */
@Serializable(with = KnowledgeChatInboxTierSerializer::class)
enum class KnowledgeChatInboxTier(val wire: String) {
    Action("action"),
    Working("working"),
    Fyi("fyi"),
    Noise("noise"),
    Unknown("unknown");

    companion object {
        fun fromWire(value: String): KnowledgeChatInboxTier =
            entries.firstOrNull { it != Unknown && it.wire == value.trim().lowercase() } ?: Unknown
    }
}

object KnowledgeChatInboxTierSerializer : KSerializer<KnowledgeChatInboxTier> {
    override val descriptor = PrimitiveSerialDescriptor("persona.core.contracts.api.KnowledgeChatInboxTier", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): KnowledgeChatInboxTier = KnowledgeChatInboxTier.fromWire(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: KnowledgeChatInboxTier) = encoder.encodeString(value.wire)
}

/** An Inbox item listed on a chat's knowledge page (`GET /api/v1/kb/chats/{id}`, #15356). */
@Serializable
data class KnowledgeChatInboxItem(
    val id: String,
    val title: String = "",
    val tier: KnowledgeChatInboxTier? = null,
    val status: KnowledgeChatInboxStatus? = null,
    val summary: String? = null,
    val preview: String? = null,
    @SerialName("updated_at") val updatedAt: String = "",
    @SerialName("done_at") val doneAt: String? = null,
    val messages: List<KnowledgeChatInboxLine>? = null,
)

/** Acceptance state of a project milestone (`open` | `accepted` | `not_accepted`); unknown values decode to [Unknown]. */
@Serializable(with = KnowledgeMilestoneStateSerializer::class)
enum class KnowledgeMilestoneState(val wire: String) {
    Open("open"),
    Accepted("accepted"),
    NotAccepted("not_accepted"),
    Unknown("unknown");

    companion object {
        fun fromWire(value: String): KnowledgeMilestoneState =
            entries.firstOrNull { it != Unknown && it.wire == value.trim().lowercase() } ?: Unknown
    }
}

object KnowledgeMilestoneStateSerializer : KSerializer<KnowledgeMilestoneState> {
    override val descriptor = PrimitiveSerialDescriptor("persona.core.contracts.api.KnowledgeMilestoneState", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): KnowledgeMilestoneState = KnowledgeMilestoneState.fromWire(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: KnowledgeMilestoneState) = encoder.encodeString(value.wire)
}

/** A milestone flag on a project (#12927); every field optional so a later field or a damaged flag never fails a list. */
@Serializable
data class KnowledgeMilestone(
    val id: String? = null,
    val title: String? = null,
    val target: String? = null,
    val state: KnowledgeMilestoneState? = null,
)

/** Single-milestone mutation on `PUT /api/v1/kb/projects/{id}` (`kb.MilestoneEdit`). */
@Serializable
data class KnowledgeMilestoneEdit(
    val id: String? = null,
    val title: String? = null,
    val target: String? = null,
    val state: KnowledgeMilestoneState? = null,
    val remove: Boolean? = null,
)

/** Undo payload returned by `PUT /api/v1/kb/projects/{id}` when a tree parent or milestone edit succeeds. */
@Serializable
data class KnowledgeProjectTreeUndo(
    val parent: String? = null,
    val milestones: List<KnowledgeMilestone>? = null,
)

/** Response body of `PUT /api/v1/kb/{kind}/{id}`. */
@Serializable
data class KnowledgeUpdateResponse(
    val id: String = "",
    val undo: KnowledgeProjectTreeUndo? = null,
    val tree: KnowledgeProjectTree? = null,
)

/** A project as the tree names it: a parent, one above it, one under it. */
@Serializable
data class KnowledgeProjectRef(val id: String = "", val name: String? = null, val status: String? = null, val children: Int? = null)

/** `tree` of a project's detail (`GET /api/v1/kb/projects/{id}`, #12927). */
@Serializable
data class KnowledgeProjectTree(
    val parent: KnowledgeProjectRef? = null,
    val ancestors: List<KnowledgeProjectRef>? = null,
    val children: List<KnowledgeProjectRef>? = null,
    val milestones: List<KnowledgeMilestone>? = null,
    @SerialName("parent_locked") val parentLocked: Boolean = false,
    val depth: Int? = null,
)

/** Kind of a lesson learned from accepted project tasks (`server/internal/kb/project_lessons.go`). */
@Serializable(with = ProjectLessonKindSerializer::class)
enum class ProjectLessonKind(val wire: String) {
    RepeatedMistake("repeated_mistake"),
    MissingContext("missing_context"),
    WastedStep("wasted_step"),
    Improvement("improvement"),
    Unknown("unknown");

    companion object {
        fun fromWire(value: String): ProjectLessonKind =
            entries.firstOrNull { it != Unknown && it.wire == value.trim().lowercase() } ?: Unknown
    }
}

object ProjectLessonKindSerializer : KSerializer<ProjectLessonKind> {
    override val descriptor = PrimitiveSerialDescriptor("persona.core.contracts.api.ProjectLessonKind", PrimitiveKind.STRING)
    override fun deserialize(decoder: Decoder): ProjectLessonKind = ProjectLessonKind.fromWire(decoder.decodeString())
    override fun serialize(encoder: Encoder, value: ProjectLessonKind) = encoder.encodeString(value.wire)
}

/** A to-do that taught a project lesson. */
@Serializable
data class ProjectLessonSource(
    @SerialName("todo_id") val todoId: String = "",
    val title: String? = null,
)

/** One lesson learned from accepted tasks on a project (`GET /api/v1/kb/projects/{id}/lessons`). */
@Serializable
data class ProjectLesson(
    val id: String,
    val kind: ProjectLessonKind = ProjectLessonKind.Unknown,
    val text: String = "",
    val seen: Int = 1,
    @SerialName("first_seen_at") val firstSeenAt: String? = null,
    @SerialName("last_seen_at") val lastSeenAt: String? = null,
    val stale: Boolean = false,
    val edited: Boolean = false,
    val sources: List<ProjectLessonSource> = emptyList(),
)

/** Response of `GET`/`PUT`/`DELETE /api/v1/kb/projects/{id}/lessons[/{lesson}]`. */
@Serializable
data class ProjectLessonsList(
    val enabled: Boolean = false,
    val lessons: List<ProjectLesson> = emptyList(),
)

/** Outcome of editing or deleting a project lesson, distinguishing `409 lesson_changed` with its refreshed list. */
sealed interface ProjectLessonMutationResult {
    val list: ProjectLessonsList
    data class Updated(override val list: ProjectLessonsList) : ProjectLessonMutationResult
    data class ChangedElsewhere(override val list: ProjectLessonsList) : ProjectLessonMutationResult
}

/**
 * Tagging and manual edits (`PUT /api/v1/kb/{kind}/{id}`); the hub keeps them over its automatic writes. Only fields
 * that are non-null go on the wire; explicit empty values (such as `pinned = ""`, `parent = ""`, or empty [tags])
 * clear the corresponding field on the hub.
 */
@Serializable
data class KnowledgeUpdate(
    val importance: String? = null,
    val relevance: Int? = null,
    val tags: List<String>? = null,
    val status: String? = null,
    @SerialName("project_kind") val projectKind: String? = null,
    /** Topic or project display name (`PUT /api/v1/kb/{kind}/{id}`); locked once set by hand. */
    val name: String? = null,
    /** One-line description (`PUT /api/v1/kb/topics/{id}`); locked once set by hand. */
    val note: String? = null,
    /** Aliases to add to a topic or project (`PUT /api/v1/kb/topics/{id}`). */
    val aliases: List<String>? = null,
    /** Aliases to remove from a topic or project (`PUT /api/v1/kb/topics/{id}`). */
    @SerialName("remove_aliases") val removeAliases: List<String>? = null,
    /** Confirmed facts (`meta.pinned`); omitted preserves, explicit empty string clears. */
    val pinned: String? = null,
    /** People links to remove (`remove_people`). */
    @SerialName("remove_people") val removePeople: List<String>? = null,
    /** Chat links to remove (`remove_chats`). */
    @SerialName("remove_chats") val removeChats: List<String>? = null,
    /** Project links to remove (`remove_projects`). */
    @SerialName("remove_projects") val removeProjects: List<String>? = null,
    /** With a relationship removal: true also locks both lists (`locked_fields`); false excludes only the removed link. */
    @SerialName("lock_lists") val lockLists: Boolean? = null,
    /** Previously removed people links allowed again (`allow_people`). */
    @SerialName("allow_people") val allowPeople: List<String>? = null,
    /** Previously removed chat links allowed again (`allow_chats`). */
    @SerialName("allow_chats") val allowChats: List<String>? = null,
    /** Previously removed project links allowed again (`allow_projects`). */
    @SerialName("allow_projects") val allowProjects: List<String>? = null,
    /** Project tree parent slug (`""` moves to the top level). */
    val parent: String? = null,
    /** Full replacement list of project milestones (used by Undo). */
    val milestones: List<KnowledgeMilestone>? = null,
    /** Single milestone add, edit, or removal (`milestone`). */
    val milestone: KnowledgeMilestoneEdit? = null,
)

@Serializable
data class KnowledgeHit(val path: String, val line: String)

@Serializable
data class KnowledgeSearch(val hits: List<KnowledgeHit> = emptyList())

/** One meeting hand-off as the hub keeps it, in `detail.meta.handoffs` and the write's answer (#8852). */
@Serializable
data class MeetingHandoff(
    val id: String,
    val at: String,
    @SerialName("machine_id") val machineId: String,
    @SerialName("session_id") val sessionId: String,
    val title: String? = null,
    val transcript: Boolean? = null,
    /** `sent`, or `failed` with [problem]. */
    val state: String,
    val problem: String? = null,
)

/** The owner's choices for `POST /api/v1/recordings/{id}/handoff`; text and transcript are always on the wire. */
@Serializable
data class MeetingHandoffRequest(
    @SerialName("machine_id") val machineId: String,
    @SerialName("session_id") val sessionId: String,
    val title: String,
    val text: String,
    val transcript: Boolean,
)

/**
 * Persona's live speaking role in a hub-hosted online meeting (`participant` / `listener`, #27632, #28521).
 * Other recording attendance values (`off`, `notes`, or unknown hub strings) parse as null.
 */
enum class MeetingAttendanceRole(val wire: String) {
    Participant("participant"),
    Listener("listener");

    companion object {
        fun fromWire(value: String?): MeetingAttendanceRole? = when (value?.trim()?.lowercase()) {
            "participant" -> Participant
            "listener" -> Listener
            else -> null
        }
    }
}

/** Room status carried on `GET /api/v1/recordings/{id}/live?parts=room`. */
@Serializable
data class MeetingLiveRoom(
    val state: String? = null,
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
) {
    val isEnded: Boolean get() = state?.trim()?.lowercase() in setOf("ended", "deleted")
}

/**
 * Snapshot of a live meeting's attendance and room speaking capability from
 * `GET /api/v1/recordings/{id}/live?parts=room` or `PUT /api/v1/recordings/{id}/attendance` (#28521).
 * Every field is nullable/defaulted so older hubs or future wire values decode without error.
 */
@Serializable
data class MeetingLiveRoomState(
    val attendance: String? = null,
    @SerialName("can_speak") val canSpeak: Boolean? = null,
    @SerialName("speak_unavailable") val speakUnavailable: String? = null,
    val room: MeetingLiveRoom? = null,
    val revs: Map<String, Long>? = null,
) {
    val role: MeetingAttendanceRole? get() = MeetingAttendanceRole.fromWire(attendance)
    val roomRev: Long? get() = revs?.get("room")
    val roomEnded: Boolean? get() = room?.state?.takeIf { it.isNotBlank() }?.let { room.isEnded }
}

/** Request body for `PUT /api/v1/recordings/{id}/attendance`. */
@Serializable
data class MeetingAttendanceRequest(
    val attendance: String,
)

/** An immutable repository belongs to exactly one pairing generation. */
interface KnowledgeRepository {
    val scope: HubScope
    suspend fun list(kind: KnowledgeKind, tag: String? = null): KnowledgeList
    suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail
    suspend fun search(query: String): List<KnowledgeHit>

    /** The detail together with the Agents working on it; repositories without them answer the detail alone. */
    suspend fun entry(kind: KnowledgeKind, id: String): KnowledgeDetailResponse = KnowledgeDetailResponse(detail(kind, id))

    /** Reads an entry's detail with an optional search query (`GET /api/v1/kb/{kind}/{id}?q=`), decoding `matches` and `inbox`. */
    suspend fun entryWithQuery(kind: KnowledgeKind, id: String, query: String?): KnowledgeDetailResponse = entry(kind, id)

    /** Saves hand-made tagging; see [KnowledgeUpdate]. */
    suspend fun update(kind: KnowledgeKind, id: String, update: KnowledgeUpdate): Unit =
        throw UnsupportedOperationException("Knowledge tagging unavailable")

    /** Saves manual edits (`PUT /api/v1/kb/{kind}/{id}`) and returns the hub's response (`id`, optional `undo` and `tree`). */
    suspend fun updateEntry(kind: KnowledgeKind, id: String, update: KnowledgeUpdate): KnowledgeUpdateResponse =
        KnowledgeUpdateResponse(id = id).also { update(kind, id, update) }

    /** Reads a project's lessons learned from accepted tasks (`GET /api/v1/kb/projects/{id}/lessons`). */
    suspend fun projectLessons(projectId: String): ProjectLessonsList =
        throw UnsupportedOperationException("Project lessons unavailable")

    /** Updates one project lesson's text (`PUT /api/v1/kb/projects/{id}/lessons/{lesson}`); handles `409 lesson_changed`. */
    suspend fun editProjectLesson(projectId: String, lessonId: String, text: String): ProjectLessonMutationResult =
        throw UnsupportedOperationException("Project lessons unavailable")

    /** Deletes one project lesson (`DELETE /api/v1/kb/projects/{id}/lessons/{lesson}`); handles `409 lesson_changed`. */
    suspend fun deleteProjectLesson(projectId: String, lessonId: String): ProjectLessonMutationResult =
        throw UnsupportedOperationException("Project lessons unavailable")

    /** Asks for a recording's minutes, new or again (`POST /api/v1/recordings/{id}/minutes`, #2738): `409` while its transcript isn't complete. */
    suspend fun makeMinutes(id: String): Unit = throw UnsupportedOperationException("Minutes unavailable")

    /**
     * Makes the minutes' [actions] (their ids) to-dos (`POST /api/v1/recordings/{id}/minutes/todos`): [version] is the minutes'
     * as shown; `409 minutes_stale` when they were rewritten since (read them again first).
     */
    suspend fun addMinutesTodos(id: String, version: Int, actions: List<String>): Unit = throw UnsupportedOperationException("Minutes unavailable")

    /** Hands a finished recording to an Agent; the answer is the try the hub kept, sent or failed. */
    suspend fun handOff(id: String, request: MeetingHandoffRequest): MeetingHandoff =
        throw UnsupportedOperationException("Meeting handoff unavailable")

    /** Whether background knowledge-point topic curation (`kb_topics` on `GET /api/v1/assistant`) is enabled. */
    suspend fun topicsCurationEnabled(): Boolean =
        throw UnsupportedOperationException("Topics curation unavailable")

    /** Enables or disables background knowledge-point topic curation (`PUT /api/v1/assistant` with `kb_topics`). */
    suspend fun setTopicsCurationEnabled(enabled: Boolean): Boolean =
        throw UnsupportedOperationException("Topics curation unavailable")

    /** Reads a live meeting's room state, attendance role and speaking capability (`GET /api/v1/recordings/{id}/live?parts=room`, #28521). */
    suspend fun liveMeetingRoom(id: String): MeetingLiveRoomState =
        throw UnsupportedOperationException("Live meeting room unavailable")

    /** Switches Persona's live attendance role (`PUT /api/v1/recordings/{id}/attendance`, #28521). */
    suspend fun setMeetingAttendance(id: String, role: MeetingAttendanceRole): MeetingLiveRoomState =
        throw UnsupportedOperationException("Meeting attendance unavailable")

    /** Creates or replaces a phone recording's state on the hub (`PUT /api/v1/recordings/{id}`, #4051). */
    suspend fun putRecording(id: String, upload: RecordingUploadRequest): RecordingPutResponse =
        throw UnsupportedOperationException("Recording upload unavailable")

    /**
     * Uploads raw 16 kHz mono PCM16 audio for a hub-transcribed meeting recording at offset [atSeconds]
     * (`PUT /api/v1/recordings/{id}/audio?at=`, #4051). Returns the remaining missing spans.
     */
    suspend fun putRecordingAudio(id: String, atSeconds: Double, pcm16Bytes: ByteArray): RecordingAudioPutResponse =
        throw UnsupportedOperationException("Recording audio upload unavailable")

    /** Appends transcript segments by position (`POST /api/v1/recordings/{id}/segments`). */
    suspend fun appendRecordingSegments(id: String, append: RecordingSegmentsAppendRequest): RecordingSegmentsAppendResponse =
        throw UnsupportedOperationException("Recording segments append unavailable")

    /** Reads recording sync reconciliation state and retention windows (`GET /api/v1/recordings`). */
    suspend fun recordingStates(): RecordingSyncStateResponse =
        throw UnsupportedOperationException("Recording sync unavailable")

    /** Deletes a recording from the hub and leaves a tombstone (`DELETE /api/v1/recordings/{id}`). */
    suspend fun deleteRecording(id: String): Boolean =
        throw UnsupportedOperationException("Recording delete unavailable")

    /** Requests the hub to stop an active meeting recording (`POST /api/v1/recordings/{id}/stop`). */
    suspend fun stopRecording(id: String): RecordingStopResponse =
        throw UnsupportedOperationException("Recording stop unavailable")

    /** Reads meetings currently being recorded on any device or by the Feishu meeting bot (`GET /api/v1/recordings?now=1`). */
    suspend fun recordingsNow(): RecordingsNowResponse = RecordingsNowResponse()

    /** Reads today's upcoming Feishu video meetings (`GET /api/v1/meetings/lark/upcoming`, #32149). */
    suspend fun larkUpcomingMeetings(): LarkUpcomingMeetings =
        throw UnsupportedOperationException("Lark meeting join unavailable")

    /** Starts one-tap Feishu calendar authorization (`POST /api/v1/meetings/lark/calendar-grant`, #32149). */
    suspend fun larkCalendarGrant(): LarkCalendarGrant =
        throw UnsupportedOperationException("Lark calendar grant unavailable")

    /** Sends the Feishu meeting bot into one meeting the owner picked (`POST /api/v1/meetings/lark/join`, #32149). */
    suspend fun joinLarkMeeting(request: LarkMeetingJoinRequest): LarkMeetingJoin =
        throw UnsupportedOperationException("Lark meeting join unavailable")

    /** Polls a waiting or active Feishu meeting join (`GET /api/v1/meetings/lark/join/{recording_id}`, #32149). */
    suspend fun larkMeetingJoinStatus(recordingId: LarkJoinRecordingID): LarkMeetingJoin =
        throw UnsupportedOperationException("Lark meeting join unavailable")

    /** Enables meeting permissions on the paired Feishu bot (`POST /api/v1/bots/feishu/meetings/configure`, #32149). */
    suspend fun configureFeishuMeetingPermissions(): FeishuMeetingConfigureResponse =
        throw UnsupportedOperationException("Feishu meeting permissions unavailable")
}

/** The composition root clears this before disposing a pairing's HTTP client. */
interface KnowledgeConnection {
    val current: StateFlow<KnowledgeRepository?>
    /** Hub push events for this pairing (such as `meeting_live` and `hello` on reconnect); empty when not wired. */
    val events: Flow<ServerEvent> get() = emptyFlow()
}
