package persona.core.domain.sort

import persona.core.contracts.GroupKeys
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.SpaceOrderRef
import java.util.Locale

/**
 * Space detail always includes pinned members and preserves the terminal's tab and pane order.
 * [looseFolder] is the path of a standalone directory group in By Project.
 */
data class AgentSpace(val id: String, val name: String, val members: List<AgentSession>, val looseFolder: String? = null) {
    val machineId: String get() = members.first().session.machineId
    /** True when any session in this space carries `space_role == "home"` (the computer's My terminals home space). */
    val isHomeSpace: Boolean
        get() = members.any { persona.core.contracts.api.PaneSpaceRole.of(it.session.spaceRole) == persona.core.contracts.api.PaneSpaceRole.Home }
    /** The group id the hub's `space_order` names this space by (#19150): `space_id` else `workspace_id`, or `""` for no space. */
    val orderId: String get() = members.firstNotNullOfOrNull { it.session.projectGroupId() }.orEmpty()
    /** A session that can identify the terminal space, even when a loose row sorts first. */
    val terminalSession: Session? get() = members.firstOrNull { it.session.terminalSpaceId() != null }?.session
    val preferenceKey: String get() = "$machineId/$name"
    val cwd: String get() = members.first().session.cwd
    val projectFolder: String? get() {
        looseFolder?.let { return it }
        if (orderId.isEmpty()) return null
        return mostCommonFolder(members.mapNotNull { row ->
            row.session.workspaceCwd?.takeIf(String::isNotBlank) ?: row.session.cwd.takeIf(String::isNotBlank)
        })
    }
    val priority: Int get() = members.minOf { it.state.priority }
    val updatedAt get() = members.mapNotNull { it.updatedAt }.maxOrNull()
    val quiet: Boolean get() = quiet(AgentPreferences())
    /**
     * Nothing in it goes on: every agent is seen, none waits for the user's reply, and no held row belongs here
     * (iOS `AgentListOrder.isQuiet`). Idle-row visibility is separately [AgentSession.stays].
     * Ordinary pinned sessions already keep their row visible; they do not by themselves promote a quiet space.
     */
    fun quiet(mutes: AgentPreferences): Boolean = members.none {
        !it.isQuiet || it.isWaiting || it.awaitsReply(mutes) || it.justFinished(mutes) || it.heldInList
    }
}

private fun Session.terminalSpaceId(): String? = spaceId?.takeIf { it.isNotEmpty() && it != "-" }

/** The hub's project key, when this session belongs to a space or workspace. */
fun Session.projectGroupId(): String? = terminalSpaceId() ?: workspaceId?.takeIf(String::isNotEmpty)

private fun mostCommonFolder(paths: List<String>): String? = paths.groupingBy { it }.eachCount().entries
    .minWithOrNull(compareByDescending<Map.Entry<String, Int>> { it.value }.thenBy { it.key })?.key

/** Match the shared core's `space_groups`: determine owners from named groups before adding loose rows. */
private fun projectMembers(rows: List<AgentSession>): Map<String, List<AgentSession>> {
    val groups = mutableMapOf<String, MutableList<AgentSession>>()
    val loose = mutableListOf<AgentSession>()
    for (row in rows) {
        val group = row.session.projectGroupId()
        if (group == null) loose += row
        else groups.getOrPut("${row.session.machineId}/$group") { mutableListOf() }.add(row)
    }
    if (loose.isEmpty()) return groups

    val owners = mutableMapOf<Pair<String, String>, String?>()
    for ((id, members) in groups) {
        // Match on raw cwd, even when workspaceCwd supplies the New Agent directory.
        val cwd = mostCommonFolder(members.mapNotNull { it.session.cwd.takeIf(String::isNotEmpty) }) ?: continue
        val key = members.first().session.machineId to cwd
        owners[key] = if (key in owners) null else id
    }
    for (row in loose) {
        val machine = row.session.machineId
        val cwd = row.session.cwd
        val id = if (cwd.isEmpty()) "$machine/-" else owners[machine to cwd] ?: "$machine/-/$cwd"
        groups.getOrPut(id) { mutableListOf() }.add(row)
    }
    return groups
}

fun agentSpaces(sessions: List<AgentSession>, byProject: Boolean = false): List<AgentSpace> {
    val rows = sessions.filter { it.isLive && !it.session.assistant }
    val groups = if (byProject) projectMembers(rows) else rows.groupBy { "${it.session.machineId}/${it.session.spaceId ?: "-"}" }
    return groups.map { (id, members) ->
        val first = members.first().session
        val name = first.spaceName ?: first.folderName
        val looseFolder = first.cwd.takeIf { byProject && it.isNotEmpty() && first.projectGroupId() == null }
        // The tabs in order, a tab's agents by their place in it (#2320: the initiator first).
        val sorted = members.sortedWith(compareBy<AgentSession> { it.session.slotIndex ?: 0 }
            .thenBy { it.session.slotId.orEmpty() }.thenBy(PaneOrder) { it.session })
        AgentSpace(id, name, sorted, looseFolder)
    }.sortedWith(compareBy<AgentSpace> { it.priority }.thenByDescending { it.updatedAt }.thenBy { it.id })
}

