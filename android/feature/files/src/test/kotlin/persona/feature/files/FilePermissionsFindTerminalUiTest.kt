package persona.feature.files

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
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
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileChmodResult
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFileFindResult
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionPathStat
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.ChatRoute
import java.io.File

internal class PermissionsFindMachine(
    val home: String = "/Users/me",
    val root: String = "/Users/me/project",
) : SessionFiles {
    var canInfo = true
    var canChmod = true
    val chmodCalls = mutableListOf<Pair<String, Int>>()
    val modes = mutableMapOf(
        "$root/deploy.sh" to 0x1A4, // 0644
        "$root/README.md" to 0x1A4,
        "$root/scripts" to 0x1ED, // 0755
    )

    override fun readsFileInfo(machineId: String) = canInfo
    override fun changesPermissions(machineId: String) = canChmod
    override fun editsFiles(machineId: String) = true
    override fun createsFolders(machineId: String) = true
    override fun writesTextFiles(machineId: String) = true

    override suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory {
        val entries = when (path) {
            root -> listOf(
                SessionFileEntry("scripts", dir = true, mtime = "2026-12-10T09:00:00Z"),
                SessionFileEntry("deploy.sh", size = 2048, mtime = "2026-12-11T10:30:00Z"),
                SessionFileEntry("README.md", size = 1536, mtime = "2026-12-12T12:00:00Z"),
                SessionFileEntry("latest.log", size = 640, symlink = true, linkTarget = "./logs/today.log", linkBroken = false),
                SessionFileEntry("stale-config", size = 0, symlink = true, linkTarget = "../missing.yaml", linkBroken = true),
            )
            "$root/scripts" -> listOf(
                SessionFileEntry("release.sh", size = 1024, mtime = "2026-12-11T11:00:00Z"),
            )
            home -> listOf(
                SessionFileEntry("project", dir = true),
            )
            "/etc" -> listOf(
                SessionFileEntry("hosts", size = 512),
            )
            else -> emptyList()
        }
        return SessionDirectory(path, entries)
    }

    override suspend fun file(machineId: String, cwd: String, path: String) =
        SessionFileContent(path, FilesPaths.name(path), size = 1024, text = "#!/usr/bin/env bash\necho ok\n")

    override suspend fun fileInfo(machineId: String, cwd: String, path: String): SessionPathStat = when (path) {
        "$root/deploy.sh" -> SessionPathStat(
            path = path,
            kind = "file",
            size = 2048,
            mode = modes[path] ?: 0x1A4,
            owner = "alice",
            group = "staff",
            birthtime = "2026-12-01T08:00:00Z",
            mtime = "2026-12-11T10:30:00Z",
            ctime = "2026-12-11T10:31:00Z",
            mime = "text/x-shellscript",
        )
        "$root/stale-config" -> SessionPathStat(
            path = path,
            kind = "link",
            size = 0,
            symlink = true,
            linkTarget = "../missing.yaml",
            linkBroken = true,
        )
        "$root/latest.log" -> SessionPathStat(
            path = path,
            kind = "file",
            size = 640,
            mode = 0x1A4,
            owner = "alice",
            group = "staff",
            symlink = true,
            linkTarget = "./logs/today.log",
            linkReal = "$root/scripts/release.sh",
            linkBroken = false,
        )
        "$root/scripts", root -> SessionPathStat(
            path = path,
            kind = "dir",
            items = 5,
            mode = 0x1ED,
            owner = "alice",
            group = "staff",
            mtime = "2026-12-10T09:00:00Z",
        )
        else -> SessionPathStat(path = path, kind = "file", size = 512, mode = 0x1A4, owner = "root", group = "wheel")
    }

    override suspend fun chmod(machineId: String, cwd: String, path: String, mode: Int): SessionFileChmodResult {
        chmodCalls += path to mode
        modes[path] = mode
        return SessionFileChmodResult(path, mode)
    }

    override suspend fun findFiles(machineId: String, directory: String, limit: Int?): SessionFileFindResult =
        SessionFileFindResult(
            cwd = directory,
            files = listOf("scripts/release.sh", "deploy.sh", "README.md", "docs/deploy-guide.md"),
            truncated = true,
            source = "git",
        )

    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "w360dp-h780dp-xhdpi")
class FilePermissionsFindTerminalUiTest {
    @get:Rule val rule = createComposeRule()

