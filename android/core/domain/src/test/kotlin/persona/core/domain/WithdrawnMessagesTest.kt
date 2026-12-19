package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ImagePayload
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.OutboxMessage
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatLinesMemo
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.LineOptions
import persona.core.domain.lines.LineStore
import persona.core.domain.lines.chatLines
import persona.core.domain.lines.chatTurns
import persona.core.domain.rewind.EditActionLabel
import persona.core.domain.rewind.EditBlockReason
import persona.core.domain.rewind.Rewind

class WithdrawnMessagesTest {
    private val key = SessionKey("mac-1", "sess-1")
    private val chatKey = key.path

    private fun userText(
        id: String,
        seq: Int,
        text: String,
        clientMsgId: String? = null,
        withdrawn: Boolean = false,
        queued: Boolean? = null,
    ) = Item(
        id = id,
        seq = seq,
        role = "user",
        kind = "text",
        text = text,
        clientMsgId = clientMsgId,
        withdrawn = withdrawn,
        queued = queued,
        ts = "2026-12-13T10:00:00Z",
    )

    private fun userImage(
        id: String,
        seq: Int,
        clientMsgId: String? = null,
        withdrawn: Boolean = false,
    ) = Item(
        id = id,
        seq = seq,
        role = "user",
        kind = "image",
        image = ImagePayload(mime = "image/png", data = "iVBORw0KGgo="),
        clientMsgId = clientMsgId,
        withdrawn = withdrawn,
        ts = "2026-12-13T10:00:00Z",
    )

    private fun reply(id: String, seq: Int, text: String) = Item(
        id = id,
        seq = seq,
        role = "assistant",
        kind = "text",
        text = text,
        ts = "2026-12-13T10:00:05Z",
    )

    @Test fun storeRetainsWithdrawnItemsWhileLinesTurnsAndRowsExcludeTextAndSiblingImages() {
        val store = LineStore()
        val u1 = userText("m1#0", 1, "First question", clientMsgId = "c1")
        val a1 = reply("a1#0", 2, "First answer")
        val u2 = userText("m2#0", 3, "Interrupted prompt", clientMsgId = "c2", withdrawn = false)
        val u2Img = userImage("m2#1", 3, clientMsgId = "c2", withdrawn = false)
        store.replace(listOf(u1, a1, u2, u2Img).map(::LineItem))

        // Before withdrawal, m2 is drawn as a turn.
        assertEquals(2, store.snapshot().turns.size)

        // When m2 turns withdrawn (even if only text carries withdrawn, sibling # image is hidden too):
        store.merge(listOf(u2.copy(withdrawn = true), u2Img.copy(withdrawn = true)).map(::LineItem))
        // Store retains all four items including withdrawn ones.
        assertEquals(4, store.items.size)
        assertTrue(store.items.first { it.id == "m2#0" }.item.withdrawn)
        assertTrue(store.items.first { it.id == "m2#1" }.item.withdrawn)

        val snap = store.snapshot(LineOptions(live = false))
        assertEquals(1, snap.turns.size)
        assertEquals("m1#0", snap.turns.single().id)
        assertTrue(snap.lines.none { line ->
            (line as? ChatLine.Row)?.row?.id?.startsWith("m2#") == true ||
                line is ChatLine.UserImages ||
                line is ChatLine.EmptyResponse
        })

        // Partial mark on text item still hides sibling user image sharing the `#` entry prefix.
        val partialItems = listOf(u1, a1, u2.copy(withdrawn = true), u2Img.copy(withdrawn = false))
        val partialSnap = chatLines(partialItems.map(::LineItem))
        assertEquals(1, partialSnap.turns.size)
        assertTrue(partialSnap.lines.none { it is ChatLine.UserImages })
        assertEquals(1, chatTurns(partialItems.map(::LineItem)).size)

        // ChatLinesMemo stays in parity with chatLines when transitioning non-withdrawn -> withdrawn.
        val memo = ChatLinesMemo()
        val before = memo.lines(listOf(u1, a1, u2, u2Img).map(::LineItem), LineOptions(live = true))
        assertEquals("m2#0", before.liveTurnId)
        val after = memo.lines(listOf(u1, a1, u2.copy(withdrawn = true), u2Img.copy(withdrawn = true)).map(::LineItem), LineOptions(live = false))
        assertEquals(snap.lines, after.lines)
        assertNull(after.liveTurnId)

        // Preview rows also omit withdrawn text and sibling image items.
        val rows = buildRows(partialItems, "[Image]")
        assertEquals(listOf("m1#0", "a1#0"), rows.map { it.id })
    }

    @Test fun withdrawnTailDetectsNewestWithdrawnOwnerPromptOnly() {
        val u1 = userText("m1#0", 1, "First", clientMsgId = "c1")
        val a1 = reply("a1#0", 2, "Done")
        val u2 = userText("m2#0", 3, "Withdrawn", clientMsgId = "c2", withdrawn = true)
        val u2Img = userImage("m2#1", 3, clientMsgId = "c2", withdrawn = true)

        assertTrue(WithdrawnMessages.isWithdrawnTail(listOf(u1, a1, u2, u2Img)))
        // After a newer non-withdrawn message lands, tail is no longer withdrawn.
        val u3 = userText("m3#0", 4, "Sent again", clientMsgId = "c3", withdrawn = false)
        assertFalse(WithdrawnMessages.isWithdrawnTail(listOf(u1, a1, u2, u2Img, u3)))
        // A wake notice after a withdrawn prompt starts its own work, not a withdrawn tail.
        val wake = Item("wk#0", 4, role = "system", kind = "notice", text = "Task finished", wake = true)
        assertFalse(WithdrawnMessages.isWithdrawnTail(listOf(u1, a1, u2, u2Img, wake)))
    }

