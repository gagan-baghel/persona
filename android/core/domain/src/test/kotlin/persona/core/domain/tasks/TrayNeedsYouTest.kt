package persona.core.domain.tasks

import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.InboxSuggestion
import persona.core.contracts.Interaction
import persona.core.contracts.JsonCodec
import persona.core.contracts.PlanTask
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.AssistantInboxDraft
import java.time.Instant

/**
 * The main conversation's Needs you as one projection (#23995): the in-app tray and the home-screen widget read the same
 * rows and count, so a task waiting for the owner's go-live approval is "Needs you" on both, cards or not.
 */
class TrayNeedsYouTest {
    private val at = "2026-11-10T08:00:00Z"
    private val now = Instant.parse("2026-11-10T09:30:00Z").toEpochMilli()
    private val main = SessionKey("hub", "main")
    private val idle = Session(machineId = "box", sessionId = "worker", title = "Example Agent", cwd = "/example",
        state = "idle", status = "idle", updatedAt = at)

    private fun todo(id: String, extra: String) = JsonCodec.decodeFromString(Todo.serializer(), """
        {"id":"$id","title":"Task $id","origin":"main","created_at":"$at","updated_at":"$at",
         "agents":[{"machine_id":"box","session_id":"worker-$id","linked_at":"$at"}]$extra}
    """.trimIndent())

    /** Merged and waiting for the owner to let it go live: no card anywhere, only the to-do says so. */
    private val goLive = todo("live", ""","delivery":{"state":"merged","gate":"Approve the go-live","unblock":"user"}""")
    private val verdict = todo("verdict", ""","supervision":{"supervisor":"main","state":"needs_user","reviews":[{"at":"$at","verdict":"needs_user","note":"Pick a route."}]}""")
    private val plan = TaskPlan("plan-1", "main", listOf(PlanTask(title = "Draft the outline")), "open", at)
    private val message = FeedItem("feed-1", "main", at, "message", body = buildJsonObject {
        put("item_id", "mail-1"); put("title", "Reply to the landlord"); put("draft", "Thanks, Tuesday works.")
    })
    private val inbox = AssistantInboxDraft("lark-1", "Team chat", InboxSuggestion(kind = "reply", text = "On it."))
    private val own = Interaction("own-1", main.machineId, main.sessionId, kind = "question", createdAt = at)

    private fun needs(todos: List<Todo>, cards: List<Interaction> = emptyList(), plans: List<TaskPlan> = emptyList(),
        feed: List<FeedItem> = emptyList(), drafts: List<AssistantInboxDraft> = emptyList()): TrayNeedsYou {
        val entries = assistantEntries("main", "main", todos, listOf(idle), cards, plans, feed, now)
        return trayNeedsYou("main", entries, cards, drafts, groupByOrigin = true)
    }

    @Test fun aGoLiveApprovalNeedsTheOwnerWithoutAnyCard() {
        val got = needs(listOf(goLive))
        assertEquals(1, got.count)
        val first = got.first as TrayNeedsYouRow.Task
        assertEquals("live", first.entry.todo.id)
    }

    @Test fun nothingWaitingIsZeroAndNoFirstRow() {
        val got = needs(emptyList())
        assertEquals(0, got.count)
        assertNull(got.first)
    }

    @Test fun countsAndOrdersEveryKindAsTheTrayDraws() {
        val got = needs(listOf(goLive, verdict), cards = listOf(own), plans = listOf(plan), feed = listOf(message), drafts = listOf(inbox))
        // own card, plan, the two decisions (go-live hold before the verdict: both rank 0, newest created first, same time: listed order), drafts
        assertEquals(got.rows.size, got.count)
        assertEquals(6, got.count)
        assertEquals("request:own-1", got.rows[0].key)
        assertEquals("plan:plan-1", got.rows[1].key)
        assertEquals(setOf("task:live", "task:verdict"), got.rows.subList(2, 4).map { it.key }.toSet())
        assertEquals(listOf("draft:lark-1", "draft:feed-1"), got.rows.subList(4, 6).map { it.key })
        assertTrue(got.rows.subList(2, 4).all { it is TrayNeedsYouRow.Task })
    }