/** Stable structural order for spaces (`sort: "structural"`): named spaces by host `space_index`, then name and id. */
internal val StructuralSpaceOrder: Comparator<AgentSpace> = compareBy<AgentSpace>(
    { if (it.orderId.isEmpty()) 1 else 0 },
    { space -> space.members.mapNotNull { it.session.spaceIndex }.minOrNull() ?: Int.MAX_VALUE },
    { it.name },
    { it.id },
)

/**
 * Orders [spaces] (already in the app's own order) according to the hub's `space_order` (#19150;
 * `docs/protocol/agent-states.md` "Space order"): named spaces first-to-last per hub, then unnamed
 * spaces in the app's order. Across multiple hubs each hub keeps its own order while the app's order
 * chooses between their next spaces; a hub with no entries keeps the app's order.
 */
fun orderSpacesByHub(spaces: List<AgentSpace>, spaceOrder: List<SpaceOrderRef>?, byProject: Boolean = false): List<AgentSpace> {
    if (spaceOrder.isNullOrEmpty() || spaces.size <= 1) return spaces
    val placesByHub = mutableMapOf<String?, MutableMap<Pair<String, String>, Int>>()
    for (ref in spaceOrder) {
        val hub = GroupKeys.namespaceOf(ref.machineId)
        val places = placesByHub.getOrPut(hub) { mutableMapOf() }
        places.putIfAbsent(ref.machineId to ref.id, places.size)
    }
    val hubs = mutableListOf<String?>()
    val queues = mutableMapOf<String?, MutableList<Pair<Int, Int>>>()
    spaces.forEachIndexed { index, space ->
        val hub = GroupKeys.namespaceOf(space.machineId)
        if (hub !in queues) hubs += hub
        val place = placesByHub[hub]?.let { places ->
            if (byProject) places[space.machineId to space.orderId]
            else space.members.mapNotNull { places[space.machineId to it.session.projectGroupId().orEmpty()] }.minOrNull()
                ?: places[space.machineId to space.orderId]
        } ?: Int.MAX_VALUE
        queues.getOrPut(hub) { mutableListOf() }.add(index to place)
    }
    val heads = hubs.map { hub ->
        ArrayDeque(
            queues.getValue(hub)
                .sortedWith(compareBy<Pair<Int, Int>> { it.second }.thenBy { it.first })
                .map { it.first },
        )
    }
    val out = ArrayList<AgentSpace>(spaces.size)
    while (true) {
        val next = heads.indices.filter { heads[it].isNotEmpty() }.minByOrNull { heads[it].first() } ?: break
        out += spaces[heads[next].removeFirst()]
    }
    return out
}

/** A project's folder on its own computer, and the parent displayed when the project name is shared. */
data class AgentProjectFolder(val machineId: String, val path: String, val qualifier: String? = null)

internal fun projectFolders(spaces: List<AgentSpace>, machines: List<Machine>): Map<String, AgentProjectFolder> {
    val names = spaces.groupingBy { it.machineId to it.name.lowercase(Locale.ROOT) }.eachCount()
    val homes = machines.associate { it.id to it.home }
    return spaces.mapNotNull { space ->
        val folder = space.projectFolder ?: return@mapNotNull null
        val qualifier = if (names.getValue(space.machineId to space.name.lowercase(Locale.ROOT)) > 1)
            projectParent(folder, homes[space.machineId].orEmpty()) else null
        space.id to AgentProjectFolder(space.machineId, folder, qualifier)
    }.toMap()
}

private fun projectParent(folder: String, home: String): String? {
    val path = folder.trimEnd('/', '\\')
    val separator = path.indexOfLast { it == '/' || it == '\\' }
    if (separator < 0) return null
    val windows = '\\' in path || path.getOrNull(1) == ':'
    val root = separator == 0 || windows && separator == 2 && path[1] == ':'
    val parent = path.take(separator + if (root) 1 else 0)
    val prefix = home.trimEnd('/', '\\')
    if (prefix.isEmpty()) return parent
    if (parent.equals(prefix, ignoreCase = windows)) return "~"
    return if (parent.startsWith(prefix, ignoreCase = windows) && parent.getOrNull(prefix.length) in listOf('/', '\\'))
        "~" + parent.drop(prefix.length) else parent
}

fun AgentPreferences.togglePin(id: String, space: Boolean = false): AgentPreferences {
    fun List<String>.toggle() = if (id in this) filterNot { it == id } else this + id
    return if (space) copy(spaces = spaces.toggle()) else copy(sessions = sessions.toggle())
}

/** Same rule as iOS: muting inside a muted space is the agent's own mute, so it survives unmuting the space. */
fun AgentPreferences.toggleMute(id: String, spaceKey: String?): AgentPreferences {
    val rest = copy(sessions = sessions.filterNot { it == id }, allowed = allowed - id)
    return when {
        !mutes(id, spaceKey) -> rest.copy(sessions = rest.sessions + id)
        spaceKey != null && spaceKey in spaces -> rest.copy(allowed = rest.allowed + id)
        else -> rest
    }
}
