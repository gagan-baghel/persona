package persona.feature.chat

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalAddress
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

// Pure rules for "Put in terminal" on shell code blocks in chats (aligned 1:1 with Web PR #24780:
// web/src/ui/code-terminal.ts, web/src/lib/put-in-terminal.ts, web/src/views/chat/put-in-terminal-reads.ts;
// docs/integrations/terminal.md "Web: Put in terminal"). Tested directly without Android dependencies.

/** Fence languages that hold POSIX / fish shell commands and offer Put in terminal. */
private val SHELL_FENCE_LANGUAGES: Set<String> = setOf(
    "bash",
    "sh",
    "zsh",
    "fish",
    "shell",
    "console",
    "shell-session",
    "shellsession",
    "terminal",
)

/** Fence languages that show an interactive session transcript (prompts plus output below them). */
private val SESSION_FENCE_LANGUAGES: Set<String> = setOf(
    "console",
    "shell-session",
    "shellsession",
)

/** Maximum command size in UTF-8 bytes (16 KiB). Larger blocks are refused and offered as Copy instead. */
internal const val PUT_IN_TERMINAL_LIMIT_BYTES: Int = 16 * 1024

/** Plain shells at their prompt: a single-line command typed there waits for Enter. */
private val SHELL_PROMPT_PROGRAMS: Set<String> = setOf("zsh", "bash", "fish", "sh")

/**
 * Shells whose line editor handles bracketed paste as a single edit by default, so multi-line commands never
 * execute line-by-line on arrival (zsh 5.1+, fish 2.3+; macOS `/bin/bash` 3.2 and `sh` do not).
 */
private val MULTILINE_SAFE_SHELLS: Set<String> = setOf("zsh", "fish")

private val USER_PROMPT_REGEX = Regex("^[$%](?: |$)")
private val ROOT_PROMPT_REGEX = Regex("^#(?: |$)")
private val CONTINUATION_REGEX = Regex("^>(?: |$)")
private val UNSAFE_CONTROL_CHARS = Regex("[\\u0000-\\u0008\\u000b-\\u001f\\u007f-\\u009f]")
private val LEADING_BLANK_LINES = Regex("^(?:[ \\t]*\\n)+")
private val TRAILING_WHITESPACE = Regex("\\s+$")

internal fun isShellFenceLanguage(lang: String): Boolean =
    lang.trim().lowercase(Locale.ROOT) in SHELL_FENCE_LANGUAGES

// ── Offer gating ───────────────────────────────────────────────────────────────────────────

internal data class PutInTerminalOfferFacts(
    /** The hub announces `pane_home_space` for the target computer(s). */
    val hubSupported: Boolean,
    /** This device has full access (not read-only). */
    val fullDevice: Boolean,
    /** Settings › Agents › "Offer Put in terminal on commands in chats" (on by default). */
    val settingEnabled: Boolean,
    /** Number of eligible online computers whose host announces `abilities.home_space`. */
    val capableCount: Int,
)

/** Shown only when every precondition holds so users never see a dead button. */
internal fun offersPutInTerminal(facts: PutInTerminalOfferFacts): Boolean =
    facts.hubSupported && facts.fullDevice && facts.settingEnabled && facts.capableCount > 0

// ── Safe command extraction & sanitization ─────────────────────────────────────────────────

internal enum class PrepareRefusal { Empty, TooLong }

internal sealed interface PreparedTerminalText {
    data class Ready(val text: String, val lines: Int) : PreparedTerminalText
    data class Refused(val reason: PrepareRefusal) : PreparedTerminalText
}

private data class PromptedExtraction(val commands: List<String>, val other: Boolean)

private fun extractPrompted(lines: List<String>, prompt: Regex): PromptedExtraction {
    val commands = mutableListOf<String>()
    var other = false
    var open = false // previous line was a command that a `> ` line continues
    for (line in lines) {
        val isCommand = (open && CONTINUATION_REGEX.containsMatchIn(line)) ||
            (prompt.containsMatchIn(line) && line.drop(2).trim().isNotEmpty())
        if (isCommand) {
            commands.add(line.drop(2))
        } else if (line.trim().isNotEmpty()) {
            other = true
        }
        open = isCommand
    }
    return PromptedExtraction(commands, other)
}

