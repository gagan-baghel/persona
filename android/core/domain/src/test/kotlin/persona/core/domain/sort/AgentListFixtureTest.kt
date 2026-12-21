package persona.core.domain.sort

import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.parseTime
import kotlinx.serialization.json.*
import org.junit.Assert.assertEquals
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.junit.runners.Parameterized

@RunWith(Parameterized::class)
class AgentListFixtureTest internal constructor(private val fixture: ListFixture) {
    companion object {
        @JvmStatic @Parameterized.Parameters(name = "{0}")
        fun cases(): List<Array<Any>> = listFixtures("spec/fixtures/sort")
    }

    @Test fun matchesExpected() {
        val input = fixture.input
        val actual = when (fixture.operation) {
            "session_state" -> obj("sessions" to input.sessions().map {
                obj("id" to it.id, "state" to it.state.wire, "is_live" to it.isLive,
                    "is_quiet" to it.isQuiet, "is_waiting" to it.isWaiting, "sort_date" to it.sortDate?.toString())
            })
            "hub_state" -> obj("state" to deriveHubState(
                JsonCodec.decodeFromJsonElement(Session.serializer(), input.getValue("session")),
                parseTime(input.optional("seen_at")),
            ).wire)
            "agents_list" -> {
                val settings = input.obj("settings")
                assumeTrue("iOS-only search settings: ${iosOnlySettings(settings)}", iosOnlySettings(settings).isEmpty())
                val grouping = AgentGrouping.entries.single { it.name.equals(settings.string("grouping"), ignoreCase = true) }
                // The raw root and descendants where a case has them: this list hangs subtasks under their parent and
                // keeps a parent a search finds through them itself (codexTaskForest), as iOS's CodexTasks does before
                // its core gets the prepared `search_subtasks`.
                val sessions = if ("native_sessions" in input) input.objects("native_sessions").map(AgentSession::fromJson) else input.sessions()
                val result = buildAgentList(sessions, input.objects("machines").map {
                    JsonCodec.decodeFromJsonElement(Machine.serializer(), it)
                }, input.obj("pins").preferences(), input.obj("mutes").preferences(), AgentListSettings(
                    grouping = grouping,
                    quick = AgentQuickFilter.entries.single { it.name.equals(settings.string("quick"), ignoreCase = true) },
                    machineFilter = settings.string("machine_filter"), query = settings.string("query"),
                    kept = settings.strings("kept").toSet(), folded = settings.strings("folded").toSet(),
                    heldSeen = (settings["held_seen"] as? JsonObject).orEmpty().mapValues { (_, place) ->
                        AgentSeenPlace.entries.single { it.wire == place.jsonPrimitive.content }
                    },
                    expandedIdle = settings.strings("expanded_idle").toSet(), expandedQuiet = settings.strings("expanded_quiet").toSet(),
                ), held = settings.optional("held"))
                val output = linkedMapOf<String, Any?>(
                    "counts" to result.counts.filterKeys { it.source == null }.mapKeys { it.key.name.replaceFirstChar(Char::lowercase) },
                    "groups" to result.groups.map { group ->
                        linkedMapOf<String, Any?>(
                            "id" to group.id, "title" to group.title, "rows" to group.rows.map { it.id },
                            "visible_rows" to group.visibleRows.map { it.id }, "folded" to group.folded,
                        ).apply {
                            group.parent?.let { put("parent", it) }
                            group.stateCounts?.let { put("state_counts", it.mapKeys { entry -> entry.key.wire }) }
                            group.spoken?.let { put("spoken", it) }
                            if ("held_seen" in settings) put("held_seen", group.heldSeen)
                        }
                    },
                    "unread_shown" to result.unreadShown,
                )
                if (grouping == AgentGrouping.Space) output["quiet_title"] = result.quietTitle
                json(output)
            }
            else -> error("Unknown operation: ${fixture.operation}")
        }
        val expected = when {
            fixture.operation != "agents_list" -> fixture.expected
            input.obj("settings").string("grouping") == "state" -> fiveSections(fixture.expected.jsonObject, input)
            else -> reordered(fixture.expected.jsonObject)
        }
        assertEquals(fixture.name, expected, actual)
    }

