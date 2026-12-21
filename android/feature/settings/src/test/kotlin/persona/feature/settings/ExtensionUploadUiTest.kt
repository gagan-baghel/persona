package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.awaitCancellation
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.api.ExtensionUploadInput
import persona.core.contracts.api.ExtensionUploadProgress
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewAction
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.contracts.generated.ExtensionUIUpload
import persona.core.designsystem.PersonaTheme
import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ExtensionUploadUiTest {
    @get:Rule val rule = createComposeRule()

    private val uploadSpec = ExtensionUIUpload(
        accept = listOf(".epub", ".txt"),
        maxBytes = 200 * 1024 * 1024,
        maxFiles = 5,
    )

    private fun shelfView(
        title: String = "Bookshelf",
        sectionTitle: String = "Library",
        rowTitle: String = "Imported books",
        rowValue: String = "12",
        noteLabel: String = "Collection tag",
        uploadButton: String = "Import books",
        refreshButton: String = "Refresh list",
    ) = ExtensionView(
        title = title,
        sections = listOf(
            ExtensionViewSection(
                title = sectionTitle,
                items = listOf(
                    ExtensionViewItem(type = "row", title = rowTitle, value = rowValue, icon = "doc"),
                    ExtensionViewItem(type = "field", name = "tag", label = noteLabel, kind = "text", value = ""),
                    ExtensionViewItem(
                        type = "button",
                        title = uploadButton,
                        action = ExtensionViewAction(id = "import", submit = true, upload = true),
                    ),
                    ExtensionViewItem(
                        type = "button",
                        title = refreshButton,
                        action = ExtensionViewAction(id = "refresh", upload = false),
                    ),
                ),
            ),
        ),
    )

    private fun picked(name: String, size: Long = 1024L) = ExtensionPickedFile(
        name = name,
        size = size,
        openInput = { ByteArrayInputStream(ByteArray(size.coerceAtMost(1024L).toInt()) { 0x61 }) },
    )

    private fun captureIfRequested(name: String) {
        val dir = System.getenv("PERSONA_SHOTS") ?: return
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("upload-shot").captureToImage().asAndroidBitmap()
        File(dir).mkdirs()
        File(dir, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun uploadsPickedFilesWithProgressAndSubmitsActionWithUploadIds() {
        val gate = CompletableDeferred<Unit>()
        val started = CompletableDeferred<Unit>()
        val receivedUploads = mutableListOf<List<String>>()
        val receivedValues = mutableListOf<Map<String, String>?>()
        var dark by mutableStateOf(false)
        val api = object : ExtensionApiStub() {
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?) = listOf(
                ExtensionUiPlace(
                    extension = "bookshelf",
                    id = "shelf",
                    title = "Bookshelf",
                    placement = "nav_page",
                    upload = uploadSpec,
                ),
            )

            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?) =
                shelfView()

            override suspend fun uploadUiFiles(
                extension: String,
                ui: String,
                files: List<ExtensionUploadInput>,
                onProgress: (ExtensionUploadProgress) -> Unit,
            ): List<String> {
                onProgress(ExtensionUploadProgress("novel.epub", 0, files.size, 64 * 1024L, 140 * 1024L))
                started.complete(Unit)
                gate.await()
                onProgress(ExtensionUploadProgress("notes.txt", 1, files.size, 140 * 1024L, 140 * 1024L))
                return listOf("up_101", "up_102")
            }

            override suspend fun uiAction(
                extension: String,
                ui: String,
                action: String,
                context: ExtensionUiContext?,
                state: String?,
                values: Map<String, String>?,
                uploads: List<String>?,
            ): ExtensionUiResult {
                receivedUploads += uploads.orEmpty()
                receivedValues += values
                return ExtensionUiResult(view = shelfView(rowValue = "14"), toast = "Imported 2 books")
            }
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalExtensionUploadPicker provides { _, onPicked ->
                    onPicked(listOf(picked("novel.epub", 100 * 1024L), picked("notes.txt", 40 * 1024L)))
                },
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    Box(Modifier.testTag("upload-shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        ExtensionUiPage(api, "bookshelf", "shelf", "Bookshelf", onBack = {})
                    }
                }
            }
        }

        rule.onNodeWithText("Import books").assertIsDisplayed()
        captureIfRequested("extension-upload-360dp-en-light-ready")

        rule.onNode(hasSetTextAction()).performTextInput("Reading")
        rule.onNodeWithText("Import books").performClick()
        rule.waitUntil(5_000) { started.isCompleted }

        rule.onNodeWithTag("extension-upload-progress").assertIsDisplayed()
        rule.onNodeWithTag("extension-upload-progress-title").assertTextContains("Uploading novel.epub", substring = true)
        rule.onNodeWithTag("extension-upload-cancel").assertIsDisplayed()
        captureIfRequested("extension-upload-360dp-en-light-uploading")

        gate.complete(Unit)
        rule.waitUntil(5_000) { receivedUploads.isNotEmpty() }
        rule.onNodeWithText("14").assertIsDisplayed()
        assertEquals(listOf(listOf("up_101", "up_102")), receivedUploads)
        assertEquals(mapOf("tag" to "Reading"), receivedValues.single())
    }

    @Test fun rejectsInvalidFilesLocallyWithoutNetworkAndAllowsSafeRetryAfterFailure() {
        var uploadCalls = 0
        var actionCalls = 0
        var pickerAttempt = 0
        var dark by mutableStateOf(true)
        val api = object : ExtensionApiStub() {
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?) = listOf(
                ExtensionUiPlace("bookshelf", "shelf", "Bookshelf", "nav_page", upload = uploadSpec),
            )

            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?) =
                shelfView()

            override suspend fun uploadUiFiles(
                extension: String,
                ui: String,
                files: List<ExtensionUploadInput>,
                onProgress: (ExtensionUploadProgress) -> Unit,
            ): List<String> {
                uploadCalls++
                if (uploadCalls == 1) throw IOException("connection reset")
                return listOf("up_retry_ok")
            }

            override suspend fun uiAction(
                extension: String,
                ui: String,
                action: String,
                context: ExtensionUiContext?,
                state: String?,
                values: Map<String, String>?,
                uploads: List<String>?,
            ): ExtensionUiResult {
                actionCalls++
                return ExtensionUiResult(view = shelfView(rowValue = "13"))
            }
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalExtensionUploadPicker provides { _, onPicked ->
                    pickerAttempt++
                    when (pickerAttempt) {
                        1 -> onPicked(listOf(picked("archive.pdf", 1024L)))
                        else -> onPicked(listOf(picked("story.epub", 2048L)))
                    }
                },
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    Box(Modifier.testTag("upload-shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        ExtensionUiPage(api, "bookshelf", "shelf", "Bookshelf", onBack = {})
                    }
                }
            }
        }

        rule.onNodeWithText("Import books").assertIsDisplayed()
        // 1) Invalid extension rejected locally: zero upload/action calls, inline localized error shown.
        rule.onNodeWithText("Import books").performClick()
        rule.onNodeWithTag("extension-upload-error").assertIsDisplayed()
        rule.onNodeWithTag("extension-upload-error")
            .assertTextContains("archive.pdf isn't one of the types this page takes (.epub, .txt)", substring = true)
        assertEquals(0, uploadCalls)
        assertEquals(0, actionCalls)
        captureIfRequested("extension-upload-360dp-en-dark-validation-error")

        // 2) Valid file fails over network: error shown, retry succeeds cleanly.
        rule.onNodeWithText("Import books").performClick()
        rule.waitUntil(5_000) { uploadCalls == 1 }
        rule.onNodeWithTag("extension-upload-error").assertIsDisplayed()
        rule.onNodeWithTag("extension-upload-error").assertTextContains("Couldn't upload:", substring = true)
        assertEquals(0, actionCalls)

        rule.onNodeWithText("Import books").performClick()
        rule.waitUntil(5_000) { actionCalls == 1 }
        rule.onNodeWithText("13").assertIsDisplayed()
        rule.onNodeWithTag("extension-upload-error").assertDoesNotExist()
    }

    @Test fun cancellingActiveUploadStopsTransferWithoutCallingActionAndAllowsRetry() {
        val started = CompletableDeferred<Unit>()
        var cancelledCount = 0
        var attempts = 0
        var actionCalls = 0
        val api = object : ExtensionApiStub() {
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?) = listOf(
                ExtensionUiPlace("bookshelf", "shelf", "Bookshelf", "nav_page", upload = uploadSpec),
            )

            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?) =
                shelfView()

            override suspend fun uploadUiFiles(
                extension: String,
                ui: String,
                files: List<ExtensionUploadInput>,
                onProgress: (ExtensionUploadProgress) -> Unit,
            ): List<String> {
                attempts++
                if (attempts == 1) {
                    onProgress(ExtensionUploadProgress("big.epub", 0, 1, 512 * 1024L, 2 * 1024 * 1024L))
                    started.complete(Unit)
                    try {
                        awaitCancellation()
                    } catch (e: kotlinx.coroutines.CancellationException) {
                        cancelledCount++
                        throw e
                    }
                }
                return listOf("up_after_cancel")
            }

            override suspend fun uiAction(
                extension: String,
                ui: String,
                action: String,
                context: ExtensionUiContext?,
                state: String?,
                values: Map<String, String>?,
                uploads: List<String>?,
            ): ExtensionUiResult {
                actionCalls++
                return ExtensionUiResult(view = shelfView(rowValue = "15"))
            }
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalExtensionUploadPicker provides { _, onPicked ->
                    onPicked(listOf(picked("big.epub", 2 * 1024 * 1024L)))
                },
            ) {
                PersonaTheme(reduceMotion = true) {
                    ExtensionUiPage(api, "bookshelf", "shelf", "Bookshelf", onBack = {})
                }
            }
        }

        rule.onNodeWithText("Import books").performClick()
        rule.waitUntil(5_000) { started.isCompleted }
        rule.onNodeWithTag("extension-upload-cancel").performClick()
        rule.waitUntil(5_000) { cancelledCount == 1 }
        rule.onNodeWithTag("extension-upload-progress").assertDoesNotExist()
        rule.onNodeWithTag("extension-upload-error").assertDoesNotExist()
        assertEquals(0, actionCalls)

        // Safe retry immediately after cancel succeeds.
        rule.onNodeWithText("Import books").performClick()
        rule.waitUntil(5_000) { actionCalls == 1 }
        rule.onNodeWithText("15").assertIsDisplayed()
    }

    @Test fun nonUploadActionsRemainUnchangedAndMissingDeclarationShowsUnavailable() {
        var plainActions = 0
        var pickerOpened = false
        val api = object : ExtensionApiStub() {
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?) = emptyList<ExtensionUiPlace>()

            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?) =
                shelfView()

            override suspend fun uiAction(
                extension: String,
                ui: String,
                action: String,
                context: ExtensionUiContext?,
                state: String?,
                values: Map<String, String>?,
            ): ExtensionUiResult {
                plainActions++
                assertEquals("refresh", action)
                return ExtensionUiResult(view = shelfView(rowValue = "12"))
            }
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalExtensionUploadPicker provides { _, _ -> pickerOpened = true },
            ) {
                PersonaTheme(reduceMotion = true) {
                    ExtensionUiPage(api, "bookshelf", "shelf", "Bookshelf", onBack = {})
                }
            }
        }

        rule.onNodeWithText("Refresh list").performClick()
        rule.waitUntil(5_000) { plainActions == 1 }
        assertTrue(!pickerOpened)

        rule.onNodeWithText("Import books").performClick()
        rule.onNodeWithTag("extension-upload-error").assertIsDisplayed()
        rule.onNodeWithTag("extension-upload-error").assertTextContains("This page can't take files here", substring = true)
        assertEquals(1, plainActions)
        assertTrue(!pickerOpened)
    }

    @Test
    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun rendersChineseUploadProgressAndErrorStatesCleanlyAt360dp() {
        val gate = CompletableDeferred<Unit>()
        val started = CompletableDeferred<Unit>()
        var dark by mutableStateOf(true)
        var pickerStep = 0
        val api = object : ExtensionApiStub() {
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?) = listOf(
                ExtensionUiPlace("bookshelf", "shelf", "书架", "nav_page", upload = uploadSpec),
            )

            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?) =
                shelfView(
                    title = "书架",
                    sectionTitle = "藏书",
                    rowTitle = "已导入书籍",
                    rowValue = "12 本",
                    noteLabel = "分类标签",
                    uploadButton = "导入书籍",
                    refreshButton = "刷新列表",
                )

            override suspend fun uploadUiFiles(
                extension: String,
                ui: String,
                files: List<ExtensionUploadInput>,
                onProgress: (ExtensionUploadProgress) -> Unit,
            ): List<String> {
                onProgress(ExtensionUploadProgress("示例读物.epub", 0, files.size, 8 * 1024 * 1024L, 16 * 1024 * 1024L))
                started.complete(Unit)
                gate.await()
                return listOf("up_zh_1")
            }

            override suspend fun uiAction(
                extension: String,
                ui: String,
                action: String,
                context: ExtensionUiContext?,
                state: String?,
                values: Map<String, String>?,
                uploads: List<String>?,
            ): ExtensionUiResult = ExtensionUiResult(
                view = shelfView(
                    title = "书架",
                    sectionTitle = "藏书",
                    rowTitle = "已导入书籍",
                    rowValue = "13 本",
                    noteLabel = "分类标签",
                    uploadButton = "导入书籍",
                    refreshButton = "刷新列表",
                ),
            )
        }

        rule.setContent {
            CompositionLocalProvider(
                LocalExtensionUploadPicker provides { _, onPicked ->
                    pickerStep++
                    when (pickerStep) {
                        1 -> onPicked(listOf(picked("示例读物.epub", 10 * 1024 * 1024L), picked("书单.txt", 6 * 1024 * 1024L)))
                        else -> onPicked(listOf(picked("扫描件.pdf", 4096L)))
                    }
                },
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    Box(Modifier.testTag("upload-shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        ExtensionUiPage(api, "bookshelf", "shelf", "书架", onBack = {})
                    }
                }
            }
        }

        rule.onNodeWithText("导入书籍").assertIsDisplayed()
        rule.onNodeWithText("导入书籍").performClick()
        rule.waitUntil(5_000) { started.isCompleted }
        rule.onNodeWithTag("extension-upload-progress").assertIsDisplayed()
        captureIfRequested("extension-upload-360dp-zh-dark-uploading")

        gate.complete(Unit)
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithText("13 本").assertIsDisplayed() }.isSuccess
        }

        dark = false
        rule.onNodeWithText("导入书籍").performClick()
        rule.onNodeWithTag("extension-upload-error").assertIsDisplayed()
        rule.onNodeWithTag("extension-upload-error")
            .assertTextContains("扫描件.pdf 不是这个页面接收的类型（.epub, .txt）", substring = true)
        captureIfRequested("extension-upload-360dp-zh-light-validation-error")
    }
}