/**
 * Extracts only the commands from a console/shell-session transcript:
 * - When any line carries a user prompt (`$ ` or `% `), keeps those lines and their `> ` continuations and drops
 *   all output, blank lines, and `# ` comments.
 * - Root's `# ` is treated as a prompt only when every non-blank line carries it (or continues one); otherwise
 *   `# ` beside bare lines may be comments over bare commands, so the block is left as written.
 */
internal fun withoutShellPrompts(text: String): String {
    val lines = text.split('\n')
    if (lines.any { USER_PROMPT_REGEX.containsMatchIn(it) }) {
        return extractPrompted(lines, USER_PROMPT_REGEX).commands.joinToString("\n")
    }
    val root = extractPrompted(lines, ROOT_PROMPT_REGEX)
    return if (root.commands.isNotEmpty() && !root.other) root.commands.joinToString("\n") else text
}

private fun trimEdgeLines(value: String): String =
    value.replace(LEADING_BLANK_LINES, "").replace(TRAILING_WHITESPACE, "")

/**
 * Prepares code-block text for typing into a terminal without running it:
 * - Normalizes CRLF and CR to LF.
 * - Strips ESC and every C0/DEL/C1 control character except tab and LF (so nothing can trigger control sequences
 *   or terminate a bracketed paste early).
 * - Strips leading blank lines and trailing whitespace/newlines (so nothing can press Enter).
 * - For console transcripts, extracts only prompted commands (dropping output and comments).
 * - For a single-line command, replaces tabs with spaces so typing never triggers shell tab-completion.
 * - Refuses empty results and commands exceeding [PUT_IN_TERMINAL_LIMIT_BYTES] in UTF-8 bytes.
 */
internal fun prepareTerminalText(raw: String, lang: String): PreparedTerminalText {
    val normalized = raw
        .replace("\r\n", "\n")
        .replace('\r', '\n')
        .replace(UNSAFE_CONTROL_CHARS, "")
    var text = trimEdgeLines(normalized)
    if (lang.trim().lowercase(Locale.ROOT) in SESSION_FENCE_LANGUAGES) {
        text = trimEdgeLines(withoutShellPrompts(text))
    }
    if (text.isEmpty()) return PreparedTerminalText.Refused(PrepareRefusal.Empty)
    val lines = text.split('\n').size
    if (lines == 1) {
        text = text.replace('\t', ' ')
    }
    if (text.toByteArray(Charsets.UTF_8).size > PUT_IN_TERMINAL_LIMIT_BYTES) {
        return PreparedTerminalText.Refused(PrepareRefusal.TooLong)
    }
    return PreparedTerminalText.Ready(text = text, lines = lines)
}

// ── Shell & home-space inspection ──────────────────────────────────────────────────────────

/** Bare lowercase program name (`"-zsh"`, `"/bin/bash"`, `" Fish "` -> `"zsh"`, `"bash"`, `"fish"`). */
internal fun shellProgramOf(foreground: String?): String {
    val firstWord = foreground.orEmpty().trim().split(Regex("\\s+")).firstOrNull().orEmpty()
    return firstWord.removePrefix("-").substringAfterLast('/').removePrefix("-").lowercase(Locale.ROOT)
}

internal fun atShellPrompt(foreground: String?): Boolean =
    shellProgramOf(foreground) in SHELL_PROMPT_PROGRAMS

internal fun takesMultilinePaste(foreground: String?): Boolean =
    shellProgramOf(foreground) in MULTILINE_SAFE_SHELLS

private fun isPlainShellPane(pane: PaneItem): Boolean =
    pane.agent.isNullOrEmpty() && pane.sessionId.isNullOrEmpty() && pane.agentSession.isNullOrEmpty()

private fun paneTerminalAddress(pane: PaneItem): String =
    pane.terminal.ifEmpty { TerminalAddress.PREFIX + pane.pane }

internal fun homeCapableHost(response: PanesResponse?): PaneHost? =
    response?.hosts?.firstOrNull { it.abilities?.homeSpace == true }

internal fun isHomeNodeOutdated(response: PanesResponse?): Boolean {
    if (homeCapableHost(response) != null) return false
    val tabHosts = response?.hosts.orEmpty().filter { it.newTab }
    return tabHosts.any { it.kind.isEmpty() || it.kind == "herdr" }
}

private fun findHomeSpace(response: PanesResponse?): Pair<PaneHost, PaneSpace>? {
    for (host in response?.hosts.orEmpty()) {
        val space = host.workspaces.firstOrNull { it.isHome }
        if (space != null) return host to space
    }
    return null
}

