package persona.feature.files

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionMoveConflictPolicy
import persona.core.contracts.api.SessionUploadedFile
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.ChatRoute
import java.io.ByteArrayInputStream
import java.io.File
import java.io.InputStream

internal class UploadUiMachine(
    val home: String = "/Users/me",
    val root: String = "/Users/me/project",
    var supportsUpload: Boolean = true,
) : SessionFiles {
    val entries = mutableListOf(
        SessionFileEntry("docs", dir = true, mtime = "2026-12-10T09:00:00Z"),
        SessionFileEntry("quarterly-report.pdf", size = 2_450_000, mtime = "2026-12-12T10:00:00Z"),
        SessionFileEntry("README.md", size = 1_536, mtime = "2026-12-12T12:00:00Z"),
    )
    val uploadedCalls = mutableListOf<Pair<String, SessionMoveConflictPolicy?>>()
    var uploadHandler: (suspend (
        directory: String,
        name: String,
        contentLength: Long,
        conflict: SessionMoveConflictPolicy?,
        onProgress: (Long, Long) -> Unit,
    ) -> SessionUploadedFile)? = null

    override fun uploadsFiles(machineId: String): Boolean = supportsUpload
    override fun createsFolders(machineId: String): Boolean = true
    override fun writesTextFiles(machineId: String): Boolean = true
    override fun editsFiles(machineId: String): Boolean = true

    override suspend fun upload(
        machineId: String,
        cwd: String,
        directory: String,
        name: String,
        contentLength: Long,
        openInput: () -> InputStream,
        conflict: SessionMoveConflictPolicy?,
        onProgress: (uploaded: Long, total: Long) -> Unit,
    ): SessionUploadedFile {
        uploadedCalls += name to conflict
        uploadHandler?.let { return it(directory, name, contentLength, conflict, onProgress) }
        val _ = openInput().use { it.readBytes() }
        onProgress(contentLength, contentLength)
        if (entries.none { it.name == name }) {
            entries += SessionFileEntry(name, size = contentLength, mtime = "2026-12-14T09:30:00Z")
        }
        return SessionUploadedFile(path = "$directory/$name", name = name, size = contentLength)
    }

    override suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory {
        val list = if (path == "/etc") listOf(SessionFileEntry("hosts", size = 512)) else entries.toList()
        return SessionDirectory(path, list)
    }

    override suspend fun file(machineId: String, cwd: String, path: String) =
        SessionFileContent(path, FilesPaths.name(path), size = 128, text = "sample")

    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "w360dp-h780dp-xhdpi")
class FileUploadUiTest {
    @get:Rule val rule = createComposeRule()

