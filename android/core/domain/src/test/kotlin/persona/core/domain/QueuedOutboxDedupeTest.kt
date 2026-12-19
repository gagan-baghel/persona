package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.OutboxMessage

class QueuedOutboxDedupeTest {
    private val key = SessionKey("m1", "s1")

    private fun outbox(
        id: String,
        text: String,
        state: DeliveryState = DeliveryState.Sent,
        session: SessionKey = key,
    ) = OutboxMessage(id, session, text, state)

    @Test fun singleQueuedMessageIsDedupedFromSentOutbox() {
        val outbox = listOf(outbox("c1", "Run the test suite after this"))
        assertEquals(emptyList<String>(), chatBubbles(outbox, key, emptyList(), listOf("Run the test suite after this")).map { it.clientMessageId })
    }

    @Test fun multipleQueuedMessagesDedupeOnlyMatchingEntries() {
        val outbox = listOf(
            outbox("c1", "First follow-up"),
            outbox("c2", "Not queued yet"),
            outbox("c3", "Second follow-up"),
        )
        val visible = chatBubbles(outbox, key, emptyList(), listOf("First follow-up", "Second follow-up"))
        assertEquals(listOf("c2"), visible.map { it.clientMessageId })
    }

    @Test fun identicalTextSentTwiceConsumesQueuedEntriesOneToOne() {
        val outbox = listOf(
            outbox("c1", "Continue"),
            outbox("c2", "Continue"),
        )
        assertEquals(
            listOf("c2"),
            chatBubbles(outbox, key, emptyList(), listOf("Continue")).map { it.clientMessageId },
        )
        assertEquals(
            emptyList<String>(),
            chatBubbles(outbox, key, emptyList(), listOf("Continue", "Continue")).map { it.clientMessageId },
        )
    }

    @Test fun nonSentStatesAreNeverDedupedAndDoNotConsumeQueuedEntries() {
        val nonSentStates = DeliveryState.entries.filter { it != DeliveryState.Sent }
        val entries = nonSentStates.mapIndexed { idx, state -> outbox("n$idx", "Same prompt", state) } +
            outbox("s1", "Same prompt", DeliveryState.Sent)

        val visible = chatBubbles(entries, key, emptyList(), listOf("Same prompt"))
        assertEquals(
            nonSentStates.indices.map { "n$it" },
            visible.map { it.clientMessageId },
        )
    }

    @Test fun sendingAndFailedOutboxMessagesStayVisibleEvenWhenQueuedMatches() {
        val outbox = listOf(
            outbox("sending-1", "Check logs", DeliveryState.Sending),
            outbox("queued-local", "Check logs", DeliveryState.Queued),
            outbox("offline-1", "Check logs", DeliveryState.WaitingForNetwork),
            outbox("refused-1", "Check logs", DeliveryState.Refused),
            outbox("rejected-1", "Check logs", DeliveryState.Rejected),
            outbox("unknown-1", "Check logs", DeliveryState.Unknown),
            outbox("sent-1", "Check logs", DeliveryState.Sent),
        )
        val visible = chatBubbles(outbox, key, emptyList(), listOf("Check logs", "Check logs"))
        assertEquals(
            listOf("sending-1", "queued-local", "offline-1", "refused-1", "rejected-1", "unknown-1"),
            visible.map { it.clientMessageId },
        )
    }

    @Test fun whitespaceAndNewlinesNormalizeWhenMatchingQueuedText() {
        val outbox = listOf(
            outbox("c1", "  Line one\r\n\n  Line two\t "),
        )
        assertEquals(
            emptyList<String>(),
            chatBubbles(outbox, key, emptyList(), listOf("Line one Line two")).map { it.clientMessageId },
        )
    }

    @Test fun truncatedAgyPreviewMatchesLongerSentOutboxWithoutStealingExactMatch() {
        val outbox = listOf(
            outbox("c1", "Check logs"),
            outbox("c2", "Check logs and run the linter at the end"),
            outbox("c3", "Also run the linter at the end"),
            outbox("c4", "Also run the linter at the end"),
        )
        val visible = chatBubbles(
            outbox,
            key,
            emptyList(),
            listOf("Check logs...", "Check logs", "Also run the linter…"),
        )
        assertEquals(listOf("c4"), visible.map { it.clientMessageId })
    }

    @Test fun shortEllipsisPrefixDoesNotOvermatch() {
        assertFalse(matchesQueuedOutboxText("Fix...", "Fix the crash in chat"))
        assertTrue(matchesQueuedOutboxText("Fix t...", "Fix the crash in chat"))
    }

