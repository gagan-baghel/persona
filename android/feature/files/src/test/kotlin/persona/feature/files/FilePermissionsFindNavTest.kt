package persona.feature.files

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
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
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class FilePermissionsFindNavTest {
    private val resources get() = ApplicationProvider.getApplicationContext<Context>().resources

    @Test fun permissionFormattingBitsAndHumanReadableSummaries() {
        assertEquals("rw-r--r--", FilePermissions.symbolic(0x1A4)) // 0644
        assertEquals("644", FilePermissions.octal(0x1A4))
        assertEquals("rwxr-xr-x", FilePermissions.symbolic(0x1ED)) // 0755
        assertEquals("755", FilePermissions.octal(0x1ED))
        assertEquals("---------", FilePermissions.symbolic(0))
        assertEquals("000", FilePermissions.octal(0))
        assertEquals("rwsr-xr-x", FilePermissions.symbolic(0x9ED)) // 4755
        assertEquals("4755", FilePermissions.octal(0x9ED))
        assertEquals("rwxrwxrwt", FilePermissions.symbolic(0x3FF)) // 1777
        assertEquals("1777", FilePermissions.octal(0x3FF))

        assertTrue(FilePermissions.hasBit(0x1A4, roleIndex = 0, permIndex = 0)) // Owner R
        assertTrue(FilePermissions.hasBit(0x1A4, roleIndex = 0, permIndex = 1)) // Owner W
        assertFalse(FilePermissions.hasBit(0x1A4, roleIndex = 0, permIndex = 2)) // Owner X
        val withExec = FilePermissions.toggleBit(0x1A4, roleIndex = 0, permIndex = 2, enabled = true)
        assertEquals(0x1E4, withExec) // 0744
        val withoutOtherRead = FilePermissions.toggleBit(withExec, roleIndex = 2, permIndex = 0, enabled = false)
        assertEquals(0x1E0, withoutOtherRead) // 0740

        // Short summary when group == others (0644)
        assertEquals("Owner: Read & write · Everyone else: Read only", FilePermissions.summaryWords(resources, 0x1A4))
        // Full summary when group != others (0750)
        assertEquals(
            "Owner: Read, write & run · Group: Read & run · Everyone else: No access",
            FilePermissions.summaryWords(resources, 0x1E8),
        )
        // Human-readable diff lists only modified classes
        assertEquals(
            "Owner: Read & write → Read, write & run · Everyone else: Read only → No access",
            FilePermissions.changeSummaryWords(resources, fromMode = 0x1A4, toMode = 0x1E0),
        )
        assertEquals("rw-r--r-- (644) → rwxr----- (740)", FilePermissions.codeTransition(0x1A4, 0x1E0))
    }

    @Test fun pathSegmentsAnchorAtHomeOrRootAndGatePermissionsByOsAndLocation() {
        val home = "/Users/me"
        val inHome = FilesNavPaths.segments("/Users/me/work/app/src", home = home, sessionFolder = "/Users/me/work/app")
        assertEquals(listOf("~", "work", "app", "src"), inHome.map { it.title })
        assertTrue(inHome[0].isHome)
        assertTrue(inHome[2].isSession)
        assertFalse(inHome[3].isSession)

        val outside = FilesNavPaths.segments("/etc/nginx", home = home, sessionFolder = "/Users/me/work/app")
        assertEquals(listOf("/", "etc", "nginx"), outside.map { it.title })
        assertFalse(outside[0].isHome)
        assertFalse(FilesPaths.isWritable("/etc/nginx", home))

        // Permission editing gates
        assertTrue(FilesNavPaths.canChangePermissions("/Users/me/work/run.sh", home, "darwin", hubSupportsChmod = true))
        assertFalse(FilesNavPaths.canChangePermissions("/Users/me/work/run.sh", home, "Windows", hubSupportsChmod = true))
        assertFalse(FilesNavPaths.canChangePermissions("/Users/me/work/run.sh", home, "linux", hubSupportsChmod = false))
        assertFalse(FilesNavPaths.canChangePermissions("/Users/me/work/link.sh", home, "linux", hubSupportsChmod = true, isSymlink = true))
        assertFalse(FilesNavPaths.canChangePermissions("/Users/me", home, "linux", hubSupportsChmod = true))
        assertFalse(FilesNavPaths.canChangePermissions("/etc/hosts", home, "linux", hubSupportsChmod = true))
        assertFalse(FilesNavPaths.canChangePermissions("/Users/me/.persona/hub.json", home, "linux", hubSupportsChmod = true))
    }

    @Test fun findEngineExtractsFoldersAndRanksExactPrefixWordStartAndSubstring() {
        val entries = FileFindEngine.entries(
            listOf(
                "src/app/readme_notes.md",
                "docs/my-readme.txt",
                "README.md",
                "src/readme/guide.txt",
            ),
        )
        // Parent folders extracted
        assertTrue(entries.any { it.dir && it.path == "src/readme" })
        assertTrue(entries.any { it.dir && it.path == "src/app" })

        val hits = FileFindEngine.search(entries, "readme")
        // Exact name folder "src/readme" beats prefix "README.md" & "readme_notes.md", which beat word-start "my-readme.txt"
        assertEquals("src/readme", hits[0].path)
        assertTrue(hits[0].dir)
        assertEquals("README.md", hits[1].path)
        assertEquals("src/app/readme_notes.md", hits[2].path)
        assertEquals("docs/my-readme.txt", hits[3].path)

        val multiWord = FileFindEngine.search(entries, "readme notes")
        assertEquals(listOf("src/app/readme_notes.md"), multiWord.map { it.path })
        assertTrue(FileFindEngine.search(entries, "   ").isEmpty())
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun controllerHandlesHistoryShowInFilesFindDebounceAndUnsupportedChmod() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        var findRequests = 0
        var findFailure: Exception? = null
        val api = object : SessionFiles {
            override fun readsFileInfo(machineId: String) = true
            override fun changesPermissions(machineId: String) = true

            override suspend fun directory(machineId: String, cwd: String, path: String): SessionDirectory {
                val entries = when (path) {
                    "/Users/me/proj" -> listOf(
                        SessionFileEntry("src", dir = true),
                        SessionFileEntry("README.md", size = 128),
                    )
                    "/Users/me/proj/src" -> listOf(SessionFileEntry("Main.kt", size = 256))
                    "/Users/me" -> listOf(SessionFileEntry("proj", dir = true))
                    else -> emptyList()
                }
                return SessionDirectory(path, entries)
            }

            override suspend fun findFiles(machineId: String, directory: String, limit: Int?): SessionFileFindResult {
                findRequests++
                findFailure?.let { throw it }
                return SessionFileFindResult(
                    cwd = directory,
                    files = listOf("src/Main.kt", "src/Utils.kt", "README.md"),
                    truncated = true,
                )
            }

            override suspend fun chmod(machineId: String, cwd: String, path: String, mode: Int): SessionFileChmodResult =
                SessionFileChmodResult(path, mode)

            override suspend fun fileInfo(machineId: String, cwd: String, path: String): SessionPathStat =
                SessionPathStat(path, kind = "file", size = 128, mode = 0x1A4)

            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, FilesPaths.name(path), text = "ok")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }

        val controller = FilesController(
            api = api,
            machineId = "mac",
            cwd = "/Users/me/proj",
            scope = this,
            computeDispatcher = Dispatchers.Unconfined,
            findDebounceMs = 50L,
            findUnsupported = { "update node to search" },
        )
        controller.start()
        advanceUntilIdle()
        assertEquals("/Users/me/proj", controller.state.value.here)
        assertFalse(controller.state.value.canGoBack)

        // Back / Forward / Home history
        controller.navigateTo("/Users/me/proj/src")
        advanceUntilIdle()
        assertEquals("/Users/me/proj/src", controller.state.value.here)
        assertTrue(controller.state.value.canGoBack)
        assertFalse(controller.state.value.canGoForward)

        controller.goBack()
        advanceUntilIdle()
        assertEquals("/Users/me/proj", controller.state.value.here)
        assertTrue(controller.state.value.canGoForward)

        controller.goForward()
        advanceUntilIdle()
        assertEquals("/Users/me/proj/src", controller.state.value.here)

        controller.goHome("/Users/me")
        advanceUntilIdle()
        assertEquals("/Users/me", controller.state.value.here)

        // Show in Files jumps to parent and highlights filename temporarily
        controller.showInFiles("/Users/me/proj/src/Main.kt", isDir = false)
        advanceTimeBy(100L)
        assertEquals("/Users/me/proj/src", controller.state.value.here)
        assertEquals("Main.kt", controller.state.value.highlightedName)
        advanceTimeBy(2_600L)
        assertNull(controller.state.value.highlightedName)

        // Find by name: caches index across queries and surfaces truncated flag
        controller.find("main")
        advanceUntilIdle()
        val ready = controller.state.value.findState as FileFindState.Ready
        assertEquals(listOf("src/Main.kt"), ready.hits.map { it.path })
        assertTrue(ready.truncated)
        assertEquals(1, findRequests)

        controller.find("readme")
        advanceUntilIdle()
        assertEquals(1, findRequests) // served from 60s cache

        // Legacy node without fs/find
        findFailure = HubFailure(HubError.Server, status = 404, message = "unknown method")
        controller.find("utils", forceRefresh = true)
        advanceUntilIdle()
        val failed = controller.state.value.findState as FileFindState.Failed
        assertEquals("update node to search", failed.message)

        // Unsupported chmod error mapping (409 unsupported on Windows)
        val refusal = editRefusal(HubFailure(HubError.Server, status = 409, code = "unsupported"), "run.sh")
        assertEquals(EditRefusal.Unsupported, refusal)
        assertTrue(editRefusalText(resources, refusal).contains("Unix"))
    }
}
