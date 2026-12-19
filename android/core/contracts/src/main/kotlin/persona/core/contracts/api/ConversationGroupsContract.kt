@file:OptIn(
    kotlinx.serialization.ExperimentalSerializationApi::class,
    kotlinx.serialization.SealedSerializationApi::class,
)

package persona.core.contracts.api

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonEncoder
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.encodeToJsonElement

/**
 * The eight semantic colors a sidebar conversation group may take (#25940, #25988),
 * matching `assistantwire.ConversationGroupColors` in order. Red is reserved for errors.
 */
val ConversationGroupColors: List<String> = listOf(
    "gray",
    "blue",
    "green",
    "amber",
    "orange",
    "pink",
    "purple",
    "teal",
)

/** Maximum sidebar conversation groups kept by the hub (`convtags.GroupsMax`). */
const val CONVERSATION_GROUPS_MAX: Int = 20

/** Maximum Unicode code points in a conversation group tag (`convtags.TagMaxRunes`). */
const val CONVERSATION_GROUP_NAME_MAX_CODE_POINTS: Int = 32

/** Maximum tags one conversation may carry (`convtags.TagsMax`). */
const val CONVERSATION_GROUP_TAGS_MAX: Int = 10

/**
 * One sidebar conversation group (`assistantwire.ConversationGroup`, #25940): a tag and its color.
 * A conversation belongs to the first group in list order whose [tag] it carries.
 */
@Serializable
data class ConversationGroup(
    @SerialName("tag") val tag: String,
    @SerialName("color") val color: String = "",
)

/**
 * The hub's ordered sidebar conversation groups (`conversation_groups` on `GET` / `PUT /api/v1/assistant`, #25940).
 *
 * - [Unsupported] means the field was absent (older hub before #25940 -> render `conversation_tag_filters` read-only).
 * - `ConversationGroupsSetting(entries = null, supported = true)` means JSON `null` (never set yet -> project
 *   `conversation_tag_filters` in order without writing them).
 * - `ConversationGroupsSetting(entries = emptyList(), supported = true)` means an explicitly saved `[]` (no groups,
 *   even if `conversation_tag_filters` still exist).
 */
@Serializable(with = ConversationGroupsSettingSerializer::class)
data class ConversationGroupsSetting(
    val entries: List<ConversationGroup>?,
    val supported: Boolean = true,
) {
    val customized: Boolean get() = supported && entries != null

    companion object {
        val Unsupported = ConversationGroupsSetting(entries = null, supported = false)
    }
}

private object NullableConversationGroupsDescriptor : SerialDescriptor by JsonElement.serializer().descriptor {
    override val isNullable: Boolean get() = true
}

object ConversationGroupsSettingSerializer : KSerializer<ConversationGroupsSetting> {
    override val descriptor: SerialDescriptor = NullableConversationGroupsDescriptor

    override fun deserialize(decoder: Decoder): ConversationGroupsSetting {
        val input = decoder as JsonDecoder
        val element = input.decodeJsonElement()
        return ConversationGroupsSetting(
            entries = if (element is JsonNull) null else input.json.decodeFromJsonElement<List<ConversationGroup>>(element),
            supported = true,
        )
    }

    override fun serialize(encoder: Encoder, value: ConversationGroupsSetting) {
        val output = encoder as JsonEncoder
        val element = value.entries?.let { list ->
            JsonArray(list.map { output.json.encodeToJsonElement(ConversationGroup.serializer(), it) })
        } ?: JsonNull
        output.encodeJsonElement(element)
    }
}

/** Hub acknowledgement returned by conversation group mutation routes (`assistantwire.ConversationGroupAnswer`). */
@Serializable
data class ConversationGroupAnswer(
    val ok: Boolean = false,
    val changed: Boolean = false,
)

/** Base refusal for conversation group mutations; carries HTTP status/code for feature-layer messaging. */
sealed class ConversationGroupException(
    message: String,
    override val status: Int? = null,
    override val code: String? = null,
    override val delivered: String? = null,
    cause: Throwable? = null,
) : Exception(message, cause), HubCodedFailure

/** HTTP 409: destination group name already exists on rename, or the group list changed concurrently. */
class ConversationGroupConflictException(
    message: String,
    code: String? = null,
    cause: Throwable? = null,
) : ConversationGroupException(message, status = 409, code = code, cause = cause)

/** HTTP 404: the source group no longer exists on rename. */
class ConversationGroupNotFoundException(
    message: String,
    code: String? = null,
    cause: Throwable? = null,
) : ConversationGroupException(message, status = 404, code = code, cause = cause)

/** HTTP 502 `assistant_in_doubt` / `delivered == "unknown"`: commit outcome could not be confirmed. */
class ConversationGroupUnconfirmedException(
    message: String,
    status: Int? = null,
    code: String? = null,
    cause: Throwable? = null,
) : ConversationGroupException(message, status = status, code = code, delivered = "unknown", cause = cause)