    @Test fun photoAttachmentsDedupeWithPathPrefixPlaceholdersAndStandIns() {
        val photoOnlyA = outbox(
            "img-a",
            "Please look at the image\n\n<attached_images>\n/tmp/uploads/a.png\n</attached_images>",
        )
        val photoOnlyB = outbox(
            "img-b",
            "Please look at the image\n\n<attached_images>\n/tmp/uploads/b.png\n</attached_images>",
        )
        // Unrelated text never hides a photo-only outbox bubble.
        assertEquals(
            listOf("img-a"),
            chatBubbles(listOf(photoOnlyA), key, emptyList(), listOf("Some unrelated text")).map { it.clientMessageId },
        )
        // Matching path with node `path:` prefix and Claude `[Image #1]` placeholder dedupes only photo A, keeping photo B.
        val queuedA = "[Image #1]\n\nPlease look at the image\n<attached_images>\npath:/tmp/uploads/a.png\n</attached_images>"
        assertEquals(
            listOf("img-b"),
            chatBubbles(listOf(photoOnlyA, photoOnlyB), key, emptyList(), listOf(queuedA)).map { it.clientMessageId },
        )
        // Placeholder-only queued photo matches by photo count.
        assertEquals(
            emptyList<String>(),
            chatBubbles(listOf(photoOnlyA), key, emptyList(), listOf("[Image #1]\n\nPlease look at the image")).map { it.clientMessageId },
        )
        // Text + photo outbox dedupes against plain-text TUI queue preview.
        val textAndPhoto = outbox(
            "img-text",
            "Check the screenshot\n\n<attached_images>\n/tmp/uploads/screen.png\n</attached_images>",
        )
        assertEquals(
            emptyList<String>(),
            chatBubbles(listOf(textAndPhoto), key, emptyList(), listOf("Check the screenshot")).map { it.clientMessageId },
        )
    }

    @Test fun photoOnlyQueueMatchesTheSameWindowsPath() {
        val prefix = "Please look at the image\n\n<attached_images>\n"
        val photo = """C:\Temp\photo.jpg"""
        val sent = "$prefix$photo\n</attached_images>"
        assertTrue(matchesQueuedOutboxText("${prefix}path: $photo\n</attached_images>", sent))
        assertFalse(matchesQueuedOutboxText("${prefix}path: C:/Temp/other.jpg\n</attached_images>", sent))
    }

    @Test fun fileAndContextAttachmentsRequireMatchingAttachmentsAndSupportLegacyTags() {
        val fileA = outbox(
            "file-a",
            "Check this report\n\n<persona-file kind=\"file\" path=\"/tmp/a.pdf\" name=\"a.pdf\" size=\"120\"/>",
        )
        val fileB = outbox(
            "file-b",
            "Check this report\n\n<persona-file kind=\"file\" path=\"/tmp/b.pdf\" name=\"b.pdf\" size=\"120\"/>",
        )
        val queuedLegacyFileA = "Check this report\n\n<jarvis-file kind=\"file\" path=\"/tmp/a.pdf\" name=\"a.pdf\" size=\"120\"/>"
        assertEquals(
            listOf("file-b"),
            chatBubbles(listOf(fileA, fileB), key, emptyList(), listOf(queuedLegacyFileA)).map { it.clientMessageId },
        )
        // Plain text without the file tag must not hide a file-bearing outbox entry.
        assertEquals(
            listOf("file-a"),
            chatBubbles(listOf(fileA), key, emptyList(), listOf("Check this report")).map { it.clientMessageId },
        )

        val contextMsg = outbox(
            "ctx-1",
            "<persona-context kind=\"quote\" title=\"Release\" url=\"\">\nLine one\nLine two\n</persona-context>\n\nSee the context above.",
        )
        val queuedLegacyContext = "<jarvis-context kind=\"quote\" title=\"Release\" url=\"\">\nLine one   Line two\n</jarvis-context>\n\nRefer to the content above."
        assertEquals(
            emptyList<String>(),
            chatBubbles(listOf(contextMsg), key, emptyList(), listOf(queuedLegacyContext)).map { it.clientMessageId },
        )
    }

    @Test fun dequeuedMessageEnteringTranscriptTransitionsSeamlesslyWithoutDuplication() {
        val msg = outbox("c1", "Ship the fix", DeliveryState.Sent)
        // Phase 1: queued while session is busy -> hidden from upper stream (shown in ChatQueueStrip).
        assertEquals(emptyList<String>(), chatBubbles(listOf(msg), key, emptyList(), listOf("Ship the fix")).map { it.clientMessageId })
        // Phase 2: dequeued briefly before transcript echo arrives -> visible again so message never disappears.
        assertEquals(listOf("c1"), chatBubbles(listOf(msg), key, emptyList(), emptyList()).map { it.clientMessageId })
        // Phase 3: transcript echoes the item -> hidden from outbox so only the transcript bubble renders.
        val transcript = listOf(Item("l1#0", 1, role = "user", kind = "text", text = "Ship the fix", clientMsgId = "c1"))
        assertEquals(emptyList<String>(), chatBubbles(listOf(msg), key, transcript, emptyList()).map { it.clientMessageId })
    }

    @Test fun blankOutboxOrQueuedStringsNeverMatchAccidentally() {
        val blank = outbox("b1", "   \n  ", DeliveryState.Sent)
        assertEquals(listOf("b1"), chatBubbles(listOf(blank), key, emptyList(), listOf("  ")).map { it.clientMessageId })
    }
}