    @Test fun chatBubblesSettlesPendingOutboxWhenWithdrawnItemCarriesClientMsgId() {
        val pending = listOf(
            OutboxMessage("MSG-2", key, "Take this back", DeliveryState.Sending, createdAt = 1000L),
            OutboxMessage("msg-3", key, "Still queued", DeliveryState.Queued, createdAt = 2000L),
        )
        val items = listOf(
            userText("m2#0", 2, "Take this back", clientMsgId = "msg-2", withdrawn = true),
        )
        val visible = chatBubbles(pending, key, items)
        assertEquals(listOf("msg-3"), visible.map { it.clientMessageId })
    }

    @Test fun findRestorableRestoresOwnNewestSendOnceAndRejectsOtherDevicesOrStaleSends() {
        val history = OwnSendHistory()
        val pic = ImagePayload("image/jpeg", "AQID")
        history.record(chatKey, "c2", "Check this draft", imageCount = 1, sentAtMillis = 1_000L, images = listOf(pic))

        val u1 = userText("m1#0", 1, "Earlier", clientMsgId = "c1")
        val a1 = reply("a1#0", 2, "Reply")
        val u2 = userText("m2#0", 3, "Check this draft", clientMsgId = "C2", withdrawn = true)
        val u2Img = userImage("m2#1", 3, clientMsgId = "C2", withdrawn = true)

        // 1. Own newest withdrawn send is restorable.
        val candidate = WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, u2, u2Img), emptyList(), history)
        assertNotNull(candidate)
        assertEquals("c2", candidate!!.send.clientMessageId)
        assertEquals("Check this draft", candidate.send.text)
        assertEquals(listOf(pic), candidate.send.images)
        assertEquals(listOf("m2#0", "m2#1"), candidate.items.map { it.id })

        // 2. Newer pending outbox message blocks restore.
        val newerPending = listOf(OutboxMessage("c3", key, "Newer", DeliveryState.Sending, createdAt = 2_000L))
        assertNull(WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, u2, u2Img), newerPending, history))

        // 3. Newer queued user item in transcript blocks restore.
        val queuedLater = userText("m3#0", 4, "Queued follow-up", clientMsgId = "c3", queued = true)
        assertNull(WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, u2, u2Img, queuedLater), emptyList(), history))

        // 4. One-shot claim succeeds once and blocks subsequent refreshes / restarts.
        assertTrue(history.claimRestore(chatKey, "C2"))
        assertFalse(history.claimRestore(chatKey, "c2"))
        assertNull(WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, u2, u2Img), emptyList(), history))

        // 5. Persisted restored key survives adopt() across relaunch.
        val restarted = OwnSendHistory()
        restarted.adopt(
            savedEntries = listOf(OwnSendRecord(chatKey, "c2", "Check this draft", 1, 1_000L)),
            savedRestored = history.snapshotRestored(),
            nowMillis = 2_000L,
        )
        assertNull(WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, u2, u2Img), emptyList(), restarted))

        // 6. Another device's client_msg_id or terminal message (no client_msg_id) is never restored.
        val otherDevice = userText("m4#0", 5, "From laptop", clientMsgId = "other-device-id", withdrawn = true)
        val terminalTyped = userText("m5#0", 6, "Typed in terminal", clientMsgId = null, withdrawn = true)
        assertNull(WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, otherDevice), emptyList(), history))
        assertNull(WithdrawnMessages.findRestorable(chatKey, key, listOf(u1, a1, terminalTyped), emptyList(), history))
    }

    @Test fun editLastMessageAndRewindSkipWithdrawnPrompts() {
        val u1 = userText("m1#0", 1, "Keep this prompt", clientMsgId = "c1")
        val a1 = reply("a1#0", 2, "Answer 1")
        val u2 = userText("m2#0", 3, "Withdrawn prompt", clientMsgId = "c2", withdrawn = true)
        val u2Img = userImage("m2#1", 3, clientMsgId = "c2", withdrawn = true)
        val items = listOf(u1, a1, u2, u2Img)

        // Prompts list omits withdrawn entries (matching Claude Code /rewind).
        assertEquals(listOf("m1#0"), Rewind.prompts(items).map { it.id })
        assertEquals(0, Rewind.laterTurnsAfter(items, "m1#0"))
        assertNull(Rewind.target(items, "m2#0"))

        // Edit-last-message skips the withdrawn tail and returns u1.
        val editable = Rewind.lastEditablePrompt(items)
        assertNotNull(editable)
        assertEquals("m1#0", editable!!.id)
        assertEquals("Keep this prompt", editable.raw)

        // When only a withdrawn prompt exists, nothing is recalled.
        assertNull(Rewind.lastEditablePrompt(listOf(u2, u2Img)))

        // Non-withdrawn image-only tail still returns null rather than silently rewinding an earlier turn.
        val imageOnlyTail = userImage("m3#0", 4, clientMsgId = "c3", withdrawn = false)
        assertNull(Rewind.lastEditablePrompt(listOf(u1, a1, imageOnlyTail)))

        // Eligibility rejects withdrawn items.
        val session = Session(
            machineId = "mac-1",
            sessionId = "sess-1",
            agent = "claude",
            status = "idle",
            state = "idle",
            capabilities = SessionCapabilities(read = true, send = true, rewind = true, editInPlace = true),
        )
        val elig = Rewind.eligibility(session, u2)
        assertFalse(elig.showEditAction)
        assertEquals(EditActionLabel.None, elig.actionLabel)
        assertFalse(elig.canEditInPlace)
        assertFalse(elig.canRewind)
        assertEquals(EditBlockReason.NonUserItem, elig.blockReason)
    }
}
