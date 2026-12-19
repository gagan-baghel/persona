package persona.feature.files

import android.content.ActivityNotFoundException
import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.content.pm.ProviderInfo
import android.database.Cursor
import android.net.Uri
import android.os.Environment
import android.os.ParcelFileDescriptor
import android.provider.MediaStore
import androidx.core.content.FileProvider
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowContentResolver
import persona.core.contracts.api.SessionFileContent
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.concurrent.atomic.AtomicInteger

/** Fake MediaStore / SAF [ContentProvider] recording inserts, updates, deletes and streamed bytes on disk. */
internal class RecordingDownloadProvider(private val rootDir: File) : ContentProvider() {
    data class InsertedRow(val collection: Uri, val values: ContentValues)

    private var nextId = 1
    val inserts = mutableListOf<Pair<Uri, InsertedRow>>()
    val updates = mutableListOf<Pair<Uri, ContentValues>>()
    val deletedUris = mutableListOf<Uri>()
    private val files = LinkedHashMap<Uri, File>()

    override fun onCreate(): Boolean = true

    override fun insert(uri: Uri, values: ContentValues?): Uri {
        val id = nextId++
        val itemUri = uri.buildUpon().appendPath(id.toString()).build()
        val copy = ContentValues(values ?: ContentValues())
        inserts += itemUri to InsertedRow(uri, copy)
        val _ = rootDir.mkdirs()
        files[itemUri] = File(rootDir, "item-$id.bin")
        return itemUri
    }

    override fun openFile(uri: Uri, mode: String): ParcelFileDescriptor {
        val _ = rootDir.mkdirs()
        val backing = files.getOrPut(uri) { File(rootDir, "doc-${files.size + 1}.bin") }
        val flags = ParcelFileDescriptor.MODE_READ_WRITE or ParcelFileDescriptor.MODE_CREATE or ParcelFileDescriptor.MODE_TRUNCATE
        return ParcelFileDescriptor.open(backing, flags)
    }

    override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?): Int {
        updates += uri to ContentValues(values ?: ContentValues())
        return 1
    }

    override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?): Int {
        deletedUris += uri
        val removed = files.remove(uri)
        val _ = removed?.delete()
        return 1
    }

    override fun query(
        uri: Uri,
        projection: Array<out String>?,
        selection: String?,
        selectionArgs: Array<out String>?,
        sortOrder: String?,
    ): Cursor? = null

    override fun getType(uri: Uri): String? = null

    fun bytesOf(uri: Uri): ByteArray? = files[uri]?.takeIf(File::isFile)?.readBytes()
}

internal fun registerDownloadProvider(context: Context, authority: String, rootDir: File): RecordingDownloadProvider =
    RecordingDownloadProvider(rootDir).also { provider ->
        provider.attachInfo(context, ProviderInfo().apply { this.authority = authority })
        ShadowContentResolver.registerProviderInternal(authority, provider)
    }

