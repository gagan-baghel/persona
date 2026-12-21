package persona.feature.files

import android.content.Context
import android.graphics.Bitmap
import android.provider.MediaStore
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFileOperation
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.contracts.api.SessionMovedFile
import persona.core.contracts.api.SessionZippedFile
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.ChatRoute
import java.io.File
import java.io.OutputStream
import java.util.concurrent.atomic.AtomicBoolean

internal class CopyAndZipMachine(val root: String = "/Users/me/project") : SessionFiles {
    data class CopyCall(
        val paths: List<String>,
        val dir: String,
        val conflict: SessionMoveConflictPolicy?,
        val opId: String?,
    )

    data class ZipCall(
        val paths: List<String>,
        val name: String?,
        val dir: String?,
        val opId: String?,
    )

    var canEdit = true
    var canCopy = true
    var canZip = true
    var canMkdir = true
    var canWrite = true
    val copyCalls = mutableListOf<CopyCall>()
    val zipCalls = mutableListOf<ZipCall>()
    var copyConflictName: String? = null
    var holdZip: CompletableDeferred<Unit>? = null
    val zipCancelled = AtomicBoolean(false)
    var zipProgress: SessionFileOperation? = null
    val extraEntries = mutableListOf<SessionFileEntry>()

    override fun editsFiles(machineId: String) = canEdit
    override fun copiesFiles(machineId: String) = canCopy
    override fun zipsFiles(machineId: String) = canZip
    override fun createsFolders(machineId: String) = canMkdir
    override fun writesTextFiles(machineId: String) = canWrite

    override suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory {
        val entries = when (path) {
            root -> listOf(
                SessionFileEntry("Sources", dir = true),
                SessionFileEntry("Docs", dir = true),
                SessionFileEntry("README.md", size = 2048),
                SessionFileEntry("notes.txt", size = 512),
            ) + extraEntries
            else -> emptyList()
        }
        return SessionDirectory(path, entries)
    }

    override suspend fun file(machineId: String, cwd: String, path: String) =
        SessionFileContent(path, FilesPaths.name(path), text = "hello")

    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff(path, "")
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")

    override suspend fun copy(
        machineId: String,
        cwd: String,
        paths: List<String>,
        directory: String,
        conflict: SessionMoveConflictPolicy?,
        operationId: String?,
    ): List<SessionMovedFile> {
        copyCalls += CopyCall(paths, directory, conflict, operationId)
        val collide = copyConflictName
        if (collide != null && conflict == null && paths.any { FilesPaths.name(it) == collide }) {
            throw SessionFileExistsException(collide)
        }
        return paths.map { p ->
            val base = FilesPaths.name(p)
            val finalName = if (conflict == SessionMoveConflictPolicy.KeepBoth) {
                val dot = base.lastIndexOf('.')
                if (dot > 0) "${base.substring(0, dot)} 2${base.substring(dot)}" else "$base 2"
            } else base
            SessionMovedFile(p, joinRemotePath(directory, finalName))
        }
    }

    override suspend fun zip(
        machineId: String,
        cwd: String,
        paths: List<String>,
        name: String?,
        directory: String?,
        operationId: String?,
    ): SessionZippedFile {
        zipCalls += ZipCall(paths, name, directory, operationId)
        holdZip?.let { gate ->
            try {
                gate.await()
            } catch (cancelled: CancellationException) {
                zipCancelled.set(true)
                throw cancelled
            }
        }
        val finalName = FilesPaths.ensureZipExtension(name ?: "Archive.zip")
        if (directory != null) {
            extraEntries += SessionFileEntry(finalName, size = 1024)
        }
        return SessionZippedFile(
            path = joinRemotePath(directory ?: "/tmp/persona-zips/z-1", finalName),
            name = finalName,
            size = 1024L,
            files = paths.size,
        )
    }

    override suspend fun fileOperation(machineId: String, operationId: String): SessionFileOperation =
        zipProgress?.copy(id = operationId) ?: SessionFileOperation(
            id = operationId,
            kind = "zip",
            state = "running",
            filesDone = 2,
            filesTotal = 5,
            bytesDone = 1024L,
            bytesTotal = 4096L,
        )

