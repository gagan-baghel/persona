package persona.platform.phonetools

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.api.PhoneToolResult

/**
 * phone_messages_compose (iOS MessagesTool, #2279): the messages app opens with the recipients and text filled in, and
 * the user sends it there, or not. Persona never sends a message itself, needs no SMS permission and reads none. Unlike
 * iOS's sheet, another app's composer cannot tell Persona whether the user sent it, so the result says it was handed over.
 */
internal object MessagesTool {
    fun compose(context: Context, args: JsonObject): PhoneToolResult {
        val draft = try {
            MessageDraft.parse(args)
        } catch (failure: PhoneToolFailure) {
            return PhoneToolText.failure(failure, PhoneSource.Messages)
        }
        draft.recipients.firstOrNull { '@' in it }?.let { address ->
            return PhoneToolText.unavailable(
                "安卓的短信只能发给电话号码，“$address”是邮箱地址（iMessage），什么也没打开 / Android's messages app texts " +  // i18n-ignore: tool result for the model
                    "phone numbers; \"$address\" is an email address (iMessage), which Android cannot text. Nothing was " +
                    "opened: pass phone numbers only.",
            )
        }
        val intent = Intent(Intent.ACTION_SENDTO, draft.uri())
            .putExtra(SMS_BODY, draft.body)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (intent.resolveActivity(context.packageManager) == null) return messagesFailure()
        return try {
            context.startActivity(intent)
            PhoneToolResult.text(buildJsonObject {
                put("handed_to_android", true)
                put("recipients", buildJsonArray { draft.recipients.forEach { add(JsonPrimitive(it)) } })
                put("note", "Android's messages app shows the message; it is sent only if the user taps Send there. " +
                    "Persona cannot tell whether it was sent.")
            }.toString())
        } catch (_: ActivityNotFoundException) {
            messagesFailure()
        } catch (_: SecurityException) {
            messagesFailure()
        }
    }

    /** The extra Android's messages apps read the prefilled text from (the platform's documented SENDTO example). */
    private const val SMS_BODY = "sms_body"

    private fun messagesFailure() = PhoneToolText.unavailable(
        "安卓未能打开短信 App，什么也没发 / Android could not open a messages app that can send texts. Install or enable one and try again; nothing was sent.",  // i18n-ignore: tool result for the model
    )
}

/** The message to prefill, checked as iOS's MessagesTool.Draft checks it, before anything opens. */
internal data class MessageDraft(val recipients: List<String>, val body: String) {
    /** smsto: with the recipients as given, each encoded on its own and separated by ';'. */
    fun uri(): Uri = Uri.parse("smsto:" + recipients.joinToString(";") { Uri.encode(it, "+") })

    companion object {
        private const val MOST = 20

        fun parse(args: JsonObject): MessageDraft {
            val items = args["recipients"] as? JsonArray
                ?: invalid("recipients must be a list of phone numbers or email addresses")
            val recipients = items.mapNotNull { it.printed()?.trim() }.filter { it.isNotEmpty() }
            if (recipients.isEmpty() || recipients.size > MOST) invalid("pass 1–20 recipients")
            for (recipient in recipients) {
                if ('@' !in recipient && recipient.count(::isNumber) < 3) {
                    invalid("\"$recipient\" is not a phone number or email address")
                }
            }
            val body = args["body"]?.printed()?.takeIf { it.isNotBlank() } ?: invalid("body is required")
            return MessageDraft(recipients, body)
        }

        /** iOS JSONValue.string: a string, or a number or boolean as it prints; null for anything else. */
        private fun JsonElement.printed(): String? = (this as? JsonPrimitive)?.takeUnless { it is JsonNull }?.content

        /** Swift Character.isNumber: decimal digits, letter numbers and other Unicode numbers. */
        private fun isNumber(char: Char) = when (Character.getType(char)) {
            Character.DECIMAL_DIGIT_NUMBER.toInt(), Character.LETTER_NUMBER.toInt(), Character.OTHER_NUMBER.toInt() -> true
            else -> false
        }
    }
}