    @Test fun anAskingTaskIsOneRowAtItsOldestCard() {
        val ask = Interaction("ask-1", "box", "worker-verdict", kind = "permission", createdAt = at)
        val later = Interaction("ask-2", "box", "worker-verdict", kind = "question", createdAt = "2026-11-10T08:05:00Z")
        val got = needs(listOf(verdict), cards = listOf(later, ask))
        assertEquals(1, got.count)
        val row = got.first as TrayNeedsYouRow.Card
        assertEquals("ask-1", row.request.id)
        assertEquals("task:verdict", row.key)
    }

    @Test fun theTraysCardsAreItsOwnItsTasksAndItsManagersAgents() {
        val taskKeys = conversationTaskKeys(listOf(goLive, verdict), main)
        assertEquals(setOf(SessionKey("box", "worker-live"), SessionKey("box", "worker-verdict")), taskKeys)
        val mine = Session(machineId = "box", sessionId = "loose", title = "Loose", cwd = "/", state = "idle", status = "idle", manager = "assistant")
        val theirs = Session(machineId = "box", sessionId = "other", title = "Other", cwd = "/", state = "idle", status = "idle", manager = "someone")
        val cards = listOf(
            own,
            Interaction("task-card", "box", "worker-live", kind = "question"),
            Interaction("mine", "box", "loose", kind = "question"),
            Interaction("theirs", "box", "other", kind = "question"),
            Interaction("elsewhere", "box~g0123abcd", "loose", kind = "question"),
        )
        val shown = trayRequests(main, cards, listOf(mine, theirs), taskKeys, owner = "assistant", defaultManager = "assistant")
        assertEquals(listOf("own-1", "task-card", "mine"), shown.map { it.id })
    }

    @Test fun sessionlessOwnerCardsHomeOnlyToTheMainConversation() {
        val cards = listOf(
            Interaction("sessionless-approval", "hub", "", kind = "permission", createdAt = at, outwardWrite = true),
            Interaction("sessionless-ask", "hub", "", kind = "question", createdAt = at),
            Interaction("sessionless-held", "hub", "", kind = "permission", delegating = true, createdAt = at),
            Interaction("sessionless-mirror", "hub", "", kind = "permission", mirrorOf = "sessionless-approval", createdAt = at),
        )
        val other = SessionKey("hub", "other-main")
        // A non-main conversation calls without the main flag and does not claim a sessionless card.
        assertEquals(
            emptyList<String>(),
            trayRequests(other, cards, emptyList(), emptySet(), owner = "assistant", defaultManager = "assistant",
                includeSessionlessOwnerCards = false).map { it.id },
        )
        // The main conversation claims owner-held, non-mirror cards only, matching server persona_cards (D18).
        val shown = trayRequests(main, cards, emptyList(), emptySet(), owner = "assistant", defaultManager = "assistant",
            includeSessionlessOwnerCards = true)
        assertEquals(listOf("sessionless-approval", "sessionless-ask"), shown.map { it.id })
        // The flag defaults off for existing callers/widgets.
        assertEquals(
            emptyList<String>(),
            trayRequests(main, cards, emptyList(), emptySet(), owner = "assistant", defaultManager = "assistant").map { it.id },
        )
        // The second filter inside trayNeedsYou (own = conversation cards) must also admit the homed sessionless card
        // only when the main-conversation flag is on.
        val entries = assistantEntries("main", "main", emptyList(), listOf(idle), cards, emptyList(), emptyList(), now)
        val withoutFlag = trayNeedsYou("main", entries, cards, emptyList(), groupByOrigin = true)
        assertEquals(emptyList<String>(), withoutFlag.own.map { it.id })
        val withFlag = trayNeedsYou("main", entries, cards, emptyList(), groupByOrigin = true, includeSessionlessOwnerCards = true)
        assertEquals(listOf("sessionless-approval", "sessionless-ask"), withFlag.own.map { it.id })
    }

    @Test fun draftsMoveHereUnchanged() {
        assertEquals(listOf(TrayDraft.Inbox(inbox), TrayDraft.Feed(message)), trayDrafts(listOf(inbox), listOf(message)))
        assertEquals("mail-1", TrayDraft.Feed(message).id)
    }
}
