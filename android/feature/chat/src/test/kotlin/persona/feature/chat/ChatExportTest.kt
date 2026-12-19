package persona.feature.chat

import android.content.Context
import android.content.Intent
import android.content.res.Configuration
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.Injected
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.api.DeliveryState
import persona.feature.chat.media.MediaShare
import java.io.File
import java.time.Instant
import java.time.ZoneOffset
import java.util.Locale

/**
 * Unit tests for #9470: Include questions merging/ordering/deduplication, compaction recovery and withdrawn
 * filtering, Copy plain-text formatting, ~16,000 px / 64 MiB pagination, blank-row slicing, preference
 * persistence, trilingual strings, and permission-free multi-image sharing.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ChatExportTest {
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val res = context.resources

    private fun item(
        seq: Int,
        role: String,
        text: String,
        kind: String = "text",
        id: String = "m$seq",
        withdrawn: Boolean = false,
        injected: Injected? = null,
        ts: String? = "2026-12-15T10:0${seq % 10}:00Z",
    ) = Item(
        id = id,
        seq = seq,
        ts = ts,
        role = role,
        kind = kind,
        text = text,
        withdrawn = withdrawn,
        injected = injected,
    )

    // --- Include questions & PickQuestions ---

    @Test
    fun replyBringsItsTurnQuestionsAndPrecedingUnansweredQuestionsInOrder() {
        val items = listOf(
            item(1, "user", "Widget refresh is too slow"),
            item(2, "user", "Also check battery drain"),
            item(3, "assistant", "Found the root cause."),
            item(4, "user", "Does 15 min use more battery?"),
            item(5, "assistant", "Slightly more."),
        )
        val map = PickQuestions.mapFromItems(items)
        assertEquals(listOf("m1", "m2"), map["m3"])
        assertEquals(listOf("m4"), map["m5"])
        assertNull("A user question brings nothing", map["m1"])
    }

    @Test
    fun injectedLoopWithdrawnAndCompactionRecoveryOnlyItemsAreNeverQuestionsOrPickable() {
        val recoveryOnly = """<persona-context kind="compaction-recovery">Checkpoint summary</persona-context>"""
        val legacyRecoveryOnly = """<persona-context kind="context" title="压缩恢复块" checkpoint="cp-7">Old summary</persona-context>"""
        val items = listOf(
            item(1, "user", "/loop 5m check build"),
            item(2, "user", "Injected notice", injected = Injected("task_notice", "Task completed")),
            item(3, "user", "Withdrawn prompt", id = "e3#0", withdrawn = true),
            item(4, "user", "", kind = "image", id = "e3#1"),
            item(5, "user", recoveryOnly),
            item(6, "user", legacyRecoveryOnly),
            item(7, "assistant", "Still green."),
        )
        val map = PickQuestions.mapFromItems(items)
        assertNull(map["m7"])

        val pickable = PickQuestions.pickableTargets(items, resources = res)
        assertEquals(listOf("m7"), pickable.map { it.id })
    }

    @Test
    fun broughtLeavesOutAlreadyPickedAndOffersOnlyWhenUnpickedQuestionsExist() {
        val questions = mapOf("a1" to listOf("q1"), "a2" to listOf("q2", "q3"))
        assertEquals(setOf("q1", "q2", "q3"), PickQuestions.brought(setOf("a1", "a2"), questions))
        assertEquals(setOf("q3"), PickQuestions.brought(setOf("a2", "q2"), questions))
        assertTrue(PickQuestions.offered(setOf("a1"), questions))
        assertFalse("Question already picked", PickQuestions.offered(setOf("a1", "q1"), questions))
        assertFalse("Only questions picked", PickQuestions.offered(setOf("q1"), questions))
    }

    @Test
    fun orderedTargetsDeduplicatesAndPreservesChatOrderForAllActions() {
        val items = listOf(
            item(1, "user", "First question"),
            item(2, "assistant", "First answer"),
            item(3, "user", "Second question"),
            item(4, "assistant", "Second answer"),
        )
        val pick = ForwardPick()
        pick.updateQuestions(PickQuestions.mapFromItems(items))
        val a2 = messageTargetOf(items[3], resources = res)!!
        val a1 = messageTargetOf(items[1], resources = res)!!
        pick.start(a2, InMemoryChatExportPreferences(include = true))
        pick.toggle(a1)

        // Even though a2 was picked before a1, output is strictly in chat order with questions brought once.
        val withQuestions = pick.resolvedTargets(items, resources = res)
        assertEquals(listOf("m1", "m2", "m3", "m4"), withQuestions.map { it.id })

        // Turning Include questions off returns only the explicitly picked replies in chat order.
        assertTrue(pick.setIncludeQuestions(false))
        val withoutQuestions = pick.resolvedTargets(items, resources = res)
        assertEquals(listOf("m2", "m4"), withoutQuestions.map { it.id })
    }

    @Test
    fun includeQuestionsDefaultsOnAndPersistsInSharedPreferences() {
        val prefs = SharedPreferencesChatExportPreferences(context)
        context.getSharedPreferences("persona_chat_export", Context.MODE_PRIVATE).edit().clear().commit()

        assertTrue(prefs.includeQuestions())
        assertTrue(prefs.showHeading())

        val pick = ForwardPick()
        pick.start(MessageTarget("a1", "Answer", user = false), prefs)
        assertTrue(pick.includeQuestions)

        assertTrue(pick.setIncludeQuestions(false, prefs))
        assertFalse(prefs.includeQuestions())

        val next = ForwardPick()
        next.start(MessageTarget("a2", "Another answer", user = false), prefs)
        assertFalse("Persisted preference is restored on next start", next.includeQuestions)

        prefs.setShowHeading(false)
        assertFalse(SharedPreferencesChatExportPreferences(context).showHeading())
    }

    @Test
    fun forwardPickEnforcesMessageLimitAcrossPickedAndBroughtQuestions() {
        val questions = (0 until 20).associate { i -> "a$i" to listOf("q$i") }
        val prefs = InMemoryChatExportPreferences(include = true)
        val pick = ForwardPick()
        pick.updateQuestions(questions)
        pick.start(MessageTarget("a0", "Reply 0", user = false), prefs)

        for (i in 1 until 20) {
            pick.toggle(MessageTarget("a$i", "Reply $i", user = false))
        }
        assertEquals("15 replies + 15 brought questions = 30 max", ForwardMessage.MOST / 2, pick.selected?.size)
        assertEquals(ForwardMessage.MOST, pick.goingIds.size)
        assertTrue(pick.refused)

        // Turning Include questions off frees room to pick more replies, then turning it back on is refused.
        assertTrue(pick.setIncludeQuestions(false, prefs))
        for (i in 15 until 20) {
            pick.toggle(MessageTarget("a$i", "Reply $i", user = false))
        }
        assertEquals(20, pick.selected?.size)
        assertFalse(pick.setIncludeQuestions(true, prefs))
        assertFalse(pick.includeQuestions)
        assertTrue(pick.refused)
    }

    @Test
    fun selectAllAndClearSelectionRespectCapAndExcludePending() {
        val pick = ForwardPick()
        val first = MessageTarget("m1", "Hello", user = true)
        pick.start(first, InMemoryChatExportPreferences())

        val candidates = (1..35).map { i ->
            MessageTarget("m$i", "Msg $i", user = i % 2 == 1, pending = if (i == 35) DeliveryState.Queued else null)
        }
        pick.selectAll(candidates)
        assertEquals(ForwardMessage.MOST, pick.selected?.size)
        assertTrue(pick.refused)
        assertFalse("Pending message must never be selected", "m35" in pick.selected.orEmpty())

        pick.clearSelection()
        assertEquals(0, pick.selected?.size)
        assertFalse(pick.refused)
    }

    // --- Compaction recovery & Copy formatting ---

    @Test
    fun compactionRecoveryBlocksAreDroppedWhileUserQuotesStayInCopyAndExport() {
        val raw = """
            <persona-context kind="compaction-recovery">New recovery block</persona-context>
            <persona-context kind="context" checkpoint="cp-1">Legacy untitled recovery</persona-context>
            <persona-context kind="context" title="Compaction recovery" checkpoint="cp-2">Legacy EN recovery</persona-context>
            <persona-context kind="context" title="圧縮後の復元" checkpoint="cp-3">Legacy JA recovery</persona-context>
            <persona-context kind="context" title="Trip notes" url="">Confirmed dates</persona-context>
            <persona-context kind="context" title="Custom note" checkpoint="cp-4">Not a recovery title</persona-context>

            What should I **book**?
        """.trimIndent()

        val model = messageModel(raw, user = true)
        assertEquals(listOf("Trip notes", "Custom note"), model.contexts.map { it.title })

        val formatted = ExportText.formatBody(raw, machine = null, user = true, resources = res)
        assertFalse(formatted.contains("New recovery block"))
        assertFalse(formatted.contains("Legacy untitled recovery"))
        assertFalse(formatted.contains("Legacy EN recovery"))
        assertFalse(formatted.contains("Legacy JA recovery"))
        assertTrue(formatted.contains("Trip notes"))
        assertTrue(formatted.contains("Confirmed dates"))
        assertTrue(formatted.contains("Custom note"))
        assertTrue(formatted.contains("What should I **book**?"))
    }

    @Test
    fun copyTextFormatsAuthorLinesBlankLinesMediaPlaceholdersAndSanitizesHubTokens() {
        val enRes = resourcesForLocale(Locale.ENGLISH)
        val zhRes = resourcesForLocale(Locale.SIMPLIFIED_CHINESE)

        val userRaw = "Check https://hub.example.com/file?path=a.txt&token=secret123&sig=abc\n\n\n\nThanks!"
        val userBody = ExportText.formatBody(userRaw, machine = null, user = true, resources = enRes)
        assertFalse(userBody.contains("secret123"))
        assertFalse(userBody.contains("\n\n\n"))

        val photoOnly = ExportMessage(
            id = "u2",
            role = ForwardMessage.Role.User,
            author = "Me",
            text = "",
            hasImages = true,
        )
        val reply = ExportMessage(
            id = "a1",
            role = ForwardMessage.Role.Agent,
            author = "Claude",
            text = "## Summary\nAll checks passed.",
        )

        val enText = ExportText.copy(
            listOf(
                ExportMessage("u1", ForwardMessage.Role.User, "Me", userBody),
                photoOnly,
                reply,
            ),
            enRes,
        )
        assertEquals(
            "Me:\nCheck https://hub.example.com/file?path=a.txt\n\nThanks!\n\nMe:\n[Image]\n\nClaude:\n## Summary\nAll checks passed.",
            enText,
        )

        val zhText = ExportText.copy(
            listOf(
                ExportMessage("u1", ForwardMessage.Role.User, "我", "看看图片"),
                ExportMessage("u2", ForwardMessage.Role.User, "我", "", hasImages = true),
            ),
            zhRes,
        )
        assertEquals("我：\n看看图片\n\n我：\n[图片]", zhText)
    }

    // --- Pagination, ExportParts, ExportSlicer, Subtitle ---

    @Test
    fun exportPartsSplitsLongCodeFencesAndGroupsPlainBlocks() {
        val short = "Intro:\n```kotlin\nval a = 1\n\nval b = 2\n```"
        val shortParts = ExportParts.of(short)
        assertEquals(1, shortParts.size)

        val longCode = "```kotlin\n" + (1..130).joinToString("\n") { "val x$it = $it" } + "\n```"
        val codeParts = ExportParts.of(longCode)
        assertEquals(3, codeParts.size)
        assertTrue(codeParts.all { it.isCodePiece })
        assertTrue(codeParts.first().markdown.contains("val x1 = 1"))
        assertTrue(codeParts.first().markdown.contains("val x60 = 60"))
        assertTrue(codeParts.last().markdown.contains("val x130 = 130"))

        val para = "a".repeat(500)
        val grouped = ExportParts.of(listOf(para, para, para).joinToString("\n\n"))
        assertEquals("Two 500-char blocks fit one 1200-char run; third starts next", 2, grouped.size)
    }

    @Test
    fun pageHeightHonors16000PxAnd64MiBCaps() {
        // 360dp @ 2x = 720px wide -> pixel cap (16,000) is tighter than 64 MiB.
        assertEquals(ExportPages.MAX_PIXELS, ExportPages.maxPageHeightPx(720))

        // 393dp @ 3x = 1179px wide -> 64 MiB memory cap is tighter than 16,000 px.
        val tall3x = ExportPages.maxPageHeightPx(1179)
        assertTrue(tall3x <= ExportPages.MAX_PIXELS)
        assertTrue(1179L * tall3x * 4L <= ExportPages.MAX_BYTES)
    }

    @Test
    fun exportPagesSplitsBetweenBlocksAndSlicesTallBlocksOnBlankRows() {
        val simple = ExportPages.split(heights = listOf(100, 300, 300, 50), gaps = listOf(0, 10, 10, 10), room = 500, least = 100)
        assertEquals(listOf(listOf(0, 1), listOf(2, 3)), simple.map { page -> page.map { it.block } })

        // Create a real bitmap with horizontal text-like bands every 90 px separated by blank white rows.
        val bmp = Bitmap.createBitmap(40, 1000, Bitmap.Config.ARGB_8888)
        try {
            val canvas = Canvas(bmp)
            canvas.drawColor(Color.WHITE)
            val paint = Paint().apply { color = Color.BLACK }
            for (band in 0 until 11) {
                val top = band * 90 + 10
                canvas.drawRect(4f, top.toFloat(), 36f, (top + 60).toFloat(), paint)
            }
            val blanks = ExportSlicer.blankRows(bmp)
            assertTrue(blanks.isNotEmpty())
            assertFalse("Ink row must not be reported as blank", 20 in blanks)
            assertTrue("Gap row between bands must be reported as blank", 80 in blanks)

            val paged = ExportPages.split(heights = listOf(200, 1000), gaps = listOf(0, 10), room = 400, least = 120) { _, from, limit ->
                ExportSlicer.bestCut(blanks, from, limit, 120)
            }
            val tallSlices = paged.flatten().filter { it.block == 1 }
            assertEquals(0, tallSlices.first().from)
            assertEquals(1000, tallSlices.last().to)
            for (i in 0 until tallSlices.lastIndex) {
                assertEquals("Slices must be contiguous", tallSlices[i].to, tallSlices[i + 1].from)
                assertTrue("Cut row ${tallSlices[i].to} must land on a blank row", tallSlices[i].to in blanks)
            }
            for (page in paged) {
                val used = page.mapIndexed { idx, s -> s.height + if (idx == 0) 0 else 10 }.sum()
                assertTrue("Page height $used exceeded room 400", used <= 400)
            }
        } finally {
            bmp.recycle()
        }
    }

    @Test
    fun subtitleFormatsSingleDayAndMultiDayRanges() {
        val day1 = Instant.parse("2026-12-12T08:00:00Z")
        val day2 = Instant.parse("2026-12-15T09:00:00Z")
        val single = ExportSubtitle.format(
            listOf(ExportMessage("1", ForwardMessage.Role.User, "Me", "Hi", time = day1)),
            agent = "Claude",
            locale = Locale.US,
            zone = ZoneOffset.UTC,
        )
        assertTrue(single.endsWith(" · Claude"))
        assertFalse(single.contains("–"))

        val range = ExportSubtitle.format(
            listOf(
                ExportMessage("1", ForwardMessage.Role.User, "Me", "Hi", time = day1),
                ExportMessage("2", ForwardMessage.Role.Agent, "Claude", "Hello", time = day2),
            ),
            agent = "Claude",
            locale = Locale.US,
            zone = ZoneOffset.UTC,
        )
        assertTrue(range.contains(" – "))
        assertTrue(range.endsWith(" · Claude"))
    }

    // --- Trilingual resources & permission-free sharing ---

    @Test
    fun allChatExportStringsExistAcrossEnZhAndJa() {
        val ids = listOf(
            R.string.chat_export_select_messages,
            R.string.chat_export_select_all,
            R.string.chat_export_deselect_all,
            R.string.chat_export_include_questions,
            R.string.chat_export_include_questions_hint,
            R.string.chat_export_goes_with_answer,
            R.string.chat_export_copy,
            R.string.chat_export_forward,
            R.string.chat_export_image,
            R.string.chat_export_copied_one,
            R.string.chat_export_copy_failed,
            R.string.chat_export_image_placeholder,
            R.string.chat_export_title,
            R.string.chat_export_title_and_date,
            R.string.chat_export_failed,
            R.string.chat_export_retry,
            R.string.chat_export_share,
            R.string.chat_export_brand,
            R.string.chat_export_on,
            R.string.chat_export_off,
            R.string.chat_export_generating,
        )
        for (locale in listOf(Locale.ENGLISH, Locale.SIMPLIFIED_CHINESE, Locale.JAPANESE)) {
            val localized = resourcesForLocale(locale)
            for (id in ids) {
                assertTrue("Blank string $id in $locale", localized.getString(id).isNotBlank())
            }
            assertTrue(localized.getString(R.string.chat_export_page_of, 1, 3).contains("1"))
            assertTrue(localized.getString(R.string.chat_export_page_of, 1, 3).contains("3"))
            assertTrue(localized.getString(R.string.chat_export_copied_author, "Persona").contains("Persona"))
            assertTrue(localized.getString(R.string.chat_export_select_limit, 30).contains("30"))
            assertTrue(localized.getString(R.string.chat_export_share_count, 2).contains("2"))
        }
    }

    @Test
    fun mediaShareSharesSingleAndMultiplePngsViaFileProviderWithoutStoragePermission() {
        // FileProvider keeps its folders in a static cache: without this, an earlier test's (deleted) cache folder in the
        // same JVM is the only root it knows, and the share finds no root for this test's files (#32440).
        useChatFileProvider(context)
        val folder = ChatExportRenderer.outputFolder(context).apply { mkdirs() }
        val file1 = File(folder, "Persona-1.png").apply { writeBytes(byteArrayOf(1, 2, 3)) }
        val file2 = File(folder, "Persona-2.png").apply { writeBytes(byteArrayOf(4, 5, 6)) }

        val app = shadowOf(context as android.app.Application)
        assertTrue(MediaShare.shareImageFiles(context, listOf(file1)))
        val singleChooser = app.nextStartedActivity
        assertNotNull(singleChooser)
        assertEquals(Intent.ACTION_CHOOSER, singleChooser.action)
        @Suppress("DEPRECATION")
        val singleSend = singleChooser.getParcelableExtra<Intent>(Intent.EXTRA_INTENT)
        assertNotNull(singleSend)
        assertEquals(Intent.ACTION_SEND, singleSend!!.action)
        assertEquals("image/png", singleSend.type)
        assertTrue((singleSend.flags and Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0)
        @Suppress("DEPRECATION")
        val singleUri = singleSend.getParcelableExtra<Uri>(Intent.EXTRA_STREAM)
        assertNotNull(singleUri)
        assertEquals("content", singleUri!!.scheme)
        assertTrue(singleUri.toString().contains("Persona-1.png"))

        assertTrue(MediaShare.shareImageFiles(context, listOf(file1, file2)))
        val multiChooser = app.nextStartedActivity
        assertNotNull(multiChooser)
        @Suppress("DEPRECATION")
        val multiSend = multiChooser.getParcelableExtra<Intent>(Intent.EXTRA_INTENT)
        assertNotNull(multiSend)
        assertEquals(Intent.ACTION_SEND_MULTIPLE, multiSend!!.action)
        assertEquals("image/png", multiSend.type)
        assertTrue((multiSend.flags and Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0)
        @Suppress("DEPRECATION")
        val uris = multiSend.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)
        assertNotNull(uris)
        assertEquals(2, uris!!.size)
        assertTrue(uris[0].toString().contains("Persona-1.png"))
        assertTrue(uris[1].toString().contains("Persona-2.png"))
    }

    // --- Audit regression tests (#32263) ---

    @Test
    fun photoOnlyUserMessageKeepsTextEmptyForExportAndRejectsStandaloneEmptyRawImageItem() {
        val enRes = resourcesForLocale(Locale.ENGLISH)
        val photoRaw = "<attached_images>\n/tmp/hiking.jpg\n</attached_images>"
        val photoItem = item(1, "user", photoRaw, kind = "text", id = "u-photo")
        val target = messageTargetOf(photoItem, resources = enRes)
        assertNotNull(target)
        assertTrue(canPickTarget(target))

        val exported = exportMessageOf(
            target = target!!,
            raw = photoItem.text.orEmpty(),
            session = null,
            machine = null,
            style = ChatRenderStyle.Assistant,
            resources = enRes,
        )
        assertEquals(listOf("/tmp/hiking.jpg"), exported.photos)
        assertTrue(exported.hasImages)
        assertEquals("Caption-less photo export must not bake [Image] into text", "", exported.text)
        assertEquals("Me:\n[Image]", ExportText.copy(listOf(exported), enRes))

        // Standalone kind="image" item with empty raw cannot carry content to Forward or Export.
        val standaloneImage = item(2, "user", "", kind = "image", id = "u-standalone")
        val reply = item(3, "assistant", "Nice photo!", kind = "text", id = "a-after")
        assertNull(messageTargetOf(standaloneImage, resources = enRes))
        assertFalse(
            canPickTarget(
                MessageTarget(
                    id = standaloneImage.id,
                    text = "",
                    user = true,
                    raw = "",
                    hasImages = true,
                    imageOnly = true,
                ),
            ),
        )
        val qMap = PickQuestions.mapFromItems(listOf(standaloneImage, reply))
        assertNull("Standalone raw-less image item must not be brought as a question", qMap[reply.id])
    }

    @Test
    fun buildBlocksSkipsEmptySanitizedUserMessage() {
        val emptyUser = ExportMessage("u-empty", ForwardMessage.Role.User, "Me", text = "", photos = emptyList(), hasImages = false)
        val reply = ExportMessage("a1", ForwardMessage.Role.Agent, "Claude", text = "Done.")

        val blocks = ChatExportRenderer.buildBlocks(
            messages = listOf(emptyUser, reply),
            title = "Chat",
            subtitle = "Today",
            showHeading = false,
        )
        assertEquals(1, blocks.size)
        assertTrue(blocks.single() is ExportRenderBlock.AssistantFirst)

        val onlyEmpty = ChatExportRenderer.buildBlocks(
            messages = listOf(emptyUser),
            title = "Chat",
            subtitle = "Today",
            showHeading = false,
        )
        assertTrue(onlyEmpty.isEmpty())
    }

    @Test
    fun selectAllWithIncludeQuestionsRespects30MessageEffectiveCap() {
        // 31 messages: 15 Q/A pairs (u1..a15) + extra reply a15b; naive takeLast(30) starts at a1 which brings u1 = 31!
        val items31 = buildList {
            var seq = 1
            for (t in 1..15) {
                add(item(seq++, "user", "Question $t", id = "u$t"))
                add(item(seq++, "assistant", "Answer $t", id = "a$t"))
            }
            add(item(seq, "assistant", "Follow-up answer", id = "a15b"))
        }
        val targets31 = PickQuestions.pickableTargets(items31, resources = res)
        assertEquals(31, targets31.size)

        val pick = ForwardPick()
        pick.updateQuestions(PickQuestions.mapFromItems(items31))
        pick.start(targets31.last(), InMemoryChatExportPreferences(include = true))
        pick.selectAll(targets31)

        assertTrue("Effective count ${pick.goingIds.size} must not exceed 30", pick.goingIds.size <= ForwardMessage.MOST)
        assertEquals(29, pick.goingIds.size)
        assertTrue(pick.refused)
        assertTrue("Footer should flip to Clear once capped tail is selected", pick.isAllSelected(targets31))

        // 32 messages: 16 Q/A pairs -> tail u2..a16 fits exactly 30 messages with zero overflow.
        val items32 = buildList {
            var seq = 1
            for (t in 1..16) {
                add(item(seq++, "user", "Question $t", id = "u$t"))
                add(item(seq++, "assistant", "Answer $t", id = "a$t"))
            }
        }
        val targets32 = PickQuestions.pickableTargets(items32, resources = res)
        val pick32 = ForwardPick()
        pick32.updateQuestions(PickQuestions.mapFromItems(items32))
        pick32.start(targets32.last(), InMemoryChatExportPreferences(include = true))
        pick32.selectAll(targets32)

        assertEquals(ForwardMessage.MOST, pick32.goingIds.size)
        assertEquals(ForwardMessage.MOST, pick32.selected?.size)
        assertTrue(pick32.refused)
        assertTrue(pick32.isAllSelected(targets32))
    }

    @Test
    fun tallSinglePagePreviewUsesWidthMatchedCrispTilesInsteadOfOverDownsampling() = runBlocking {
        assertEquals(1, ChatExportRenderer.previewSampleSize(imageWidthPx = 720, targetWidthPx = 680))
        assertEquals(2, ChatExportRenderer.previewSampleSize(imageWidthPx = 1440, targetWidthPx = 680))

        val folder = File(context.cacheDir, "chat-export-tile-test").apply { mkdirs() }
        val tallFile = File(folder, "tall.png")
        val src = Bitmap.createBitmap(720, 6000, Bitmap.Config.ARGB_8888)
        try {
            Canvas(src).drawColor(Color.WHITE)
            tallFile.outputStream().use { assertTrue(src.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        } finally {
            src.recycle()
        }

        val page = ExportPageFile(pageNumber = 1, totalPages = 1, file = tallFile, widthPx = 720, heightPx = 6000)
        val tiles = ChatExportRenderer.previewTiles(page, targetWidthPx = 680)
        assertEquals(3, tiles.size)
        assertEquals(0, tiles[0].srcTopPx)
        assertEquals(2048, tiles[0].srcBottomPx)
        assertEquals(2048, tiles[1].srcTopPx)
        assertEquals(4096, tiles[1].srcBottomPx)
        assertEquals(4096, tiles[2].srcTopPx)
        assertEquals(6000, tiles[2].srcBottomPx)

        val midTile = ChatExportRenderer.decodePreviewTile(tallFile, tiles[1].srcTopPx, tiles[1].srcBottomPx, targetWidthPx = 680)
        assertNotNull(midTile)
        try {
            assertEquals("Tile must preserve full crisp width instead of blurring", 720, midTile!!.width)
            assertEquals(2048, midTile.height)
        } finally {
            midTile?.recycle()
            folder.deleteRecursively()
        }
    }

    @Test
    fun encodeAndCaptureRecycleBitmapsEvenWhenCoroutineAlreadyCancelled() = runBlocking {
        val footerBmp = Bitmap.createBitmap(200, 40, Bitmap.Config.ARGB_8888)
        val blockBmp = Bitmap.createBitmap(200, 80, Bitmap.Config.ARGB_8888)

        var footerCancelled = false
        val footerJob = launch(start = CoroutineStart.UNDISPATCHED) {
            cancel()
            try {
                ChatExportRenderer.encodeFooterPng(footerBmp)
            } catch (cancelled: CancellationException) {
                footerCancelled = true
                throw cancelled
            }
        }
        footerJob.join()
        assertTrue(footerCancelled)
        assertTrue("Footer bitmap must be recycled even if cancelled before dispatch", footerBmp.isRecycled)

        var blockCancelled = false
        val blockJob = launch(start = CoroutineStart.UNDISPATCHED) {
            cancel()
            try {
                ChatExportRenderer.captureToPng(blockBmp, gapBeforePx = 0, roomPx = 1000)
            } catch (cancelled: CancellationException) {
                blockCancelled = true
                throw cancelled
            }
        }
        blockJob.join()
        assertTrue(blockCancelled)
        assertTrue("Block bitmap must be recycled even if cancelled before dispatch", blockBmp.isRecycled)
    }

    @Test
    fun pruneStaleRunsPreservesRecentShareWindowAndDeletesExpiredOrExcessRuns() {
        val root = File(context.cacheDir, "chat-export-prune-test").apply {
            deleteRecursively()
            mkdirs()
        }
        try {
            val now = 1_700_000_000_000L
            val keep = File(root, "run-current").apply { mkdirs(); setLastModified(now) }
            val recent = File(root, "run-recent").apply { mkdirs(); setLastModified(now - 5_000L) }
            val expired = File(root, "run-expired").apply { mkdirs(); setLastModified(now - ChatExportRenderer.STALE_RUN_TTL_MS - 1_000L) }

            ChatExportRenderer.pruneStaleRuns(root, keep = keep, nowMs = now)
            assertTrue(keep.exists())
            assertTrue("Recent run must stay alive while Share Sheet reads its FileProvider URI", recent.exists())
            assertFalse("Expired run beyond TTL must be pruned", expired.exists())

            // Exceeding MAX_RECENT_RUNS trims only the oldest runs beyond the cap.
            val extras = (1..10).map { i ->
                File(root, "run-extra-$i").apply { mkdirs(); setLastModified(now - i * 1_000L) }
            }
            ChatExportRenderer.pruneStaleRuns(root, keep = keep, nowMs = now, maxRecentRuns = 4)
            assertTrue(keep.exists())
            assertTrue(extras[0].exists())
            assertTrue(extras[1].exists())
            assertTrue(extras[2].exists())
            assertFalse("Excess older runs beyond cap must be pruned", extras.last().exists())
        } finally {
            root.deleteRecursively()
        }
    }

    private fun resourcesForLocale(locale: Locale) =
        context.createConfigurationContext(Configuration(res.configuration).apply { setLocale(locale) }).resources
}
