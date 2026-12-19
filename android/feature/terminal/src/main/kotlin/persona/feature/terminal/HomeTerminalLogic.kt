package persona.feature.terminal

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.MAX_TAB_LABEL_LENGTH
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.normalizeTabLabel
import persona.core.domain.engines.HostAbilities

// Pure rules for the Terminal home space (My terminals, docs/integrations/terminal.md "Home space"),
// tab rename/close safety (aligned with Web home-terminal.ts / home-tabs.ts and iOS HomeTerminal.swift),
// and device-local saved commands. Tested directly without Android dependencies.

/** A plain shell pane: no Agent runs there, and it is not a stopped Agent's retained terminal. */
fun isPlainHomeShell(pane: PaneItem): Boolean =
    pane.agent.isNullOrEmpty() && pane.sessionId.isNullOrEmpty() && pane.agentSession.isNullOrEmpty()

/** The host whose node explicitly announced `abilities.home_space == true`; null on older nodes or unsupported engines. */
fun homeHost(response: PanesResponse?): PaneHost? =
    response?.hosts?.firstOrNull { it.abilities?.homeSpace == true }

/** One plain shell of My terminals, as the horizontal tab strip displays it. */
data class HomeShell(
    /** What the terminal stream opens by (`pane:<pane>`). */
    val id: String,
    /** The host's bare pane id (`w1:p2`). */
    val pane: String,
    val tabId: String,
    /** Tab number when the host numbers tabs. */
    val number: Int? = null,
    /** The tab's label (or pane title fallback); empty means the UI uses its localized "Terminal" label. */
    val label: String = "",
    /** Secondary description (title / foreground program), for accessibility or tooltips. */
    val title: String = "",
    /** Foreground program reported by the host, without reading the screen. */
    val foreground: String? = null,
)

/** The home space (`role == "home"`) and its owning host, once created on the computer. */
data class HomeSpaceInfo(
    val host: PaneHost,
    val space: PaneSpace,
    val abilities: HostAbilities,
    val shells: List<HomeShell>,
) {
    /** Whether the home space lists [terminalId] (including an Agent started in one of its tabs). */
    fun containsTerminal(terminalId: String): Boolean =
        host.panes.any { it.workspaceId == space.id && (paneTerminalId(it) == terminalId || it.sessionId == terminalId) }
}

private fun paneTerminalId(pane: PaneItem): String =
    pane.terminal.ifEmpty { TerminalAddress.PREFIX + pane.pane }

private fun homePaneNumber(pane: String): Int =
    Regex(":p(\\d+)$").find(pane)?.groupValues?.get(1)?.toIntOrNull() ?: Int.MAX_VALUE

private fun naturalCompare(a: String, b: String): Int {
    val parts = Regex("\\d+|\\D+")
    val left = parts.findAll(a).map { it.value }.toList()
    val right = parts.findAll(b).map { it.value }.toList()
    for (i in 0 until minOf(left.size, right.size)) {
        val x = left[i]
        val y = right[i]
        val cmp = if (x[0].isDigit() && y[0].isDigit()) {
            x.toBigInteger().compareTo(y.toBigInteger())
        } else {
            x.compareTo(y)
        }
        if (cmp != 0) return cmp
    }
    return left.size - right.size
}

/**
 * Finds the home space strictly by wire `role == "home"`, never by matching a label such as `~` or `Persona ~/`.
 * Ordinary workspaces whose label happens to be `~` remain ordinary workspaces.
 */