    override suspend fun download(
        machineId: String,
        cwd: String,
        path: String,
        into: OutputStream,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        val bytes = "PK\u0005\u0006".toByteArray()
        into.write(bytes)
        into.flush()
        onProgress(bytes.size.toLong(), bytes.size.toLong())
        return bytes.size.toLong()
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "w360dp-h780dp-xhdpi")
class FileCopyAndZipUiTest {
    @get:Rule val rule = createComposeRule()
    @get:Rule val temp = TemporaryFolder()

    private fun exportShot(fileName: String, captureDialog: Boolean = false) {
        val dirPath = System.getenv("B2_18_SHOTS_DIR")?.takeIf { it.isNotBlank() } ?: return
        val outDir = File(dirPath).apply { mkdirs() }
        val node = if (captureDialog) rule.onNode(isDialog()) else rule.onRoot()
        val bitmap = node.captureToImage().asAndroidBitmap()
        File(outDir, fileName).outputStream().use { out ->
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    @Test fun directoryOverflowMenuAndDuplicateAndCompressSheetWorkAt360dp() {
        val machine = CopyAndZipMachine()
        val toasts = Toasts()
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            home = "/Users/me",
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Open Sources folder overflow menu: has Download as ZIP, Duplicate, Copy to…, Compress
        rule.onNodeWithContentDescription("Actions for Sources").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Download as ZIP").assertExists()
        rule.onNodeWithText("Duplicate").assertExists()
        rule.onNodeWithText("Copy to…").assertExists()
        rule.onNodeWithText("Compress").assertExists()
        exportShot("04_dir_overflow_menu_light_360dp.png", captureDialog = true)

        // Tap Duplicate -> copies into current dir with KeepBoth
        rule.onAllNodes(hasText("Duplicate") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) { machine.copyCalls.isNotEmpty() }
        assertEquals(listOf("${machine.root}/Sources"), machine.copyCalls.single().paths)
        assertEquals(machine.root, machine.copyCalls.single().dir)
        assertEquals(SessionMoveConflictPolicy.KeepBoth, machine.copyCalls.single().conflict)

        // Open Compress sheet from Sources menu, validate invalid name, then submit custom archive name
        rule.onNodeWithContentDescription("Actions for Sources").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("Compress") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-compress-sheet").assertExists()
        exportShot("05_compress_sheet_light_360dp.png", captureDialog = true)

        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-compress-field"))).performTextReplacement("bad/name.zip")
        rule.onNodeWithTag("files-compress-submit").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("A name can’t contain “/”").assertExists()

        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-compress-field"))).performTextReplacement("release-bundle")
        rule.onNodeWithTag("files-compress-submit").performClick()
        rule.waitUntil(5_000) { machine.zipCalls.isNotEmpty() }
        assertEquals("release-bundle.zip", machine.zipCalls.single().name)
        assertEquals(machine.root, machine.zipCalls.single().dir)
    }

    @Test fun multiSelectBarCopyConflictAndScreenshotsRenderCleanlyAt360dp() {
        val machine = CopyAndZipMachine()
        machine.copyConflictName = "README.md"
        val toasts = Toasts()
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = dark, style = AppStyle.Glass, reduceMotion = true) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            home = "/Users/me",
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Enter multi-select via Sources overflow menu -> Select
        rule.onNodeWithContentDescription("Actions for Sources").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("Select") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()

        // Also select README.md
        rule.onNodeWithText("README.md").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("files-selection-header").assertExists()
        rule.onNodeWithText("2 selected").assertExists()
        rule.onNodeWithTag("files-selection-bar").assertExists()
        rule.onNodeWithTag("files-select-download").assertIsEnabled()
        rule.onNodeWithTag("files-select-copy").assertIsEnabled()
        rule.onNodeWithTag("files-select-move").assertIsEnabled()
        rule.onNodeWithTag("files-select-compress").assertIsEnabled()
        rule.onNodeWithTag("files-select-trash").assertIsEnabled()
        exportShot("01_multiselect_bar_light_360dp.png")

        dark = true
        rule.waitForIdle()
        exportShot("02_multiselect_bar_dark_360dp.png")

        // Tap Copy -> pick Docs folder -> Copy Here -> hits 409 exists on README.md -> CopyConflictDialog!
        rule.onNodeWithTag("files-select-copy").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-move-destination").assertExists()
        rule.onNode(hasText("Docs") and hasAnyAncestor(hasTestTag("files-move-destination"))).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Copy Here").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-copy-conflict-dialog").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-copy-conflict-keep").assertExists()
        rule.onNodeWithTag("files-copy-conflict-replace").assertExists()
        rule.onNodeWithTag("files-copy-conflict-skip").assertExists()
        rule.onNodeWithTag("files-copy-conflict-cancel").assertExists()
        exportShot("06_copy_conflict_dialog_dark_360dp.png", captureDialog = true)

        // Tap Skip -> drops README.md and copies only Sources!
        rule.onNodeWithTag("files-copy-conflict-skip").performClick()
        rule.waitUntil(5_000) { machine.copyCalls.size >= 2 }
        assertEquals(listOf("${machine.root}/Sources"), machine.copyCalls.last().paths)
        assertEquals("${machine.root}/Docs", machine.copyCalls.last().dir)
    }

