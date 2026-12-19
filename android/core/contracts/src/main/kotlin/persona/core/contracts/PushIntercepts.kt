@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** One push the hub held in low-distraction or attention mode. Optional destination fields allow rolling upgrades. */
@KeepGeneratedSerializer
@Serializable(with = PushInterceptSerializer::class)
data class PushIntercept(
    val at: String,
    @WireEnum("P0", "P1", "P2", "unknown")
    val level: String,
    val reason: String,
    val summary: String? = null,
    val title: String? = null,
    val body: String? = null,
    @SerialName("related_key") val relatedKey: String? = null,
    val manager: String? = null,
    val also: List<String>? = null,
    @SerialName("todo_id") val todoId: String? = null,
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
    val group: String? = null,
    val url: String? = null,
)

object PushInterceptSerializer : WireSerializer<PushIntercept>(PushIntercept.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = LnModeResponseSerializer::class)
data class LnModeResponse(val enabled: Boolean = false)

object LnModeResponseSerializer : WireSerializer<LnModeResponse>(LnModeResponse.generatedSerializer())

@KeepGeneratedSerializer
@Serializable(with = PushInterceptsResponseSerializer::class)
data class PushInterceptsResponse(val intercepts: List<PushIntercept> = emptyList())

object PushInterceptsResponseSerializer : WireSerializer<PushInterceptsResponse>(PushInterceptsResponse.generatedSerializer())