fun homeSpace(response: PanesResponse?): HomeSpaceInfo? {
    for (host in response?.hosts.orEmpty()) {
        val space = host.workspaces.firstOrNull { it.isHome } ?: continue
        val tabsById = host.tabs.filter { it.workspaceId == space.id }.associateBy { it.id }
        val shells = host.panes
            .filter { it.workspaceId == space.id && isPlainHomeShell(it) }
            .sortedWith(
                compareBy<PaneItem> { tabsById[it.tabId]?.number ?: Int.MAX_VALUE }
                    .then { a, b -> naturalCompare(a.tabId, b.tabId) }
                    .thenBy { homePaneNumber(it.pane) },
            )
            .map { pane ->
                val tab = tabsById[pane.tabId]
                val trimmedTitle = pane.title?.trim().orEmpty()
                val trimmedFg = pane.foreground?.trim().orEmpty()
                val details = listOf(trimmedTitle, trimmedFg)
                    .filter(String::isNotEmpty)
                    .distinct()
                    .joinToString(" · ")
                HomeShell(
                    id = paneTerminalId(pane),
                    pane = pane.pane,
                    tabId = pane.tabId,
                    number = tab?.number,
                    label = tab?.label?.trim()?.takeIf(String::isNotEmpty) ?: trimmedTitle,
                    title = details,
                    foreground = pane.foreground,
                )
            }
        return HomeSpaceInfo(host = host, space = space, abilities = HostAbilities.of(host), shells = shells)
    }
    return null
}

/** Plain shells of the computer's home space, in tab order. */
fun homeShells(response: PanesResponse?): List<HomeShell> = homeSpace(response)?.shells.orEmpty()

/** Whether any host of the computer currently lists [terminalId]. */
fun listsTerminal(response: PanesResponse?, terminalId: String): Boolean =
    response?.hosts.orEmpty().any { host ->
        host.panes.any { paneTerminalId(it) == terminalId || it.sessionId == terminalId }
    }

/** Why a computer cannot keep My terminals. */
enum class HomeUnavailable {
    HubOutdated,
    UnknownComputer,
    Offline,
    Loading,
    NodeOutdated,
    OtherEngine,
    NoEngine,
}

/**
 * Why an online computer's listing cannot keep My terminals; null when ready.
 * Only classic herdr keeps the home space: when no host reports `abilities.home_space`:
 * - [HomeUnavailable.NodeOutdated] if a herdr host opens tabs (an older node Persona can update);
 * - [HomeUnavailable.OtherEngine] if only other terminal apps open tabs;
 * - [HomeUnavailable.NoEngine] if no host opens tabs.
 */
fun homeUnavailable(response: PanesResponse?): HomeUnavailable? {
    if (homeHost(response) != null) return null
    val tabHosts = response?.hosts.orEmpty().filter { it.newTab }
    if (tabHosts.any { it.kind.isEmpty() || it.kind == "herdr" }) return HomeUnavailable.NodeOutdated
    return if (tabHosts.isNotEmpty()) HomeUnavailable.OtherEngine else HomeUnavailable.NoEngine
}

// ── Recency (device-local, IDs only, never uploaded) ───────────────────────────────

/**
 * Computers this device recently opened a home-space terminal on (newest first) and the last terminal shown on each.
 */
data class HomeTerminalRecency(
    val order: List<String> = emptyList(),
    val pane: Map<String, String> = emptyMap(),
) {
    /** Records that [terminalId] was shown on [machineId], promoting [machineId] to the front. */
    fun noteShown(machineId: String, terminalId: String): HomeTerminalRecency {
        if (machineId.isBlank() || terminalId.isBlank()) return this
        if (order.firstOrNull() == machineId && pane[machineId] == terminalId) return this
        val nextOrder = (listOf(machineId) + order.filterNot { it == machineId }).take(MAX_RECENT_COMPUTERS)
        val nextPane = buildMap {
            for (mid in nextOrder) {
                if (mid == machineId) put(mid, terminalId)
                else pane[mid]?.let { put(mid, it) }
            }
        }
        return HomeTerminalRecency(nextOrder, nextPane)
    }

    /** Forgets [terminalId] on [machineId] when closed or gone, preserving [machineId]'s position in [order]. */
    fun forgetShell(machineId: String, terminalId: String): HomeTerminalRecency {
        if (pane[machineId] != terminalId) return this
        return copy(pane = pane - machineId)
    }

    companion object {
        const val MAX_RECENT_COMPUTERS = 20
        val EMPTY = HomeTerminalRecency()

        fun decode(raw: String?): HomeTerminalRecency {
            if (raw.isNullOrBlank()) return EMPTY
            val root = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return EMPTY
            val order = (root["order"] as? JsonArray)
                ?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank) }
                ?.distinct()
                ?.take(MAX_RECENT_COMPUTERS)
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
            return HomeTerminalRecency(order, pane)
        }

        fun encode(recency: HomeTerminalRecency): String = buildJsonObject {
            put("order", buildJsonArray { recency.order.forEach { add(JsonPrimitive(it)) } })
            put("pane", buildJsonObject { recency.pane.forEach { (k, v) -> put(k, JsonPrimitive(v)) } })
        }.toString()
    }
}