    private fun exportShot(fileName: String, captureTopDialog: Boolean = false) {
        val dirPath = System.getenv("FILES_UPLOAD_SHOTS_DIR")?.takeIf { it.isNotBlank() } ?: return
        val outDir = File(dirPath).apply { mkdirs() }
        val node = if (captureTopDialog) rule.onAllNodes(isDialog()).onLast() else rule.onRoot()
        val bitmap = node.captureToImage().asAndroidBitmap()
        File(outDir, fileName).outputStream().use { out ->
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    private fun fakeSource(name: String, size: Long): LocalUploadSource = LocalUploadSource(
        name = name,
        size = size,
        openInput = { ByteArrayInputStream(ByteArray(32)) },
    )

    @Test fun createMenuProgressBarAndConflictDialogRenderAndWorkInLightEnglishAt360dp() {
        val machine = UploadUiMachine()
        val progressGate = CompletableDeferred<Unit>()
        machine.uploadHandler = { directory, name, contentLength, conflict, onProgress ->
            if (name == "quarterly-report.pdf" && conflict == null) {
                throw SessionFileExistsException(name = name)
            }
            if (name == "quarterly-report.pdf" && conflict == SessionMoveConflictPolicy.Replace) {
                onProgress((contentLength * 0.45).toLong(), contentLength)
                progressGate.await()
            }
            onProgress(contentLength, contentLength)
            if (machine.entries.none { it.name == name }) {
                machine.entries += SessionFileEntry(name, size = contentLength, mtime = "2026-12-14T09:30:00Z")
            }
            SessionUploadedFile(path = "$directory/$name", name = name, size = contentLength)
        }
        val toasts = Toasts()
        val batch = listOf(
            fakeSource("quarterly-report.pdf", 2_600_000L),
            fakeSource("slides-deck.pptx", 1_800_000L),
            fakeSource("notes.md", 4_096L),
        )

        rule.setContent {
            CompositionLocalProvider(
                LocalAppFeedback provides toasts,
                LocalUploadFilePicker provides { onPicked -> onPicked(batch) },
            ) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            home = machine.home,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // 1. Open + menu and verify Upload files entry
        rule.onNodeWithTag("files-new-action").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("New folder").assertExists()
        rule.onNodeWithText("New text file").assertExists()
        rule.onNodeWithText("Upload files").assertExists()
        exportShot("01_upload_menu_light_en_360dp.png")

        // 2. Tap Upload files -> hits 409 exists on quarterly-report.pdf -> Conflict dialog with Apply to 2 remaining items
        rule.onAllNodes(hasText("Upload files") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-conflict-dialog").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-upload-apply-remaining").assertIsOff()
        rule.onNodeWithText("Apply to 2 remaining items").assertExists()
        rule.onNodeWithTag("files-upload-apply-remaining").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-upload-apply-remaining").assertIsOn()
        exportShot("05_upload_conflict_dialog_light_en_360dp.png", captureTopDialog = true)

        // 3. Choose Replace -> resumes streaming upload and shows bottom progress bar with batch 1/3 and Cancel
        rule.onNodeWithTag("files-upload-conflict-replace").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-progress").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-upload-cancel").assertExists()
        exportShot("03_upload_progress_bar_light_en_360dp.png")

        // 4. Complete upload -> refreshes listing with new files and clears bottom bar
        progressGate.complete(Unit)
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-progress").fetchSemanticsNode() }.isFailure &&
                runCatching { rule.onNodeWithText("slides-deck.pptx").fetchSemanticsNode() }.isSuccess
        }
        assertEquals(
            listOf(
                "quarterly-report.pdf" to null,
                "quarterly-report.pdf" to SessionMoveConflictPolicy.Replace,
                "slides-deck.pptx" to SessionMoveConflictPolicy.Replace,
                "notes.md" to SessionMoveConflictPolicy.Replace,
            ),
            machine.uploadedCalls,
        )
        assertTrue(toasts.shown.any { it.first.contains("Uploaded 3 files") })
    }

    @Test fun folderMenuAndCancelUploadWorkInDarkEnglishAt360dp() {
        val machine = UploadUiMachine()
        val holdGate = CompletableDeferred<Unit>()
        machine.uploadHandler = { directory, name, contentLength, _, onProgress ->
            onProgress((contentLength * 0.6).toLong(), contentLength)
            holdGate.await()
            SessionUploadedFile(path = "$directory/$name", name = name, size = contentLength)
        }
        val toasts = Toasts()
        val batch = listOf(fakeSource("archive.tar.gz", 5_200_000L), fakeSource("readme.txt", 1_024L))

        rule.setContent {
            CompositionLocalProvider(
                LocalAppFeedback provides toasts,
                LocalUploadFilePicker provides { onPicked -> onPicked(batch) },
            ) {
                PersonaTheme(darkTheme = true, style = AppStyle.Glass, reduceMotion = true) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            home = machine.home,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Open folder ⋯ action sheet and verify Upload files entry
        rule.onNodeWithTag("files-folder-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Upload files").assertExists()
        exportShot("02_folder_menu_upload_dark_en_360dp.png", captureTopDialog = true)

        // Start upload from folder ⋯ sheet and cancel via bottom bar Cancel button
        rule.onAllNodes(hasText("Upload files") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-cancel").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-upload-cancel").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-progress").fetchSemanticsNode() }.isFailure
        }
        assertEquals(listOf("archive.tar.gz" to null), machine.uploadedCalls)
        assertTrue(toasts.shown.any { it.first.contains("Upload cancelled") })
    }

    @Test fun readOnlyFolderAndUnsupportedHubHideUploadEntry() {
        val readOnlyMachine = UploadUiMachine(root = "/etc", supportsUpload = true)
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = "/etc",
                        api = readOnlyMachine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = "/Users/me",
                    )
                }
            }
        }
        rule.waitForIdle()

        // Outside home: read-only badge shown, + create menu hidden, folder ⋯ menu hides Upload files
        rule.onNodeWithTag("files-readonly-badge").assertExists()
        rule.onNodeWithTag("files-new-action").assertDoesNotExist()
        rule.onNodeWithTag("files-folder-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Upload files").assertDoesNotExist()
    }

    @Test fun hubWithoutUploadDirFeatureHidesUploadEntry() {
        val legacyMachine = UploadUiMachine(supportsUpload = false)
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = legacyMachine.root,
                        api = legacyMachine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = legacyMachine.home,
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("files-new-action").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("New folder").assertExists()
        rule.onNodeWithText("Upload files").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun darkChineseProgressBarAndConflictDialogRenderCleanlyAt360dp() {
        val machine = UploadUiMachine()
        val progressGate = CompletableDeferred<Unit>()
        machine.uploadHandler = { directory, name, contentLength, conflict, onProgress ->
            if (name == "quarterly-report.pdf" && conflict == null) {
                throw SessionFileExistsException(name = name)
            }
            onProgress((contentLength * 0.62).toLong(), contentLength)
            progressGate.await()
            SessionUploadedFile(path = "$directory/$name", name = name, size = contentLength)
        }
        val batch = listOf(
            fakeSource("quarterly-report.pdf", 3_200_000L),
            fakeSource("design-spec.pdf", 1_400_000L),
            fakeSource("changelog.md", 8_192L),
        )

        rule.setContent {
            CompositionLocalProvider(
                LocalUploadFilePicker provides { onPicked -> onPicked(batch) },
            ) {
                PersonaTheme(darkTheme = true, style = AppStyle.Glass, reduceMotion = true) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            home = machine.home,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("files-new-action").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("上传文件") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-conflict-dialog").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithText("应用到其余 2 个冲突项").assertExists()
        rule.onNodeWithTag("files-upload-apply-remaining").performClick()
        rule.waitForIdle()
        exportShot("06_upload_conflict_dialog_dark_zh_360dp.png", captureTopDialog = true)

        // Keep Both -> shows dark Chinese progress bar with 1/3 batch count and Cancel
        rule.onNodeWithTag("files-upload-conflict-keep").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-upload-progress").fetchSemanticsNode() }.isSuccess &&
                runCatching { rule.onNodeWithTag("files-upload-conflict-dialog").fetchSemanticsNode() }.isFailure
        }
        exportShot("04_upload_progress_bar_dark_zh_360dp.png")
        progressGate.complete(Unit)
    }
}
