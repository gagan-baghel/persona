package persona.core.domain.answer

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.Interaction
import persona.core.contracts.ProtocolCompatibility

/**
 * Presentation impact tier for approval cards (aligned with `web/src/lib/approval-action.ts`).
 * Policy risk classification stays in [approvalImpact] (unloosened).
 */
enum class ActionImpact(val wire: String) {
    Irreversible("irreversible"),
    Money("money"),
    InPerson("in_person"),
    Deploy("deploy"),
    Publish("publish"),
    Push("push"),
    Send("send"),
    External("external"),
    RemoteRead("remote_read"),
    Unknown("unknown"),
    LocalChange("local_change"),
    LocalRead("local_read");

    fun toApprovalImpactOrNull(): ApprovalImpact? = when (this) {
        Irreversible -> ApprovalImpact.Irreversible
        Money -> ApprovalImpact.Money
        InPerson -> ApprovalImpact.InPerson
        Deploy -> ApprovalImpact.Deploy
        Publish -> ApprovalImpact.Publish
        Push -> ApprovalImpact.Push
        Send -> ApprovalImpact.Send
        External -> ApprovalImpact.External
        RemoteRead -> ApprovalImpact.RemoteRead
        Unknown -> ApprovalImpact.Unknown
        LocalChange, LocalRead -> null
    }

    companion object {
        fun from(impact: ApprovalImpact): ActionImpact = when (impact) {
            ApprovalImpact.Push -> Push
            ApprovalImpact.Publish -> Publish
            ApprovalImpact.Deploy -> Deploy
            ApprovalImpact.RemoteRead -> RemoteRead
            ApprovalImpact.Send -> Send
            ApprovalImpact.External -> External
            ApprovalImpact.Money -> Money
            ApprovalImpact.Irreversible -> Irreversible
            ApprovalImpact.InPerson -> InPerson
            ApprovalImpact.Unknown -> Unknown
        }
    }
}

/** Semantic summary of what an approval request does and whether its effects need extra review. */
data class ApprovalActionSummary(
    val verbs: List<String>,
    val impact: ActionImpact,
    val complex: Boolean,
)

/** Parsed command payload from a permission card's `tool_input` (`command` or `cmd`). */
sealed interface ApprovalCommandValue {
    data class Text(val value: String) : ApprovalCommandValue
    data class Argv(val words: List<String>) : ApprovalCommandValue
}

private data class ClassifiedAction(val verb: String, val impact: ActionImpact)

private val LocalReadAction = ClassifiedAction("read_files", ActionImpact.LocalRead)
private val LocalChangeAction = ClassifiedAction("edit_files", ActionImpact.LocalChange)
private val RemoteReadAction = ClassifiedAction("remote_read", ActionImpact.RemoteRead)
private val UnknownAction = ClassifiedAction("unknown", ActionImpact.Unknown)

private val ActionShellTools = setOf("Bash", "exec_command", "shell")
private val ActionLocalFileTools = setOf(
    "Read", "Write", "Edit", "MultiEdit", "NotebookEdit", "apply_patch", "Grep", "Glob",
)
private val ActionShells = setOf("sh", "bash", "zsh")
private val ImpactRank = listOf(
    ActionImpact.Irreversible,
    ActionImpact.Money,
    ActionImpact.InPerson,
    ActionImpact.Deploy,
    ActionImpact.Publish,
    ActionImpact.Push,
    ActionImpact.Send,
    ActionImpact.External,
    ActionImpact.RemoteRead,
    ActionImpact.Unknown,
    ActionImpact.LocalChange,
    ActionImpact.LocalRead,
)
private val DangerousConfirmImpacts = setOf(
    ApprovalImpact.Irreversible,
    ApprovalImpact.Money,
    ApprovalImpact.InPerson,
    ApprovalImpact.Deploy,
    ApprovalImpact.Publish,
    ApprovalImpact.Push,
    ApprovalImpact.Send,
    ApprovalImpact.External,
)
private val ReadOnlyCommands = setOf(
    "ls", "cat", "head", "tail", "wc", "rg", "grep", "egrep", "fgrep", "pwd",
    "stat", "file", "du", "df", "tree", "diff", "cmp", "comm", "uniq", "cut", "tr",
    "nl", "column", "fold", "rev", "paste", "expand", "unexpand", "od", "hexdump",
    "xxd", "strings", "shasum", "sha256sum", "sha512sum", "md5", "md5sum", "cksum",
    "readlink", "realpath", "basename", "dirname", "which", "whereis", "type",
    "id", "whoami", "uname", "uptime", "date", "hostname", "printenv", "jq",
)
private val DestructiveDiskCommands = setOf("dd", "mkfs", "fdisk", "diskutil", "parted", "wipefs")

