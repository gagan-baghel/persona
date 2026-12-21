package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.FILE_CHMOD_FEATURE
import persona.core.contracts.api.FILE_INFO_FEATURE
import persona.core.contracts.api.MAX_CHMOD_MODE
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PANE_CWD_FEATURE
import persona.core.contracts.api.PanesResponse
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
import persona.core.contracts.api.SessionPathStats
import persona.core.contracts.api.TerminalPanes
import kotlinx.coroutines.flow.flowOf

class SessionFilesPermissionsFindContractTest {
    @Test fun decodesDetailedPathStatAndSymlinkEntryFields() {
        val rawStats = """
            {
              "stats": [
                {
                  "path": "/Users/me/project/deploy.sh",
                  "kind": "file",
                  "size": 1536,
                  "mode": 493,
                  "owner": "alice",
                  "group": "staff",
                  "mtime": "2026-12-10T10:00:00Z",
                  "ctime": "2026-12-10T10:05:00Z",
                  "birthtime": "2026-12-01T08:00:00Z",
                  "symlink": true,
                  "link_target": "./scripts/deploy.sh",
                  "link_real": "/Users/me/project/scripts/deploy.sh",
                  "link_broken": false,
                  "mime": "text/x-shellscript"
                },
                {
                  "path": "/Users/me/project/src",
                  "kind": "dir",
                  "items": 10000,
                  "items_more": true
                },
                {
                  "path": "/Users/me/project/legacy.txt",
                  "kind": "file",
                  "size": 42
                }
              ]
            }
        """.trimIndent()
        val decoded = JsonCodec.decodeFromString<SessionPathStats>(rawStats)
        assertEquals(3, decoded.stats.size)

        val script = decoded.stats[0]
        assertTrue(script.detailed)
        assertEquals(493, script.mode)
        assertEquals("alice", script.owner)
        assertEquals("staff", script.group)
        assertEquals("2026-12-01T08:00:00Z", script.birthtime)
        assertEquals("2026-12-10T10:00:00Z", script.mtime)
        assertEquals("2026-12-10T10:05:00Z", script.ctime)
        assertTrue(script.symlink)
        assertEquals("./scripts/deploy.sh", script.linkTarget)
        assertEquals("/Users/me/project/scripts/deploy.sh", script.linkReal)
        assertFalse(script.linkBroken)
        assertEquals("text/x-shellscript", script.mime)

        val folder = decoded.stats[1]
        assertTrue(folder.detailed)
        assertEquals(10000, folder.items)
        assertTrue(folder.itemsMore)

        val legacy = decoded.stats[2]
        assertFalse(legacy.detailed)
        assertNull(legacy.mode)

        val entry = JsonCodec.decodeFromString<SessionFileEntry>(
            """{"name":"dead-link","dir":false,"symlink":true,"link_target":"../missing.txt","link_broken":true}""",
        )
        assertTrue(entry.symlink)
        assertEquals("../missing.txt", entry.linkTarget)
        assertTrue(entry.linkBroken)

        val find = JsonCodec.decodeFromString<SessionFileFindResult>(
            """{"cwd":"/repo","files":["src/Main.kt","README.md"],"truncated":true,"source":"git"}""",
        )
        assertEquals("/repo", find.cwd)
        assertEquals(listOf("src/Main.kt", "README.md"), find.files)
        assertTrue(find.truncated)
        assertEquals("git", find.source)

        val chmod = JsonCodec.decodeFromString<SessionFileChmodResult>("""{"path":"/repo/run.sh","mode":493}""")
        assertEquals("/repo/run.sh", chmod.path)
        assertEquals(0x1ED, chmod.mode)
        assertEquals("file_info", FILE_INFO_FEATURE)
        assertEquals("file_chmod", FILE_CHMOD_FEATURE)
        assertEquals("pane_cwd", PANE_CWD_FEATURE)
        assertEquals(511, MAX_CHMOD_MODE)
    }

    @Test fun defaultImplementationsKeepExistingFakesCompatible() = runBlocking {
        val minimalFiles = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }
        assertFalse(minimalFiles.readsFileInfo("m1"))
        assertFalse(minimalFiles.changesPermissions("m1"))
        assertTrue(runCatching { minimalFiles.fileInfo("m1", "/repo", "/repo/a") }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalFiles.chmod("m1", "/repo", "/repo/a", 420) }.exceptionOrNull() is UnsupportedOperationException)
        assertTrue(runCatching { minimalFiles.findFiles("m1", "/repo") }.exceptionOrNull() is UnsupportedOperationException)

        val calls = mutableListOf<String>()
        val minimalPanes = object : TerminalPanes {
            override val available = flowOf(true)
            override suspend fun panes(machineId: String) = PanesResponse()
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?): NewPaneTab {
                calls += "$machineId|$workspaceId|$kind|$cwd"
                return NewPaneTab("p1", "pane:p1", "t1")
            }
        }
        assertFalse(minimalPanes.opensInFolder("m1"))
        val tab = minimalPanes.openInFolder("m1", "/repo/src", "ws-1")
        assertEquals("pane:p1", tab.terminal)
        assertEquals(listOf("m1|ws-1|null|/repo/src"), calls)
    }
}
