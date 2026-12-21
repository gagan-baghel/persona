package persona.feature.files

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.net.Uri
import android.provider.MediaStore
import androidx.activity.compose.LocalActivityResultRegistryOwner
import androidx.activity.result.ActivityResultRegistry
import androidx.activity.result.ActivityResultRegistryOwner
import androidx.activity.result.contract.ActivityResultContract
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.test.assertHeightIsAtLeast
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertWidthIsAtLeast
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.core.app.ActivityOptionsCompat
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowContentResolver
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitShow
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRevision
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction.FilePreviewShare
import persona.core.navigation.ChatRoute
import java.io.File
import java.io.OutputStream
import java.nio.charset.StandardCharsets
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

private class DownloadToasts : AppFeedback {
    val shown = mutableListOf<Triple<String, FeedbackStyle?, FeedbackAction?>>()
    override fun failure(error: Throwable, operation: Boolean) = true
    override fun notice(message: String) = true.also { shown += Triple(message, FeedbackStyle.Info, null) }
    override fun notice(message: String, style: FeedbackStyle) = true.also { shown += Triple(message, style, null) }
    override fun notice(message: String, action: FeedbackAction) = true.also { shown += Triple(message, null, action) }
    override fun notice(message: String, action: FeedbackAction, style: FeedbackStyle) =
        true.also { shown += Triple(message, style, action) }
}

private class FakeSafRegistryOwner(
    private val context: Context,
    var chosenUri: Uri? = null,
) : ActivityResultRegistryOwner {
    val launchedIntents = mutableListOf<Intent>()

    override val activityResultRegistry: ActivityResultRegistry = object : ActivityResultRegistry() {
        override fun <I, O> onLaunch(
            requestCode: Int,
            contract: ActivityResultContract<I, O>,
            input: I,
            options: ActivityOptionsCompat?,
        ) {
            val intent = contract.createIntent(context, input)
            launchedIntents += intent
            val resultCode = if (chosenUri != null) Activity.RESULT_OK else Activity.RESULT_CANCELED
            val resultData = chosenUri?.let { Intent().setData(it) }
            val _ = dispatchResult(requestCode, resultCode, resultData)
        }
    }
}

private class DownloadableMachine : SessionFiles {
    val root = "/Users/me/project"
    val downloadsRequested = mutableListOf<String>()
    var holdFirstChunkLatch: CountDownLatch? = null
    var releaseStream: CompletableDeferred<Unit>? = null

    private val payloads = mapOf(
        "$root/spec.pdf" to "%PDF-1.7-full-spec".repeat(9_000).toByteArray(StandardCharsets.UTF_8),
        "$root/slides.pptx" to "PK\u0003\u0004pptx-binary".repeat(8_000).toByteArray(StandardCharsets.UTF_8),
        "$root/App.kt" to ("fun main() = println(\"hello\")\n".repeat(4_000)).toByteArray(StandardCharsets.UTF_8),
        "$root/photo.png" to ByteArray(120_000) { (it % 251).toByte() },
        "$root/clip.mp4" to ByteArray(160_000) { (it % 197).toByte() },
        "$root/firmware.bin" to ByteArray(140_000) { (it % 173).toByte() },
    )

    fun bytesFor(path: String): ByteArray = payloads.getValue(path)

    override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(
        root,
        listOf(
            SessionFileEntry("docs", dir = true),
            SessionFileEntry("spec.pdf", size = bytesFor("$root/spec.pdf").size.toLong()),
            SessionFileEntry("slides.pptx", size = bytesFor("$root/slides.pptx").size.toLong()),
            SessionFileEntry("App.kt", size = bytesFor("$root/App.kt").size.toLong()),
            SessionFileEntry("photo.png", size = bytesFor("$root/photo.png").size.toLong()),
            SessionFileEntry("clip.mp4", size = bytesFor("$root/clip.mp4").size.toLong()),
            SessionFileEntry("firmware.bin", size = bytesFor("$root/firmware.bin").size.toLong()),
        ),
    )

    override suspend fun file(machineId: String, cwd: String, path: String): SessionFileContent = filePreview(machineId, cwd, path)