private val ActionTokenRegex = Regex(
    """[ \t]+|&&|\|\||[;|\n]|(?:\d+&?|&)?>{1,2}\s*(?:/dev/null|&[12])(?=$|[\s;|&<>])|(?:[\w~./:@%,+=*-]+|'[^']*'|"[^"\\${'$'}`]*"|\\[\w-])+""",
)
private val BenignRedirectTokenRegex = Regex("""^(?:\d+&?|&)?>{1,2}\s*(?:/dev/null|&[12])$""")
private val AcronymRegex = Regex("""^[A-Z0-9]+$""")
private val CamelCaseBrandRegex = Regex("""[a-z][A-Z]""")
private val GitForceShortFlagRegex = Regex("""^-[a-zA-Z]*f""")
private val GitBranchReadFlagRegex = Regex(
    """^(?:-[arvl]|--all|--remotes|--list|--show-current|--contains|--no-contains|--merged|--no-merged|--sort=.*|--format=.*|-v+)$""",
)
private val GitTagReadFlagRegex = Regex(
    """^(?:-l|--list|-n\d*|--contains|--no-contains|--merged|--no-merged|--sort=.*|--format=.*)$""",
)
private val GitOutputEqRegex = Regex("""^--output=.+""")
private val SortCompressRegex = Regex("""^--compress-program(?:=|$)""")
private val SortOutputRegex = Regex("""^(?:-o|--output(?:=|$))""")
private val WgetConfigRegex = Regex("""^(?:-K|--config|-i$|--input-file|-e$|--execute)""")
private val CurlConfigRegex = Regex("""^(?:-K|--config)""")
private val HttpMutateFlagRegex = Regex(
    """^(?:--(?:data|form|upload-file|json|post-|body-)|-[dFT]|-X(?!GET)|--method(?:=|$)|--request(?:=|$))""",
)
private val HttpDownloadFlagRegex = Regex("""^(?:-[oO]|--output|--remote-name)""")
private val GhApiMutateRegex = Regex("""^(?:-[fFX]|--(?:field|raw-field|input|method))""")
private val LarkSendRegex = Regex("""^(?:\+(?:send|reply)|\+messages-(?:send|reply)|messages\.(?:create|reply))$""")
private val LarkReadSuffixRegex = Regex("""(?:\.|-)(?:list|get|search)$""")
private val LarkMutateRegex = Regex("""^(?:\+(?:update|create|delete)|[\w.-]+[.-](?:update|create|delete))$""")
private val WrappedShellFlagRegex = Regex("""^-l?c$""")
private val McpPrefixRegex = Regex("""^mcp__(.+?)__""")
private val PatchAddRegex = Regex("""^\*\*\* Add File: """, RegexOption.MULTILINE)
private val PatchUpdateRegex = Regex("""^\*\*\* Update File: """, RegexOption.MULTILINE)
private val PatchDeleteRegex = Regex("""^\*\*\* Delete File: """, RegexOption.MULTILINE)
private val PatchMoveRegex = Regex("""^\*\*\* Move to: """, RegexOption.MULTILINE)
private val ProgramExeSuffixRegex = Regex("""\.exe$""", RegexOption.IGNORE_CASE)