internal fun homePlainPane(response: PanesResponse?, terminalId: String): PaneItem? {
    val (host, space) = findHomeSpace(response) ?: return null
    return host.panes.firstOrNull {
        it.workspaceId == space.id && paneTerminalAddress(it) == terminalId && isPlainShellPane(it)
    }
}

/**
 * Infers whether a new tab in My terminals would safely take multi-line bracketed paste by inspecting sibling
 * plain shells currently sitting at a shell prompt. Returns null if no sibling says; false if all known shells
 * are unsafe (e.g. bash/sh).
 */
internal fun newTabTakesMultiline(response: PanesResponse?): Boolean? {
    val (host, space) = findHomeSpace(response) ?: return null
    val promptShells = host.panes.filter {
        it.workspaceId == space.id && isPlainShellPane(it) && atShellPrompt(it.foreground)
    }
    if (promptShells.isEmpty()) return null
    return promptShells.any { takesMultilinePaste(it.foreground) }
}

// ── Device-local home recency (read-only mirror of HomeTerminalRecency in SharedPreferences "persona-terminal") ──

internal data class PutInTerminalRecency(
    val order: List<String> = emptyList(),
    val pane: Map<String, String> = emptyMap(),
) {
    companion object {
        val EMPTY = PutInTerminalRecency()
        private const val MAX_COMPUTERS = 20

        fun decode(raw: String?): PutInTerminalRecency {
            if (raw.isNullOrBlank()) return EMPTY
            val root = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return EMPTY
            val order = (root["order"] as? JsonArray)
                ?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank) }
                ?.distinct()
                ?.take(MAX_COMPUTERS)
                .orEmpty()
            val allowed = order.toSet()
            val pane = (root["pane"] as? JsonObject)
                ?.entries
                ?.mapNotNull { (mid, value) ->
                    val id = (value as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank)
                    if (mid in allowed && id != null) mid to id else null
                }
                ?.toMap()
                .orEmpty()
            return PutInTerminalRecency(order, pane)
        }
    }
}

// ── Target shell selection ─────────────────────────────────────────────────────────────────

internal data class PutTargetComputer(
    val id: String,
    val online: Boolean,
    val supportsHomeSpace: Boolean = true,
)

internal enum class CopyInsteadReason { Offline, Unable, UnableOutdated, Lines }

internal sealed interface PutTarget {
    /** Reuse the most recently used home-space shell on [machineId], sitting at its prompt. */
    data class ExistingShell(val machineId: String, val terminalId: String) : PutTarget
    /** Open a new tab in My terminals (`reuse = false`), optionally in the Agent's [cwd]. */
    data class NewTab(val machineId: String, val cwd: String? = null) : PutTarget
    /** Nothing is put in a terminal; offer Copy with a plain-language reason. */
    data class Copy(val reason: CopyInsteadReason, val machineId: String) : PutTarget
    /** No computer was used yet and several can keep My terminals; invite the user to open Terminal once. */
    data object Choose : PutTarget
}

internal data class PutTargetInput(
    val assistant: Boolean,
    val chatMachineId: String,
    val sessionCwd: String? = null,
    val computers: List<PutTargetComputer>,
    val listings: Map<String, PanesResponse?>,
    val recency: PutInTerminalRecency = PutInTerminalRecency.EMPTY,
    val lines: Int,
)

/**
 * Selects where the command goes (aligned 1:1 with Web `putTarget`):
 * - Agent chat: always opens a new tab on the Agent's own computer in its working folder (never another computer).
 * - Assistant chat: reuses the last used home shell on the most recently used capable online computer while it
 *   sits at a shell prompt; otherwise opens a new tab there; if none was used yet, opens a new tab on the sole
 *   capable computer, or asks the user to open Terminal once to pick among multiple computers.
 */
