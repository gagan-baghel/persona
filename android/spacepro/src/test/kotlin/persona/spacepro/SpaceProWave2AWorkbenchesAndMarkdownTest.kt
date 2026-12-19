package persona.spacepro

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.ImagePayload
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.MetricSample
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.TodoAsk
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.ItemsQuery
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.TasksApi
import persona.core.contracts.FeedResponse
import persona.core.contracts.FeedItem
import persona.core.contracts.TaskPlan
import persona.spacepro.state.HubParitySnapshot
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.InboxItemSummary
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.projectTranscriptRows
import persona.spacepro.ui.BoundedMemoryLru
import persona.spacepro.ui.InboxWorkbenchFilter
import persona.spacepro.ui.SpatialImageCache
import persona.spacepro.ui.SpatialLinkSanitizer
import persona.spacepro.ui.SpatialMarkdownBlock
import persona.spacepro.ui.SpatialMarkdownChunker
import persona.spacepro.ui.SpatialMarkdownParser
import persona.spacepro.ui.SpatialTableAlignment
import persona.spacepro.ui.SpatialWorkbenchModel
import persona.spacepro.ui.TodosWorkbenchFilter
import java.time.Instant
import java.time.ZoneOffset
import kotlin.random.Random

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave2AWorkbenchesAndMarkdownTest {

    // -------------------------------------------------------------------------
    // 1. Rich SpatialMarkdown: GFM Tables, HorizontalRule, Safe Links & Fuzzing
    // -------------------------------------------------------------------------

    @Test
    fun markdownParsesTablesAlignmentsHorizontalRulesAndNormalizesRaggedRows() {
        val doc = """
            ## Status Report

            | Module | Tests | Pass Rate |
            | :--- | :---: | ---: |
            | spacepro | 180 | 100% |
            | core | 708 |
            | extra | 12 | 99% | ignored |

            ---

            Read [Design Docs](https://example.com/docs) and avoid [Bad](javascript:alert(1)).
        """.trimIndent()

        val blocks = SpatialMarkdownParser.parse(doc)
        assertEquals(4, blocks.size)
        assertEquals(SpatialMarkdownBlock.Heading(2, "Status Report"), blocks[0])

        val table = blocks[1] as SpatialMarkdownBlock.Table
        assertEquals(listOf("Module", "Tests", "Pass Rate"), table.headers)
        assertEquals(
            listOf(SpatialTableAlignment.Left, SpatialTableAlignment.Center, SpatialTableAlignment.Right),
            table.alignments,
        )
        assertEquals(3, table.rows.size)
        assertEquals(listOf("spacepro", "180", "100%"), table.rows[0])
        assertEquals(listOf("core", "708", ""), table.rows[1])
        assertEquals(listOf("extra", "12", "99%"), table.rows[2])

        assertEquals(SpatialMarkdownBlock.HorizontalRule, blocks[2])
        assertTrue(blocks[3] is SpatialMarkdownBlock.Paragraph)

        val links = SpatialLinkSanitizer.extractLinks((blocks[3] as SpatialMarkdownBlock.Paragraph).text)
        assertEquals(1, links.size)
        assertEquals("https://example.com/docs", links[0].url)
        assertEquals("Design Docs", links[0].label)
        assertEquals("example.com", links[0].host)
    }

    @Test
    fun linkSanitizerStrictlyRejectsUnsafeSchemesAndControlCharacters() {
        val unsafe = listOf(
            "",
            "   ",
            "javascript:alert(1)",
            "JAVASCRIPT:void(0)",
            "file:///etc/passwd",
            "data:text/html,<script>alert(1)</script>",
            "intent://scan/#Intent;end",
            "content://media/external/images/1",
            "tel:+1234567890",
            "https://",
            "http://example.com/foo\nbar",
            "https://example.com/a b",
            "https://example.com/" + "a".repeat(2100),
        )
        unsafe.forEach { raw ->
            assertNull("Unsafe URL must be rejected: '$raw'", SpatialLinkSanitizer.sanitizeExternalUrl(raw))
        }
        assertEquals(
            "https://docs.example.com/guide?tab=1#top",
            SpatialLinkSanitizer.sanitizeExternalUrl("  https://docs.example.com/guide?tab=1#top  "),
        )
        assertEquals(
            "http://example.org/status",
            SpatialLinkSanitizer.sanitizeExternalUrl("http://example.org/status"),
        )
    }

    @Test
    fun markdownTableParserAndChunkerPreserveInvariantsUnderSeededFuzzing() {
        val rng = Random(20261208L)
        val tokens = listOf("|", "---", ":---:", "---:", "###", "```", ">", "-", "1.", "text", "[a](https://example.com)", " ")
        repeat(200) {
            val lineCount = rng.nextInt(1, 28)
            val doc = buildString {
                repeat(lineCount) {
                    val width = rng.nextInt(0, 7)
                    repeat(width) {
                        append(tokens[rng.nextInt(tokens.size)])
                        append(' ')
                    }
                    append('\n')
                }
            }
            val parsed = SpatialMarkdownParser.parse(doc)
            val cached = SpatialMarkdownParser.parseCached(doc)
            assertEquals(parsed, cached)

            parsed.filterIsInstance<SpatialMarkdownBlock.Table>().forEach { table ->
                assertTrue(table.headers.size >= 2)
                assertEquals(table.headers.size, table.alignments.size)
                table.rows.forEach { row ->
                    assertEquals("Every table row must match header column count", table.headers.size, row.size)
                }
            }

            val chunks = SpatialMarkdownChunker.chunk(parsed, maxBlocksPerChunk = 4, maxCharsPerChunk = 120)
            assertEquals("Chunking must preserve exact block order and content", parsed, chunks.flatten())
            chunks.forEach { slice ->
                assertTrue("Chunk must be non-empty", slice.isNotEmpty())
                assertTrue("Chunk must respect maxBlocksPerChunk", slice.size <= 4)
            }
        }
    }

    // -------------------------------------------------------------------------
    // 2. Bounded LRU Cache & Sample-Size Invariants
    // -------------------------------------------------------------------------

    @Test
    fun boundedMemoryLruEnforcesEntryAndByteBoundsUnderRandomizedWorkload() {
        val rng = Random(99123L)
        val lru = BoundedMemoryLru<Int, String>(maxEntries = 8, maxBytes = 100L)
        repeat(300) { step ->
            val key = rng.nextInt(0, 20)
            if (rng.nextBoolean()) {
                val size = rng.nextLong(1L, 140L)
                lru.put(key, "v-$step", size)
            } else {
                val _ = lru.get(key)
            }
            assertTrue("LRU size exceeded maxEntries: ${lru.size()}", lru.size() <= 8)
            assertTrue("LRU bytes exceeded maxBytes: ${lru.bytesUsed()}", lru.bytesUsed() <= 100L)
            assertTrue("LRU bytes went negative: ${lru.bytesUsed()}", lru.bytesUsed() >= 0L)
        }

        // Verify true LRU ordering: touching key 1 keeps it alive when key 2 is evicted.
        val orderLru = BoundedMemoryLru<Int, String>(maxEntries = 2, maxBytes = 100L)
        orderLru.put(1, "a", 10L)
        orderLru.put(2, "b", 10L)
        assertEquals("a", orderLru.get(1))
        orderLru.put(3, "c", 10L)
        assertEquals("a", orderLru.get(1))
        assertNull(orderLru.get(2))
        assertEquals("c", orderLru.get(3))
    }

    @Test
    fun imageSampleSizeAlwaysReturnsPowerOfTwoBoundingDimensions() {
        assertEquals(1, SpatialImageCache.computeSampleSize(0, 0, 1600))
        assertEquals(1, SpatialImageCache.computeSampleSize(-50, 800, 1600))
        assertEquals(1, SpatialImageCache.computeSampleSize(1200, 900, 1600))
        assertEquals(2, SpatialImageCache.computeSampleSize(3200, 1800, 1600))
        assertEquals(4, SpatialImageCache.computeSampleSize(4032, 3024, 1600))
        val rng = Random(42L)
        repeat(200) {
            val w = rng.nextInt(1, 12_000)
            val h = rng.nextInt(1, 12_000)
            val sample = SpatialImageCache.computeSampleSize(w, h, 1600)
            assertTrue("sample must be positive power of two: $sample", sample >= 1 && (sample and (sample - 1)) == 0)
            assertTrue("scaled width must fit cap: $w / $sample", w / sample <= 1600)
            assertTrue("scaled height must fit cap: $h / $sample", h / sample <= 1600)
        }
    }

    // -------------------------------------------------------------------------
    // 3. Inline & Attached Chat Image Projection (preserving Phase 2 contracts)
    // -------------------------------------------------------------------------

    @Test
    fun projectTranscriptRowsAttachesRenderableUserImagesAndProjectsStandaloneAssistantImages() {
        val userPayload = ImagePayload(mime = "image/jpeg", data = "AQID")
        val assistantPayload = ImagePayload(mime = "image/png", lazy = true)
        val items = listOf(
            Item(id = "u-img-1", seq = 1, role = "user", kind = "image", image = userPayload),
            Item(
                id = "u-txt-1",
                seq = 2,
                role = "user",
                kind = "text",
                text = "Check this\n\n<attached_images>\n- /tmp/photo.jpg\n</attached_images>",
            ),
            Item(id = "a-img-1", seq = 3, role = "assistant", kind = "image", image = assistantPayload),
            // Payload-less image item must stay ignored to preserve legacy Phase 2 contract.
            Item(id = "a-img-empty", seq = 4, role = "assistant", kind = "image", image = null),
        )

        val rows = projectTranscriptRows(items, emptyList())
        assertEquals(2, rows.size)

        val userRow = rows[0] as TranscriptRow.MessageRow
        assertEquals("u-txt-1", userRow.stableId)
        assertEquals("Check this", userRow.text)
        assertEquals(1, userRow.imageCount)
        assertEquals(listOf("u-img-1"), userRow.imageItemIds)
        assertEquals(userPayload, userRow.inlineImagePayloads["u-img-1"])

        val assistantImgRow = rows[1] as TranscriptRow.MessageRow
        assertEquals("a-img-1", assistantImgRow.stableId)
        assertFalse(assistantImgRow.isUser)
        assertEquals("", assistantImgRow.text)
        assertEquals(1, assistantImgRow.imageCount)
        assertEquals(listOf("a-img-1"), assistantImgRow.imageItemIds)
        assertEquals(assistantPayload, assistantImgRow.inlineImagePayloads["a-img-1"])
    }

    // -------------------------------------------------------------------------
    // 4. Native Spatial Workbench Filtering & Ordering Models
    // -------------------------------------------------------------------------

    @Test
    fun workbenchModelSortsInboxTodosAndComputersDeterministically() {
        val inbox = listOf(
            InboxItemSummary(id = "i-done", title = "Done item", preview = "", source = "lark", done = true),
            InboxItemSummary(id = "i-read", title = "Read item", preview = "", source = "mail", unread = false),
            InboxItemSummary(id = "i-unread", title = "Unread item", preview = "", source = "lark", unread = true),
            InboxItemSummary(
                id = "i-wait",
                title = "Needs reply",
                preview = "",
                source = "lark",
                linkedProgressState = "waiting_on_you",
            ),
        )
        assertEquals(
            listOf("i-wait", "i-unread", "i-read"),
            SpatialWorkbenchModel.filterInbox(inbox, InboxWorkbenchFilter.Open).map { it.id },
        )
        assertEquals(
            listOf("i-done"),
            SpatialWorkbenchModel.filterInbox(inbox, InboxWorkbenchFilter.Done).map { it.id },
        )
        assertEquals(
            listOf("i-wait", "i-unread", "i-read", "i-done"),
            SpatialWorkbenchModel.filterInbox(inbox, InboxWorkbenchFilter.All).map { it.id },
        )

        val now = Instant.parse("2026-12-08T08:00:00Z")
        val todos = listOf(
            Todo(id = "t-done-old", title = "Done old", doneAt = "2026-12-06T08:00:00Z"),
            Todo(id = "t-done-new", title = "Done new", doneAt = "2026-12-07T08:00:00Z"),
            Todo(id = "t-regular", title = "Regular"),
            Todo(id = "t-high", title = "High", priority = "high"),
            Todo(id = "t-overdue", title = "Overdue", dueDate = "2026-12-07"),
            Todo(id = "t-ask", title = "Needs owner", ask = TodoAsk(question = "Approve?")),
            Todo(id = "t-agent", title = "Running", agents = listOf(TodoAgent("m1", "s1"))),
        )
        assertEquals(
            listOf("t-ask", "t-overdue", "t-high", "t-agent", "t-regular"),
            SpatialWorkbenchModel.filterAndSortTodos(todos, TodosWorkbenchFilter.Open, emptyMap(), now, ZoneOffset.UTC).map { it.id },
        )
        assertEquals(
            listOf("t-ask"),
            SpatialWorkbenchModel.filterAndSortTodos(todos, TodosWorkbenchFilter.Waiting, emptyMap(), now, ZoneOffset.UTC).map { it.id },
        )
        assertEquals(
            listOf("t-done-new", "t-done-old"),
            SpatialWorkbenchModel.filterAndSortTodos(todos, TodosWorkbenchFilter.Done, emptyMap(), now, ZoneOffset.UTC).map { it.id },
        )

        val machines = listOf(
            Machine(id = "m-off", name = "Alpha Offline", online = false),
            Machine(id = "m-idle", name = "Beta Studio", online = true),
            Machine(id = "m-busy", name = "Gamma Dev", online = true),
        )
        val sessions = listOf(
            Session(machineId = "m-busy", sessionId = "s1", status = "blocked", state = "needs_you", pendingInteractions = 1),
            Session(machineId = "m-busy", sessionId = "s2", status = "working", state = "working"),
            Session(machineId = "m-idle", sessionId = "asst", assistant = true),
        )
        val parity = HubParitySnapshot(
            machineLoads = mapOf(
                "m-off" to MetricSample(t = 1L, cpu = 95.0, memUsed = 16, memTotal = 16),
                "m-busy" to MetricSample(t = 1L, cpu = 42.6, memUsed = 24, memTotal = 32),
            ),
        )
        val cards = SpatialWorkbenchModel.buildMachineCards(machines, sessions, parity)
        assertEquals(listOf("m-busy", "m-idle", "m-off"), cards.map { it.machine.id })
        assertEquals(43, cards[0].cpuPercent)
        assertEquals(75, cards[0].memoryPercent)
        assertEquals(2, cards[0].totalSessions)
        assertEquals(1, cards[0].needsYouCount)
        assertEquals(1, cards[0].workingCount)
        assertEquals(0, cards[1].totalSessions) // assistant sessions excluded from computer agent count
        assertNull("Offline machine must not surface stale CPU metric", cards[2].cpuPercent)
        assertNull("Offline machine must not surface stale memory metric", cards[2].memoryPercent)
    }

    // -------------------------------------------------------------------------
    // 5. Controller Mutations: Inbox Done + Rollback, Todos CRUD, New Chat, Images
    // -------------------------------------------------------------------------

    @Test
    fun controllerNativeWorkbenchMutationsNewChatAndImageLoadingWorkWithRollback() = runTest {
        var failInboxDone = false
        var failPatchTodo = false
        val newAssistant = Session(
            machineId = "m-asst",
            sessionId = "asst-new-1",
            title = "New Chat",
            assistant = true,
            status = "idle",
            state = "idle",
        )
        val fakeInbox = object : InboxAssistantTransport {
            override val scope: String = "hub-1"
            override suspend fun inbox(): JsonObject = buildJsonObject {}
            override suspend fun setDone(itemId: String, done: Boolean): JsonObject {
                if (failInboxDone) throw IllegalStateException("hub error")
                return buildJsonObject {}
            }
            override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = buildJsonObject {}
            override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = buildJsonObject {}
            override suspend fun assistant(): JsonObject = buildJsonObject {}
            override suspend fun createConversation(main: Boolean): JsonObject = buildJsonObject {
                put("session", JsonCodec.encodeToJsonElement(newAssistant))
            }
            override suspend fun pins(): JsonObject = buildJsonObject {}
            override suspend fun mutes(): JsonObject = buildJsonObject {}
            override suspend fun media(ref: String): ByteArray = ByteArray(0)
        }
        val fakeTasks = object : TasksApi {
            override suspend fun todos(): List<Todo> = emptyList()
            override suspend fun createTodo(title: String, notes: String, due: persona.core.contracts.TodoDue?): Todo =
                Todo(id = "todo-created-1", title = title, notes = notes)
            override suspend fun patchTodo(id: String, title: String?, notes: String?, done: Boolean?): Todo {
                if (failPatchTodo) throw IllegalStateException("patch failed")
                return Todo(id = id, title = "Patched", doneAt = if (done == true) "2026-12-08T08:00:00Z" else null)
            }
            override suspend fun retryTask(todoId: String): Todo =
                Todo(id = todoId, title = "Retried", startError = null)
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = TaskPlan(id = id)
            override suspend fun dismissPlan(id: String): TaskPlan = TaskPlan(id = id)
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = FeedItem(id = "f1")
            override suspend fun today(conversation: String): FeedItem = FeedItem(id = "f2")
            override suspend fun mainConversation(): String? = null
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        }
        val sampleBytes = byteArrayOf(1, 2, 3, 4)
        val fakeChat = object : ChatTransport {
            override suspend fun machines(): List<Machine> = emptyList()
            override suspend fun sessions(): List<Session> = listOf(newAssistant)
            override suspend fun interactions(): List<Interaction> = emptyList()
            override suspend fun items(session: SessionKey, query: ItemsQuery): ItemsResponse = ItemsResponse()
            override suspend fun fullItem(session: SessionKey, itemId: String): Item = Item(itemId, 1)
            override suspend fun image(session: SessionKey, itemId: String): ByteArray =
                if (itemId == "img-ok") sampleBytes else throw IllegalStateException("missing")
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        val noopMsg = object : MessageTransport {
            override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
            override val supportsClientOps: Boolean = false
            override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
        }

        val controller = SpatialAppController(scope = backgroundScope)
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-1", "gen-1"),
            transport = noopMsg,
            composer = null,
            chatTransport = fakeChat,
            inboxTransport = fakeInbox,
            tasksApi = fakeTasks,
            hubParity = HubParitySnapshot(
                inboxItems = listOf(InboxItemSummary(id = "in-1", title = "Hello", preview = "World", source = "lark", unread = true)),
                todos = listOf(Todo(id = "t-1", title = "Existing", startError = "offline")),
            ),
        )

        // 1. Inbox mark done succeeds
        controller.setInboxItemDone("in-1", done = true)
        runCurrent()
        assertTrue(controller.state.value.hubParity.inboxItems.single().done)
        assertTrue(controller.state.value.mutatingInboxIds.isEmpty())

        // 2. Inbox reopen fails -> rolls back cleanly and sets bannerNotice
        failInboxDone = true
        controller.setInboxItemDone("in-1", done = false)
        runCurrent()
        assertTrue("Failed reopen must roll back to done=true", controller.state.value.hubParity.inboxItems.single().done)
        assertNotNull(controller.state.value.bannerNotice)
        assertTrue(controller.state.value.mutatingInboxIds.isEmpty())

        // 3. Create todo prepends cleanly
        controller.createTodo("  Ship Wave 2A  ")
        runCurrent()
        assertEquals("todo-created-1", controller.state.value.hubParity.todos.first().id)
        assertEquals("Ship Wave 2A", controller.state.value.hubParity.todos.first().title)
        assertFalse(controller.state.value.creatingTodo)

        // 4. Patch todo failure rolls back
        failPatchTodo = true
        controller.setTodoDone("t-1", done = true)
        runCurrent()
        assertFalse(controller.state.value.hubParity.todos.first { it.id == "t-1" }.isDone)

        // 5. Retry failed todo clears startError
        controller.retryTodoTask("t-1")
        runCurrent()
        assertNull(controller.state.value.hubParity.todos.first { it.id == "t-1" }.startError)

        // 6. Create New Chat selects new assistant session and exits web/settings overlays
        controller.openHubWebDestination(HubWebDestination.Inbox, forceWeb = true)
        controller.createNewAssistantChat()
        runCurrent()
        assertEquals(PrimaryDestination.Assistant, controller.state.value.primaryDestination)
        assertEquals(newAssistant.key, controller.state.value.selectedAssistantSessionKey)
        assertNull(controller.state.value.activeWebDestination)
        assertFalse(controller.state.value.forceWebParity)
        assertFalse(controller.state.value.creatingAssistantChat)

        // 7. loadChatImage returns bytes when present and null safely on error
        assertArrayEquals(sampleBytes, controller.loadChatImage(newAssistant.key, "img-ok"))
        assertNull(controller.loadChatImage(newAssistant.key, "img-missing"))
    }
}