private val ToolActions: Map<String, ClassifiedAction> = mapOf(
    "Read" to LocalReadAction,
    "Grep" to LocalReadAction,
    "Glob" to LocalReadAction,
    "Write" to ClassifiedAction("write_files", ActionImpact.LocalChange),
    "Edit" to LocalChangeAction,
    "MultiEdit" to LocalChangeAction,
    "NotebookEdit" to LocalChangeAction,
    "WebFetch" to RemoteReadAction,
    "WebSearch" to RemoteReadAction,
    "kb_get" to LocalReadAction,
    "kb_search" to LocalReadAction,
    "kb_update" to LocalChangeAction,
    "todo_create" to ClassifiedAction("create_todo", ActionImpact.LocalChange),
    "todo_update" to ClassifiedAction("edit_todo", ActionImpact.LocalChange),
    "todo_complete" to ClassifiedAction("edit_todo", ActionImpact.LocalChange),
    "todo_delete" to ClassifiedAction("delete_todo", ActionImpact.Irreversible),
    "persona_settings" to ClassifiedAction("settings", ActionImpact.LocalChange),
    "phone_calendar_create_event" to ClassifiedAction("calendar", ActionImpact.External),
    "phone_calendar_update_event" to ClassifiedAction("calendar", ActionImpact.External),
    "phone_calendar_delete_event" to ClassifiedAction("calendar_delete", ActionImpact.Irreversible),
    "phone_reminders_create" to ClassifiedAction("reminder", ActionImpact.LocalChange),
    "phone_reminders_update" to ClassifiedAction("reminder", ActionImpact.LocalChange),
    "mail_move" to ClassifiedAction("move_mail", ActionImpact.External),
    "mail_read" to RemoteReadAction,
    "mail_search" to RemoteReadAction,
    "conversation_send" to ClassifiedAction("send", ActionImpact.Send),
    "file_transfer" to ClassifiedAction("transfer", ActionImpact.External),
)

private fun programBasename(program: String): String =
    program.split('/', '\\').lastOrNull()?.replace(ProgramExeSuffixRegex, "").orEmpty()

private fun unquoteRedirectTarget(raw: String): String {
    val out = StringBuilder(raw.length)
    var i = 0
    while (i < raw.length) {
        val c = raw[i]
        if (c == '\'' || c == '"') {
            val end = raw.indexOf(c, i + 1)
            if (end == -1) return raw
            out.append(raw, i + 1, end)
            i = end + 1
        } else if (c == '\\' && i + 1 < raw.length) {
            out.append(raw[i + 1])
            i += 2
        } else {
            out.append(c)
            i++
        }
    }
    return out.toString()
}

/**
 * Quote-aware scan of output redirections. Returns true when any unquoted redirect's COMPLETE target word,
 * after quote/escape removal, is not exactly `/dev/null` or an fd descriptor (`&1`/`&2`).
 */
private fun hasUnsafeRedirect(source: String): Boolean {
    var quote: Char? = null
    var i = 0
    while (i < source.length) {
        val c = source[i]
        if (quote != null) {
            if (c == '\\') {
                i += 2
                continue
            }
            if (c == quote) quote = null
            i++
            continue
        }
        if (c == '\'' || c == '"') {
            quote = c
            i++
            continue
        }
        if (c == '\\') {
            i += 2
            continue
        }
        if (c == '<') return true
        if (c != '>') {
            i++
            continue
        }
        var j = i + 1
        if (j < source.length && source[j] == '>') j++
        if (j < source.length && source[j] == '|') j++
        while (j < source.length && (source[j] == ' ' || source[j] == '\t')) j++
        val raw = StringBuilder()
        var targetQuote: Char? = null
        while (j < source.length) {
            val ch = source[j]
            if (targetQuote != null) {
                if (ch == '\\') {
                    raw.append(ch)
                    if (j + 1 < source.length) raw.append(source[j + 1])
                    j += 2
                    continue
                }
                if (ch == targetQuote) {
                    targetQuote = null
                    j++
                    continue
                }
                raw.append(ch)
                j++
                continue
            }
            if (ch == '\'' || ch == '"') {
                targetQuote = ch
                j++
                continue
            }
            if (ch == '\\') {
                raw.append(ch)
                if (j + 1 < source.length) raw.append(source[j + 1])
                j += 2
                continue
            }
            if (ch == ' ' || ch == '\t' || ch == '\n' || ch == ';' || ch == '|' || ch == '<' || ch == '>') break
            raw.append(ch)
            j++
        }
        val target = unquoteRedirectTarget(raw.toString())
        val benign = target == "/dev/null" || target == "&1" || target == "&2"
        if (!benign) return true
        i = j
    }
    return false
}