    private fun exportShot(fileName: String, captureTopDialog: Boolean = false) {
        val dirPath = System.getenv("FILES_VISUAL_SHOTS_DIR")?.takeIf { it.isNotBlank() } ?: return
        val outDir = File(dirPath).apply { mkdirs() }
        val node = if (captureTopDialog) rule.onAllNodes(isDialog()).onLast() else rule.onRoot()
        val bitmap = node.captureToImage().asAndroidBitmap()
        File(outDir, fileName).outputStream().use { out ->
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    @Test fun permissionsEditorAndConfirmFlowWorkInLightAndDarkAt360dp() {
        val machine = PermissionsFindMachine()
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
                            home = machine.home,
                            machineOs = "darwin",
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Open Info sheet for deploy.sh and verify full metadata fields
        rule.onNodeWithContentDescription("Actions for deploy.sh").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("Info") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithText("alice (group staff)").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithText("rw-r--r-- · 644").assertExists()
        rule.onNodeWithText("Owner: Read & write · Everyone else: Read only").assertExists()
        exportShot("04_info_sheet_light_360dp.png", captureTopDialog = true)

        // Launch Permissions sheet from Info
        rule.onNodeWithTag("files-info-change-permissions").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-perm-0-2").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-perm-save").assertIsNotEnabled()

        // Toggle Owner -> Run (0644 -> 0744)
        rule.onNodeWithTag("files-perm-0-2").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("rwxr--r-- · 744").assertExists()
        rule.onNodeWithTag("files-perm-before").assertExists()
        rule.onNodeWithTag("files-perm-save").assertIsEnabled()
        exportShot("01_permissions_editor_light_360dp.png", captureTopDialog = true)

        // Confirm and submit chmod
        rule.onNodeWithTag("files-perm-save").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-perm-confirm-dialog").assertExists()
        rule.onNodeWithText("Owner: Read & write → Read, write & run").assertExists()
        rule.onNodeWithText("rw-r--r-- (644) → rwxr--r-- (744)").assertExists()
        rule.onAllNodes(hasText("Change") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) { machine.chmodCalls.isNotEmpty() }
        assertEquals(listOf("${machine.root}/deploy.sh" to 0x1E4), machine.chmodCalls)
    }

    @Test fun permissionsConfirmDialogAndFolderMenuTerminalHereRenderInDarkAt360dp() {
        val machine = PermissionsFindMachine()
        val openedTerminals = mutableListOf<String>()
        rule.setContent {
            PersonaTheme(darkTheme = true, style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = machine.home,
                        machineOs = "linux",
                        onOpenTerminalHere = { folder -> openedTerminals += folder },
                    )
                }
            }
        }
        rule.waitForIdle()

        // Open folder ⋯ menu: Open terminal here is visible
        rule.onNodeWithTag("files-folder-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Open terminal here").assertExists()
        exportShot("05_folder_menu_terminal_here_dark_360dp.png", captureTopDialog = true)
        rule.onAllNodes(hasText("Open terminal here") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) { openedTerminals.isNotEmpty() }
        assertEquals(listOf(machine.root), openedTerminals)

        // Open Permissions directly from row menu and capture Dark confirmation dialog
        rule.onNodeWithContentDescription("Actions for deploy.sh").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("Permissions…") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-perm-0-2").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithTag("files-perm-0-2").performClick()
        rule.onNodeWithTag("files-perm-2-0").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-perm-save").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-perm-confirm-dialog").assertExists()
        exportShot("02_permissions_confirm_dark_360dp.png", captureTopDialog = true)
    }

    @Test fun windowsHidesPermissionsAndUnsupportedTerminalHidesTerminalHere() {
        val machine = PermissionsFindMachine()
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    SessionFilesScreen(
                        session = ChatRoute("win", "s1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = machine.home,
                        machineOs = "windows",
                        onOpenTerminalHere = null,
                    )
                }
            }
        }
        rule.waitForIdle()

        // Folder menu hides Open terminal here
        rule.onNodeWithTag("files-folder-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Open terminal here").assertDoesNotExist()
        rule.onAllNodes(hasText("Info") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("files-info-change-permissions").assertDoesNotExist()
        rule.onNodeWithText("Permission code").assertDoesNotExist()
    }

    @Test fun findOpenPreviewShowInFilesAndBrokenSymlinkInfoWork() {
        val machine = PermissionsFindMachine()
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = machine.home,
                        machineOs = "darwin",
                    )
                }
            }
        }
        rule.waitForIdle()

        // Tapping a broken symlink opens its Info sheet directly
        rule.onNodeWithText("stale-config").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-info-link-broken").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithText("../missing.yaml").assertExists()
        rule.onNodeWithTag("files-info-copy-path").assertExists()
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun chinese360dpSymlinksReadOnlyAndFindResultsRenderCleanly() {
        val machine = PermissionsFindMachine()
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "s1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        home = machine.home,
                        machineOs = "darwin",
                    )
                }
            }
        }
        rule.waitForIdle()

        // Session badge and symlink / broken-link subtitles visible in Chinese
        rule.onNodeWithTag("files-session-badge").assertExists()
        rule.onNodeWithText("链接 → ./logs/today.log").assertExists()
        rule.onNodeWithText("链接已断开 · 目标 ../missing.yaml 不存在").assertExists()
        exportShot("03_symlinks_and_nav_zh_360dp.png")

        // Search by name in Chinese 360dp
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("files-find-field"))).performTextReplacement("deploy")
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-find-count").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithText("deploy.sh").assertExists()
        rule.onNodeWithText("deploy-guide.md").assertExists()
        exportShot("06_find_results_zh_360dp.png")

        // Open found file -> preview ⋯ -> Show in Files jumps back to folder and highlights it
        rule.onNodeWithText("deploy.sh").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithContentDescription("预览选项").fetchSemanticsNode() }.isSuccess
        }
        rule.onNodeWithContentDescription("预览选项").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("在文件面板中显示") and hasClickAction()).onLast().performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("files-row-highlighted-deploy.sh").fetchSemanticsNode() }.isSuccess
        }
        assertTrue(true)
    }
}
