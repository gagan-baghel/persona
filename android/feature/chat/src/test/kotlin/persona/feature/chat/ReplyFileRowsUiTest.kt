package persona.feature.chat

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.compose.ui.unit.width
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitShow
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionPathStat
import persona.core.contracts.api.SessionPathStats
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FileThumbnails
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.ByteArrayOutputStream
import java.io.File

/**
 * UI and 360 dp light/dark screenshot tests for reply picture thumbnails and non-picture file folding
 * (#25541 / #25663).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h1200dp-xhdpi")
class ReplyFileRowsUiTest {
    @get:Rule val rule = createComposeRule()

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    @Before fun setUp() {
        FileThumbnails.clear()
    }

    @After fun tearDown() {
        scope.cancel()
        FileThumbnails.clear()
    }

    private fun screenPng(accent: Int, dark: Boolean): ByteArray {
        val bitmap = Bitmap.createBitmap(128, 192, Bitmap.Config.ARGB_8888)
        Canvas(bitmap).apply {
            drawColor(if (dark) 0xFF15161A.toInt() else 0xFFF3F4F8.toInt())
            val card = Paint().apply { color = if (dark) 0xFF23252C.toInt() else 0xFFFFFFFF.toInt() }
            val bar = Paint().apply { color = accent }
            val line = Paint().apply { color = if (dark) 0xFF4B4E59.toInt() else 0xFFC5C9D3.toInt() }
            drawRect(12f, 16f, 84f, 30f, bar)
            for (row in 0 until 3) {
                val top = 46f + row * 38f
                drawRect(12f, top, 116f, top + 28f, card)
                drawRect(20f, top + 6f, 36f, top + 22f, bar)
                drawRect(44f, top + 10f, 104f - row * 12f, top + 18f, line)
            }
            drawRect(12f, 164f, 116f, 180f, bar)
        }
        return ByteArrayOutputStream().also { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()
    }

    private fun docPng(): ByteArray {
        val bitmap = Bitmap.createBitmap(72, 96, Bitmap.Config.ARGB_8888)
        Canvas(bitmap).apply {
            drawColor(0xFFF7F5F0.toInt())
            val ink = Paint().apply { color = 0xFF8A94A8.toInt() }
            for (i in 0 until 6) drawRect(10f, 14f + i * 12f, if (i % 3 == 2) 44f else 62f, 18f + i * 12f, ink)
        }
        return ByteArrayOutputStream().also { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()
    }

    private fun presenceFor(paths: Collection<String>): PathPresence {
        val existing = paths.toSet()
        val presence = PathPresence(scope, { asked ->
            SessionPathStats(asked.map { SessionPathStat(it, if (it in existing) "file" else "missing") })
        })
        presence.ask(paths.toList())
        val deadline = System.currentTimeMillis() + 5_000
        while (paths.any { presence.kind(it) == null } && System.currentTimeMillis() < deadline) {
            Thread.sleep(15)
        }
        return presence
    }

    private fun actionsWith(
        presence: PathPresence,
        opened: MutableList<String>,
        requestedSizes: MutableList<Pair<String, Int>>? = null,
        thumbnails: ((String) -> Pair<String, suspend (Int) -> ByteArray?>)?,
    ): ChatRowActions = ChatRowActions(
        session = SessionKey("mac", "s-reply-files"),
        fullText = { it.text.orEmpty() },
        openPath = { path, _ -> opened += path },
        paths = presence,
        photos = null,
        pictures = { emptyList() },
        openImages = { _, _ -> },
        menu = null,
        retryLineId = null,
        onRetry = {},
        thumbnails = thumbnails?.let { provider ->
            { path ->
                val (key, loader) = provider(path)
                key to { px: Int ->
                    requestedSizes?.add(path to px)
                    loader(px)
                }
            }
        },
    )

    @Test fun threePicturesRenderWrappingThumbnailsWithoutFilenamesOrFoldAndSupportTapAndLongPress() {
        val shots = listOf(
            "/Users/me/code/weather/shots/home-dark.png",
            "/Users/me/code/weather/shots/settings-light.png",
            "/Users/me/code/weather/shots/usage-chart.png",
        )
        val presence = presenceFor(shots)
        val opened = mutableListOf<String>()
        val sizes = mutableListOf<Pair<String, Int>>()
        val payloads = mapOf(
            shots[0] to screenPng(0xFF7C5CFF.toInt(), dark = true),
            shots[1] to screenPng(0xFFFF8A3D.toInt(), dark = false),
            shots[2] to screenPng(0xFF2E9E6B.toInt(), dark = false),
        )
        val actions = actionsWith(presence, opened, sizes) { path ->
            "mac\n$path" to { _: Int -> payloads[path] }
        }
        val reply = "三张截图都更新好了：\n\n```\n${shots.joinToString("\n")}\n```"

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.page)) {
                        MessageContent(Item("a-pics", role = "assistant", kind = "text", text = reply), user = false)
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.waitUntil(5_000) { sizes.size >= 3 }
        rule.waitForIdle()

        // Requested at long side 256 px, no fold row, no filename rendered underneath thumbnails.
        assertTrue(sizes.all { it.second == REPLY_PICTURE_THUMB_PIXELS })
        rule.onNodeWithTag("reply-files-fold").assertDoesNotExist()
        for (path in shots) {
            val tag = "reply-picture-$path"
            rule.onNodeWithTag(tag).assertExists()
            val bounds = rule.onNodeWithTag(tag).getUnclippedBoundsInRoot()
            assertEquals(56f, bounds.width.value, 1f)
            assertEquals(56f, bounds.height.value, 1f)
            rule.onNodeWithContentDescription(fileLabel(path)).assertExists()
            rule.onNodeWithText(fileLabel(path)).assertDoesNotExist()
        }

        // Tap opens the picture using the same action as the original picture chip.
        rule.onNodeWithTag("reply-picture-${shots[0]}").performClick()
        rule.waitForIdle()
        assertEquals(listOf(shots[0]), opened)

        // Long press reveals the filename and full path in an action sheet.
        rule.onNodeWithTag("reply-picture-${shots[1]}").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText("settings-light.png").assertExists()
        rule.onNodeWithText(shots[1]).assertExists()
    }

    @Test fun mixedPictureAndTwoNonPicturesFoldAndExpandInPlace() {
        val paths = listOf(
            "/Users/me/code/weather/q4/usage-chart.png",
            "/Users/me/code/weather/q4/q4-report.pdf",
            "/Users/me/code/weather/q4/stations.csv",
        )
        val presence = presenceFor(paths)
        val opened = mutableListOf<String>()
        val actions = actionsWith(presence, opened) { path ->
            "mac\n$path" to { _: Int -> if (path.endsWith(".png")) screenPng(0xFF2E9E6B.toInt(), false) else docPng() }
        }
        val reply = "报告和数据都生成好了：\n\n```\n${paths.joinToString("\n")}\n```"

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.page)) {
                        MessageContent(Item("a-mixed", role = "assistant", kind = "text", text = reply), user = false)
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("reply-picture-${paths[0]}").assertExists()
        rule.onNodeWithTag("reply-files-fold").assertExists()
        rule.onNodeWithText("2 个文件").assertExists()
        rule.onNodeWithText("stations.csv").assertDoesNotExist()
        rule.onNodeWithText("q4-report.pdf").assertDoesNotExist()

        // Expand in place: both the CSV chip and PDF document card appear.
        rule.onNodeWithTag("reply-files-fold").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("stations.csv").assertExists()
        rule.onNodeWithText("q4-report.pdf").assertExists()

        // Collapse again: both hide.
        rule.onNodeWithTag("reply-files-fold").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("stations.csv").assertDoesNotExist()
        rule.onNodeWithText("q4-report.pdf").assertDoesNotExist()
    }

    @Test fun fourNonPictureFilesFoldAndExpand() {
        val paths = listOf(
            "/Users/me/code/weather/q4/q4-report.pdf",
            "/Users/me/code/weather/q4/summary.docx",
            "/Users/me/code/weather/q4/stations.csv",
            "/Users/me/code/weather/q4/attachments.zip",
        )
        val presence = presenceFor(paths)
        val opened = mutableListOf<String>()
        val actions = actionsWith(presence, opened) { path -> "mac\n$path" to { _: Int -> docPng() } }
        val reply = "四个文件都放在 q4 下了：\n\n```\n${paths.joinToString("\n")}\n```"

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.page)) {
                        MessageContent(Item("a-four", role = "assistant", kind = "text", text = reply), user = false)
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("4 个文件").assertExists()
        rule.onNodeWithText("stations.csv").assertDoesNotExist()
        rule.onNodeWithText("q4-report.pdf").assertDoesNotExist()

        rule.onNodeWithTag("reply-files-fold").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("stations.csv").assertExists()
        rule.onNodeWithText("attachments.zip").assertExists()
        rule.onNodeWithText("q4-report.pdf").assertExists()
        rule.onNodeWithText("summary.docx").assertExists()
    }

    @Test fun eightPicturesWrapAndFailedThumbnailDegradesToChip() {
        val shots = (1..8).map { "/Users/me/code/weather/shots/shot-$it.png" }
        val pair = listOf(
            "/Users/me/code/weather/shots/good.png",
            "/Users/me/code/weather/shots/broken.png",
        )
        val presence = presenceFor(shots + pair)
        val opened = mutableListOf<String>()
        val actions = actionsWith(presence, opened) { path ->
            "mac\n$path" to { _: Int ->
                if (path.endsWith("broken.png")) byteArrayOf(0x01, 0x02, 0x03) // corrupt image bytes -> decode fails
                else screenPng(0xFF4B7BFF.toInt(), dark = path.hashCode() % 2 == 0)
            }
        }
        val eightReply = "八张截图：\n\n```\n${shots.joinToString("\n")}\n```"
        val brokenReply = "两张图：\n\n```\n${pair.joinToString("\n")}\n```"

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(
                        Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.page),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                    ) {
                        MessageContent(Item("a-eight", role = "assistant", kind = "text", text = eightReply), user = false)
                        MessageContent(Item("a-broken", role = "assistant", kind = "text", text = brokenReply), user = false)
                    }
                }
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("broken.png").fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()

        // All 8 valid pictures appear as thumbnails and wrap onto a second row at 360 dp.
        for (path in shots) rule.onNodeWithTag("reply-picture-$path").assertExists()
        val firstTop = rule.onNodeWithTag("reply-picture-${shots.first()}").getUnclippedBoundsInRoot().top
        val lastTop = rule.onNodeWithTag("reply-picture-${shots.last()}").getUnclippedBoundsInRoot().top
        assertTrue("Expected 8 thumbnails to wrap onto multiple rows ($firstTop -> $lastTop)", lastTop > firstTop)

        // Good picture stays a thumbnail; broken picture degrades gracefully to a file chip (no blank tile).
        rule.onNodeWithTag("reply-picture-${pair[0]}").assertExists()
        rule.onNodeWithTag("reply-picture-${pair[1]}").assertDoesNotExist()
        rule.onNodeWithText("broken.png").assertExists()
    }

    @Test fun firstAndMiddleFailedPicturesDegradeWithoutCascadingToSubsequentPictures() {
        val paths = listOf(
            "/Users/me/code/weather/shots/broken-first.png",
            "/Users/me/code/weather/shots/good-1.png",
            "/Users/me/code/weather/shots/broken-middle.png",
            "/Users/me/code/weather/shots/good-2.png",
            "/Users/me/code/weather/shots/good-3.png",
        )
        val presence = presenceFor(paths)
        val opened = mutableListOf<String>()
        val actions = actionsWith(presence, opened) { path ->
            "mac\n$path" to { _: Int ->
                if ("broken-" in path) byteArrayOf(0x01, 0x02, 0x03)
                else screenPng(0xFF2E9E6B.toInt(), dark = false)
            }
        }
        val reply = "五张图：\n\n```\n${paths.joinToString("\n")}\n```"

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.page)) {
                        MessageContent(Item("a-cascade", role = "assistant", kind = "text", text = reply), user = false)
                    }
                }
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithTag("reply-files-fold").fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()

        // First and middle failed pictures degrade and fold under "2 个文件"; all three healthy pictures stay thumbnails.
        rule.onNodeWithTag("reply-picture-${paths[0]}").assertDoesNotExist()
        rule.onNodeWithTag("reply-picture-${paths[2]}").assertDoesNotExist()
        rule.onNodeWithTag("reply-picture-${paths[1]}").assertExists()
        rule.onNodeWithTag("reply-picture-${paths[3]}").assertExists()
        rule.onNodeWithTag("reply-picture-${paths[4]}").assertExists()
        rule.onNodeWithText("2 个文件").assertExists()

        rule.onNodeWithTag("reply-files-fold").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("broken-first.png").assertExists()
        rule.onNodeWithText("broken-middle.png").assertExists()
        rule.onNodeWithText("good-1.png").assertDoesNotExist()
        rule.onNodeWithText("good-2.png").assertDoesNotExist()
        rule.onNodeWithText("good-3.png").assertDoesNotExist()
    }

    @Test fun withoutFileThumbCapabilityPicturesDegradeToChipsWithZeroThumbRequests() {
        val shots = listOf(
            "/Users/me/code/weather/shots/home-dark.png",
            "/Users/me/code/weather/shots/settings-light.png",
        )
        val presence = presenceFor(shots)
        val opened = mutableListOf<String>()
        var thumbCalls = 0
        val fakeFiles = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, fileLabel(path))
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(isRepo = false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = throw UnsupportedOperationException()
            override suspend fun thumbnail(machineId: String, cwd: String, path: String, size: Int): ByteArray? {
                thumbCalls++
                return screenPng(0xFF7C5CFF.toInt(), dark = false)
            }
        }
        val fakeRepo = object : ChatRepository {
            override suspend fun fullText(session: SessionKey, itemId: String) = ""
            override suspend fun loadImage(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
            override fun observe(session: SessionKey) = throw UnsupportedOperationException()
        }
        val reply = "两张截图：\n\n```\n${shots.joinToString("\n")}\n```"

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                val actions = rememberChatRowActions(
                    key = SessionKey("mac", "s-no-thumb"),
                    repository = fakeRepo,
                    replyImages = null,
                    localImages = null,
                    photos = null,
                    retryId = null,
                    exhausted = null,
                    onOpenPath = { path, _ -> opened += path },
                    pathPresence = presence,
                    files = fakeFiles,
                    cwd = "/Users/me/code/weather",
                    onOpenPathState = { path, _ -> opened += path },
                    onOpenImages = { _, _ -> },
                    currentItems = { emptyList() },
                    menu = MessageMenuState(),
                    onRetry = {},
                    imageDescription = "Image",
                    supportsFileThumb = false,
                )
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.page)) {
                        MessageContent(Item("a-no-thumb", role = "assistant", kind = "text", text = reply), user = false)
                    }
                }
            }
        }
        rule.waitForIdle()

        // Zero thumbnail calls; both pictures immediately degrade to chips and fold under "2 个文件".
        assertEquals(0, thumbCalls)
        rule.onNodeWithTag("reply-picture-${shots[0]}").assertDoesNotExist()
        rule.onNodeWithTag("reply-picture-${shots[1]}").assertDoesNotExist()
        rule.onNodeWithText("2 个文件").assertExists()
        rule.onNodeWithTag("reply-files-fold").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("home-dark.png").assertExists()
        rule.onNodeWithText("settings-light.png").assertExists()
    }

    @Test fun capture360dpLightAndDarkScreenshotsForVisualReview() {
        val shotsDir = System.getProperty("persona.replyFileShots")
            ?.takeIf { it.isNotBlank() }
            ?.let(::File)
            ?: File("build/reply-file-shots")
        shotsDir.mkdirs()

        val threeShots = listOf(
            "/Users/me/code/weather/shots/home-dark.png",
            "/Users/me/code/weather/shots/settings-light.png",
            "/Users/me/code/weather/shots/usage-chart.png",
        )
        val mixed = listOf(
            "/Users/me/code/weather/q4/usage-chart.png",
            "/Users/me/code/weather/q4/q4-report.pdf",
            "/Users/me/code/weather/q4/stations.csv",
        )
        val fourFiles = listOf(
            "/Users/me/code/weather/q4/q4-report.pdf",
            "/Users/me/code/weather/q4/summary.docx",
            "/Users/me/code/weather/q4/stations.csv",
            "/Users/me/code/weather/q4/attachments.zip",
        )
        val eightShots = (1..8).map { "/Users/me/code/weather/shots/screen-$it.png" }
        val brokenPair = listOf(
            "/Users/me/code/weather/shots/home-dark.png",
            "/Users/me/code/weather/shots/broken.png",
        )
        val allPaths = (threeShots + mixed + fourFiles + eightShots + brokenPair).distinct()
        val presence = presenceFor(allPaths)
        val opened = mutableListOf<String>()
        val paletteAccents = listOf(0xFF7C5CFF.toInt(), 0xFFFF8A3D.toInt(), 0xFF2E9E6B.toInt(), 0xFF2D7FF9.toInt())
        val actions = actionsWith(presence, opened) { path ->
            "mac\n$path" to { _: Int ->
                when {
                    path.endsWith("broken.png") -> byteArrayOf(0x01, 0x02)
                    ReplyFileSplit.isPicture(path) -> screenPng(
                        accent = paletteAccents[kotlin.math.abs(path.hashCode()) % paletteAccents.size],
                        dark = path.contains("dark") || kotlin.math.abs(path.hashCode()) % 2 == 1,
                    )
                    else -> docPng()
                }
            }
        }

        val replyThree = "三张截图都更新好了：首页深色、设置页浅色和用量图。\n\n```\n${threeShots.joinToString("\n")}\n```"
        val replyMixed = "季度报告和数据都生成好了，用量图也截了一张：\n\n```\n${mixed.joinToString("\n")}\n```"
        val replyFour = "四个文件都放在 q4 下了：报告、摘要、原始数据和打包的附件。\n\n```\n${fourFiles.joinToString("\n")}\n```"
        val replyEight = "八张截图都放在 shots 下了：\n\n```\n${eightShots.joinToString("\n")}\n```"
        val replyBroken = "两张图，其中第二张预览画不出来：\n\n```\n${brokenPair.joinToString("\n")}\n```"

        var dark by mutableStateOf(false)
        var scene by mutableStateOf(0)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column(
                        Modifier
                            .testTag("shot")
                            .width(360.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(Tokens.Space.page),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                    ) {
                        if (scene == 0) {
                            MessageContent(Item("s1", role = "assistant", kind = "text", text = replyThree), user = false)
                            MessageContent(Item("s2", role = "assistant", kind = "text", text = replyMixed), user = false)
                            MessageContent(Item("s3", role = "assistant", kind = "text", text = replyFour), user = false)
                        } else {
                            MessageContent(Item("s4", role = "assistant", kind = "text", text = replyEight), user = false)
                            MessageContent(Item("s5", role = "assistant", kind = "text", text = replyBroken), user = false)
                        }
                    }
                }
            }
        }

        fun save(name: String) {
            rule.waitForIdle()
            Thread.sleep(180)
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }

        // Scene 0: folded state (light + dark), then expand folds (light + dark).
        for (isDark in listOf(false, true)) {
            dark = isDark
            save("reply-files-folded-${if (isDark) "dark" else "light"}")
        }
        val folds = rule.onAllNodesWithTag("reply-files-fold")
        folds[0].performClick()
        folds[1].performClick()
        rule.waitForIdle()
        for (isDark in listOf(false, true)) {
            dark = isDark
            save("reply-files-expanded-${if (isDark) "dark" else "light"}")
        }

        // Scene 1: 8 wrapping thumbnails + failed thumbnail graceful degradation to chip (light + dark).
        scene = 1
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("broken.png").fetchSemanticsNodes().isNotEmpty()
        }
        for (isDark in listOf(false, true)) {
            dark = isDark
            save("reply-files-eight-and-fallback-${if (isDark) "dark" else "light"}")
        }
    }
}
