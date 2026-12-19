package persona.core.contracts.api

import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

// Settings › Translation (docs/android/android.md "Translation", the iOS Translator.swift, the web's lib/translate.ts): when it is on, content not
// in the target language is translated by the hub's translation model: mail (on by default) and the Feishu chats picked
// in settings (none by default: there are too many messages).

/** How a reply's translation displays in chat: under each block (bilingual) or replacing the reply's words. */
enum class ReplyTranslationMode(val wire: String) {
    Bilingual("bilingual"),
    Translation("translation");

    companion object {
        fun fromWire(value: String?): ReplyTranslationMode =
            if (value == Translation.wire) Translation else Bilingual
    }
}

/** A Feishu chat whose messages are translated; its name is kept for the settings list. */
@Serializable
data class TranslateChat(val id: String, val name: String)

/** One target the hub can translate into. */
data class TranslateLanguage(val code: String, val name: String)

data class TranslationPrefs(
    val enabled: Boolean = false,
    val target: String = DEFAULT_TARGET,
    val mail: Boolean = true,
    val chats: List<TranslateChat> = emptyList(),
    val replyMode: ReplyTranslationMode = ReplyTranslationMode.Bilingual,
) {
    /** Mail gets translated now. */
    val translatesMail: Boolean get() = enabled && mail

    /** Messages of this Feishu chat get translated now. */
    fun translates(chat: String?): Boolean = enabled && chat != null && chats.any { it.id == chat }

    /** What the hub keeps for this device, so it translates new mail as it comes in. */
    val hubCopy: HubTranslatePrefs get() = HubTranslatePrefs(enabled, target, mail)

    companion object {
        const val DEFAULT_TARGET = "zh-Hans"

        /** The targets in `server/internal/assistantwire/inbox.go` (`TranslateLanguages`), in the order the other apps list them. */
        val languages: List<TranslateLanguage> = listOf(
            TranslateLanguage("zh-Hans", "简体中文"), TranslateLanguage("zh-Hant", "繁體中文"), TranslateLanguage("en", "English"), // i18n-ignore: language autonyms
            TranslateLanguage("ja", "日本語"), TranslateLanguage("ko", "한국어"), TranslateLanguage("fr", "Français"), // i18n-ignore: language autonyms
            TranslateLanguage("de", "Deutsch"), TranslateLanguage("es", "Español"), TranslateLanguage("ru", "Русский"),
            TranslateLanguage("pt", "Português"),
        )

        fun languageName(code: String): String = languages.firstOrNull { it.code == code }?.name ?: code

        /** A stored target the hub no longer knows falls back to the default. */
        fun knownTarget(code: String?): String = code?.takeIf { c -> languages.any { it.code == c } } ?: DEFAULT_TARGET
    }
}

/** The `translate` field of a device's prefs on the hub (`PUT /api/v1/devices/{id}/prefs`). */
@Serializable
data class HubTranslatePrefs(val enabled: Boolean = false, val target: String = "", val mail: Boolean = false)

/** Settings › Translation on this phone: kept on the device (not per hub, like iOS), sent to the paired hub (the selected group's). */
interface TranslationSettings {
    val prefs: StateFlow<TranslationPrefs>
    fun update(transform: (TranslationPrefs) -> TranslationPrefs)
}

/** A Feishu chat to pick for translation (the pinned ones, then the recent ones). */
data class LarkChatChoice(val id: String, val name: String, val avatar: String? = null, val isGroup: Boolean = true)

/** A mail's translation (`POST /api/v1/translate/mail`): the hub reads the message itself. */
data class MailTranslation(val subject: String, val text: String, val clipped: Boolean = false)

/** The hub's translation of a mail item, done as it came in (`translations[target]` on the inbox item). */
data class ItemTranslation(val subject: String, val preview: String)

/**
 * One block of a reply as split by the manager for streaming translation (`inbox_translate_stream.go`):
 * concatenating `prefix + source` for every block followed by `suffix` reproduces the original reply verbatim.
 */
@Serializable
data class ReplyTranslationBlock(
    val id: String,
    val kind: String = "",
    val prefix: String = "",
    val source: String = "",
    val cont: String? = null,
)

/** One event in a streaming reply translation (`start`, `delta`, `end`, `wait`, `error`, or `done`). */
@Serializable
data class ReplyTranslationEvent(
    val type: String,
    val id: String? = null,
    val text: String? = null,
    val kept: Boolean = false,
    val target: String? = null,
    val blocks: List<ReplyTranslationBlock>? = null,
    val suffix: String? = null,
    val code: String? = null,
    val error: String? = null,
    @SerialName("retry_after") val retryAfter: Int? = null,
)

/**
 * Response of `POST /api/v1/translate/message`: either a streaming job (`id`, `events`, `next`) or an older
 * hub/manager's non-streaming whole translation (`text`, with `id == null`).
 */
@Serializable
data class ReplyTranslationAnswer(
    val id: String? = null,
    val events: List<ReplyTranslationEvent> = emptyList(),
    val next: Int = 0,
    val text: String? = null,
)

/** The manager's translations (`server/internal/assistant/inboxtranslate/inbox_translate.go`), relayed by the hub. */
interface TranslationTransport {
    /** `POST /api/v1/translate {texts, target}`: short texts in order, "" where the model gave nothing. */
    suspend fun translate(texts: List<String>, target: String): List<String>

    /** `POST /api/v1/translate/mail {account_id, uid, mailbox, target}`. */
    suspend fun translateMail(account: String, uid: Long, mailbox: String, target: String): MailTranslation

    /** `POST /api/v1/translate/message {text, target, stream: true}` (or legacy `{text}` from older hubs). */
    suspend fun startReplyTranslation(text: String, target: String): ReplyTranslationAnswer =
        throw UnsupportedOperationException("startReplyTranslation is not supported")

    /** `POST /api/v1/translate/message {id, after}`: held up to 1.5 s by the hub until events arrive. */
    suspend fun pollReplyTranslation(id: String, after: Int): ReplyTranslationAnswer =
        throw UnsupportedOperationException("pollReplyTranslation is not supported")

    /** `POST /api/v1/translate/message {id, cancel: true}`: stops the running translation on the hub. */
    suspend fun cancelReplyTranslation(id: String) {
        throw UnsupportedOperationException("cancelReplyTranslation is not supported")
    }
}