/**
 * Tokenizes literal shell commands for presentation and proportional confirmation, allowing home-relative `~`
 * paths and output-to-null/descriptor redirections while rejecting substitution, real-file redirection, and
 * shell evaluation.
 */
private fun literalActionCommands(source: String): List<List<String>>? {
    if (hasUnsafeRedirect(source)) return null
    val commands = mutableListOf<List<String>>()
    var words = mutableListOf<String>()
    var offset = 0
    while (offset < source.length) {
        val match = ActionTokenRegex.matchAt(source, offset) ?: return null
        val token = match.value
        offset += token.length
        when {
            token[0] == ' ' || token[0] == '\t' -> continue
            BenignRedirectTokenRegex.matches(token) -> continue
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

/**
 * Sentence-cases a joined list of translated action phrases: only the first phrase keeps its leading capital;
 * acronyms and CamelCase brands ("MCP", "GitHub") keep their first letter.
 */
fun sentenceCaseActions(labels: List<String>): List<String> = labels.mapIndexed { index, label ->
    if (index == 0 || label.isEmpty()) return@mapIndexed label
    val firstWord = label.trimStart().split(Regex("""\s+"""), limit = 2).firstOrNull().orEmpty()
    if (AcronymRegex.matches(firstWord) || CamelCaseBrandRegex.containsMatchIn(firstWord)) {
        label
    } else {
        label[0].lowercaseChar() + label.substring(1)
    }
}

/** Extracts the command string or argv array from a permission interaction's `tool_input`. */
fun approvalCommand(ix: Interaction): ApprovalCommandValue? {
    if (ix.gatedCommand == null && ix.toolName !in ActionShellTools) return null
    val input = ix.toolInput as? JsonObject ?: return null
    val commandElem = input["command"]?.takeUnless { it is JsonNull }
    val cmdElem = input["cmd"]?.takeUnless { it is JsonNull }
    if (commandElem != null && cmdElem != null) return null
    val value = commandElem ?: cmdElem ?: return null
    if (value is JsonPrimitive && value.isString) return ApprovalCommandValue.Text(value.content)
    if (value is JsonArray && value.isNotEmpty()) {
        val words = value.mapNotNull { (it as? JsonPrimitive)?.takeIf { p -> p.isString }?.content }
        if (words.size == value.size) return ApprovalCommandValue.Argv(words)
    }
    return null
}

private fun gitWritesOutput(flags: List<String>): Boolean = flags.withIndex().any { (index, flag) ->
    GitOutputEqRegex.matches(flag) || (flag == "--output" && index + 1 < flags.size)
}

private fun gitAction(args: List<String>): ClassifiedAction {
    var index = 0
    while (index + 1 < args.size && args[index] == "-C" && args[index + 1].isNotEmpty()) {
        index += 2
    }
    val verb = args.getOrNull(index)
    val flags = if (index + 1 <= args.size) args.drop(index + 1) else emptyList()
    return when (verb) {
        "push" -> ClassifiedAction("push", ActionImpact.Push)
        "send-email" -> ClassifiedAction("send", ActionImpact.Send)
        "fetch", "ls-remote" -> RemoteReadAction
        "pull" -> ClassifiedAction("git_pull", ActionImpact.External)
        "reset" -> ClassifiedAction(
            "git_reset",
            if ("--hard" in flags) ActionImpact.Irreversible else ActionImpact.LocalChange,
        )
        "rebase" -> ClassifiedAction("git_rebase", ActionImpact.LocalChange)
        "checkout", "switch" -> ClassifiedAction(
            "git_checkout",
            if ("--force" in flags || "-f" in flags || "--" in flags) ActionImpact.Irreversible else ActionImpact.LocalChange,
        )
        "clean" -> if (flags.any { it == "--force" || GitForceShortFlagRegex.containsMatchIn(it) }) {
            ClassifiedAction("delete_files", ActionImpact.Irreversible)
        } else {
            ClassifiedAction("git_read", ActionImpact.LocalRead)
        }
        "diff", "log", "show", "blame", "shortlog" -> if (gitWritesOutput(flags)) {
            ClassifiedAction("write_files", ActionImpact.LocalChange)
        } else {
            ClassifiedAction("git_read", ActionImpact.LocalRead)
        }
        "status", "rev-parse", "describe", "ls-files" -> ClassifiedAction("git_read", ActionImpact.LocalRead)
        "branch" -> when {
            flags.isEmpty() || flags.all { GitBranchReadFlagRegex.matches(it) } ->
                ClassifiedAction("git_read", ActionImpact.LocalRead)
            flags.any { it == "-D" || it == "-d" || it == "--delete" } ->
                ClassifiedAction("delete_files", ActionImpact.Irreversible)
            else -> ClassifiedAction("git_edit", ActionImpact.LocalChange)
        }
        "tag" -> when {
            flags.all { GitTagReadFlagRegex.matches(it) } ->
                ClassifiedAction("git_read", ActionImpact.LocalRead)
            flags.any { it == "-d" || it == "--delete" } ->
                ClassifiedAction("delete_files", ActionImpact.Irreversible)
            else -> ClassifiedAction("git_edit", ActionImpact.LocalChange)
        }
        "add", "commit", "merge" -> ClassifiedAction("git_edit", ActionImpact.LocalChange)
        else -> UnknownAction
    }
}

private fun findAction(args: List<String>): ClassifiedAction {
    for (arg in args) {
        if (arg in setOf("-exec", "-execdir", "-ok", "-okdir")) return UnknownAction
        if (arg == "-delete") return ClassifiedAction("delete_files", ActionImpact.Irreversible)
        if (arg in setOf("-fprint", "-fprint0", "-fprintf", "-fls")) {
            return ClassifiedAction("write_files", ActionImpact.LocalChange)
        }
    }
    return LocalReadAction
}

private fun sortAction(args: List<String>): ClassifiedAction {
    for (arg in args) {
        if (SortCompressRegex.containsMatchIn(arg)) return UnknownAction
        if (SortOutputRegex.containsMatchIn(arg)) return ClassifiedAction("write_files", ActionImpact.LocalChange)
    }
    return LocalReadAction
}

private fun shellAction(words: List<String>): ClassifiedAction {
    if (words.isEmpty()) return UnknownAction
    val name = programBasename(words[0])
    val args = words.drop(1)
    val verb = args.getOrNull(0).orEmpty()
    val action = args.getOrNull(1).orEmpty()
    if (name == "git") return gitAction(args)
    if (name in setOf("rm", "rmdir", "unlink", "shred", "srm")) {
        return ClassifiedAction("delete_files", ActionImpact.Irreversible)
    }
    if (name in DestructiveDiskCommands || name.startsWith("mkfs.")) {
        return ClassifiedAction("irreversible", ActionImpact.Irreversible)
    }
    if (name in setOf("sudo", "su", "doas")) {
        return ClassifiedAction("elevated_command", ActionImpact.Irreversible)
    }
    if (name == "mv") return ClassifiedAction("move_files", ActionImpact.LocalChange)
    if (name in setOf("chmod", "chown", "chgrp")) return ClassifiedAction("file_access", ActionImpact.LocalChange)
    if (name in setOf("ssh", "scp", "sftp", "rsync")) return ClassifiedAction("remote_command", ActionImpact.External)
    if (name == "curl" || name == "wget") {
        if ((name == "wget" && args.any { WgetConfigRegex.containsMatchIn(it) }) ||
            (name == "curl" && args.any { CurlConfigRegex.containsMatchIn(it) })
        ) return UnknownAction
        if (args.any { HttpMutateFlagRegex.containsMatchIn(it) }) {
            return ClassifiedAction("remote_request", ActionImpact.External)
        }
        if (name == "wget" || args.any { HttpDownloadFlagRegex.containsMatchIn(it) }) {
            return ClassifiedAction("download", ActionImpact.RemoteRead)
        }
        return RemoteReadAction
    }
    if ((name == "docker" && verb == "push") ||
        (name in setOf("npm", "pnpm", "yarn", "cargo", "gem", "bun") && verb == "publish") ||
        (name == "twine" && verb == "upload") ||
        (name == "gh" && verb == "release" && action in setOf("create", "upload"))
    ) return ClassifiedAction("publish", ActionImpact.Publish)
    if ((name in setOf("vercel", "netlify", "firebase", "wrangler") && verb == "deploy") ||
        (name == "kubectl" && (verb in setOf("apply", "delete", "replace", "set", "patch", "scale") ||
            (verb == "rollout" && action in setOf("restart", "undo", "pause", "resume")))) ||
        (name == "terraform" && verb in setOf("apply", "destroy")) ||
        (name == "helm" && verb in setOf("install", "upgrade", "uninstall"))
    ) return ClassifiedAction("deploy", ActionImpact.Deploy)
    if (name == "kubectl" && (verb in setOf("get", "describe", "logs") ||
            (verb == "rollout" && action in setOf("status", "history")))
    ) return RemoteReadAction
    if (name == "gh" || name == "glab") {
        if (verb == "api") {
            return if (args.drop(1).any { GhApiMutateRegex.containsMatchIn(it) }) {
                ClassifiedAction("remote_request", ActionImpact.External)
            } else {
                RemoteReadAction
            }
        }
        if (verb in setOf("issue", "pr", "mr") && action in setOf("comment", "review", "create", "note")) {
            return ClassifiedAction("send", ActionImpact.Send)
        }
        if (verb in setOf("issue", "pr", "mr", "repo", "release", "run") &&
            action in setOf("view", "list", "status", "checks", "diff")
        ) return RemoteReadAction
        if (action in setOf("merge", "close", "reopen", "edit", "delete", "update")) {
            return ClassifiedAction("remote_change", ActionImpact.External)
        }
        return UnknownAction
    }
    if (name == "lark-cli") {
        if (verb == "im" && LarkSendRegex.matches(action)) return ClassifiedAction("send", ActionImpact.Send)
        if (action in setOf("+search", "+fetch", "+list", "+get", "status") || LarkReadSuffixRegex.containsMatchIn(action)) {
            return RemoteReadAction
        }
        if (LarkMutateRegex.matches(action)) return ClassifiedAction("remote_change", ActionImpact.External)
        return UnknownAction
    }
    if (name in setOf("mail", "mailx", "sendmail")) return ClassifiedAction("send", ActionImpact.Send)
    if (name == "find") return findAction(args)
    if (name == "sort") return sortAction(args)
    if (name in ReadOnlyCommands) return LocalReadAction
    if (name == "env" && args.isEmpty()) return LocalReadAction
    if (name == "command" && (verb == "-v" || verb == "-V")) return LocalReadAction
    if ((name in setOf("npm", "pnpm", "yarn", "bun") && verb in setOf("test", "lint", "typecheck", "check")) ||
        (name == "go" && verb in setOf("test", "vet")) ||
        (name == "cargo" && verb in setOf("test", "check", "clippy")) ||
        (name == "swift" && verb == "test") ||
        name in setOf("pytest", "vitest", "jest")
    ) return ClassifiedAction("run_tests", ActionImpact.LocalChange)
    if (name in setOf("mkdir", "touch", "cp")) return ClassifiedAction("write_files", ActionImpact.LocalChange)
    if (name == "echo" || name == "printf") return ClassifiedAction("display_text", ActionImpact.LocalRead)
    if (name == "cd") return ClassifiedAction("change_directory", ActionImpact.LocalRead)
    return UnknownAction
}

private fun JsonObject?.hasTruthy(key: String): Boolean {
    val value = this?.get(key) ?: return false
    return when (value) {
        is JsonNull -> false
        is JsonPrimitive -> if (value.isString) value.content.isNotEmpty() else value.content != "false" && value.content != "0"
        else -> true
    }
}

private fun commandActions(ix: Interaction): List<ClassifiedAction> {
    val command = approvalCommand(ix) ?: return listOf(UnknownAction)
    val input = ix.toolInput as? JsonObject
    if (input.hasTruthy("env") || input.hasTruthy("shell")) return listOf(UnknownAction)
    val commands: List<List<String>>? = when (command) {
        is ApprovalCommandValue.Text -> literalActionCommands(command.value.trim())
        is ApprovalCommandValue.Argv -> {
            val wrapped = command.words.size == 3 &&
                programBasename(command.words[0]) in ActionShells &&
                WrappedShellFlagRegex.matches(command.words[1])
            if (wrapped) literalActionCommands(command.words[2].trim()) else listOf(command.words)
        }
    }
    if (commands.isNullOrEmpty()) return listOf(UnknownAction)
    val hasRemoteFetch = commands.any { programBasename(it.firstOrNull().orEmpty()) in setOf("curl", "wget") }
    val hasShellExec = commands.any { programBasename(it.firstOrNull().orEmpty()) in ActionShells }
    if (hasRemoteFetch && hasShellExec) return listOf(ClassifiedAction("remote_command", ActionImpact.Irreversible))
    val actions = commands.map(::shellAction)
    return if (actions.size > 1) actions.filter { it.verb != "change_directory" } else actions
}

private fun patchActions(ix: Interaction): List<ClassifiedAction> {
    val raw = ((ix.toolInput as? JsonObject)?.get("input") as? JsonPrimitive)
        ?.takeIf { it.isString }?.content ?: return listOf(UnknownAction)
    val trimmed = raw.trim()
    if (!trimmed.startsWith("*** Begin Patch\n") || !trimmed.endsWith("\n*** End Patch")) return listOf(UnknownAction)
    val actions = mutableListOf<ClassifiedAction>()
    if (PatchAddRegex.containsMatchIn(raw)) actions += ClassifiedAction("write_files", ActionImpact.LocalChange)
    if (PatchUpdateRegex.containsMatchIn(raw)) actions += LocalChangeAction
    if (PatchDeleteRegex.containsMatchIn(raw)) actions += ClassifiedAction("delete_files", ActionImpact.Irreversible)
    if (PatchMoveRegex.containsMatchIn(raw)) actions += ClassifiedAction("move_files", ActionImpact.LocalChange)
    return actions.ifEmpty { listOf(UnknownAction) }
}

private fun personaToolName(tool: String): String {
    val prefix = McpPrefixRegex.find(tool)
    val stripped = if (prefix != null && ProtocolCompatibility.managedProvider(prefix.groupValues[1])) {
        tool.substring(prefix.value.length)
    } else {
        tool
    }
    return ProtocolCompatibility.canonicalTool(stripped)
}

private fun provenReadActions(ix: Interaction): List<ClassifiedAction>? {
    if (ix.readOnlyCommand != true || ix.kind != "permission" || ix.gatedCommand != null || ix.toolName !in ActionShellTools) {
        return null
    }
    val own = commandActions(ix)
    if (own.any { it.impact != ActionImpact.LocalRead && it.impact != ActionImpact.Unknown }) return null
    return if (own.all { it.impact == ActionImpact.LocalRead }) own else listOf(LocalReadAction)
}

/** Classifies what an approval interaction does for descriptive titles and proportional confirmation. */
fun approvalAction(ix: Interaction): ApprovalActionSummary {
    val tool = ix.toolName.orEmpty()
    val policyImpact = approvalImpact(ix)
    val proven = provenReadActions(ix)
    val actions: List<ClassifiedAction> = when {
        ix.editableText != null || !ix.senderOptions.isNullOrEmpty() -> listOf(ClassifiedAction("send", ActionImpact.Send))
        proven != null -> proven
        ix.gatedCommand != null || tool in ActionShellTools -> commandActions(ix)
        tool == "apply_patch" -> patchActions(ix)
        else -> {
            val name = personaToolName(tool)
            listOf(
                ToolActions[name] ?: when {
                    policyImpact == null && ix.kind == "permission" -> ClassifiedAction("unknown", ActionImpact.LocalChange)
                    policyImpact != null && policyImpact != ApprovalImpact.Unknown ->
                        ClassifiedAction(policyImpact.wire, ActionImpact.from(policyImpact))
                    else -> UnknownAction
                },
            )
        }
    }
    val verbs = actions.map { it.verb }.distinct().ifEmpty { listOf("change_directory") }
    val impacts = actions.map { it.impact }.toMutableSet()
    if (policyImpact != null && policyImpact != ApprovalImpact.Unknown) {
        impacts += ActionImpact.from(policyImpact)
    }
    if (ix.outwardWrite == true) impacts += ActionImpact.External
    val impact = ImpactRank.firstOrNull { it in impacts } ?: ActionImpact.LocalRead
    val complex = proven == null && (
        ActionImpact.Unknown in impacts ||
            verbs.size > 2 ||
            ix.gatedCommand?.risk == "unknown" ||
            (policyImpact == ApprovalImpact.Unknown && tool in ActionLocalFileTools)
        )
    return ApprovalActionSummary(verbs = verbs, impact = impact, complex = complex)
}

/** True when [impact] denotes a dangerous or outward action that should hide "Always allow" during confirmation. */
fun isDangerousConfirmImpact(impact: ApprovalImpact?): Boolean = impact != null && impact in DangerousConfirmImpacts

/**
 * Proportional confirmation gate without loosening [approvalImpact]:
 * - Recognized read-only and ordinary local commands approve in one tap (`null`).
 * - Genuinely dangerous operations (destructive, external, push, publish, deploy, send, money, in-person)
 *   and unrecognized/opaque commands require a second confirmation (non-null [ApprovalImpact]).
 */
fun confirmationImpact(ix: Interaction): ApprovalImpact? {
    val policyImpact = approvalImpact(ix)
    if (ix.kind == "screen") return policyImpact
    if (ix.kind != "permission") return null
    val action = approvalAction(ix)
    if (policyImpact != null && policyImpact in DangerousConfirmImpacts) return policyImpact
    val actionPolicyImpact = action.impact.toApprovalImpactOrNull()
    if (actionPolicyImpact != null && actionPolicyImpact in DangerousConfirmImpacts) return actionPolicyImpact
    if (policyImpact == null) return null
    val gated = ix.gatedCommand
    if (gated != null && gated.risk != "read") return policyImpact
    if (!ix.fields.isNullOrEmpty()) return policyImpact
    if ((action.impact == ActionImpact.LocalRead || action.impact == ActionImpact.LocalChange ||
            action.impact == ActionImpact.RemoteRead) && !action.complex
    ) {
        return null
    }
    return policyImpact
}