    override suspend fun filePreview(machineId: String, cwd: String, path: String): SessionFileContent {
        val name = FilesPaths.name(path)
        val size = payloads[path]?.size?.toLong() ?: 0L
        return when {
            name.endsWith(".pdf") -> SessionFileContent(path, name, size = size, mime = "application/pdf", stream = true)
            name.endsWith(".pptx") -> SessionFileContent(
                path,
                name,
                size = size,
                mime = "application/vnd.openxmlformats-officedocument.presentationml.presentation",
                stream = true,
            )
            name.endsWith(".kt") -> SessionFileContent(
                path,
                name,
                size = size,
                mime = "text/plain",
                text = "fun main() = println(\"preview\")\n",
                truncated = true,
            )
            name.endsWith(".png") -> SessionFileContent(path, name, size = size, mime = "image/png", stream = true)
            name.endsWith(".mp4") -> SessionFileContent(path, name, size = size, mime = "video/mp4", stream = true)
            else -> SessionFileContent(path, name, size = size, mime = "application/octet-stream", stream = true)
        }
    }

    override suspend fun download(
        machineId: String,
        cwd: String,
        path: String,
        into: OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        downloadsRequested += path
        val data = bytesFor(path)
        val total = data.size.toLong()
        val firstChunk = minOf(64 * 1024, data.size)
        onProgress(0L, total)
        into.write(data, 0, firstChunk)
        onProgress(firstChunk.toLong(), total)
        holdFirstChunkLatch?.countDown()
        releaseStream?.await()
        if (firstChunk < data.size) {
            into.write(data, firstChunk, data.size - firstChunk)
            onProgress(total, total)
        }
        into.flush()
        return total
    }

    override suspend fun download(machineId: String, cwd: String, path: String, into: File): Long {
        into.parentFile?.mkdirs()
        return into.outputStream().use { out -> download(machineId, cwd, path, out) { _, _ -> } }
    }

    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff(path, "")
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
}

@RunWith(AndroidJUnit4::class)
class FileDownloadUiTest {
    @get:Rule
    val rule = createComposeRule()

