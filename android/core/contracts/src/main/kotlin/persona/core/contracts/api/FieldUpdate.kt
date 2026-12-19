@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.nullable
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonEncoder
import kotlinx.serialization.json.JsonNull

/** A supplied JSON patch field. A null property omits the field, while [Clear] sends explicit JSON null. */
@Serializable(with = FieldUpdateSerializer::class)
sealed interface FieldUpdate<out T : Any> {
    data object Clear : FieldUpdate<Nothing>
    data class Set<T : Any>(val value: T) : FieldUpdate<T>
}

internal class FieldUpdateSerializer<T : Any>(private val valueSerializer: KSerializer<T>) : KSerializer<FieldUpdate<T>> {
    override val descriptor = valueSerializer.descriptor.nullable

    override fun serialize(encoder: Encoder, value: FieldUpdate<T>) {
        val output = encoder as JsonEncoder
        output.encodeJsonElement(when (value) {
            FieldUpdate.Clear -> JsonNull
            is FieldUpdate.Set -> output.json.encodeToJsonElement(valueSerializer, value.value)
        })
    }

    override fun deserialize(decoder: Decoder): FieldUpdate<T> {
        val input = decoder as JsonDecoder
        val element = input.decodeJsonElement()
        return if (element == JsonNull) FieldUpdate.Clear
        else FieldUpdate.Set(input.json.decodeFromJsonElement(valueSerializer, element))
    }
}
