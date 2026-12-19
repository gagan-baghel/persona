package persona.feature.chat

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.MailTranslation
import persona.core.contracts.api.ReplyTranslationAnswer
import persona.core.contracts.api.ReplyTranslationBlock
import persona.core.contracts.api.ReplyTranslationEvent
import persona.core.contracts.api.ReplyTranslationMode
import persona.core.contracts.api.TranslationTransport
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class ReplyTranslationManagerTest {
    private class FakeTranslationTransport(
        private val onStart: suspend (String, String) -> ReplyTranslationAnswer,
        private val onPoll: suspend (String, Int) -> ReplyTranslationAnswer = { id, after ->
            ReplyTranslationAnswer(id = id, events = listOf(ReplyTranslationEvent(type = "done")), next = after)
        },
    ) : TranslationTransport {
        val starts = mutableListOf<Pair<String, String>>()
        val polls = mutableListOf<Pair<String, Int>>()
        val cancels = mutableListOf<String>()

        override suspend fun translate(texts: List<String>, target: String) = texts
        override suspend fun translateMail(account: String, uid: Long, mailbox: String, target: String) =
            MailTranslation("", "")

        override suspend fun startReplyTranslation(text: String, target: String): ReplyTranslationAnswer {
            starts += text to target
            return onStart(text, target)
        }

        override suspend fun pollReplyTranslation(id: String, after: Int): ReplyTranslationAnswer {
            polls += id to after
            return onPoll(id, after)
        }

        override suspend fun cancelReplyTranslation(id: String) {
            cancels += id
        }
    }

    @Test
    fun streamsBlocksSwitchesModesHidesAndReusesCache() = runTest {
        val pollGate = CompletableDeferred<ReplyTranslationAnswer>()
        val source = "First line.\n\nSecond line."
        val blocks = listOf(
            ReplyTranslationBlock("1", "paragraph", "", "First line."),
            ReplyTranslationBlock("2", "paragraph", "\n\n", "Second line."),
        )
        val transport = FakeTranslationTransport(
            onStart = { _, target ->
                ReplyTranslationAnswer(
                    id = "job-1",
                    next = 2,
                    events = listOf(
                        ReplyTranslationEvent(type = "start", target = target, blocks = blocks, suffix = ""),
                        ReplyTranslationEvent(type = "delta", id = "1", text = "第一"),
                    ),
                )
            },
            onPoll = { _, _ -> pollGate.await() },
        )
        val persistedModes = mutableListOf<ReplyTranslationMode>()
        val manager = ReplyTranslationManager(
            transport = transport,
            scope = backgroundScope,
            defaultErrorText = "Translation failed.",
            onModeChanged = { persistedModes += it },
            sleepMillis = {},
        )

        manager.toggle("m1", source, "zh-Hans")
        runCurrent()

        val streaming = manager.stateOf("m1", "zh-Hans")
        assertNotNull(streaming)
        assertEquals(ReplyTranslationPhase.Streaming, streaming!!.phase)
        assertTrue(streaming.visible)
        assertTrue(streaming.running)
        assertEquals("第一", streaming.blockStates["1"]?.text)

        pollGate.complete(
            ReplyTranslationAnswer(
                id = "job-1",
                next = 5,
                events = listOf(
                    ReplyTranslationEvent(type = "end", id = "1", text = "第一行。"),
                    ReplyTranslationEvent(type = "end", id = "2", text = "第二行。"),
                    ReplyTranslationEvent(type = "done"),
                ),
            ),
        )
        runCurrent()

        val done = manager.stateOf("m1", "zh-Hans")!!
        assertEquals(ReplyTranslationPhase.Done, done.phase)
        assertFalse(done.running)
        assertTrue(done.visible)
        assertTrue(done.switchable)
        assertEquals(ReplyTranslationMode.Bilingual, done.mode)
        assertEquals("First line.\n第一行。\n\nSecond line.\n第二行。", done.copiedText())

        manager.setMode("m1", ReplyTranslationMode.Translation)
        val inPlace = manager.stateOf("m1", "zh-Hans")!!
        assertTrue(inPlace.inPlace)
        assertEquals("第一行。\n\n第二行。", inPlace.translatedMarkdown())
        assertEquals(listOf(ReplyTranslationMode.Translation), persistedModes)

        // Hide -> original, then toggle again -> shows cached translation without another hub call.
        manager.toggle("m1", source, "zh-Hans")
        assertFalse(manager.isVisible("m1", "zh-Hans"))
        manager.toggle("m1", source, "zh-Hans")
        runCurrent()
        assertTrue(manager.isVisible("m1", "zh-Hans"))
        assertEquals(1, transport.starts.size)
    }

    @Test
    fun stoppingInFlightTranslationCancelsOnHubAndDropsPartialDeltas() = runTest {
        val pollGate = CompletableDeferred<ReplyTranslationAnswer>()
        val blocks = listOf(ReplyTranslationBlock("1", "paragraph", "", "Hello"))
        val transport = FakeTranslationTransport(
            onStart = { _, _ ->
                ReplyTranslationAnswer(
                    id = "job-cancel",
                    next = 2,
                    events = listOf(
                        ReplyTranslationEvent(type = "start", target = "zh-Hans", blocks = blocks, suffix = ""),
                        ReplyTranslationEvent(type = "delta", id = "1", text = "你"),
                    ),
                )
            },
            onPoll = { _, _ -> pollGate.await() },
        )
        val manager = ReplyTranslationManager(transport, backgroundScope, "Failed", sleepMillis = {})

        manager.toggle("m1", "Hello", "zh-Hans")
        runCurrent()
        assertTrue(manager.stateOf("m1", "zh-Hans")!!.running)

        // Toggling while running stops and cancels on hub.
        manager.toggle("m1", "Hello", "zh-Hans")
        runCurrent()
        val stopped = manager.stateOf("m1", "zh-Hans")!!
        assertEquals(ReplyTranslationPhase.Stopped, stopped.phase)
        assertFalse(stopped.shown)
        assertEquals("", stopped.blockStates["1"]?.text)
        assertEquals(listOf("job-cancel"), transport.cancels)
    }

    @Test
    fun legacyWholeReplyFallbackAndNothingToTranslate() = runTest {
        val legacyTransport = FakeTranslationTransport(
            onStart = { _, _ -> ReplyTranslationAnswer(id = null, text = "整段旧版译文") },
        )
        val legacyManager = ReplyTranslationManager(legacyTransport, backgroundScope, "Failed", sleepMillis = {})
        legacyManager.toggle("m1", "Hello legacy", "zh-Hans")
        runCurrent()
        val legacy = legacyManager.stateOf("m1", "zh-Hans")!!
        assertEquals(ReplyTranslationPhase.Done, legacy.phase)
        assertTrue(legacy.visible)
        assertTrue(legacy.inPlace)
        assertFalse(legacy.switchable)
        assertEquals("整段旧版译文", legacy.translatedMarkdown())

        val sameTransport = FakeTranslationTransport(
            onStart = { _, _ ->
                ReplyTranslationAnswer(
                    id = "job-empty",
                    next = 2,
                    events = listOf(
                        ReplyTranslationEvent(type = "start", target = "zh-Hans", blocks = emptyList(), suffix = "你好"),
                        ReplyTranslationEvent(type = "done"),
                    ),
                )
            },
        )
        val sameManager = ReplyTranslationManager(sameTransport, backgroundScope, "Failed", sleepMillis = {})
        sameManager.toggle("m2", "你好", "zh-Hans")
        runCurrent()
        val same = sameManager.stateOf("m2", "zh-Hans")!!
        assertTrue(same.nothingToTranslate)
        assertFalse(same.switchable)
    }

    @Test
    fun retriesOnTranslationGoneModelBusyAndTransientPollErrors() = runTest {
        var startCount = 0
        var pollCount = 0
        val slept = mutableListOf<Long>()
        val blocks = listOf(ReplyTranslationBlock("1", "paragraph", "", "Hello"))
        val transport = FakeTranslationTransport(
            onStart = { _, _ ->
                startCount++
                when (startCount) {
                    1 -> throw HubFailure(HubError.RateLimited, "Model is busy", status = 429, code = "model_busy", retryAfterSeconds = 2)
                    2 -> ReplyTranslationAnswer(
                        id = "job-a",
                        next = 1,
                        events = listOf(ReplyTranslationEvent(type = "start", target = "zh-Hans", blocks = blocks, suffix = "")),
                    )
                    else -> ReplyTranslationAnswer(
                        id = "job-b",
                        next = 1,
                        events = listOf(ReplyTranslationEvent(type = "start", target = "zh-Hans", blocks = blocks, suffix = "")),
                    )
                }
            },
            onPoll = { id, _ ->
                pollCount++
                when {
                    id == "job-a" -> throw HubFailure(HubError.Server, "Gone", status = 404, code = "translation_gone")
                    pollCount == 2 -> throw IOException("transient drop")
                    else -> ReplyTranslationAnswer(
                        id = id,
                        next = 3,
                        events = listOf(
                            ReplyTranslationEvent(type = "end", id = "1", text = "你好"),
                            ReplyTranslationEvent(type = "done"),
                        ),
                    )
                }
            },
        )
        val manager = ReplyTranslationManager(transport, backgroundScope, "Failed", sleepMillis = { slept += it })
        manager.toggle("m1", "Hello", "zh-Hans")
        runCurrent()

        val done = manager.stateOf("m1", "zh-Hans")!!
        assertEquals(ReplyTranslationPhase.Done, done.phase)
        assertEquals("你好", done.blockStates["1"]?.text)
        assertEquals(3, startCount)
        assertTrue("Expected busy sleep of 2000ms", 2_000L in slept)
        assertTrue("Expected transient poll backoff", 300L in slept)
    }

    @Test
    fun loadsFullTextForClippedItemsAndCancelAllCleansUpActiveJobs() = runTest {
        val gate = CompletableDeferred<ReplyTranslationAnswer>()
        val transport = FakeTranslationTransport(
            onStart = { _, _ ->
                ReplyTranslationAnswer(
                    id = "job-clipped",
                    next = 1,
                    events = listOf(
                        ReplyTranslationEvent(
                            type = "start",
                            target = "zh-Hans",
                            blocks = listOf(ReplyTranslationBlock("1", "paragraph", "", "Full reply text")),
                            suffix = "",
                        ),
                    ),
                )
            },
            onPoll = { _, _ -> gate.await() },
        )
        val manager = ReplyTranslationManager(transport, backgroundScope, "Failed", sleepMillis = {})
        manager.toggle("m1", "Clipped...", "zh-Hans") { "Full reply text" }
        runCurrent()

        assertEquals(listOf("Full reply text" to "zh-Hans"), transport.starts)
        manager.cancelAll()
        runCurrent()
        assertEquals(listOf("job-clipped"), transport.cancels)
        assertEquals(ReplyTranslationPhase.Stopped, manager.stateOf("m1", "zh-Hans")?.phase)
        assertNull(manager.stateOf("m1", "en"))
    }
}