/** Orders computers with recently used ones first, preserving hub order for the rest. */
fun <T> orderByRecency(computers: List<T>, recency: HomeTerminalRecency, idOf: (T) -> String): List<T> {
    if (recency.order.isEmpty() || computers.size <= 1) return computers
    val ranks = recency.order.withIndex().associate { it.value to it.index }
    return computers.withIndex()
        .sortedWith(compareBy<IndexedValue<T>> { ranks[idOf(it.value)] ?: Int.MAX_VALUE }.thenBy { it.index })
        .map { it.value }
}

// ── Resolution (which computer & shell HomeTerminal displays) ──────────────────────

data class HomeTerminalComputer(
    val id: String,
    val name: String,
    val online: Boolean,
    val supportsHomeSpace: Boolean,
)

data class HomeTerminalListing(
    val response: PanesResponse? = null,
    val error: String? = null,
) {
    val settled: Boolean get() = response != null || error != null
}

fun homeTerminalKey(machineId: String, terminalId: String): String = "$machineId\n$terminalId"

sealed interface HomeTerminalResolution {
    val machineId: String? get() = null

    data object HubOutdated : HomeTerminalResolution
    data object NoComputers : HomeTerminalResolution
    data object NoneOnline : HomeTerminalResolution
    data object NoneCapable : HomeTerminalResolution
    data object Reading : HomeTerminalResolution
    data class Pick(val computers: List<HomeTerminalComputer>) : HomeTerminalResolution
    data class Unknown(override val machineId: String) : HomeTerminalResolution
    data class Offline(override val machineId: String) : HomeTerminalResolution
    data class Loading(override val machineId: String) : HomeTerminalResolution
    data class ReadError(override val machineId: String, val error: String) : HomeTerminalResolution
    data class Unsupported(override val machineId: String, val reason: HomeUnavailable) : HomeTerminalResolution
    data class Show(override val machineId: String, val terminalId: String) : HomeTerminalResolution
    data class Create(override val machineId: String) : HomeTerminalResolution
    data class Closed(override val machineId: String) : HomeTerminalResolution
}

/**
 * Decides which computer and shell the Terminal page displays (mirrors Web `resolveHome` and iOS `HomeTerminal.resolve`):
 * - Explicit computer -> last used computer (never silently swapped if offline or outdated) ->
 *   sole capable online computer -> sole outdated online computer -> picker or empty status.
 * - On the chosen computer: explicit shell unless confirmed gone (then last remaining shell, or [HomeTerminalResolution.Closed]
 *   without auto-creating a new shell), else remembered shell if still in the home space, else [HomeTerminalResolution.Create]
 *   (`POST /panes {home: true, reuse: true}`).
 */
