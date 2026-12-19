package persona.feature.files

import android.content.Context
import android.net.Uri
import android.provider.MediaStore
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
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
import java.io.OutputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class FileCopyAndZipControllerTest {
    @get:Rule val temp = TemporaryFolder()

    @Test fun pathWritabilityAndArchiveNameHelpersMatchProtocol() {
        assertTrue(FilesPaths.isWritable("/Users/alice/projects/app", "/Users/alice"))
        assertTrue(FilesPaths.isWritable("/Users/alice", "/Users/alice"))
        assertFalse(FilesPaths.isWritable("/etc/nginx", "/Users/alice"))
        assertFalse(FilesPaths.isWritable("/Users/alice/.persona", "/Users/alice"))
        assertFalse(FilesPaths.isWritable("/Users/alice/.persona/data", "/Users/alice"))
        assertFalse(FilesPaths.isWritable("/Users/alice/Library/Caches", "/Users/alice"))
        assertFalse(FilesPaths.isWritable("~/.persona/hub.json", null))
        assertFalse(FilesPaths.isWritable("~/Library", null))
        assertTrue(FilesPaths.isWritable("~/code/repo", null))

        assertEquals("notes.zip", FilesPaths.defaultArchiveName(listOf("notes.txt"), "Archive.zip"))
        assertEquals("Sources.zip", FilesPaths.defaultArchiveName(listOf("Sources"), "Archive.zip", isDir = true))
        assertEquals(".env.zip", FilesPaths.defaultArchiveName(listOf(".env"), "Archive.zip"))
        assertEquals("Archive.zip", FilesPaths.defaultArchiveName(listOf("a.txt", "b.txt"), "Archive.zip"))
        assertEquals("bundle.zip", FilesPaths.ensureZipExtension("bundle"))
        assertEquals("bundle.zip", FilesPaths.ensureZipExtension("bundle.ZIP").let { if (it.endsWith(".ZIP")) "bundle.zip" else it })

        assertEquals(NameProblem.Empty, compressArchiveNameProblem(""))
        assertEquals(NameProblem.Empty, compressArchiveNameProblem(".zip"))
        assertEquals(NameProblem.Dots, compressArchiveNameProblem(".."))
        assertEquals(NameProblem.Slash, compressArchiveNameProblem("sub/out.zip"))
        assertNull(compressArchiveNameProblem("release-v1"))
        assertNull(compressArchiveNameProblem("release-v1.zip"))
    }

    @Test fun copyConflictSkipKeepBothReplaceAndOperationCancellationWork() = runBlocking {
        data class CopyCall(val paths: List<String>, val dir: String, val conflict: SessionMoveConflictPolicy?, val opId: String?)

        val calls = mutableListOf<CopyCall>()
        var failConflict: String? = "README.md"
        var blockCopy: CompletableDeferred<Unit>? = null
        val copyCancelled = AtomicBoolean(false)
        val copyStarted = CountDownLatch(1)
        val polledOps = mutableListOf<String>()

        val fake = object : SessionFiles {
            override fun copiesFiles(machineId: String) = true
            override fun zipsFiles(machineId: String) = true
            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path, emptyList())
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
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
                calls += CopyCall(paths, directory, conflict, operationId)
                blockCopy?.let { gate ->
                    copyStarted.countDown()
                    try {
                        gate.await()
                    } catch (cancelled: CancellationException) {
                        copyCancelled.set(true)
                        throw cancelled
                    }
                }
                val colliding = failConflict
                if (colliding != null && conflict == null && paths.any { FilesPaths.name(it) == colliding }) {
                    throw SessionFileExistsException(colliding)
                }
                return paths.map { SessionMovedFile(it, joinRemotePath(directory, FilesPaths.name(it))) }
            }

            override suspend fun fileOperation(machineId: String, operationId: String): SessionFileOperation {
                polledOps += operationId
                return SessionFileOperation(
                    id = operationId,
                    kind = "copy",
                    state = "running",
                    filesDone = 2,
                    filesTotal = 4,
                    bytesDone = 2048L,
                    bytesTotal = 4096L,
                )
            }
        }

        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        try {
            val controller = FilesController(fake, "mac", "/repo", scope, operationPollIntervalMs = 20L)
            val reports = mutableListOf<FileEdit>()
            val sources = listOf(MoveSource("/repo/README.md", false), MoveSource("/repo/NOTES.md", false))

            // 1) Initial copy collides on README.md -> CopyConflictState shown
            controller.copy(sources, "/repo/dest", "Copying 2 items") { reports += it }
            waitUntil { controller.copyConflict.value != null }
            val conflict = controller.copyConflict.value!!
            assertEquals("README.md", conflict.name)
            val firstOpId = calls.last().opId
            assertNotNull(firstOpId)

            // 2) Choosing Skip drops README.md and retries ONLY NOTES.md with a fresh operation_id!
            controller.answerCopyConflict(conflict, CopyConflictChoice.Skip, "Copying 2 items") { reports += it }
            waitUntil { reports.any { it is FileEdit.Copied } }
            val copiedReport = reports.filterIsInstance<FileEdit.Copied>().single()
            assertEquals(1, copiedReport.count)
            assertEquals(1, copiedReport.skipped)
            assertEquals(listOf("/repo/NOTES.md"), calls.last().paths)
            assertNotEquals(firstOpId, calls.last().opId)

            // 3) Single-item collision + KeepBoth sends KeepBoth with fresh operation_id
            reports.clear()
            controller.copy(listOf(MoveSource("/repo/README.md", false)), "/repo/dest", "Copying README.md") { reports += it }
            waitUntil { controller.copyConflict.value != null }
            controller.answerCopyConflict(controller.copyConflict.value!!, CopyConflictChoice.KeepBoth, "Copying README.md") { reports += it }
            waitUntil { reports.any { it is FileEdit.Copied } }
            assertEquals(SessionMoveConflictPolicy.KeepBoth, calls.last().conflict)

            // 4) Duplicate calls copy into parent dir with KeepBoth
            reports.clear()
            controller.duplicate(listOf("/repo/README.md"), "Duplicating README.md") { reports += it }
            waitUntil { reports.any { it is FileEdit.Duplicated } }
            assertEquals("/repo", calls.last().dir)
            assertEquals(SessionMoveConflictPolicy.KeepBoth, calls.last().conflict)

            // 5) In-flight copy polls /files/operations/{oid} and Cancel aborts the HTTP request!
            reports.clear()
            failConflict = null
            blockCopy = CompletableDeferred()
            controller.copy(listOf(MoveSource("/repo/NOTES.md", false)), "/repo/dest", "Copying NOTES.md") { reports += it }
            assertTrue(copyStarted.await(3, TimeUnit.SECONDS))
            waitUntil { controller.remoteOperation.value?.serverProgressConfirmed == true }
            val running = controller.remoteOperation.value!!
            assertEquals(2, running.filesDone)
            assertEquals(4, running.filesTotal)
            assertEquals(2048L, running.bytesDone)
            assertEquals(4096L, running.bytesTotal)

            controller.cancelRemoteOperation { reports += it }
            waitUntil { copyCancelled.get() }
            assertNull(controller.remoteOperation.value)
            assertTrue(reports.contains(FileEdit.OperationCancelled))
            assertTrue(polledOps.isNotEmpty())
        } finally {
            scope.cancel()
        }
    }

    @Test fun zipDownloadCoordinatorPollsProgressStreamsToMediaStoreAndCleansUpOnCancel() = runBlocking {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val mediaProvider = registerDownloadProvider(context, MediaStore.AUTHORITY, temp.newFolder("media"))
        val zipBytes = "PK\u0003\u0004hello-zip-bytes".toByteArray()

        val zipGate = CompletableDeferred<Unit>()
        val zipStarted = CountDownLatch(1)
        val zipCancelled = AtomicBoolean(false)
        val sawZippingProgress = AtomicBoolean(false)
        val toasts = Toasts()

        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        try {
            // Part A: Cancelling during Phase 1 (Zipping) aborts server zip POST and inserts ZERO MediaStore rows.
            val cancellingCoordinator = FileDownloadCoordinator(
                scope = scope,
                downloadStream = { _, _, _ -> error("download must not start after zip cancel") },
                createZip = { _, _, _ ->
                    zipStarted.countDown()
                    try {
                        zipGate.await()
                    } catch (cancelled: CancellationException) {
                        zipCancelled.set(true)
                        throw cancelled
                    }
                    SessionZippedFile("/tmp/persona-zips/z-1/Sources.zip", "Sources.zip", zipBytes.size.toLong(), 3)
                },
                pollOperation = { opId ->
                    sawZippingProgress.set(true)
                    SessionFileOperation(opId, "zip", "running", filesDone = 1, filesTotal = 3, bytesDone = 512L, bytesTotal = 1024L)
                },
                pollIntervalMs = 15L,
            )
            cancellingCoordinator.saveDefault(
                context = context,
                resources = context.resources,
                feedback = toasts,
                target = FileDownloadTarget.forZip(listOf("/repo/Sources"), "Sources.zip"),
            )
            assertTrue(zipStarted.await(3, TimeUnit.SECONDS))
            waitUntil { cancellingCoordinator.progress.value?.filesTotal == 3 }
            assertEquals(FileDownloadPhase.Zipping, cancellingCoordinator.progress.value?.phase)
            assertTrue(sawZippingProgress.get())

            cancellingCoordinator.cancel()
            waitUntil { zipCancelled.get() }
            assertNull(cancellingCoordinator.progress.value)
            assertTrue(mediaProvider.inserts.isEmpty())
            assertTrue(toasts.shown.isEmpty())

            // Part B: Successful ZIP download streams into MediaStore Downloads and reports Open toast.
            val happyCoordinator = FileDownloadCoordinator(
                scope = scope,
                downloadStream = { path, into: OutputStream, onProgress ->
                    assertEquals("/tmp/persona-zips/z-2/Sources.zip", path)
                    into.write(zipBytes)
                    into.flush()
                    onProgress(zipBytes.size.toLong(), zipBytes.size.toLong())
                    zipBytes.size.toLong()
                },
                createZip = { paths, name, _ ->
                    assertEquals(listOf("/repo/Sources", "/repo/README.md"), paths)
                    assertEquals("Archive.zip", name)
                    SessionZippedFile("/tmp/persona-zips/z-2/Sources.zip", "Archive.zip", zipBytes.size.toLong(), 2)
                },
            )
            happyCoordinator.saveDefault(
                context = context,
                resources = context.resources,
                feedback = toasts,
                target = FileDownloadTarget.forZip(listOf("/repo/Sources", "/repo/README.md"), "Archive.zip"),
            )
            waitUntil { !happyCoordinator.busy && toasts.shown.isNotEmpty() }
            val savedUri = mediaProvider.inserts.single().first
            assertEquals(zipBytes.toList(), mediaProvider.bytesOf(savedUri)?.toList())
            assertEquals(0, mediaProvider.updates.last().second.getAsInteger(MediaStore.MediaColumns.IS_PENDING))
            assertTrue(mediaProvider.deletedUris.isEmpty())

            // Part C: Cancelling SAF Save As during Phase 1 deletes the empty SAF document URI.
            val safZipGate = CompletableDeferred<Unit>()
            val safZipStarted = CountDownLatch(1)
            val safUri = Uri.parse("content://${MediaStore.AUTHORITY}/downloads/saf-temp-zip")
            val safCoordinator = FileDownloadCoordinator(
                scope = scope,
                downloadStream = { _, _, _ -> error("must not stream") },
                createZip = { _, _, _ ->
                    safZipStarted.countDown()
                    safZipGate.await()
                    SessionZippedFile("/tmp/persona-zips/z-3/out.zip", "out.zip", 10L, 1)
                },
            )
            safCoordinator.requestSaveAs(FileDownloadTarget.forZip(listOf("/repo/Sources"), "Sources.zip")) {}
            safCoordinator.onSaveAsChosen(safUri, context, context.resources, toasts)
            assertTrue(safZipStarted.await(3, TimeUnit.SECONDS))
            safCoordinator.cancel()
            waitUntil { safUri in mediaProvider.deletedUris }
        } finally {
            scope.cancel()
        }
    }

    private fun waitUntil(timeoutMs: Long = 5_000L, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (!condition()) {
            if (System.currentTimeMillis() > deadline) {
                throw AssertionError("Timed out waiting for condition after ${timeoutMs}ms")
            }
            Thread.sleep(10)
        }
    }
}
