package persona.feature.files

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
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
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileChangedException
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFileExistsException
import persona.core.contracts.api.SessionFileWriteOptions
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionWrittenFile
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.ChatRoute
import java.io.File

internal class CreateAndEditMachine : SessionFiles {
    data class WriteCall(val path: String, val text: String, val options: SessionFileWriteOptions)

    val root = "/Users/me/project"
    var canMkdir = true
    var canWrite = true
    val folders = linkedSetOf("src")
    val files = linkedMapOf(
        "$root/notes.txt" to SessionFileContent(
            path = "$root/notes.txt",
            name = "notes.txt",
            size = 24,
            text = "\uFEFFhello world\r\nhello again\r\n",
            revision = "rev-1",
        ),
        "$root/logo.png" to SessionFileContent(
            path = "$root/logo.png",
            name = "logo.png",
            size = 4096,
            mime = "image/png",
            stream = true,
            revision = "rev-bin",
        ),
    )
    val mkdirCalls = mutableListOf<Pair<String, String>>()
    val writeCalls = mutableListOf<WriteCall>()
    var conflictOnce: SessionFileChangedException? = null
    val existingCopyNames = mutableSetOf<String>()

    override fun createsFolders(machineId: String) = canMkdir
    override fun writesTextFiles(machineId: String) = canWrite

    override suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory {
        val entries = buildList {
            folders.forEach { add(SessionFileEntry(it, dir = true)) }
            files.values.forEach { add(SessionFileEntry(it.name, size = it.size)) }
        }
        return SessionDirectory(path, entries)
    }

    override suspend fun file(machineId: String, cwd: String, path: String): SessionFileContent =
        files[path] ?: SessionFileContent(path, FilesPaths.name(path), text = "")

    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff(path, "")
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")

    override suspend fun makeFolder(machineId: String, cwd: String, directory: String, name: String): String {
        mkdirCalls += directory to name
        if (name in folders) throw SessionFileExistsException(name)
        folders += name
        return joinRemotePath(directory, name)
    }

    override suspend fun writeTextFile(
        machineId: String,
        cwd: String,
        path: String,
        text: String,
        options: SessionFileWriteOptions,
    ): SessionWrittenFile {
        writeCalls += WriteCall(path, text, options)
        val base = FilesPaths.name(path)
        if (options.create) {
            if (path in files || base in existingCopyNames) throw SessionFileExistsException(base)
            val rev = "rev-new-${writeCalls.size}"
            files[path] = SessionFileContent(path, base, size = text.toByteArray().size.toLong(), text = text, revision = rev)
            return SessionWrittenFile(path, text.toByteArray().size.toLong(), rev)
        }
        val conflict = conflictOnce
        if (conflict != null && !options.force) {
            conflictOnce = null
            throw conflict
        }
        val rev = "rev-next-${writeCalls.size}"
        files[path] = SessionFileContent(path, base, size = text.toByteArray().size.toLong(), text = text, revision = rev)
        return SessionWrittenFile(path, text.toByteArray().size.toLong(), rev)
    }
}

@RunWith(AndroidJUnit4::class)
class FileCreateAndEditUiTest {
    @get:Rule val rule = createComposeRule()
    private val machine = CreateAndEditMachine()
    private val toasts = Toasts()