    private lateinit var context: Context
    private lateinit var tempDir: File
    private lateinit var mediaProvider: RecordingDownloadProvider
    private lateinit var safProvider: RecordingDownloadProvider
    private lateinit var toasts: DownloadToasts
    private lateinit var machine: DownloadableMachine
    private lateinit var safRegistry: FakeSafRegistryOwner

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        tempDir = kotlin.io.path.createTempDirectory("file-download-ui").toFile()
        val _ = context.cacheDir.deleteRecursively()
        val _ = context.cacheDir.mkdirs()
        mediaProvider = registerDownloadProvider(context, MediaStore.AUTHORITY, File(tempDir, "mediastore"))
        safProvider = registerDownloadProvider(context, "com.example.saf", File(tempDir, "saf"))
        registerFilesShareProvider(context)
        toasts = DownloadToasts()
        machine = DownloadableMachine()
        safRegistry = FakeSafRegistryOwner(context)
    }

    @After
    fun tearDown() {
        val _ = tempDir.deleteRecursively()
        val _ = context.cacheDir.deleteRecursively()
    }

    @Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
    @Test
    fun previewTopBarDownloadCoversAllFileTypesShows48dpTargetSavesToDownloadsOrPhotosAndOpensUri() {
        var currentPath by mutableStateOf<String?>("${machine.root}/firmware.bin")
        rule.setContent {
            CompositionLocalProvider(
                LocalAppFeedback provides toasts,
                LocalActivityResultRegistryOwner provides safRegistry,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    Box(Modifier.size(400.dp, 800.dp)) {
                        key(currentPath) {
                            SessionFilesScreen(
                                ChatRoute("mac", "s1"),
                                machine.root,
                                machine,
                                onBackToChat = {},
                                onInsertPath = {},
                                initialPath = currentPath,
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()

        // Binary empty state: both top-right icon button (48dp touch target) and center empty-state Download button exist.
        rule.onNodeWithTag("files-preview-download")
            .assertIsEnabled()
            .assertWidthIsAtLeast(48.dp)
            .assertHeightIsAtLeast(48.dp)
        rule.onNodeWithTag("files-empty-download").assertIsEnabled().performClick()
        rule.waitUntil(5_000) { toasts.shown.isNotEmpty() }
        val (binMsg, binStyle, openBin) = toasts.shown.last()
        assertEquals("已保存到下载", binMsg)
        assertEquals(FeedbackStyle.Success, binStyle)
        assertNotNull(openBin)
        assertEquals("打开", openBin!!.label)
        assertArrayEquals(machine.bytesFor("${machine.root}/firmware.bin"), mediaProvider.bytesOf(mediaProvider.inserts.last().first))

        // Tapping "打开" fires ACTION_VIEW with FLAG_GRANT_READ_URI_PERMISSION on the saved content:// URI.
        rule.runOnIdle { openBin.run() }
        val viewIntent = shadowOf(ApplicationProvider.getApplicationContext<android.app.Application>()).nextStartedActivity
        assertEquals(Intent.ACTION_VIEW, viewIntent.action)
        assertEquals(mediaProvider.inserts.last().first, viewIntent.data)
        assertTrue((viewIntent.flags and Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0)

        // Verify top-right download button works across code (truncated text -> full download), Office (.pptx -> original), PDF, image, video.
        for ((fileName, expectedToast) in listOf(
            "App.kt" to "已保存到下载",
            "slides.pptx" to "已保存到下载",
            "spec.pdf" to "已保存到下载",
            "photo.png" to "已保存到相册",
            "clip.mp4" to "已保存到相册",
        )) {
            toasts.shown.clear()
            currentPath = "${machine.root}/$fileName"
            rule.waitUntil(5_000) {
                runCatching { rule.onNodeWithTag("files-preview-download").assertIsEnabled(); true }.getOrDefault(false)
            }
            val insertsBefore = mediaProvider.inserts.size
            rule.onNodeWithTag("files-preview-download").performClick()
            rule.waitUntil(5_000) { toasts.shown.isNotEmpty() }
            assertEquals(fileName, expectedToast, toasts.shown.last().first)
            assertTrue(fileName, mediaProvider.inserts.size > insertsBefore)
            assertArrayEquals(fileName, machine.bytesFor("${machine.root}/$fileName"), mediaProvider.bytesOf(mediaProvider.inserts.last().first))
        }
    }

    @Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
    @Test
    fun progressBarShowsDownloadedAndTotalBytesAndCancelCleansUpPendingMediaStoreEntry() {
        val firstChunkSent = CountDownLatch(1)
        val gate = CompletableDeferred<Unit>()
        machine.holdFirstChunkLatch = firstChunkSent
        machine.releaseStream = gate

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    Box(Modifier.size(400.dp, 800.dp)) {
                        SessionFilesScreen(
                            ChatRoute("mac", "s1"),
                            machine.root,
                            machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            initialPath = "${machine.root}/firmware.bin",
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("files-preview-download").performClick()
        assertTrue(firstChunkSent.await(5, TimeUnit.SECONDS))
        rule.waitForIdle()

        // Bottom progress bar shows filename, byte progress ("已下载 64 KB / 137 KB"), and Cancel button; top download button is disabled while busy.
        rule.onNodeWithTag("files-download-progress").assertExists()
        rule.onNodeWithText("已下载", substring = true).assertExists()
        rule.onNodeWithTag("files-preview-download").assertIsNotEnabled()

        val pendingUri = mediaProvider.inserts.single().first
        assertEquals(1, mediaProvider.inserts.single().second.values.getAsInteger(MediaStore.MediaColumns.IS_PENDING))
        assertTrue(mediaProvider.deletedUris.isEmpty())

        // Clicking Cancel stops the transfer, dismisses the bar, and deletes the IS_PENDING row from MediaStore!
        rule.onNodeWithTag("files-download-cancel").performClick()
        gate.complete(Unit)
        rule.waitUntil(5_000) { pendingUri in mediaProvider.deletedUris }
        rule.waitForIdle()
        rule.onNodeWithTag("files-download-progress").assertDoesNotExist()
        assertTrue(mediaProvider.updates.isEmpty())
        assertTrue(toasts.shown.isEmpty())
    }

    @Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
    @Test
    fun hidingPreviewShareAlsoRemovesTheLongPressShortcutAndKeepsSaveActions() {
        val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), FilePreviewShare.surface.region.id,
            entries = listOf(UIPlacementEntry(FilePreviewShare.id, UIPlacementBinding(hosts = listOf("android")), Hidden))))
        val placements = MutableStateFlow(UIPlacementEditorState(UIPlacementSnapshot(
            UIPlacementLayout(revision = UIPlacementRevision("accepted"), baseline = baseline),
            UIPlacementRecommendation("current", baseline),
        ), UIPlacementAccess.Ready))
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides placements, LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    SessionFilesScreen(ChatRoute("mac", "s1"), machine.root, machine, onBackToChat = {}, onInsertPath = {},
                        initialPath = "${machine.root}/slides.pptx")
                }
            }
        }
        rule.onNodeWithTag("files-preview-download").performTouchInput { longClick() }
        rule.onNodeWithText("保存到下载").assertExists()
        rule.onNodeWithText("另存为…").assertExists()
        rule.onNodeWithText("分享").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
    @Test
    fun longPressDownloadAndMoreMenuAndFileListRowMenuSupportDownloadSaveAsAndNoViewerNotice() {
        var inBrowser by mutableStateOf(false)
        val noViewerWrapper = object : ContextWrapper(context) {
            override fun startActivity(intent: Intent?) {
                if (intent?.action == Intent.ACTION_VIEW) throw ActivityNotFoundException("no viewer")
                super.startActivity(intent)
            }
        }
        rule.setContent {
            CompositionLocalProvider(
                LocalContext provides noViewerWrapper,
                LocalAppFeedback provides toasts,
                LocalActivityResultRegistryOwner provides safRegistry,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    Box(Modifier.size(400.dp, 800.dp)) {
                        key(inBrowser) {
                            SessionFilesScreen(
                                ChatRoute("mac", "s1"),
                                machine.root,
                                machine,
                                onBackToChat = {},
                                onInsertPath = {},
                                initialPath = if (inBrowser) null else "${machine.root}/slides.pptx",
                            )
                        }
                    }
                }
            }
        }
        rule.waitForIdle()

        // 1. Long-pressing top-bar download icon opens menu with "保存到下载", "另存为…", "分享"; picking "另存为…" writes via SAF.
        val safDoc1 = Uri.parse("content://com.example.saf/doc/slides-copy")
        safRegistry.chosenUri = safDoc1
        rule.onNodeWithTag("files-preview-download").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText("保存到下载").assertExists()
        rule.onNodeWithText("分享").assertExists()
        rule.onNodeWithText("另存为…").performClick()
        rule.waitUntil(5_000) { toasts.shown.isNotEmpty() }
        assertEquals(Intent.ACTION_CREATE_DOCUMENT, safRegistry.launchedIntents.last().action)
        assertEquals("slides.pptx", safRegistry.launchedIntents.last().getStringExtra(Intent.EXTRA_TITLE))
        assertEquals(
            "application/vnd.openxmlformats-officedocument.presentationml.presentation",
            safRegistry.launchedIntents.last().type,
        )
        assertEquals("已保存「slides.pptx」", toasts.shown.last().first)
        assertArrayEquals(machine.bytesFor("${machine.root}/slides.pptx"), safProvider.bytesOf(safDoc1))

        // Tapping "打开" when no app handles the MIME type shows the polite notice instead of crashing.
        val openAction = toasts.shown.last().third!!
        rule.runOnIdle { openAction.run() }
        assertEquals("手机上没有可打开此文件的应用", toasts.shown.last().first)

        // 2. Preview ⋯ options sheet also offers "另存为…".
        toasts.shown.clear()
        val safDoc2 = Uri.parse("content://com.example.saf/doc/slides-from-sheet")
        safRegistry.chosenUri = safDoc2
        rule.onNodeWithContentDescription("预览选项").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("另存为…") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) { toasts.shown.isNotEmpty() }
        assertArrayEquals(machine.bytesFor("${machine.root}/slides.pptx"), safProvider.bytesOf(safDoc2))

        // 3. FilesScreen browser row menu: folders do NOT show "下载", while files offer "下载" and "另存为…".
        toasts.shown.clear()
        inBrowser = true
        rule.waitForIdle()
        rule.onNodeWithContentDescription("docs 的操作").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("下载").assertDoesNotExist()
        // Dismiss folder sheet by opening a file's row menu after closing or verify on a fresh file row.
        inBrowser = false
        rule.waitForIdle()
        inBrowser = true
        rule.waitForIdle()

        rule.onNodeWithContentDescription("App.kt 的操作").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("下载") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) { toasts.shown.isNotEmpty() }
        assertEquals("已保存到下载", toasts.shown.last().first)
        assertArrayEquals(machine.bytesFor("${machine.root}/App.kt"), mediaProvider.bytesOf(mediaProvider.inserts.last().first))
    }
}
