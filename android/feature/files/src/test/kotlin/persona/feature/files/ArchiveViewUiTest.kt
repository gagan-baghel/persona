package persona.feature.files

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.SessionArchiveEntry
import persona.core.contracts.api.SessionArchiveListing
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileEntry
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.navigation.ChatRoute
import java.io.File
import java.io.OutputStream
import java.time.Instant
import java.time.ZoneOffset

/**
 * 360dp Robolectric UI interaction and screenshot tests for Android archive preview (`file_archive`).
 * Screenshots are written only when `-Dpersona.shots=<external-dir>` is passed (never committed to git).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ArchiveViewUiTest {
    @get:Rule val rule = createComposeRule()

    private fun shotsDir(): File? =
        (System.getProperty("persona.shots") ?: System.getenv("PERSONA_ARCHIVE_SHOTS"))
            ?.takeIf { it.isNotBlank() }
            ?.let { File(it).also { d -> d.mkdirs() } }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun english360dpArchiveTreeEntryAndErrorFlows() {
        runArchiveUiSuite(locale = "en", backDesc = "Back", expandLabel = "Expand all", collapseLabel = "Collapse all")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun chinese360dpArchiveTreeAndBadges() {
        runArchiveUiSuite(locale = "zh", backDesc = "返回", expandLabel = "全部展开", collapseLabel = "全部折叠")
    }

    private fun runArchiveUiSuite(locale: String, backDesc: String, expandLabel: String, collapseLabel: String) {
        val api = ArchiveUiShotFiles()
        val cwd = "/Users/me/code/release"
        var dark by mutableStateOf(false)
        var initialPath by mutableStateOf("$cwd/release-2.4.tar.gz")
        var runKey by mutableStateOf(0)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").size(360.dp, 780.dp).background(PersonaTheme.palette.background)) {
                    key(runKey, initialPath) {
                        SessionFilesScreen(
                            session = ChatRoute("mac", "s1"),
                            cwd = cwd,
                            api = api,
                            onBackToChat = {},
                            onInsertPath = {},
                            initialPath = initialPath,
                        )
                    }
                }
            }
        }

        fun waitForTag(tag: String) {
            rule.waitUntil(timeoutMillis = 5_000) {
                rule.onAllNodesWithTag(tag).fetchSemanticsNodes().isNotEmpty()
            }
            rule.waitForIdle()
        }

        fun capture(name: String) {
            rule.waitForIdle()
            val dir = shotsDir() ?: return
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            val suffix = if (dark) "dark" else "light"
            File(dir, "archive-$name-$locale-360dp-$suffix.png").outputStream().use {
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }

        val themes = if (locale == "en") listOf(false, true) else listOf(false)
        for (isDark in themes) {
            dark = isDark
            initialPath = "$cwd/release-2.4.tar.gz"
            runKey += 1

            // 1. Archive directory tree with summary, unsafe notice, filter (>15 entries), and badges
            waitForTag("archive-tree")
            rule.onNodeWithTag("archive-summary").assertIsDisplayed()
            rule.onNodeWithTag("archive-unsafe-notice").assertIsDisplayed()
            rule.onNodeWithTag("archive-filter").assertIsDisplayed()
            rule.onNodeWithText(expandLabel).assertIsDisplayed()
            rule.onNodeWithTag("archive-expand-toggle").performClick()
            rule.waitUntil(timeoutMillis = 5_000) {
                rule.onAllNodesWithText(collapseLabel).fetchSemanticsNodes().isNotEmpty()
            }
            rule.waitForIdle()
            rule.onNodeWithText(collapseLabel).assertIsDisplayed()
            capture("tree-expanded")

            // 2. Filter narrows rows, open readable entry, verify preview, then Back restores filter & tree
            rule.onNode(hasSetTextAction()).performTextInput("README")
            rule.waitUntil(timeoutMillis = 5_000) {
                rule.onAllNodesWithTag("archive-row-release/README.md").fetchSemanticsNodes().isNotEmpty()
            }
            rule.waitForIdle()
            rule.onNodeWithTag("archive-row-release/README.md").assertIsDisplayed()
            rule.onNodeWithTag("archive-row-release/README.md").performClick()
            waitForTag("archive-entry-preview")
            rule.waitUntil(timeoutMillis = 5_000) {
                rule.onAllNodesWithText("Release 2.4 Notes", substring = true).fetchSemanticsNodes().isNotEmpty()
            }
            rule.waitForIdle()
            rule.onNodeWithText("Release 2.4 Notes", substring = true).assertIsDisplayed()
            capture("entry-preview")

            // Navigate back and confirm filter state is preserved
            rule.onNodeWithContentDescription(backDesc).performClick()
            waitForTag("archive-tree")
            rule.onNodeWithTag("archive-row-release/README.md").assertIsDisplayed()

            // 3. Error state (archive_changed with Reload + Download archive)
            initialPath = "$cwd/changed.zip"
            runKey += 1
            waitForTag("archive-problem")
            rule.onNodeWithTag("archive-problem-retry").assertIsDisplayed()
            rule.onNodeWithTag("archive-problem-download").assertIsDisplayed()
            capture("error-changed")
        }
    }
}

private class ArchiveUiShotFiles : SessionFiles {
    private val now = Instant.now()
    private fun ago(seconds: Long) = now.minusSeconds(seconds).atOffset(ZoneOffset.ofHours(8)).toString()

    override fun previewsArchives(machineId: String): Boolean = true

    override suspend fun archiveList(machineId: String, cwd: String, path: String): SessionArchiveListing {
        if (path.endsWith("changed.zip")) {
            throw HubFailure(HubError.Protocol, status = 409, code = "file_changed")
        }
        val entries = mutableListOf(
            SessionArchiveEntry("release/README.md", "README.md", isDir = false, size = 1_840, sizeKnown = true, mtime = ago(180), mime = "text/markdown"),
            SessionArchiveEntry("release/config.json", "config.json", isDir = false, size = 420, sizeKnown = true, mtime = ago(900), mime = "application/json"),
            SessionArchiveEntry("release/secrets/key.pem", "key.pem", isDir = false, size = 2_048, sizeKnown = true, mtime = ago(3600), encrypted = true),
            SessionArchiveEntry("release/bin/current", "current", isDir = false, size = 0, sizeKnown = false, mtime = ago(7200), symlink = true, linkTarget = "../v2.4/server"),
            SessionArchiveEntry("release/artifacts/dataset.bin", "dataset.bin", isDir = false, size = 78L shl 20, sizeKnown = true, mtime = ago(86_400)),
        )
        for (i in 1..14) {
            entries.add(
                SessionArchiveEntry(
                    path = "release/logs/worker-$i.log",
                    name = "worker-$i.log",
                    isDir = false,
                    size = (i * 512).toLong(),
                    sizeKnown = true,
                    mtime = ago(i * 600L),
                    mime = "text/plain",
                ),
            )
        }
        return SessionArchiveListing(
            path = path,
            name = FilesPaths.name(path),
            format = "tar.gz",
            size = 82_400_120L,
            revision = "rev-24",
            entries = entries,
            totalEntries = entries.size,
            unsafeEntries = 2,
            maxEntryBytes = 50L shl 20,
        )
    }

    override suspend fun downloadArchiveEntry(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        into: OutputStream,
        inline: Boolean,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        val text = when {
            entry.endsWith("README.md") -> """
                # Release 2.4 Notes

                - Added fast archive browsing without downloading full bundles.
                - Protected against path traversal, symlinks, and oversized entries.

                ```json
                {"status": "ready", "version": "2.4.0"}
                ```
            """.trimIndent()
            entry.endsWith("config.json") -> """{"service":"persona","archive":true,"maxEntryMiB":50}"""
            else -> "sample log output\n"
        }
        val bytes = text.toByteArray()
        onProgress(0L, bytes.size.toLong())
        into.write(bytes)
        into.flush()
        onProgress(bytes.size.toLong(), bytes.size.toLong())
        return bytes.size.toLong()
    }

    override suspend fun downloadArchiveEntry(
        machineId: String,
        cwd: String,
        path: String,
        entry: String,
        revision: String,
        into: File,
        inline: Boolean,
        onProgress: (downloaded: Long, total: Long) -> Unit,
    ): Long {
        val bytes = "binary".toByteArray()
        into.writeBytes(bytes)
        onProgress(bytes.size.toLong(), bytes.size.toLong())
        return bytes.size.toLong()
    }

    override suspend fun directory(machineId: String, cwd: String, path: String) =
        SessionDirectory(path, listOf(SessionFileEntry("release-2.4.tar.gz", size = 82_400_120L)))
    override suspend fun file(machineId: String, cwd: String, path: String) =
        SessionFileContent(path, FilesPaths.name(path), size = 82_400_120L, mime = "application/gzip", stream = true)
    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(isRepo = false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
}