    private fun show(initialPath: String? = null) {
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides toasts) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        initialPath = initialPath,
                    )
                }
            }
        }
        rule.waitForIdle()
    }

    private fun tap(text: String) {
        rule.onAllNodes(hasText(text) and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp")
    @Test fun capabilityFlagsGateNewAndEditControls() {
        machine.canMkdir = false
        machine.canWrite = false
        show()
        rule.onNodeWithTag("files-new-action").assertDoesNotExist()
        rule.onNodeWithText("notes.txt").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-preview-edit").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp")
    @Test fun newFolderValidatesNamePreservesDraftOn409ExistsAndRefreshes() {
        show()
        rule.onNodeWithTag("files-new-action").performClick()
        rule.waitForIdle()
        tap("New folder")

        // Slash rejected client-side without hitting API
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-new-item-field"))).performTextReplacement("bad/name")
        rule.onNodeWithTag("files-new-item-submit").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("A name can’t contain “/”").assertExists()
        assertTrue(machine.mkdirCalls.isEmpty())

        // 409 exists keeps sheet open with inline error and draft intact
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-new-item-field"))).performTextReplacement("src")
        rule.onNodeWithTag("files-new-item-submit").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("“src” already exists there").assertExists()
        rule.onNodeWithTag("files-new-item-sheet").assertExists()

        // Valid name creates folder, closes sheet, refreshes browser
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-new-item-field"))).performTextReplacement("docs")
        rule.onNodeWithTag("files-new-item-submit").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("docs").assertExists()
        assertEquals(Triple("Created “docs”", FeedbackStyle.Success, null), toasts.shown.last())
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp")
    @Test fun newTextFileCreatesAndOpensDirectlyInInlineEditor() {
        show()
        rule.onNodeWithTag("files-new-action").performClick()
        rule.waitForIdle()
        tap("New text file")
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-new-item-field"))).performTextReplacement("draft.md")
        rule.onNodeWithTag("files-new-item-submit").performClick()
        rule.waitForIdle()

        assertEquals(1, machine.writeCalls.size)
        assertTrue(machine.writeCalls.single().options.create)
        assertEquals("${machine.root}/draft.md", machine.writeCalls.single().path)
        rule.onNodeWithTag("files-editor-root").assertExists()
        rule.onNodeWithText("draft.md").assertExists()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp")
    @Test fun inlineEditorSupportsUndoFindReplaceCrlfBomPreservationAndDiscardPrompt() {
        show(initialPath = "${machine.root}/notes.txt")
        rule.onNodeWithTag("files-preview-edit").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-root").assertExists()
        rule.onNodeWithTag("files-editor-save").assertIsNotEnabled()
        rule.onNodeWithTag("files-editor-undo").assertIsNotEnabled()
        rule.onNodeWithText("3 lines · CRLF · UTF-8 BOM").assertExists()

        // Find & replace all
        rule.onNodeWithTag("files-editor-find-toggle").performClick()
        rule.waitForIdle()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-editor-find-field"))).performTextReplacement("hello")
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-match-count", useUnmergedTree = true).assertExists()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-editor-replace-field"))).performTextReplacement("hi")
        rule.onNodeWithTag("files-editor-replace-all").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("files-editor-save").assertIsEnabled()
        rule.onNodeWithTag("files-editor-undo").assertIsEnabled()

        // Unsaved exit asks for confirmation; Keep editing preserves draft
        rule.onNodeWithContentDescription("Back").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Discard your changes?").assertExists()
        tap("Keep editing")
        rule.onNodeWithTag("files-editor-root").assertExists()

        // Undo reverts to clean state
        rule.onNodeWithTag("files-editor-undo").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-save").assertIsNotEnabled()

        // Re-apply replacement and save -> restores CRLF + UTF-8 BOM and sends original sha256 + revision
        rule.onNodeWithTag("files-editor-replace-all").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-save").performClick()
        rule.waitForIdle()

        val write = machine.writeCalls.single()
        assertEquals("${machine.root}/notes.txt", write.path)
        assertEquals("\uFEFFhi world\r\nhi again\r\n", write.text)
        assertEquals("rev-1", write.options.revision)
        assertEquals(sha256Hex("\uFEFFhello world\r\nhello again\r\n"), write.options.sha256)
        assertFalse(write.options.force)
        assertEquals("Saved", toasts.shown.last().first)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp")
    @Test fun fileChangedConflictSupportsAllFourRecoveryActions() {
        // 1) Keep editing -> Save as copy (skips taken notes 2.txt -> writes notes 3.txt)
        machine.conflictOnce = SessionFileChangedException(revision = "rev-9", mtime = "2026-12-14T02:15:00Z")
        machine.existingCopyNames += "notes 2.txt"
        show(initialPath = "${machine.root}/notes.txt")
        rule.onNodeWithTag("files-preview-edit").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-body").performTextReplacement("updated body\n")
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-save").performClick()
        rule.waitForIdle()

        rule.onNodeWithText("“notes.txt” changed on the computer").assertExists()
        rule.onNodeWithTag("files-conflict-keep-editing").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-root").assertExists()

        // Trigger conflict again -> Save as copy
        machine.conflictOnce = SessionFileChangedException(revision = "rev-9", mtime = "2026-12-14T02:15:00Z")
        rule.onNodeWithTag("files-editor-save").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-conflict-save-copy").performClick()
        rule.waitForIdle()

        assertEquals("${machine.root}/notes 3.txt", machine.writeCalls.last().path)
        assertTrue(machine.writeCalls.last().options.create)
        assertEquals("Saved as “notes 3.txt”", toasts.shown.last().first)

        // 2) Overwrite anyway requires second confirmation and sends force=true
        machine.conflictOnce = SessionFileChangedException(revision = "rev-10", mtime = "2026-12-14T02:20:00Z")
        rule.onNodeWithTag("files-preview-edit").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-body").performTextReplacement("forced body\n")
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-save").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-conflict-overwrite").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Overwrite the newer version?").assertExists()
        tap("Overwrite")
        assertTrue(machine.writeCalls.last().options.force)
        assertEquals("\uFEFFforced body\r\n", machine.writeCalls.last().text)

        // 3) Discard mine reloads latest server text without forcing overwrite
        machine.files["${machine.root}/notes.txt"] = SessionFileContent(
            path = "${machine.root}/notes.txt",
            name = "notes.txt",
            size = 11,
            text = "server text",
            revision = "rev-11",
        )
        machine.conflictOnce = SessionFileChangedException(revision = "rev-11", mtime = null)
        rule.onNodeWithTag("files-preview-edit").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-body").performTextReplacement("throw away")
        rule.waitForIdle()
        rule.onNodeWithTag("files-editor-save").performClick()
        rule.waitForIdle()
        val writesBeforeDiscard = machine.writeCalls.size
        rule.onNodeWithTag("files-conflict-discard-mine").performClick()
        rule.waitForIdle()
        assertEquals(writesBeforeDiscard, machine.writeCalls.size)
        rule.onNodeWithTag("files-editor-root").assertDoesNotExist()
    }
}

