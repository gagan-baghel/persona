package persona.core.domain.answer

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.Interaction

/**
 * Conservative policy risk classification for approval cards (aligned with `web/src/lib/approval-impact.ts`).
 * Recognized local operations and trusted owner-only server decisions return `null`; everything else returns a
 * typed [ApprovalImpact] without loosening policy risk classification.
 */
enum class ApprovalImpact(val wire: String) {
    Push("push"),
    Publish("publish"),
    Deploy("deploy"),
    RemoteRead("remote_read"),
    Send("send"),
    External("external"),
    Money("money"),
    Irreversible("irreversible"),
    InPerson("in_person"),
    Unknown("unknown"),
}

private val LocalFileTools = setOf(
    "Read", "Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch", "Grep", "Glob",
)
private val ShellTools = setOf("Bash", "exec_command", "shell")
private val DrivePrefixRegex = Regex("""^[a-z]:/""", RegexOption.IGNORE_CASE)
private val SchemePrefixRegex = Regex("""^[^/]+:""")
private val AbsolutePathRegex = Regex("""^(?:/|[a-z]:[\\/])""", RegexOption.IGNORE_CASE)
private val PatchPathRegex = Regex("""^\*\*\* (?:(?:Add|Delete|Update) File|Move to): (.+)$""")
private val GitStatusFlagRegex = Regex("""^(?:-s|-b|-sb|--short|--branch|--porcelain)$""")
private val GitDiffLogFlagRegex = Regex("""^(?:--stat|--name-only|--oneline|--cached|--staged|-\d+)$""")
private val ShellDashCRegex = Regex("""^-l?c$""")
private val IfsRegex = Regex("""\${'$'}\{IFS\}|\${'$'}IFS\b""")
private val TrimShellRegex = Regex("""^[ \t\n]+|[ \t\n]+$""")
private val ShellTokenRegex = Regex(
    """[ \t]+|&&|\|\||[;|\n]|(?:[\w./:@%,+=*-]+|'[^']*'|"[^"\\${'$'}`]*"|\\[\w-])+""",
)
private val WordUnquoteRegex = Regex("""'([^']*)'|"([^"]*)"|\\([\w-])""")
private val CodexEditScopeRegex = Regex("""^codex-(?:edit|root):(.+)$""")
private val PushNameRegex = Regex("""(^|_)(push|push_files)($|_)""")
private val DeployNameRegex = Regex("""(^|_)deploy($|_)""")
private val PublishNameRegex = Regex("""(^|_)publish($|_)""")
private val LocalTerminalInputRegex = Regex("""^(send_command_input|send_input)$""", RegexOption.IGNORE_CASE)
private val SendNameRegex = Regex("""(^|_)(send|reply|forward|comment|post_message)($|_)""")

internal fun unquoteShellWord(token: String): String = WordUnquoteRegex.replace(token) { match ->
    match.groups[1]?.value ?: match.groups[2]?.value ?: match.groups[3]?.value ?: ""
}

private fun JsonElement?.asStringOrNull(): String? =
    (this as? JsonPrimitive)?.takeIf { it.isString }?.content

private fun JsonElement?.isPresentNonNull(): Boolean = this != null && this !is JsonNull

private fun JsonElement?.isTruthy(): Boolean = when (this) {
    null, is JsonNull -> false
    is JsonPrimitive -> when {
        isString -> content.isNotEmpty()
        content == "false" || content == "0" -> false
        else -> true
    }
    is JsonArray -> true
    is JsonObject -> true
}

private fun isLocalPath(path: String?): Boolean {
    if (path.isNullOrBlank()) return false
    val value = path.trim().replace('\\', '/')
    return !value.startsWith("//") && (DrivePrefixRegex.containsMatchIn(value) || !SchemePrefixRegex.containsMatchIn(value))
}

private fun isLocalTarget(path: String?, cwd: String?): Boolean {
    if (!isLocalPath(path)) return false
    val target = path!!
    return AbsolutePathRegex.containsMatchIn(target) || (isLocalPath(cwd) && AbsolutePathRegex.containsMatchIn(cwd!!))
}

private fun patchImpact(input: String?, cwd: String?): ApprovalImpact? {
    if (input == null) return ApprovalImpact.Unknown
    val lines = input.trim().split(Regex("""\r?\n""")).toMutableList()
    if (lines.size < 2 || lines.removeAt(0) != "*** Begin Patch" || lines.removeAt(lines.lastIndex) != "*** End Patch") {
        return ApprovalImpact.Unknown
    }
    var files = 0
    for (line in lines) {
        if (!line.startsWith("*** ") || line == "*** End of File") continue
        val path = PatchPathRegex.find(line)?.groupValues?.getOrNull(1)
        if (!isLocalTarget(path, cwd)) return ApprovalImpact.Unknown
        files++
    }
    return if (files > 0) null else ApprovalImpact.Unknown
}

