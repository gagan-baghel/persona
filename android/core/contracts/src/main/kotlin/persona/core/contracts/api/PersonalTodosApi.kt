package persona.core.contracts.api

import java.time.LocalDate
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoBoardDue
import persona.core.contracts.generated.TodoID

object PersonalTodosModule {
    const val ID = "personal-todos"
    const val FEATURE = "module.personal-todos"
}

/** The module must be running on the selected manager before its routes can be used. */
val HubManager.hasPersonalTodos: Boolean
    get() = online && moduleFeatures?.contains(PersonalTodosModule.FEATURE) == true

interface PersonalTodosApi {
    suspend fun list(manager: TaskManagerID): PersonalTodoPage
    suspend fun detail(manager: TaskManagerID, id: TodoID): PersonalTodoItem
    suspend fun create(manager: TaskManagerID, input: PersonalTodoCreate): PersonalTodoItem
    suspend fun patch(manager: TaskManagerID, id: TodoID, input: PersonalTodoPatch): PersonalTodoItem
    suspend fun delete(manager: TaskManagerID, id: TodoID)
    suspend fun markSomeday(manager: TaskManagerID, id: TodoID, until: String? = null): PersonalTodoItem
    suspend fun clearSomeday(manager: TaskManagerID, id: TodoID): PersonalTodoItem
    suspend fun restore(manager: TaskManagerID, id: TodoID): PersonalTodoItem
    suspend fun calendar(manager: TaskManagerID, query: PersonalTodoCalendarQuery): PersonalTodoCalendar
    suspend fun delegate(manager: TaskManagerID, id: TodoID): TaskAddress
    suspend fun handoffOffers(manager: TaskManagerID, id: TodoID, allConversations: Boolean = false): PersonalTodoHandoffOffers
    suspend fun handoff(manager: TaskManagerID, id: TodoID, input: PersonalTodoHandoffInput): PersonalTodoHandoffReceipt
}

@Serializable
data class PersonalTodoPage(val items: List<PersonalTodoItem> = emptyList(), val due: TodoBoardDue? = null)

@Serializable
data class PersonalTodoItem(
    val id: TodoID,
    val title: String,
    val notes: String = "",
    @SerialName("created_at") val createdAt: String,
    @SerialName("updated_at") val updatedAt: String,
    @SerialName("done_at") val doneAt: String? = null,
    @SerialName("due_at") val dueAt: String? = null,
    @SerialName("due_date") val dueDate: String? = null,
    @SerialName("remind_at") val remindAt: String? = null,
    @SerialName("reminded_at") val remindedAt: String? = null,
    val priority: PersonalTodoPriority = PersonalTodoPriority.Normal,
    @SerialName("someday_until") val somedayUntil: String? = null,
    @SerialName("restored_at") val restoredAt: String? = null,
    /** A historical item also managed in Tasks. Only its schedule is editable here. */
    @SerialName("schedule_only") val scheduleOnly: Boolean = false,
    val section: String? = null,
    val checklist: List<PersonalTodoStep> = emptyList(),
    val handoffs: List<PersonalTodoHandoff> = emptyList(),
    @SerialName("linked_tasks") val linkedTasks: List<LinkedTask> = emptyList(),
) {
    @Serializable
    data class LinkedTask(val id: TaskID, val title: TaskTitle, val phase: CoreTaskPhase) {
        fun address(manager: TaskManagerID): TaskAddress = TaskAddress(manager, id)
    }
}

@JvmInline
@Serializable
value class PersonalTodoStepID(val raw: String)

@Serializable
data class PersonalTodoStep(val id: PersonalTodoStepID, val title: String, val done: Boolean)

@Serializable(with = PersonalTodoPriority.Serializer::class)
enum class PersonalTodoPriority(val wire: String) {
    Normal(""), High("high"), Low("low"), Unknown("unknown");

    internal object Serializer : KSerializer<PersonalTodoPriority> {
        override val descriptor = PrimitiveSerialDescriptor("persona.personalTodoPriority", PrimitiveKind.STRING)

