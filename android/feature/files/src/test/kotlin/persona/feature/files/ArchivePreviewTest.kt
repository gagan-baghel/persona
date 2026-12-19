package persona.feature.files

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.SessionArchiveEntry
import persona.core.contracts.api.SessionArchiveListing
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitShow
import persona.core.contracts.api.SessionGitStatus
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.File

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ArchivePreviewTest {

    @Test fun matchesSupportedArchiveFormatsAndExcludesOfficeAndIWork() {
        val supported = listOf(
            "release.zip",
            "RELEASE.ZIP",
            "/tmp/archive.tar",
            "bundle.tar.gz",
            "bundle.tgz",
            "bundle.tar.bz2",
            "bundle.tbz2",
            "bundle.tbz",
            "bundle.tar.xz",
            "bundle.txz",
            "bundle.tar.zst",
            "bundle.tzst",
            "backup.7z",
            "photos.rar",
            "server.log.gz",
            "dump.sql.bz2",
            "image.raw.xz",
            "trace.json.zst",
        )
        for (name in supported) {
            assertTrue("Expected supported archive: $name", ArchiveFileType.matches(name))
        }

        val excludedDocuments = listOf(
            "report.docx", "macro.docm", "template.dotx",
            "deck.pptx", "macro.pptm", "show.ppsx", "template.potx",
            "sheet.xlsx", "macro.xlsm", "binary.xlsb",
            "doc.odt", "sheet.ods", "slides.odp",
            "memo.pages", "budget.numbers", "talk.key",
        )
        for (name in excludedDocuments) {
            assertFalse("Office/iWork ZIP container must not open as archive: $name", ArchiveFileType.matches(name))
        }

        val nonArchives = listOf("", "/", "folder/", "README.md", "/dir.zip/readme.txt", ".tar.gz")
        for (name in nonArchives) {
            assertFalse("Expected non-archive: $name", ArchiveFileType.matches(name))
        }
    }

    @Test fun buildsTreeWithSynthesizedParentsNaturalSortAutoExpandAndFilter() {
        val entries = listOf(
            SessionArchiveEntry("pkg/src/file10.kt", "file10.kt", isDir = false, size = 100, sizeKnown = true),
            SessionArchiveEntry("pkg/src/file2.kt", "file2.kt", isDir = false, size = 200, sizeKnown = true),
            SessionArchiveEntry("pkg/src/File1.kt", "File1.kt", isDir = false, size = 300, sizeKnown = true),
            SessionArchiveEntry("pkg/docs/guide.md", "guide.md", isDir = false, size = 400, sizeKnown = true),
            SessionArchiveEntry("pkg/README.md", "README.md", isDir = false, size = 50, sizeKnown = true),
            SessionArchiveEntry("pkg/src/file2.kt", "file2.kt", isDir = false, size = 999, sizeKnown = true), // duplicate ignored
        )
        val tree = ArchiveTree.build(entries)
        assertEquals(5, tree.files)
        assertEquals(3, tree.folders) // pkg, pkg/docs, pkg/src synthesized
        assertEquals(setOf("pkg"), tree.defaultExpanded)

        // With lone top-level folder auto-expanded: pkg, pkg/docs, pkg/src, pkg/README.md (folders first, natural order)
        val defaultRows = tree.flatten(tree.defaultExpanded).map { tree.nodes[it].path }
        assertEquals(listOf("pkg", "pkg/docs", "pkg/src", "pkg/README.md"), defaultRows)

        // Expand all verifies natural numeric sort: File1.kt < file2.kt < file10.kt
        val allRows = tree.flatten(tree.folderPaths).map { tree.nodes[it].path }
        assertEquals(
            listOf(
                "pkg",
                "pkg/docs",
                "pkg/docs/guide.md",
                "pkg/src",
                "pkg/src/File1.kt",
                "pkg/src/file2.kt",
                "pkg/src/file10.kt",
                "pkg/README.md",
            ),
            allRows,
        )

        // Filtering preserves ancestors even when collapsed
        val filtered = tree.flatten(emptySet(), "file2").map { tree.nodes[it].path }
        assertEquals(listOf("pkg", "pkg/src", "pkg/src/file2.kt"), filtered)
    }

    @Test fun multiRootArchiveDoesNotAutoExpand() {
        val tree = ArchiveTree.build(
            listOf(
                SessionArchiveEntry("a/one.txt", "one.txt", size = 10, sizeKnown = true),
                SessionArchiveEntry("b/two.txt", "two.txt", size = 20, sizeKnown = true),
            ),
        )
        assertTrue(tree.defaultExpanded.isEmpty())
        assertEquals(listOf("a", "b"), tree.flatten(tree.defaultExpanded).map { tree.nodes[it].path })
    }

    @Test fun largeArchive10000EntriesBuildsFlattensAndFiltersQuickly() {
        val entries = ArrayList<SessionArchiveEntry>(10_000)
        for (i in 0 until 10_000) {
            val dir = "bundle/dir_${i / 100}"
            entries.add(
                SessionArchiveEntry(
                    path = "$dir/item_$i.log",
                    name = "item_$i.log",
                    isDir = false,
                    size = (i + 1).toLong() * 128L,
                    sizeKnown = true,
                ),
            )
        }
        val startMs = System.nanoTime() / 1_000_000L
        val tree = ArchiveTree.build(entries)
        val expanded = tree.folderPaths
        val all = tree.flatten(expanded)
        val filtered = tree.flatten(emptySet(), "item_9999")
        val elapsedMs = System.nanoTime() / 1_000_000L - startMs

        assertEquals(10_000, tree.files)
        assertEquals(101, tree.folders) // bundle + 100 subdirs
        assertEquals(10_101, all.size)
        assertEquals(listOf("bundle", "bundle/dir_99", "bundle/dir_99/item_9999.log"), filtered.map { tree.nodes[it].path })
        assertTrue("10,000-entry archive build/flatten/filter took ${elapsedMs}ms", elapsedMs < 3_000L)
    }

    @Test fun errorMappingCoversAllCodesAndNeverLeaksRawCodesOrRpcNames() {
        val resources = ApplicationProvider.getApplicationContext<Context>().resources
        fun failure(status: Int, code: String? = null, msg: String = "err", userMsg: String? = null) =
            HubFailure(HubError.Protocol, message = msg, status = status, code = code, userMessage = userMsg)

        // Fallback cases for listing
        assertNull(ArchiveProblem.of(failure(409, "node_outdated"), listing = true))
        assertNull(ArchiveProblem.of(failure(404, null), listing = true))
        assertNull(ArchiveProblem.of(UnsupportedOperationException("archive list"), listing = true))
        // Non-listing node_outdated stays a plain error (no fallback)
        assertTrue(ArchiveProblem.of(failure(409, "node_outdated"), listing = false) is ArchiveProblem.Failed)

        val mapped = listOf(
            failure(422, "archive_encrypted") to ArchiveProblem.Encrypted,
            failure(422, "archive_corrupt") to ArchiveProblem.Corrupt,
            failure(415, "archive_unsupported") to ArchiveProblem.Unsupported,
            failure(413, "archive_too_large") to ArchiveProblem.ArchiveTooLarge,
            failure(422, "archive_symlink") to ArchiveProblem.Symlink,
            failure(400, "archive_invalid_entry") to ArchiveProblem.InvalidEntry,
            failure(404, "not_found") to ArchiveProblem.NotFound,
            failure(409, "file_changed") to ArchiveProblem.Changed,
        )
        val forbidden = listOf(
            "archive_encrypted", "archive_corrupt", "archive_unsupported", "archive_too_large",
            "archive_symlink", "archive_invalid_entry", "node_outdated", "file_changed", "not_found",
            "file.archive_list", "file.archive_entry", "/api/v1/",
        )
        for ((err, expected) in mapped) {
            val actual = ArchiveProblem.of(err, listing = true)
            assertEquals(expected, actual)
            val title = resources.getString(actual!!.titleRes)
            val detail = actual.message(resources)
            for (token in forbidden) {
                assertFalse("Title leaked $token: $title", title.lowercase().contains(token))
                assertFalse("Detail leaked $token: $detail", detail.lowercase().contains(token))
            }
        }
        assertEquals(ArchiveProblem.EntryTooLarge, ArchiveProblem.of(failure(413, "archive_too_large"), listing = false))
        assertTrue(ArchiveProblem.Changed.reloadArchive)
        assertFalse(ArchiveProblem.NotFound.canDownloadArchive)

        // Raw code or internal RPC in generic failure detail must be stripped
        val leakedRpc = ArchiveProblem.of(
            failure(502, "unknown", msg = "rpc file.archive_list failed with archive_corrupt", userMsg = "file.archive_list failed"),
            listing = true,
        )
        assertNotNull(leakedRpc)
        val sanitizedMessage = leakedRpc!!.message(resources)
        assertFalse(sanitizedMessage.contains("file.archive_list"))
        assertFalse(sanitizedMessage.contains("archive_corrupt"))
    }

    @Test fun entryBlockingAndTextDecoding() {
        val max = 50L shl 20
        val symlink = ArchiveTreeNode("a/link", "link", isDir = false, symlink = true, linkTarget = "../etc/passwd")
        val encrypted = ArchiveTreeNode("a/sec.txt", "sec.txt", isDir = false, encrypted = true, size = 10, sizeKnown = true)
        val huge = ArchiveTreeNode("a/big.bin", "big.bin", isDir = false, size = max + 1, sizeKnown = true)
        val ok = ArchiveTreeNode("a/ok.txt", "ok.txt", isDir = false, size = 1024, sizeKnown = true)
        assertEquals(ArchiveEntryBlock.Symlink("../etc/passwd"), ArchiveEntryBlock.of(symlink, max))
        assertEquals(ArchiveEntryBlock.Encrypted, ArchiveEntryBlock.of(encrypted, max))
        assertEquals(ArchiveEntryBlock.TooLarge(max), ArchiveEntryBlock.of(huge, max))
        assertNull(ArchiveEntryBlock.of(ok, max))

        assertEquals("hello", decodeArchivePreviewText("hello".toByteArray()))
        assertNull(decodeArchivePreviewText(byteArrayOf(0x41, 0x00, 0x42)))
        assertNull(decodeArchivePreviewText(byteArrayOf(0xFF.toByte(), 0xFE.toByte())))
        assertNotNull(prettyArchiveJson("""{"a":1,"b":[2,3]}"""))
        assertNull(prettyArchiveJson("not json"))
    }

    @Test fun controllerFallsBackOnOlderHubAndNodeOutdatedAndPreservesTreeStateAcrossEntryPreview() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val api = FakeArchiveSessionFiles()

        // 1. Older hub without file_archive capability -> never calls archiveList
        api.supportsArchive = false
        val olderController = FilesController(api, "mac", "/repo", this, computeDispatcher = dispatcher)
        olderController.push(FileSelection.File("/repo/bundle.zip"))
        advanceUntilIdle()
        assertEquals(0, api.archiveListCalls)
        assertNull(olderController.state.value.archive)
        assertEquals("/repo/bundle.zip", olderController.state.value.content?.path)

        // 2. Hub supports file_archive, but node answers 409 node_outdated -> silent fallback to filePreview
        api.supportsArchive = true
        api.archiveListError = HubFailure(HubError.Protocol, status = 409, code = "node_outdated")
        val outdatedController = FilesController(api, "mac", "/repo", this, computeDispatcher = dispatcher)
        outdatedController.push(FileSelection.File("/repo/outdated.zip"))
        advanceUntilIdle()
        assertEquals(1, api.archiveListCalls)
        assertNull(outdatedController.state.value.archive)
        assertEquals("/repo/outdated.zip", outdatedController.state.value.content?.path)

        // 3. Office document (.docx) never invokes archiveList even when hub supports file_archive
        api.archiveListError = null
        api.archiveListCalls = 0
        outdatedController.push(FileSelection.File("/repo/spec.docx"))
        advanceUntilIdle()
        assertEquals(0, api.archiveListCalls)

        // 4. Supported archive opens tree, preserves expanded/filter/scroll across single-entry preview and Back
        val controller = FilesController(api, "mac", "/repo", this, computeDispatcher = dispatcher)
        controller.push(FileSelection.File("/repo/app.tar.gz"))
        advanceUntilIdle()
        assertEquals(1, api.archiveListCalls)
        val initial = requireNotNull(controller.state.value.archive)
        assertFalse(initial.loading)
        assertEquals(setOf("app"), initial.expanded)

        controller.setAllArchiveFolders(true)
        controller.setArchiveFilter("notes")
        controller.saveArchiveScroll(index = 4, offset = 28)
        advanceUntilIdle()

        val filteredArchive = requireNotNull(controller.state.value.archive)
        val notesNode = filteredArchive.tree!!.nodes.first { it.path == "app/docs/notes.md" }
        controller.openArchiveEntry(notesNode)
        advanceUntilIdle()
        assertTrue(controller.state.value.selection is FileSelection.ArchiveEntry)

        // Back returns to archive tree with NO second archiveList call and full state preserved
        assertTrue(controller.back())
        advanceUntilIdle()
        assertEquals(1, api.archiveListCalls)
        val restored = requireNotNull(controller.state.value.archive)
        assertEquals("notes", restored.filter)
        assertEquals(4, restored.scrollIndex)
        assertEquals(28, restored.scrollOffset)
        assertTrue("app/docs" in restored.expanded)

        // Reload from entry pops entry and refreshes archive listing
        controller.openArchiveEntry(notesNode)
        advanceUntilIdle()
        controller.reloadArchiveFromEntry()
        advanceUntilIdle()
        assertEquals(2, api.archiveListCalls)
        assertTrue(controller.state.value.selection is FileSelection.File)
    }

    @Test fun archiveEntryCacheClearsTempFiles() {
        val root = File.createTempFile("archive-cache-test-", "").apply {
            val _ = delete()
            val _ = mkdirs()
        }
        try {
            val f = ArchiveEntryCache.entryFile(root, "/repo/a.zip", "src/main.kt", "rev1", "main.kt")
            f.writeText("fun main() {}")
            assertTrue(f.exists())
            ArchiveEntryCache.clear(root)
            assertFalse(f.exists())
            assertFalse(ArchiveEntryCache.directory(root).exists())
        } finally {
            val _ = root.deleteRecursively()
        }
    }
}

private class FakeArchiveSessionFiles : SessionFiles {
    var supportsArchive: Boolean = true
    var archiveListCalls: Int = 0
    var archiveListError: Throwable? = null

    override fun previewsArchives(machineId: String): Boolean = supportsArchive

    override suspend fun archiveList(machineId: String, cwd: String, path: String): SessionArchiveListing {
        archiveListCalls += 1
        archiveListError?.let { throw it }
        return SessionArchiveListing(
            path = path,
            name = FilesPaths.name(path),
            format = "tar.gz",
            size = 20_480L,
            revision = "rev-1",
            totalEntries = 2,
            unsafeEntries = 0,
            maxEntryBytes = 50L shl 20,
            entries = listOf(
                SessionArchiveEntry("app/docs/notes.md", "notes.md", isDir = false, size = 64, sizeKnown = true, mime = "text/markdown"),
                SessionArchiveEntry("app/src/main.kt", "main.kt", isDir = false, size = 128, sizeKnown = true, mime = "text/plain"),
            ),
        )
    }

    override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
    override suspend fun file(machineId: String, cwd: String, path: String) =
        SessionFileContent(path = path, name = FilesPaths.name(path), size = 1024, mime = "application/zip", stream = true)
    override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(isRepo = false)
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
}