/**
 * 360dp Glass Light/Dark and Simplified Chinese visual capture for New Folder / New Text File sheets,
 * inline text editor with Find & Replace, and 409 `file_changed` conflict recovery dialog.
 * Writes PNGs only when `-Dpersona.shots=<outside-repo-dir>` is passed (never into git).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class FileCreateAndEditShotsTest {
    @get:Rule val rule = createComposeRule()
    private var dark by mutableStateOf(false)
    private var scene by mutableStateOf("editor")

    private fun outDir(): File? = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
        ?.takeIf { it.isNotBlank() }
        ?.let { File(it).also(File::mkdirs) }

    private fun captureAll(language: String) {
        val dir = outDir() ?: return
        val machine = CreateAndEditMachine()
        val sampleFile = SessionFileContent(
            path = "${machine.root}/notes.txt",
            name = "notes.txt",
            size = 128,
            text = "\uFEFFfun greet(name: String) {\r\n    println(\"Hello, \$name\")\r\n}\r\n\r\nfun main() {\r\n    greet(\"Persona\")\r\n}\r\n",
            revision = "rev-1",
        )
        rule.setContent {
            val scope = rememberCoroutineScope()
            val controller = remember { FilesController(machine, "mac", machine.root, scope) }
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    when (scene) {
                        "preview" -> SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = machine.root,
                            api = machine,
                            onBackToChat = {},
                            onInsertPath = {},
                            initialPath = sampleFile.path,
                        )
                        "editor" -> FileTextEditor(
                            file = sampleFile,
                            path = sampleFile.path,
                            controller = controller,
                            onDone = {},
                            initialFindVisible = true,
                            initialFindQuery = "greet",
                            initialReplaceText = "welcome",
                        )
                        "new-folder" -> NewFileSheet(
                            kind = NewItemKind.Folder,
                            folderName = "project",
                            onCreate = { it },
                            onCreated = { _, _ -> },
                            onDismiss = {},
                            initialError = if (language == "zh") "那里已经有「src」了" else "“src” already exists there",
                        )
                        "new-file" -> NewFileSheet(
                            kind = NewItemKind.TextFile,
                            folderName = "project",
                            onCreate = { it },
                            onCreated = { _, _ -> },
                            onDismiss = {},
                        )
                        "conflict" -> FileChangedConflictDialog(
                            fileName = "notes.txt",
                            mtime = "2026-12-14T02:15:00Z",
                            savingCopy = false,
                            onSaveCopy = {},
                            onDiscardMine = {},
                            onOverwriteAnyway = {},
                            onKeepEditing = {},
                        )
                    }
                }
            }
        }
        val themes = if (language == "en") listOf(false, true) else listOf(false)
        for (currentScene in listOf("preview", "editor", "new-folder", "new-file", "conflict")) {
            scene = currentScene
            for (isDark in themes) {
                dark = isDark
                Snapshot.sendApplyNotifications()
                rule.waitForIdle()
                if (currentScene == "preview") {
                    rule.waitUntil(timeoutMillis = 3_000) {
                        rule.onAllNodes(hasText("hello world", substring = true)).fetchSemanticsNodes().isNotEmpty()
                    }
                    rule.waitForIdle()
                }
                val bitmap = if (currentScene == "editor" || currentScene == "preview") {
                    rule.onRoot().captureToImage().asAndroidBitmap()
                } else {
                    rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
                }
                val suffix = if (isDark) "dark" else "light"
                File(dir, "files-$currentScene-$language-glass-$suffix.png").outputStream().use {
                    bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
                }
            }
        }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    @Test fun englishGlassLightAndDark() = captureAll("en")

    @Config(sdk = [35], qualifiers = "zh-w360dp-h800dp-xhdpi")
    @Test fun simplifiedChineseGlassLight() = captureAll("zh")
}
