package persona.spacepro.state

/**
 * Typing into a Demo Mode terminal. Text joins the command on the current `$ ` prompt line, the way a shell echoes it;
 * Enter submits the line and starts a new prompt. Keys follow the `POST …/keys` order: the text first, then the keys.
 */
object DemoTerminalInput {
    const val PROMPT = "$ "
    const val QUEUED = "[demo] command queued on workstation"

    /** The bytes to draw and the command line typed so far after this input. */
    data class Result(val bytes: String, val line: String)

    fun apply(line: String, keys: List<String>, text: String): Result {
        val out = StringBuilder()
        var current = line
        fun submit() {
            out.append(if (current.isBlank()) "\r\n$PROMPT" else "\r\n$QUEUED\r\n$PROMPT")
            current = ""
        }
        // Text typed: echo it on the current line; a newline inside it submits like Enter.
        text.replace("\r\n", "\n").replace('\r', '\n').split('\n').forEachIndexed { index, part ->
            if (index > 0) submit()
            if (part.isNotEmpty()) {
                out.append(part)
                current += part
            }
        }
        for (key in keys) {
            when (key) {
                "enter" -> submit()
                "backspace" -> if (current.isNotEmpty()) {
                    current = current.dropLast(1)
                    out.append("\b \b")
                }
                "ctrl+c" -> {
                    out.append("^C\r\n$PROMPT")
                    current = ""
                }
                else -> Unit
            }
        }
        return Result(out.toString(), current)
    }
}
