package persona.core.contracts

/** Delivery states of a terminal Codex answer (#18270). */
enum class AnswerDelivery(val wire: String, val locksAnswer: Boolean) {
    Queued("queued", true),
    Unconfirmed("unconfirmed", true),
    InputDraft("input_draft", false),
    DialogOpen("dialog_open", false),
    ;

    companion object {
        /** The answer failed and the hub closed the question. It appears on the resolution event. */
        const val GONE_CODE = "codex_answer_gone"
    }
}