    @Test fun readOnlyFolderOutsideHomeAllowsZipDownloadButHidesWriteActions() {
        val machine = CopyAndZipMachine(root = "/etc/configs")
        val toasts = Toasts()
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = "/Users/me",
                    )
                }
            }
        }
        rule.waitForIdle()

        // New (+) button must not appear in read-only directory
        rule.onNodeWithTag("files-new-action").assertDoesNotExist()

        // Directory overflow menu allows Download as ZIP, hides Duplicate / Copy to… / Compress / Rename / Move… / Move to Trash
        rule.onNodeWithContentDescription("Actions for Sources").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Download as ZIP").assertExists()
        rule.onNodeWithText("Duplicate").assertDoesNotExist()
        rule.onNodeWithText("Copy to…").assertDoesNotExist()
        rule.onNodeWithText("Compress").assertDoesNotExist()
        rule.onNodeWithText("Rename").assertDoesNotExist()
        rule.onNodeWithText("Move…").assertDoesNotExist()
        rule.onNodeWithText("Move to Trash").assertDoesNotExist()

        // Select mode in read-only folder exposes ONLY ZIP Download and no write actions!
        rule.onAllNodes(hasText("Select") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-select-download").assertIsEnabled()
        rule.onNodeWithTag("files-select-copy").assertDoesNotExist()
        rule.onNodeWithTag("files-select-move").assertDoesNotExist()
        rule.onNodeWithTag("files-select-compress").assertDoesNotExist()
        rule.onNodeWithTag("files-select-trash").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun chinese360dpMultiSelectAndZipDownloadCancellationRenderCleanly() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val mediaProvider = registerDownloadProvider(context, MediaStore.AUTHORITY, temp.newFolder("media-zh"))
        val machine = CopyAndZipMachine()
        machine.holdZip = CompletableDeferred()
        machine.zipProgress = SessionFileOperation(
            id = "op-zh",
            kind = "zip",
            state = "running",
            filesDone = 3,
            filesTotal = 8,
            bytesDone = 2_097_152L,
            bytesTotal = 6_291_456L,
        )
        val toasts = Toasts()
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            home = "/Users/me",
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Enter multi-select in Chinese 360dp
        rule.onNodeWithContentDescription("Sources 的操作").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("多选") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("README.md").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("已选 2 项").assertExists()
        exportShot("03_multiselect_bar_zh_360dp.png")

        // Tap ZIP download -> shows Zipping progress bar with Cancel button in Chinese 360dp!
        rule.onNodeWithTag("files-select-download").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithText("正在打包 3 / 8", substring = true).fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-download-progress").assertExists()
        rule.onNodeWithTag("files-download-cancel").assertExists()
        exportShot("07_zip_download_progress_zh_360dp.png")

        // Tap Cancel -> aborts server zip POST and creates ZERO MediaStore rows
        rule.onNodeWithTag("files-download-cancel").performClick()
        rule.waitUntil(5_000) { machine.zipCancelled.get() }
        rule.waitForIdle()
        rule.onNodeWithTag("files-download-progress").assertDoesNotExist()
        assertTrue(mediaProvider.inserts.isEmpty())
        assertFalse(machine.zipCalls.isEmpty())
    }
}
