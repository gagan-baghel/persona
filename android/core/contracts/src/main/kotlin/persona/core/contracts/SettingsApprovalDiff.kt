package persona.core.contracts

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.decodeFromJsonElement

/** Display-only data from the manager. An unreadable version falls back to the card's original summary. */
@Serializable
data class SettingsApprovalDiff(
    val version: Int,
    val labels: Labels,
    val groups: List<Group>,
    val context: String? = null,
) {
    @Serializable
    data class Labels(val order: String, val model: String, val effort: String, val permission: String, val details: String)

    @Serializable
    data class Group(
        val title: String,
        val candidates: List<Candidate> = emptyList(),
        val fields: List<Field> = emptyList(),
        val note: String? = null,
    )

    @Serializable
    enum class Change(val mark: String) {
        @SerialName("added") Added("+"),
        @SerialName("removed") Removed("−"),
        @SerialName("unchanged") Unchanged("="),
        @SerialName("moved") Moved("↕"),
    }

    @Serializable
    data class Candidate(
        val change: Change,
        @SerialName("change_label") val changeLabel: String,
        val order: String,
        val launcher: String,
        val model: String,
        @SerialName("model_id") val modelId: String? = null,
        val effort: String,
        val permission: String,
        val options: String? = null,
    )

    @Serializable
    data class Field(val label: String, val before: String, val after: String? = null)

    companion object {
        fun from(request: Interaction): SettingsApprovalDiff? {
            if (request.toolName != "persona_settings" || request.fields?.any { it.secret == true } == true) return null
            val input = request.toolInput as? JsonObject ?: return null
            if ((input["redacted"] as? JsonPrimitive)?.booleanOrNull == true) return null
            val raw = input["settings_diff"] ?: return null
            return runCatching { JsonCodec.decodeFromJsonElement<SettingsApprovalDiff>(raw) }.getOrNull()?.takeIf {
                it.version == 1 && it.groups.isNotEmpty() &&
                    it.groups.all { group -> group.candidates.isNotEmpty() || group.fields.isNotEmpty() || !group.note.isNullOrBlank() }
            }
        }
    }
}