internal fun selectPutTarget(input: PutTargetInput): PutTarget {
    val byId = input.computers.associateBy { it.id }
    fun isOnline(mid: String): Boolean = byId[mid]?.online == true
    fun isCapable(mid: String): Boolean =
        isOnline(mid) && byId[mid]?.supportsHomeSpace == true && homeCapableHost(input.listings[mid]) != null

    val several = input.lines > 1
    fun newTabTarget(mid: String, cwd: String? = null): PutTarget =
        if (several && newTabTakesMultiline(input.listings[mid]) == false) {
            PutTarget.Copy(CopyInsteadReason.Lines, mid)
        } else {
            PutTarget.NewTab(mid, cwd?.takeIf(String::isNotBlank))
        }

    if (!input.assistant) {
        val mid = input.chatMachineId
        if (!isOnline(mid)) return PutTarget.Copy(CopyInsteadReason.Offline, mid)
        if (!isCapable(mid)) {
            val reason = if (byId[mid]?.supportsHomeSpace == true && isHomeNodeOutdated(input.listings[mid])) {
                CopyInsteadReason.UnableOutdated
            } else {
                CopyInsteadReason.Unable
            }
            return PutTarget.Copy(reason, mid)
        }
        return newTabTarget(mid, input.sessionCwd)
    }

    val used = input.recency.order.firstOrNull(::isCapable)
    if (used != null) {
        val lastId = input.recency.pane[used]
        val pane = lastId?.let { homePlainPane(input.listings[used], it) }
        if (pane == null || !atShellPrompt(pane.foreground)) {
            return newTabTarget(used)
        }
        return if (several && !takesMultilinePaste(pane.foreground)) {
            PutTarget.Copy(CopyInsteadReason.Lines, used)
        } else {
            PutTarget.ExistingShell(used, paneTerminalAddress(pane))
        }
    }

    val capable = input.computers.filter { isCapable(it.id) }
    return if (capable.size == 1) newTabTarget(capable.first().id) else PutTarget.Choose
}

// ── Shared per-machine panes listing cache with in-flight deduplication ────────────────────

/**
 * Caches `GET /machines/{mid}/panes` across code blocks so a chat with many shell blocks asks each computer once,
 * and deduplicates concurrent refreshes. On button tap, callers pass [PRESS_FRESH_MS] (5s) with a [PRESS_WAIT_MS]
 * (3s) timeout so a slow computer never hangs the button.
 */
internal class PutInTerminalReadsCache(
    private val nowMs: () -> Long = { System.currentTimeMillis() },
) {
    private data class Entry(
        val data: PanesResponse? = null,
        val readAtMs: Long = 0L,
    )

    private val entries = ConcurrentHashMap<String, Entry>()
    private val inFlight = ConcurrentHashMap<String, Deferred<Unit>>()
    private val _version = MutableStateFlow(0L)
    val version: StateFlow<Long> = _version.asStateFlow()

    fun listingOf(machineId: String): PanesResponse? = entries[machineId]?.data

    /**
     * Refreshes each machine in [machineIds] whose cached listing is older than [maxAgeMs], deduplicating
     * concurrent requests per machine.
     */
    suspend fun readListings(
        machineIds: List<String>,
        maxAgeMs: Long = LISTING_CACHE_MS,
        fetch: suspend (String) -> PanesResponse,
    ) {
        if (machineIds.isEmpty()) return
        val now = nowMs()
        coroutineScope {
            machineIds.distinct().map { mid ->
                val existing = inFlight[mid]
                if (existing != null) {
                    existing
                } else {
                    val cached = entries[mid]
                    if (cached != null && cached.readAtMs > 0L && now - cached.readAtMs < maxAgeMs) {
                        CompletableDeferred(Unit)
                    } else {
                        val deferred = async {
                            try {
                                val data = fetch(mid)
                                entries[mid] = Entry(data = data, readAtMs = nowMs())
                            } catch (e: CancellationException) {
                                throw e
                            } catch (_: Exception) {
                                val prev = entries[mid]?.data
                                entries[mid] = Entry(data = prev, readAtMs = nowMs())
                            } finally {
                                inFlight.remove(mid)
                                _version.update { it + 1L }
                            }
                        }
                        val raced = inFlight.putIfAbsent(mid, deferred)
                        if (raced != null) {
                            deferred.cancel()
                            raced
                        } else {
                            deferred
                        }
                    }
                }
            }.awaitAll()
        }
    }

    fun clear() {
        entries.clear()
        inFlight.values.forEach { it.cancel() }
        inFlight.clear()
        _version.update { it + 1L }
    }

    companion object {
        /** Background cache lifetime for listing capability checks (30s). */
        const val LISTING_CACHE_MS: Long = 30_000L
        /** Listings older than this are refreshed when the user taps "Put in terminal" (5s). */
        const val PRESS_FRESH_MS: Long = 5_000L
        /** Longest a tap waits for a refresh before deciding from cached listings (3s). */
        const val PRESS_WAIT_MS: Long = 3_000L
    }
}
