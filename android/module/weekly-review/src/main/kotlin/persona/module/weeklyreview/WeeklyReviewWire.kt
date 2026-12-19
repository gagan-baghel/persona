package persona.module.weeklyreview

import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

/**
 * Wire types for the weekly review module (`schema/wire/weekly-review.schema.json`, `docs/assistant/weekly-review.md`).
 * Unknown enum values decode cleanly to their `Unknown` case so newer hubs remain forward-compatible.
 */
@OptIn(ExperimentalSerializationApi::class)
internal val WeeklyReviewJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = true
}

enum class WeeklyReviewState(val wire: String) {
    Preparing("preparing"),
    Ready("ready"),
    Failed("failed"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewState = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewPageKind(val wire: String) {
    Summary("summary"),
    Highlights("highlights"),
    Done("done"),
    Stuck("stuck"),
    Effort("effort"),
    Rhythm("rhythm"),
    Next("next"),
    Sources("sources"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewPageKind = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewSource(val wire: String) {
    Todos("todos"),
    Assistant("assistant"),
    Conversations("conversations"),
    Agents("agents"),
    Chats("chats"),
    Knowledge("knowledge"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewSource = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewUnit(val wire: String) {
    Todos("todos"),
    Messages("messages"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewUnit = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewMeetingState(val wire: String) {
    Offered("offered"),
    Booked("booked"),
    Document("document"),
    Skipped("skipped"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewMeetingState = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewMeetingChoice(val wire: String) {
    Slot("slot"),
    Document("document"),
    Skip("skip"),
    Call("call"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewMeetingChoice = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewMeetingCall(val wire: String) {
    Ringing("ringing"),
    Answered("answered"),
    Missed("missed"),
    Ended("ended"),
    Notified("notified"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewMeetingCall = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

enum class WeeklyReviewCallMode(val wire: String) {
    Ring("ring"),
    Notify("notify"),
    Unknown("");

    companion object {
        fun parse(raw: String?): WeeklyReviewCallMode = entries.firstOrNull { it != Unknown && it.wire == raw } ?: Unknown
    }
}

@Serializable
data class WeeklyReviewItem(
    val text: String,
    val detail: String? = null,
    val project: String? = null,
    val at: String? = null,
)

@Serializable
data class WeeklyReviewMeasure(
    val label: String,
    val value: Int,
    @SerialName("unit") val rawUnit: String = "",
) {
    val unit: WeeklyReviewUnit get() = WeeklyReviewUnit.parse(rawUnit)
}

@Serializable
data class WeeklyReviewDay(
    val date: String,
    val hours: List<Int> = emptyList(),
)

@Serializable
data class WeeklyReviewSourceUse(
    @SerialName("source") val rawSource: String,
    val used: Boolean,
    val count: Int = 0,
    val note: String? = null,
) {
    val source: WeeklyReviewSource get() = WeeklyReviewSource.parse(rawSource)
}

@Serializable
data class WeeklyReviewPage(
    @SerialName("kind") val rawKind: String,
    val title: String,
    val lead: String? = null,
    val items: List<WeeklyReviewItem> = emptyList(),
    val more: Int = 0,
    val measures: List<WeeklyReviewMeasure> = emptyList(),
    val days: List<WeeklyReviewDay> = emptyList(),
    val script: String? = null,
) {
    val kind: WeeklyReviewPageKind get() = WeeklyReviewPageKind.parse(rawKind)
}

@Serializable
data class WeeklyReviewMeeting(
    @SerialName("state") val rawState: String,
    val slots: List<String> = emptyList(),
    val at: String? = null,
    @SerialName("todo_id") val todoId: String? = null,
    val minutes: Int = 30,
    @SerialName("call") val rawCall: String? = null,
) {
    val state: WeeklyReviewMeetingState get() = WeeklyReviewMeetingState.parse(rawState)
    val call: WeeklyReviewMeetingCall? get() = rawCall?.let(WeeklyReviewMeetingCall::parse)
}

@Serializable
data class WeeklyReviewMeetingPick(
    val choice: String,
    val at: String? = null,
) {
    companion object {
        fun slot(at: String) = WeeklyReviewMeetingPick(choice = WeeklyReviewMeetingChoice.Slot.wire, at = at)
        fun document() = WeeklyReviewMeetingPick(choice = WeeklyReviewMeetingChoice.Document.wire)
        fun skip() = WeeklyReviewMeetingPick(choice = WeeklyReviewMeetingChoice.Skip.wire)
        fun call() = WeeklyReviewMeetingPick(choice = WeeklyReviewMeetingChoice.Call.wire)
    }
}

@Serializable
data class WeeklyReview(
    val id: String,
    @SerialName("state") val rawState: String,
    val from: String,
    val to: String,
    val version: Int,
    val title: String,
    @SerialName("updated_at") val updatedAt: String,
    val pages: List<WeeklyReviewPage> = emptyList(),
    val sources: List<WeeklyReviewSourceUse> = emptyList(),
    val problem: String? = null,
    val meeting: WeeklyReviewMeeting? = null,
) {
    val state: WeeklyReviewState get() = WeeklyReviewState.parse(rawState)
}

@Serializable
data class WeeklyReviewSummary(
    val id: String,
    @SerialName("state") val rawState: String,
    val from: String,
    val to: String,
    val version: Int,
    val title: String,
    @SerialName("updated_at") val updatedAt: String,
) {
    val state: WeeklyReviewState get() = WeeklyReviewState.parse(rawState)
}

@Serializable
data class WeeklyReviewList(
    val reviews: List<WeeklyReviewSummary> = emptyList(),
)

@Serializable
data class WeeklyReviewSettingsSources(
    val todos: Boolean = true,
    val assistant: Boolean = true,
    val conversations: Boolean = true,
    val agents: Boolean = true,
    val chats: Boolean = true,
    val knowledge: Boolean = true,
)

@Serializable
data class WeeklyReviewSettings(
    val enabled: Boolean,
    val weekday: Int,
    val time: String,
    val sources: WeeklyReviewSettingsSources,
    @SerialName("call") val rawCall: String? = null,
) {
    val callMode: WeeklyReviewCallMode? get() = rawCall?.let(WeeklyReviewCallMode::parse)

    fun withCallMode(mode: WeeklyReviewCallMode): WeeklyReviewSettings = copy(rawCall = mode.wire)
}
