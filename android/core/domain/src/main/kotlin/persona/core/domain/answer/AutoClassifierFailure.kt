package persona.core.domain.answer

import persona.core.contracts.Item
import persona.core.contracts.Session

/**
 * Latest auto-mode safety-classifier failure observed on a running Agent session.
 * [id] identifies the failed turn/item so local dismissal resets on a newer failure.
 */
data class AutoClassifierFailure(val id: String)

private val ClassifierFailureRegex = Regex(
    "server-side auto mode classifier gave no verdict" +
        "|auto mode classifier (?:gave no verdict|is unavailable|failed|timed out|could not)" +
        "|auto mode (?:cannot|can't) (?:determine the safety|check actions|evaluate)" +
        "|auto mode could not evaluate",
    RegexOption.IGNORE_CASE,
)

/**
 * Detects when a running Agent session in Auto-review (`auto`) is blocked because the model provider
 * does not support the auto-mode safety classifier. Clears automatically once the session leaves
 * `auto` mode or a newer tool succeeds.
 */
fun detectAutoClassifierFailure(session: Session?, items: List<Item>): AutoClassifierFailure? {
    if (session == null || session.assistant || session.permissionMode != "auto") return null
    val turnError = session.turnError?.takeIf(String::isNotBlank)
    if (turnError != null && ClassifierFailureRegex.containsMatchIn(turnError)) {
        return AutoClassifierFailure(id = "turn:$turnError")
    }
    for (index in items.indices.reversed()) {
        val item = items[index]
        if (item.kind == "tool_result" && item.isError != true) {
            return null
        }
        val text = item.text?.takeIf(String::isNotBlank) ?: continue
        if (ClassifierFailureRegex.containsMatchIn(text)) {
            val id = item.id.takeIf(String::isNotBlank) ?: "seq:${item.seq}"
            return AutoClassifierFailure(id = id)
        }
    }
    return null
}