fun resolveHomeTerminal(
    hubSupported: Boolean,
    computers: List<HomeTerminalComputer>,
    requestedMachineId: String? = null,
    requestedTerminalId: String? = null,
    recency: HomeTerminalRecency = HomeTerminalRecency.EMPTY,
    listings: Map<String, HomeTerminalListing> = emptyMap(),
    gone: Set<String> = emptySet(),
): HomeTerminalResolution {
    if (!hubSupported) return HomeTerminalResolution.HubOutdated
    val byId = computers.associateBy { it.id }

    val target: HomeTerminalComputer = when {
        !requestedMachineId.isNullOrBlank() ->
            byId[requestedMachineId] ?: return HomeTerminalResolution.Unknown(requestedMachineId)
        else -> {
            val remembered = recency.order.firstNotNullOfOrNull { byId[it] }
            if (remembered != null) {
                remembered
            } else {
                if (computers.isEmpty()) return HomeTerminalResolution.NoComputers
                val online = computers.filter { it.online }
                if (online.isEmpty()) return HomeTerminalResolution.NoneOnline
                val supportedOnline = online.filter { it.supportsHomeSpace }
                val candidates = supportedOnline.ifEmpty { online }
                if (candidates.any { listings[it.id]?.settled != true }) return HomeTerminalResolution.Reading
                val capable = candidates.filter { c ->
                    c.supportsHomeSpace && homeHost(listings[c.id]?.response) != null
                }
                if (capable.size > 1) return HomeTerminalResolution.Pick(capable)
                if (capable.size == 1) {
                    capable.first()
                } else {
                    val outdated = candidates.filter { c ->
                        c.supportsHomeSpace && listings[c.id]?.response != null &&
                            homeUnavailable(listings[c.id]?.response) == HomeUnavailable.NodeOutdated
                    }
                    if (outdated.size == 1) outdated.first() else return HomeTerminalResolution.NoneCapable
                }
            }
        }
    }

    if (!target.supportsHomeSpace) {
        return HomeTerminalResolution.Unsupported(target.id, HomeUnavailable.HubOutdated)
    }
    if (!target.online) return HomeTerminalResolution.Offline(target.id)
    val listing = listings[target.id]
    val response = listing?.response
    if (response == null) {
        return if (listing?.error != null) HomeTerminalResolution.ReadError(target.id, listing.error)
        else HomeTerminalResolution.Loading(target.id)
    }
    val why = homeUnavailable(response)
    if (why != null) return HomeTerminalResolution.Unsupported(target.id, why)

    fun isGone(id: String) = homeTerminalKey(target.id, id) in gone

    if (requestedMachineId == target.id && !requestedTerminalId.isNullOrBlank()) {
        if (!isGone(requestedTerminalId)) return HomeTerminalResolution.Show(target.id, requestedTerminalId)
        val fallback = homeShells(response).filterNot { isGone(it.id) }.lastOrNull()
        return if (fallback != null) HomeTerminalResolution.Show(target.id, fallback.id)
        else HomeTerminalResolution.Closed(target.id)
    }

    val last = recency.pane[target.id]
    if (!last.isNullOrBlank() && !isGone(last) && homeSpace(response)?.containsTerminal(last) == true) {
        return HomeTerminalResolution.Show(target.id, last)
    }
    return HomeTerminalResolution.Create(target.id)
}

// ── Tab rename & safe close rules (aligned with Web home-tabs.ts) ──────────────────

/** Plain shells at their prompt: closing a tab running only these needs no confirmation. */
val PLAIN_SHELL_PROGRAMS: Set<String> = setOf("zsh", "bash", "fish", "sh")

/** Bare program name from a host's `foreground` string (`-zsh` and `/bin/zsh` -> `zsh`; empty if absent). */
fun foregroundProgramName(foreground: String?): String {
    val firstWord = foreground?.trim()?.split(Regex("\\s+"))?.firstOrNull().orEmpty()
    return firstWord.substringAfterLast('/').removePrefix("-")
}

/** Whether [foreground] is a plain shell at its prompt (unknown/empty is NOT considered safe). */
fun isPlainShellProgram(foreground: String?): Boolean =
    foregroundProgramName(foreground).lowercase() in PLAIN_SHELL_PROGRAMS

/** What closing a tab would stop: an Agent or a non-shell foreground program (blank name = unknown program). */
sealed interface TabCloseStop {
    data class Agent(val kind: String) : TabCloseStop
    data class Program(val name: String) : TabCloseStop
}