        override fun deserialize(decoder: Decoder): PersonalTodoPriority {
            val wire = decoder.decodeString()
            return entries.firstOrNull { it.wire == wire } ?: Unknown
        }

        override fun serialize(encoder: Encoder, value: PersonalTodoPriority) = encoder.encodeString(value.wire)
    }
}

/** Omitted fields preserve the current value. Use [FieldUpdate.Clear] to clear dates and reminders. */
@Serializable
data class PersonalTodoPlan(
    @SerialName("due_at") val dueAt: FieldUpdate<String>? = null,
    @SerialName("due_date") val dueDate: FieldUpdate<String>? = null,
    @SerialName("remind_at") val remindAt: FieldUpdate<String>? = null,
    val priority: PersonalTodoPriority? = null,
    val section: String? = null,
    val checklist: List<PersonalTodoStep>? = null,
)

data class PersonalTodoCreate(val title: String, val notes: String? = null, val plan: PersonalTodoPlan = PersonalTodoPlan())

data class PersonalTodoPatch(
    val title: String? = null,
    val notes: String? = null,
    val done: Boolean? = null,
    val plan: PersonalTodoPlan = PersonalTodoPlan(),
)

/** The upper civil date is exclusive. The manager chooses the time zone. */
data class PersonalTodoCalendarQuery(val from: LocalDate, val to: LocalDate, val showDone: Boolean = false)

@Serializable
data class PersonalTodoCalendar(@SerialName("time_zone") val timeZone: String, val entries: List<Entry>) {
    @Serializable
    data class Entry(
        val id: TodoID,
        val title: String,
        val day: String,
        @SerialName("due_at") val dueAt: String? = null,
        @SerialName("all_day") val allDay: Boolean,
        val done: Boolean,
        val reminding: Boolean,
        @SerialName("schedule_only") val scheduleOnly: Boolean = false,
    )
}

@Serializable
data class PersonalTodoSession(
    @SerialName("machine_id") val machineId: MachineID,
    @SerialName("session_id") val sessionId: SessionID,
)

@Serializable
data class PersonalTodoHandoff(
    @SerialName("machine_id") val machineId: MachineID,
    @SerialName("session_id") val sessionId: SessionID,
    val kind: Kind = Kind.Unknown,
    val title: String? = null,
    val at: String,
) {
    @Serializable
    enum class Kind {
        @SerialName("main") Main,
        @SerialName("conversation") Conversation,
        @SerialName("agent") Agent,
        Unknown,
    }
}

@Serializable
data class PersonalTodoHandoffOffers(
    val main: PersonalTodoSession? = null,
    val presets: List<Preset> = emptyList(),
    val targets: List<Target> = emptyList(),
    val more: Int,
    val conversations: List<Target> = emptyList(),
    @SerialName("more_conversations") val moreConversations: Int? = null,
) {
    @Serializable
    data class Preset(val id: String, val title: String, val ask: String)

    @Serializable
    data class Target(
        @SerialName("machine_id") val machineId: MachineID,
        @SerialName("session_id") val sessionId: SessionID,
        val title: String,
        val machine: String? = null,
        @SerialName("active_at") val activeAt: String,
    ) {
        val session: PersonalTodoSession get() = PersonalTodoSession(machineId, sessionId)
    }
}

/** Keep the same client ID for every retry of one send or delivery receipt. */
sealed interface PersonalTodoHandoffInput {
    val clientId: String

    data class SendToMain(val text: String, override val clientId: String) : PersonalTodoHandoffInput
    data class Record(
        val session: PersonalTodoSession,
        val kind: Kind,
        val title: String?,
        override val clientId: String,
    ) : PersonalTodoHandoffInput {
        enum class Kind(val wire: String) { Conversation("conversation"), Agent("agent") }
    }
}

@Serializable
data class PersonalTodoHandoffReceipt(
    val item: PersonalTodoItem,
    val session: PersonalTodoSession,
    val reused: Boolean,
)