internal fun registerFilesShareProvider(context: Context) {
    val cache = FileProvider::class.java.getDeclaredField("sCache").apply { isAccessible = true }.get(null) as MutableMap<*, *>
    cache.clear()
    val provider = Robolectric.buildContentProvider(FilesShareProvider::class.java).create().get()
    val _ = provider.delete(Uri.parse("content://${context.packageName}.files.share/files_share/none"), null, null)
}

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class FileDownloadTest {
    private lateinit var context: Context
    private lateinit var tempDir: File
    private lateinit var mediaProvider: RecordingDownloadProvider

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        tempDir = kotlin.io.path.createTempDirectory("file-download-test").toFile()
        val _ = context.cacheDir.deleteRecursively()
        val _ = context.cacheDir.mkdirs()
        mediaProvider = registerDownloadProvider(context, MediaStore.AUTHORITY, File(tempDir, "mediastore"))
        registerFilesShareProvider(context)
    }

    @After
    fun tearDown() {
        val _ = tempDir.deleteRecursively()
        val _ = context.cacheDir.deleteRecursively()
    }

    @Test
    fun sanitizeFileNameStripsPathsIllegalCharactersControlBytesAndCapsUtf8LengthPreservingExtension() {
        assertEquals(
            "a_b_c__d_e_f_g.pdf",
            FileDownload.sanitizeFileName("../../secret/dir\\a:b*c?\"d<e>f|g.pdf"),
        )
        assertEquals("clean_file.txt", FileDownload.sanitizeFileName("\u0000\u0007..clean:file\u007F.txt"))
        assertEquals("download", FileDownload.sanitizeFileName("..."))
        assertEquals("download", FileDownload.sanitizeFileName("   /\\  "))

        // Multi-byte CJK + 4-byte emoji truncation stays <= 180 UTF-8 bytes without splitting surrogate pairs or losing .docx.
        val longCjkAndEmoji = "报告🙂".repeat(30) + ".docx"
        val cleaned = FileDownload.sanitizeFileName(longCjkAndEmoji)
        val utf8 = cleaned.toByteArray(StandardCharsets.UTF_8)
        assertTrue("UTF-8 bytes=${utf8.size}", utf8.size <= FileDownload.MAX_FILENAME_UTF8_BYTES)
        assertTrue(cleaned.endsWith(".docx"))
        assertEquals(cleaned, String(utf8, StandardCharsets.UTF_8))
        assertFalse(cleaned.any { Character.isSurrogate(it) && !cleaned.codePoints().anyMatch { cp -> cp > 0xFFFF } })
    }

    @Test
    fun rawWholeCachesStreamDirectlyWithZeroNetworkTrafficAcrossAllSupportedCacheFolders() = runBlocking {
        val rawBytes = ByteArray(150_000) { ((it * 31) and 0xFF).toByte() }
        for (folder in FileDownload.RAW_CACHE_FOLDERS) {
            val _ = context.cacheDir.deleteRecursively()
            val path = "/workspace/sample-$folder.bin"
            val name = "sample-$folder.bin"
            val rev = "rev-1"
            val cacheFolder = File(context.cacheDir, folder)
            val _ = cacheFolder.mkdirs()
            val cacheFile = File(cacheFolder, AudioFiles.cacheName(path, rawBytes.size.toLong(), name, rev))
            cacheFile.writeBytes(rawBytes)

            val content = SessionFileContent(path, name, size = rawBytes.size.toLong(), revision = rev, stream = true)
            val target = FileDownloadTarget.from(content)
            var backendCalls = 0
            val progress = mutableListOf<Pair<Long, Long>>()
            val out = ByteArrayOutputStream()
            val written = FileDownload.streamToOutput(
                cacheDir = context.cacheDir,
                target = target,
                into = out,
                download = { _, _, _ ->
                    backendCalls++
                    error("Should have reused local whole cache in $folder")
                },
                onProgress = { done, total -> progress += done to total },
            )
            assertEquals(folder, 0, backendCalls)
            assertEquals(folder, rawBytes.size.toLong(), written)
            assertArrayEquals(folder, rawBytes, out.toByteArray())
            assertEquals(folder, 0L to rawBytes.size.toLong(), progress.first())
            assertEquals(folder, rawBytes.size.toLong() to rawBytes.size.toLong(), progress.last())
        }
    }

    @Test
    fun mismatchedCacheOfficePdfCacheAndTruncatedTextNeverUseCacheAndAlwaysStreamFromBackend() = runBlocking {
        // 1. Cache size mismatch -> must fetch from backend.
        val imgPath = "/workspace/diagram.png"
        val imgCacheDir = File(context.cacheDir, "files-image").apply { val _ = mkdirs() }
        File(imgCacheDir, AudioFiles.cacheName(imgPath, 500L, "diagram.png", "r1")).writeBytes(ByteArray(120))
        val realImgBytes = ByteArray(500) { 0x42 }
        var imgBackendCalls = 0
        val imgOut = ByteArrayOutputStream()
        val _ = FileDownload.streamToOutput(
            cacheDir = context.cacheDir,
            target = FileDownloadTarget.from(SessionFileContent(imgPath, "diagram.png", size = 500L, mime = "image/png", revision = "r1", stream = true)),
            into = imgOut,
            download = { _, into, onProgress ->
                imgBackendCalls++
                into.write(realImgBytes)
                onProgress(realImgBytes.size.toLong(), realImgBytes.size.toLong())
                realImgBytes.size.toLong()
            },
        )
        assertEquals(1, imgBackendCalls)
        assertArrayEquals(realImgBytes, imgOut.toByteArray())

        // 2. Office file: even if files-office has a converted PDF of the exact same byte length, must NEVER reuse it!
        val pptxPath = "/workspace/slides.pptx"
        val convertedPdfBytes = "%PDF-1.7 converted".toByteArray(StandardCharsets.UTF_8)
        val originalPptxBytes = "PK\u0003\u0004original-pptx!".toByteArray(StandardCharsets.UTF_8)
        assertEquals(convertedPdfBytes.size, originalPptxBytes.size)
        val officeCacheDir = File(context.cacheDir, "files-office").apply { val _ = mkdirs() }
        File(officeCacheDir, AudioFiles.cacheName(pptxPath, originalPptxBytes.size.toLong(), "slides.pptx", "r2"))
            .writeBytes(convertedPdfBytes)
        val officeContent = SessionFileContent(
            pptxPath,
            "slides.pptx",
            size = originalPptxBytes.size.toLong(),
            mime = "application/vnd.openxmlformats-officedocument.presentationml.presentation",
            revision = "r2",
            stream = true,
        )
        assertNull(FileDownload.findReusableCacheFile(context.cacheDir, FileDownloadTarget.from(officeContent)))
        var officeBackendCalls = 0
        val savedOffice = FileDownload.saveToMediaStore(
            context = context,
            target = FileDownloadTarget.from(officeContent),
            download = { _, into, onProgress ->
                officeBackendCalls++
                into.write(originalPptxBytes)
                onProgress(originalPptxBytes.size.toLong(), originalPptxBytes.size.toLong())
                originalPptxBytes.size.toLong()
            },
        )
        assertEquals(1, officeBackendCalls)
        assertFalse(savedOffice.inGallery)
        assertArrayEquals(originalPptxBytes, mediaProvider.bytesOf(savedOffice.uri))

        // 3. Truncated text (> 2 MiB preview): both saveToMediaStore and FileShare.share MUST stream the full original file!
        val fullLogBytes = ("0123456789abcdef".repeat(8_000)).toByteArray(StandardCharsets.UTF_8)
        val truncatedContent = SessionFileContent(
            path = "/workspace/server.log",
            name = "server.log",
            size = fullLogBytes.size.toLong(),
            mime = "text/plain",
            text = "truncated-2mb-head",
            truncated = true,
        )
        assertFalse(FileShare.sharesInlineText(truncatedContent))
        var logBackendCalls = 0
        val savedLog = FileDownload.saveToMediaStore(
            context = context,
            target = FileDownloadTarget.from(truncatedContent),
            download = { _, into, onProgress ->
                logBackendCalls++
                into.write(fullLogBytes)
                onProgress(fullLogBytes.size.toLong(), fullLogBytes.size.toLong())
                fullLogBytes.size.toLong()
            },
        )
        assertEquals(1, logBackendCalls)
        assertArrayEquals(fullLogBytes, mediaProvider.bytesOf(savedLog.uri))

        var shareBackendCalls = 0
        val sharedOk = FileShare.share(context, truncatedContent) { _, into ->
            shareBackendCalls++
            into.writeBytes(fullLogBytes)
            fullLogBytes.size.toLong()
        }
        assertTrue(sharedOk)
        assertEquals(1, shareBackendCalls)
        val sharedCachedFile = File(File(context.cacheDir, "files-share"), "server.log")
        assertArrayEquals(fullLogBytes, sharedCachedFile.readBytes())
    }

    @Test
    fun mediaStoreRoutesImagesVideosAndDownloadsAtomicallyAndDeletesPendingPlaceholderOnCancelOrError() = runBlocking {
        val payload = ByteArray(140_000) { (it % 199).toByte() }
        val stream: RemoteStreamDownload = { _, into, onProgress ->
            FileDownload.copyStream(payload.inputStream(), into, payload.size.toLong(), onProgress)
        }

        // Raster image -> MediaStore.Images (Pictures/Persona)
        val imgSaved = FileDownload.saveToMediaStore(
            context,
            FileDownloadTarget("/w/photo.png", "photo.png", payload.size.toLong(), mime = "image/png"),
            stream,
        )
        assertTrue(imgSaved.inGallery)
        val imgInsert = mediaProvider.inserts.last().second
        assertEquals(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, imgInsert.collection)
        assertEquals(Environment.DIRECTORY_PICTURES + "/Persona", imgInsert.values.getAsString(MediaStore.MediaColumns.RELATIVE_PATH))
        assertEquals(1, imgInsert.values.getAsInteger(MediaStore.MediaColumns.IS_PENDING))
        assertEquals(0, mediaProvider.updates.last().second.getAsInteger(MediaStore.MediaColumns.IS_PENDING))
        assertArrayEquals(payload, mediaProvider.bytesOf(imgSaved.uri))

        // Video -> MediaStore.Video (Movies/Persona)
        val vidSaved = FileDownload.saveToMediaStore(
            context,
            FileDownloadTarget("/w/demo.mp4", "demo.mp4", payload.size.toLong(), mime = "video/mp4"),
            stream,
        )
        assertTrue(vidSaved.inGallery)
        val vidInsert = mediaProvider.inserts.last().second
        assertEquals(MediaStore.Video.Media.EXTERNAL_CONTENT_URI, vidInsert.collection)
        assertEquals(Environment.DIRECTORY_MOVIES + "/Persona", vidInsert.values.getAsString(MediaStore.MediaColumns.RELATIVE_PATH))
        assertEquals(0, mediaProvider.updates.last().second.getAsInteger(MediaStore.MediaColumns.IS_PENDING))

        // SVG, PDF, Code, Binary -> MediaStore.Downloads (Download)
        for ((name, mime) in listOf(
            "vector.svg" to "image/svg+xml",
            "manual.pdf" to "application/pdf",
            "App.kt" to "text/plain",
            "firmware.bin" to "application/octet-stream",
        )) {
            val saved = FileDownload.saveToMediaStore(
                context,
                FileDownloadTarget("/w/$name", name, payload.size.toLong(), mime = mime),
                stream,
            )
            assertFalse(name, saved.inGallery)
            val ins = mediaProvider.inserts.last().second
            assertEquals(name, MediaStore.Downloads.EXTERNAL_CONTENT_URI, ins.collection)
            assertEquals(name, Environment.DIRECTORY_DOWNLOADS, ins.values.getAsString(MediaStore.MediaColumns.RELATIVE_PATH))
            assertEquals(name, 0, mediaProvider.updates.last().second.getAsInteger(MediaStore.MediaColumns.IS_PENDING))
        }

        val updatesBeforeFailures = mediaProvider.updates.size

        // Mid-stream exception -> deletes pending MediaStore entry, never flips IS_PENDING = 0.
        try {
            val _ = FileDownload.saveToMediaStore(
                context,
                FileDownloadTarget("/w/broken.pdf", "broken.pdf", 200_000L, mime = "application/pdf"),
                download = { _, into, _ ->
                    into.write(ByteArray(4096))
                    throw IOException("socket reset")
                },
            )
            fail("Expected IOException")
        } catch (_: IOException) {
            // expected
        }
        val failedUri = mediaProvider.inserts.last().first
        assertTrue(failedUri in mediaProvider.deletedUris)
        assertEquals(updatesBeforeFailures, mediaProvider.updates.size)

        // Mid-stream coroutine cancellation -> deletes pending MediaStore entry, propagates CancellationException.
        var jobRef: Job? = null
        var sawCancel = false
        jobRef = CoroutineScope(Dispatchers.Unconfined).launch {
            try {
                val _ = FileDownload.saveToMediaStore(
                    context,
                    FileDownloadTarget("/w/cancelled.pdf", "cancelled.pdf", payload.size.toLong(), mime = "application/pdf"),
                    download = { _, into, onProgress ->
                        FileDownload.copyStream(payload.inputStream(), into, payload.size.toLong()) { done, total ->
                            onProgress(done, total)
                            if (done > 0L) jobRef?.cancel()
                        }
                    },
                )
            } catch (cancelled: CancellationException) {
                sawCancel = true
                throw cancelled
            }
        }
        jobRef.join()
        val cancelledUri = mediaProvider.inserts.last().first
        assertTrue(sawCancel)
        assertTrue(cancelledUri in mediaProvider.deletedUris)
        assertEquals(updatesBeforeFailures, mediaProvider.updates.size)
        assertNull(mediaProvider.bytesOf(cancelledUri))
    }

    @Test
    fun openSavedFileGrantsReadUriPermissionDirectlyAndHandlesMissingViewerGracefully() {
        val uri = Uri.parse("content://media/external/downloads/42")
        assertTrue(FileDownload.openSavedFile(context, uri, "application/pdf"))
        val started = shadowOf(ApplicationProvider.getApplicationContext<android.app.Application>()).nextStartedActivity
        assertEquals(Intent.ACTION_VIEW, started.action)
        assertEquals(uri, started.data)
        assertEquals("application/pdf", started.type)
        assertTrue((started.flags and Intent.FLAG_GRANT_READ_URI_PERMISSION) != 0)

        val noViewerContext = object : ContextWrapper(context) {
            override fun startActivity(intent: Intent?) {
                throw ActivityNotFoundException("No PDF viewer installed")
            }
        }
        assertFalse(FileDownload.openSavedFile(noViewerContext, uri, "application/pdf"))
    }

    @Test
    fun cancellingATransferWhileUnwindingNeverClearsANewerTransfersProgressOrSingleFlightGuard() = runBlocking {
        val scopeJob = SupervisorJob()
        val scope = CoroutineScope(scopeJob + Dispatchers.Default)
        val firstEnteredStream = CompletableDeferred<Unit>()
        val firstHoldInStream = CompletableDeferred<Unit>()
        val firstUnwindingStarted = CompletableDeferred<Unit>()
        val allowFirstToFinishUnwinding = CompletableDeferred<Unit>()
        val secondProgressReported = CompletableDeferred<Unit>()
        val allowSecondToComplete = CompletableDeferred<Unit>()
        val secondPayload = ByteArray(48_000) { (it % 211).toByte() }
        val thirdCalls = AtomicInteger()

        try {
            val coordinator = FileDownloadCoordinator(scope) { path, into, onProgress ->
                when (path) {
                    "/w/first.pdf" -> {
                        onProgress(32_768L, 100_000L)
                        val _ = firstEnteredStream.complete(Unit)
                        try {
                            firstHoldInStream.await()
                            100_000L
                        } finally {
                            // Simulate a cancelled transfer still unwinding cleanup after coordinator.cancel() returned.
                            val _ = firstUnwindingStarted.complete(Unit)
                            // The release gate must stay parked while the test asserts the job is still unwinding.
                            // This finally runs inside the cancelled first job, so a plain cancellable
                            // Deferred.await() resumes with CancellationException immediately under CI load and the
                            // job completes before the assertion at the call site (issue #22149).
                            withContext(NonCancellable) {
                                allowFirstToFinishUnwinding.await()
                            }
                            // A late progress callback from the cancelled transfer must also be ignored.
                            onProgress(65_536L, 100_000L)
                        }
                    }
                    "/w/second.pdf" -> {
                        onProgress(16_384L, secondPayload.size.toLong())
                        val _ = secondProgressReported.complete(Unit)
                        allowSecondToComplete.await()
                        into.write(secondPayload)
                        onProgress(secondPayload.size.toLong(), secondPayload.size.toLong())
                        secondPayload.size.toLong()
                    }
                    else -> {
                        val _ = thirdCalls.incrementAndGet()
                        error("Unexpected concurrent transfer for $path")
                    }
                }
            }

            val firstTarget = FileDownloadTarget("/w/first.pdf", "first.pdf", 100_000L, mime = "application/pdf")
            val secondTarget = FileDownloadTarget("/w/second.pdf", "second.pdf", secondPayload.size.toLong(), mime = "application/pdf")
            val thirdTarget = FileDownloadTarget("/w/third.pdf", "third.pdf", 8_192L, mime = "application/pdf")

            // 1. Start transfer #1 and wait until it is actively streaming.
            coordinator.saveDefault(context, context.resources, null, firstTarget)
            withTimeout(5_000) { firstEnteredStream.await() }
            val firstJob = scopeJob.children.single()
            assertTrue(coordinator.busy)
            assertEquals(FileDownloadProgress("first.pdf", 32_768L, 100_000L), coordinator.progress.value)
            val firstPendingUri = mediaProvider.inserts.single().first

            // 2. Cancel transfer #1; it enters cleanup unwinding but has NOT reached coordinator's finally yet.
            coordinator.cancel()
            assertFalse(coordinator.busy)
            assertNull(coordinator.progress.value)
            withTimeout(5_000) { firstUnwindingStarted.await() }
            assertFalse("transfer #1 must still be unwinding before its finally runs", firstJob.isCompleted)

            // 3. Immediately start transfer #2 while transfer #1 is still unwinding.
            coordinator.saveDefault(context, context.resources, null, secondTarget)
            withTimeout(5_000) { secondProgressReported.await() }
            val secondJob = scopeJob.children.first { it !== firstJob }
            assertTrue(coordinator.busy)
            assertEquals(FileDownloadProgress("second.pdf", 16_384L, secondPayload.size.toLong()), coordinator.progress.value)

            // 4. Let transfer #1 finish unwinding and exit its finally completely.
            val _ = allowFirstToFinishUnwinding.complete(Unit)
            withTimeout(5_000) { firstJob.join() }
            assertTrue(firstJob.isCompleted && firstJob.isCancelled)
            assertTrue(firstPendingUri in mediaProvider.deletedUris)

            // Transfer #2's busy state and progress bar must remain intact, and single-flight must reject transfer #3.
            assertTrue("transfer #2 must stay busy after transfer #1 exits finally", coordinator.busy)
            assertEquals(
                FileDownloadProgress("second.pdf", 16_384L, secondPayload.size.toLong()),
                coordinator.progress.value,
            )
            var saveAsPickerLaunched = false
            coordinator.saveDefault(context, context.resources, null, thirdTarget)
            coordinator.requestSaveAs(thirdTarget) { saveAsPickerLaunched = true }
            coordinator.share(context, context.resources, null, thirdTarget)
            assertEquals(0, thirdCalls.get())
            assertFalse(saveAsPickerLaunched)
            assertEquals(listOf(secondJob), scopeJob.children.toList())

            // 5. Let transfer #2 complete normally and verify state resets cleanly.
            val _ = allowSecondToComplete.complete(Unit)
            withTimeout(5_000) { secondJob.join() }
            assertFalse(coordinator.busy)
            assertNull(coordinator.progress.value)
            val secondSavedUri = mediaProvider.inserts.last().first
            assertArrayEquals(secondPayload, mediaProvider.bytesOf(secondSavedUri))
        } finally {
            scope.cancel()
        }
    }
}