/**
 * Checks whether closing [tabId] in the home space would stop something other than a plain shell at its prompt.
 * Returns null if every pane in [tabId] is a plain shell at its prompt (or if [tabId] is not listed).
 */
fun closeTabStops(response: PanesResponse?, tabId: String): TabCloseStop? {
    val found = homeSpace(response) ?: return null
    for (pane in found.host.panes) {
        if (pane.workspaceId != found.space.id || pane.tabId != tabId) continue
        val agent = pane.agent
        if (!agent.isNullOrBlank()) return TabCloseStop.Agent(agent)
        if (!isPlainShellProgram(pane.foreground)) return TabCloseStop.Program(foregroundProgramName(pane.foreground))
    }
    return null
}

/** All terminal addresses (`pane:...`) belonging to [tabId] inside the home space. */
fun homeTabTerminals(response: PanesResponse?, tabId: String): List<String> {
    val found = homeSpace(response) ?: return emptyList()
    return found.host.panes
        .filter { it.workspaceId == found.space.id && it.tabId == tabId }
        .map(::paneTerminalId)
}

/**
 * Next shell to display after closing [tabId]: the next shell to its right in the strip, else the last one to its left.
 * Returns null when no other shell remains (the UI enters [HomeTerminalResolution.Closed] and never auto-opens a new shell).
 */
fun nextShellAfterTabClose(shells: List<HomeShell>, tabId: String): String? {
    val at = shells.indexOfFirst { it.tabId == tabId }
    val after = if (at < 0) null else shells.drop(at).firstOrNull { it.tabId != tabId }
    return (after ?: shells.lastOrNull { it.tabId != tabId })?.id
}

/** Validates and normalizes a new tab name (1..80 code points, collapsed spaces); null if empty or unchanged. */
fun nextTabName(typed: String?, current: String): String? {
    val name = normalizeTabLabel(typed.orEmpty())
    if (name.isEmpty() || name == normalizeTabLabel(current)) return null
    val codePoints = name.codePointCount(0, name.length)
    return if (codePoints <= MAX_TAB_LABEL_LENGTH) name
    else name.substring(0, name.offsetByCodePoints(0, MAX_TAB_LABEL_LENGTH)).trimEnd()
}

// ── Saved commands (device-local, shell defaults until edited, never auto-Enter) ───

object SavedCommands {
    /** Shell-focused defaults shown until the user edits the list (mirrors Web `SHELL_SHORTCUTS`). */
    val SHELL_DEFAULTS: List<String> = listOf("ls -la", "cd ~", "git status", "git pull", "df -h")

    fun resolve(stored: List<String>?): List<String> = stored ?: SHELL_DEFAULTS

    fun decode(raw: String?): List<String>? {
        if (raw == null) return null
        val arr = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonArray }.getOrNull() ?: return null
        return arr.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
    }

    fun encode(commands: List<String>): String = buildJsonArray {
        commands.forEach { add(JsonPrimitive(it)) }
    }.toString()

    fun add(current: List<String>, raw: String): List<String>? {
        val cleaned = raw.trim()
        if (cleaned.isEmpty()) return null
        return current + cleaned
    }

    fun update(current: List<String>, index: Int, raw: String): List<String>? {
        if (index !in current.indices) return null
        val cleaned = raw.trim()
        if (cleaned.isEmpty()) return null
        return current.toMutableList().apply { this[index] = cleaned }
    }

    fun remove(current: List<String>, index: Int): List<String> {
        if (index !in current.indices) return current
        return current.toMutableList().apply { removeAt(index) }
    }

    fun move(current: List<String>, index: Int, delta: Int): List<String> {
        val to = index + delta
        if (index !in current.indices || to !in current.indices) return current
        return current.toMutableList().apply {
            val item = this[index]
            this[index] = this[to]
            this[to] = item
        }
    }
}