    /**
     * These shared cases predate the manager's five-phase view (#15397). Android's By Status now has one section per
     * phase (Needs you → Error → Working → Done → Idle) ordered by `view.rank`; membership, folding and counts carry over.
     * The old sections map to the new ones: Unread, Awaiting reply and Just finished (a row held there included) are Done,
     * Waiting in the background is Working, Waiting is Idle, and a muted row goes by its phase. Each row's phase and rank
     * are its view as an older manager's row ([inferAgentView], replayed against spec/fixtures/agent-view by core:contracts).
     */
    private fun fiveSections(expected: JsonObject, input: JsonObject): JsonElement {
        val byId = input.sessions().associateBy { it.id }
        val keys = listOf("error", "needs", "done", "working", "idle")
        val titles = mapOf("needs" to "需要你", "error" to "出错", "working" to "进行中", "done" to "已完成", "idle" to "空闲")
        val settings = input.obj("settings")
        val folds = settings.strings("folded").toSet()
        val groups = expected.objects("groups")
        val sectionOf = HashMap<String, String>()
        val heldSeen = HashSet<String>()
        for (group in groups.filter { it.string("id").startsWith("state/") }) {
            val old = group.string("id").removePrefix("state/")
            heldSeen += group.strings("held_seen")
            for (row in group.strings("rows")) sectionOf[row] = when (old) {
                "unread", "awaiting", "just_finished" -> "done"
                else -> keys[byId.getValue(row).statusSection]
            }
        }
        // a row held in Just finished keeps that place's view (AgentSession.heldAsFinished); one held in Unread is seen
        val justFinished = groups.filter { it.string("id") == "state/just_finished" }.flatMap { it.strings("rows") }.toSet()
        val row = { id: String -> byId.getValue(id).let { if (id in justFinished && it.isQuiet) it.heldAsFinished() else it } }
        val byRank = settings.string("quick") == "all" && settings.optional("sort") != "updated"
        val comparator = compareBy<AgentSession> { if (byRank) it.view.rank else 0 }
            .thenByDescending { it.sortDate }.thenBy { it.session.sessionId }.thenBy { it.id }
        val order = groups.flatMap { it.strings("rows") }
        val stateGroups = keys.mapNotNull { key ->
            val rows = order.filter { sectionOf[it] == key }.map(row).sortedWith(comparator).map { it.id }
                .takeIf { it.isNotEmpty() } ?: return@mapNotNull null
            val id = "state/$key"
            val folded = settings.string("query").isEmpty() && (id in folds || id == StateSeenGroup && StateSeenOpened !in folds)
            JsonObject(buildMap {
                put("id", JsonPrimitive(id)); put("title", JsonPrimitive(titles.getValue(key)))
                put("rows", JsonArray(rows.map(::JsonPrimitive)))
                put("visible_rows", JsonArray((if (folded) emptyList() else rows).map(::JsonPrimitive)))
                put("folded", JsonPrimitive(folded))
                if ("held_seen" in settings) put("held_seen", JsonArray(rows.filter { it in heldSeen }.map(::JsonPrimitive)))
            })
        }
        val others = groups.filterNot { it.string("id").startsWith("state/") }
        return JsonObject(expected + ("groups" to JsonArray(others + stateGroups)) +
            ("counts" to JsonObject(expected.obj("counts") + countChanges.getOrElse(fixture.name) { emptyMap() })))
    }

    /**
     * Outside By Status a held, seen row no longer ranks as Unread (iOS `AgentListOrder.rank`): it goes by its view, after
     * live work and the idle peers updated later, as the web's replay of these cases (#16330) also reorders them.
     */
    private fun reordered(expected: JsonObject): JsonElement {
        val rows = rowOrders[fixture.name.substringAfterLast("/")] ?: return expected
        return JsonObject(expected + ("groups" to JsonArray(expected.objects("groups").map { group ->
            val order = rows[group.string("id")] ?: return@map group
            val visible = group.strings("visible_rows").toSet()
            JsonObject(group + mapOf("rows" to JsonArray(order.map(::JsonPrimitive)),
                "visible_rows" to JsonArray(order.filter { it in visible }.map(::JsonPrimitive))))
        })))
    }

    private val rowOrders = mapOf(
        "held_quiet_space_stays_active" to mapOf("machine-a/space-a" to listOf("machine-a/seen", "machine-a/held")),
        "held_set_quiet_space_stays_active" to mapOf("machine-a/space-a" to listOf("machine-a/idle-peer", "machine-a/read")),
        "held_set_machine_section_shows_read_rows" to
            mapOf("machine/machine-a" to listOf("machine-a/work", "machine-a/idle", "machine-a/read")),
    )

    /** Quick-filter counts that move with `view.counted`: Needs you counts only the rows the manager counts. */
    private val countChanges: Map<String, Map<String, JsonElement>> = emptyMap()

    /**
     * The settings of iOS's Agents search this list has no counterpart for, as a case sets them (spec/fixtures/sort/README.md):
     * a search scope other than All, Search as Code, and the dedicated machine, harness, project, model and pinned settings.
     * Their cases are skipped here, not failed.
     */
    private fun iosOnlySettings(settings: JsonObject): List<String> = buildList {
        settings.optional("search_scope")?.takeIf { it != "all" }?.let { add("search_scope=$it") }
        if (settings.optional("search_as_code") == "true") add("search_as_code")
        for (key in listOf("machine_title_filter", "harness_filter", "project_filter", "model_filter"))
            if (!settings.optional(key).isNullOrEmpty()) add(key)
        if (settings.optional("pinned_only") == "true") add("pinned_only")
    }
}