private fun commandImpact(words: List<String>): ApprovalImpact? {
    if (words.isEmpty()) return ApprovalImpact.Unknown
    val program = words[0]
    val args = words.drop(1)
    val verb = args.getOrNull(0)
    val action = args.getOrNull(1)
    if (program == "git") {
        var i = 0
        var configured = false
        while (i < args.size && (args[i] == "-C" || args[i] == "-c")) {
            if (args[i] == "-C" && !isLocalPath(args.getOrNull(i + 1))) return ApprovalImpact.Unknown
            if (args[i] == "-c") configured = true
            i += 2
        }
        val gitVerb = args.getOrNull(i)
        val flags = if (i + 1 <= args.size) args.drop(i + 1) else emptyList()
        if (gitVerb == "push") return ApprovalImpact.Push
        if (gitVerb == "send-email") return ApprovalImpact.Send
        if (configured) return ApprovalImpact.Unknown
        if (gitVerb == "status" && flags.all { GitStatusFlagRegex.matches(it) }) return null
        if ((gitVerb == "diff" || gitVerb == "log") && flags.all { GitDiffLogFlagRegex.matches(it) }) return null
        return ApprovalImpact.Unknown
    }
    if ((program == "docker" && verb == "push") ||
        (program in setOf("npm", "pnpm", "yarn", "cargo") && verb == "publish") ||
        (program == "gh" && verb == "release" && action == "create")
    ) return ApprovalImpact.Publish
    if ((program in setOf("vercel", "netlify", "firebase", "wrangler") && verb == "deploy") ||
        (program == "kubectl" && (verb in setOf("apply", "delete", "replace", "set") ||
            (verb == "rollout" && action in setOf("restart", "undo", "pause", "resume")))) ||
        (program == "terraform" && verb in setOf("apply", "destroy"))
    ) return ApprovalImpact.Deploy
    if (program == "kubectl" && verb == "rollout" && action in setOf("status", "history")) return ApprovalImpact.RemoteRead
    if (program in setOf("mail", "mailx", "sendmail") ||
        (program in setOf("gh", "glab") && verb in setOf("issue", "pr", "mr") && action in setOf("comment", "review", "create")) ||
        (program == "lark-cli" && verb == "im" && action in setOf("+send", "+reply"))
    ) return ApprovalImpact.Send
    if (program == "echo" || program == "pwd") return null
    if (program in setOf("cd", "ls", "cat", "head", "tail", "wc", "mkdir", "touch")) {
        return if (args.all(::isLocalPath)) null else ApprovalImpact.Unknown
    }
    return ApprovalImpact.Unknown
}

/**
 * Reads literal shell words, joined quotes, and simple command lists. Substitution, redirection, and other
 * shell evaluation stay outside this grammar.
 */
fun literalShellCommands(source: String): List<List<String>>? {
    val commands = mutableListOf<List<String>>()
    var words = mutableListOf<String>()
    var offset = 0
    while (offset < source.length) {
        val match = ShellTokenRegex.matchAt(source, offset) ?: return null
        val token = match.value
        offset += token.length
        when {
            token[0] == ' ' || token[0] == '\t' -> continue
            token[0] == ';' || token[0] == '&' || token[0] == '|' || token[0] == '\n' -> {
                if (words.isEmpty()) return null
                commands += words
                words = mutableListOf()
            }
            else -> words += unquoteShellWord(token)
        }
    }
    if (offset != source.length || (words.isEmpty() && !source.endsWith(";"))) return null
    if (words.isNotEmpty()) commands += words
    return commands
}

private fun shellImpact(source: String): ApprovalImpact? {
    val normalized = TrimShellRegex.replace(source, "").replace(IfsRegex, " ")
    val commands = literalShellCommands(normalized) ?: return ApprovalImpact.Unknown
    for (words in commands) {
        val impact = commandImpact(words)
        if (impact != null) return impact
    }
    return if (normalized != source && '$' in source) ApprovalImpact.Unknown else null
}

private fun decisionClassImpact(ix: Interaction): ApprovalImpact? {
    if (!ix.fields.isNullOrEmpty()) return ApprovalImpact.Unknown
    val dc = ix.decisionClass?.takeIf(String::isNotEmpty) ?: return ApprovalImpact.Unknown
    return when (dc) {
        "direction", "owner_knows" -> null
        "outward" -> ApprovalImpact.External
        "money" -> ApprovalImpact.Money
        "irreversible" -> ApprovalImpact.Irreversible
        "in_person" -> ApprovalImpact.InPerson
        else -> ApprovalImpact.Unknown
    }
}

/** Conservative policy risk classification matching `web/src/lib/approval-impact.ts`. */
fun approvalImpact(ix: Interaction): ApprovalImpact? {
    if (ix.kind == "screen" && !ix.dialog?.command.isNullOrBlank()) {
        val displayed = ix.dialog?.command
        return if (displayed != null) shellImpact(displayed) ?: ApprovalImpact.Unknown else ApprovalImpact.Unknown
    }
    if (ix.kind != "permission") return null
    if (ix.editableText != null || !ix.senderOptions.isNullOrEmpty()) return ApprovalImpact.Send
    val gated = ix.gatedCommand
    if (gated != null && gated.risk != "read" && gated.risk != "write") return ApprovalImpact.Unknown
    if (ix.outwardWrite == true) return ApprovalImpact.External
    val tool = ix.toolName.orEmpty()
    if (tool in LocalFileTools || tool in ShellTools) {
        val input = ix.toolInput as? JsonObject
        val workdirElem = input?.get("workdir")
        if (workdirElem.isPresentNonNull() && !isLocalPath(workdirElem.asStringOrNull())) return ApprovalImpact.Unknown
        val cwdElem = input?.get("cwd")
        if (cwdElem.isPresentNonNull() && !isLocalPath(cwdElem.asStringOrNull())) return ApprovalImpact.Unknown
        val cwd = workdirElem.asStringOrNull() ?: cwdElem.asStringOrNull()
        if (cwd == null && !ix.cwd.isNullOrEmpty() && !isLocalPath(ix.cwd)) return ApprovalImpact.Unknown
        if (tool == "Edit") {
            for (key in ix.alwaysKeys.orEmpty()) {
                val target = CodexEditScopeRegex.find(key)?.groupValues?.getOrNull(1)
                if (target != null && !isLocalPath(target)) return ApprovalImpact.External
            }
            if (input?.get("old_string").asStringOrNull() == null || input?.get("new_string").asStringOrNull() == null) {
                return ApprovalImpact.Unknown
            }
        }
        if (tool in setOf("Read", "Write", "Edit", "MultiEdit")) {
            return if (isLocalTarget(input?.get("file_path").asStringOrNull(), cwd)) null else ApprovalImpact.Unknown
        }
        if (tool == "NotebookEdit") {
            return if (isLocalTarget(input?.get("notebook_path").asStringOrNull(), cwd)) null else ApprovalImpact.Unknown
        }
        if (tool == "apply_patch") {
            return patchImpact(input?.get("input").asStringOrNull(), cwd)
        }
        if (tool == "Grep" || tool == "Glob") {
            return if (isLocalTarget(input?.get("path").asStringOrNull() ?: ".", cwd)) null else ApprovalImpact.Unknown
        }
        if (input?.get("shell").isTruthy() || input?.get("env").isTruthy()) return ApprovalImpact.Unknown
        val hasCmd = input?.get("cmd").isPresentNonNull()
        val hasCommand = input?.get("command").isPresentNonNull()
        if (hasCmd && hasCommand) return ApprovalImpact.Unknown
        val rawCmd = input?.get("command") ?: input?.get("cmd")
        val impact: ApprovalImpact? = when (rawCmd) {
            is JsonPrimitive -> if (rawCmd.isString) shellImpact(rawCmd.content) else ApprovalImpact.Unknown
            is JsonArray -> {
                val argv = rawCmd.mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }
                if (argv.isNotEmpty() && argv.size == rawCmd.size) {
                    val wrapped = argv.size == 3 &&
                        argv[0] in setOf("sh", "bash", "/bin/sh", "/bin/bash") &&
                        ShellDashCRegex.matches(argv[1])
                    if (wrapped) shellImpact(argv[2]) else commandImpact(argv)
                } else {
                    ApprovalImpact.Unknown
                }
            }
            else -> ApprovalImpact.Unknown
        }
        return if (impact == ApprovalImpact.Unknown && ix.readOnlyCommand == true && tool in ShellTools && ix.gatedCommand == null) {
            null
        } else {
            impact
        }
    }
    val name = tool.substringAfterLast("__").lowercase()
    if (PushNameRegex.containsMatchIn(name)) return ApprovalImpact.Push
    if (DeployNameRegex.containsMatchIn(name)) return ApprovalImpact.Deploy
    if (PublishNameRegex.containsMatchIn(name)) return ApprovalImpact.Publish
    val localTerminalInput = LocalTerminalInputRegex.matches(tool.trim())
    if (!localTerminalInput && SendNameRegex.containsMatchIn(name)) return ApprovalImpact.Send
    if (ix.gatedCommand != null) return ApprovalImpact.Unknown
    return decisionClassImpact(ix)
}
