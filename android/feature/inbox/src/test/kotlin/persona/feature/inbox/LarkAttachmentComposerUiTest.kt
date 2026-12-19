package persona.feature.inbox

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxEntry
import persona.core.contracts.api.LARK_ATTACHMENTS_FEATURE
import persona.core.contracts.api.LARK_ATTACHMENT_REPLY_FEATURE
import persona.core.contracts.api.LarkAttachmentKind
import persona.core.contracts.api.LarkAttachmentReceipt
import persona.core.contracts.api.LarkAttachmentRoute
import persona.core.contracts.api.LarkAttachmentUpload
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.*
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File
import java.nio.file.Files

/** #576 G121: 360dp Robolectric Compose UI tests and Light/Dark screenshots for Lark image & file attachments. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class LarkAttachmentComposerUiTest {
    @get:Rule val rule = createComposeRule()

    private val navigator = object : Navigator {
        override fun navigate(key: NavKey) = Unit
        override fun back() = Unit
        override fun selectTab(tab: AppTab) = Unit
    }

    private fun sampleThumbnail(): androidx.compose.ui.graphics.ImageBitmap {
        val bmp = Bitmap.createBitmap(120, 120, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bmp)
        canvas.drawColor(Color.rgb(42, 114, 214))
        val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = Color.rgb(255, 206, 86) }
        canvas.drawCircle(86f, 34f, 16f, paint)
        paint.color = Color.rgb(34, 152, 110)
        canvas.drawRect(0f, 76f, 120f, 120f, paint)
        return bmp.asImageBitmap()
    }

    private fun stagedImage(id: String = "img-1", name: String = "whiteboard.jpg", sending: Boolean = false, error: String? = null): LarkStagedAttachment {
        val f = Files.createTempFile("lark-ui-img-", ".jpg").toFile().apply { writeBytes(ByteArray(24_576) { 1 }); deleteOnExit() }
        return LarkStagedAttachment(
            id = id,
            clientId = "cid-$id",
            kind = LarkAttachmentKind.Image,
            name = name,
            mime = "image/jpeg",
            file = f,
            size = f.length(),
            thumbnail = sampleThumbnail(),
            sending = sending,
            error = error,
        )
    }

    private fun stagedFile(
        id: String = "file-1",
        name: String = "Q4-Architecture-Review.pdf",
        size: Long = 2_457_600L,
        sending: Boolean = false,
        error: String? = null,
        outcomeUnknown: Boolean = false,
    ): LarkStagedAttachment {
        val f = Files.createTempFile("lark-ui-file-", ".pdf").toFile().apply { writeBytes("pdf-bytes".toByteArray()); deleteOnExit() }
        return LarkStagedAttachment(
            id = id,
            clientId = "cid-$id",
            kind = LarkAttachmentKind.File,
            name = name,
            mime = "application/pdf",
            file = f,
            size = size,
            sending = sending,
            error = error,
            outcomeUnknown = outcomeUnknown,
        )
    }

    @Test fun attachmentOnlySendAndRemovalWorkEndToEnd() {
        val repo = RecordingInboxRepo()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val composers = ReplyComposers(repo, scope)
        val composer = composers.get(ReplyTarget.Lark("oc_chat"))
        val attachments = LarkAttachmentDraftController()
        attachments.addStaged(listOf(stagedImage("i1", "diagram.jpg"), stagedFile("f1", "spec.pdf", 12_345L)))

        rule.setContent {
            val reply by composer.state.collectAsStateWithLifecycle()
            CompositionLocalProvider(LocalHubFeatures provides setOf(LARK_ATTACHMENTS_FEATURE, LARK_ATTACHMENT_REPLY_FEATURE)) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    LarkConversationBottomBar(
                        repository = repo,
                        route = LarkRoute("oc_chat", null),
                        title = "Product Sync",
                        conversation = LarkConversation(title = "Product Sync", isGroup = true, verified = true),
                        record = null,
                        composer = composer,
                        composers = composers,
                        reply = reply,
                        navigator = navigator,
                        refreshing = false,
                        error = null,
                        readRetry = null,
                        onReadRetryChange = {},
                        onDraft = {},
                        onHandOff = {},
                        onEditingDraftChange = {},
                        onRefresh = {},
                        attachmentController = attachments,
                    )
                }
            }
        }
        rule.waitUntil(3_000) { !composer.state.value.loading }
        rule.waitForIdle()
        rule.onNodeWithTag("lark.attach.tray").assertExists()
        rule.onNodeWithTag("lark.attach.item.i1").assertExists()
        rule.onNodeWithTag("lark.attach.item.f1").assertExists()
        rule.onNodeWithContentDescription("Send").assertIsEnabled()

        // Remove the file card and send only the image (empty text)
        rule.onNodeWithTag("lark.attach.remove.f1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("lark.attach.item.f1").assertDoesNotExist()

        rule.onNodeWithContentDescription("Send").performClick()
        rule.waitUntil(3_000) { repo.uploads.size == 1 && attachments.state.value.items.isEmpty() }
        assertEquals(LarkAttachmentKind.Image, repo.uploads.single().second.kind)
        assertEquals("diagram.jpg", repo.uploads.single().second.name)
        assertTrue(repo.textReplies.isEmpty())
        assertTrue(repo.latestRefreshes >= 1)
    }

    @Test fun textAndAttachmentMixedSendAndThreadRoutePassthroughWork() {
        val repo = RecordingInboxRepo()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val composers = ReplyComposers(repo, scope)
        val composer = composers.get(ReplyTarget.Lark("oc_topic"))
        val attachments = LarkAttachmentDraftController()
        attachments.addStaged(listOf(stagedFile("f1", "notes.pdf", 4096L)))
        val threadRoute = LarkAttachmentRoute(replyTo = "om_root_1", thread = true, threadRoot = "om_root_1")

        rule.setContent {
            val reply by composer.state.collectAsStateWithLifecycle()
            CompositionLocalProvider(LocalHubFeatures provides setOf(LARK_ATTACHMENTS_FEATURE, LARK_ATTACHMENT_REPLY_FEATURE)) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    LarkConversationBottomBar(
                        repository = repo,
                        route = LarkRoute("oc_topic", null),
                        title = "Architecture",
                        conversation = LarkConversation(title = "Architecture", isGroup = true, isTopic = true, verified = true),
                        record = null,
                        composer = composer,
                        composers = composers,
                        reply = reply,
                        navigator = navigator,
                        refreshing = false,
                        error = null,
                        readRetry = null,
                        onReadRetryChange = {},
                        onDraft = {},
                        onHandOff = {},
                        onEditingDraftChange = {},
                        onRefresh = {},
                        attachmentController = attachments,
                        attachmentRoute = threadRoute,
                    )
                }
            }
        }
        rule.waitUntil(3_000) { !composer.state.value.loading }
        rule.waitForIdle()
        rule.onNodeWithTag("inbox-reply-field").performTextInput("See attached notes")
        rule.waitForIdle()
        rule.onNodeWithContentDescription("Send").performClick()

        rule.waitUntil(3_000) { repo.textReplies.size == 1 && repo.uploads.size == 1 }
        assertEquals("See attached notes", repo.textReplies.single().text)
        val (feedId, upload) = repo.uploads.single()
        assertEquals("oc_topic", feedId)
        assertEquals("om_root_1", upload.route.replyTo)
        assertTrue(upload.route.thread)
        assertEquals("om_root_1", upload.route.effectiveThreadRoot)
    }

    @Test fun pickerSheetOpensAndFailedUploadRetainsAttachmentWithNotice() {
        val repo = RecordingInboxRepo(failWith = HubFailure(HubError.Server, status = 404))
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val composers = ReplyComposers(repo, scope)
        val composer = composers.get(ReplyTarget.Lark("oc_chat"))
        val attachments = LarkAttachmentDraftController()
        attachments.addStaged(listOf(stagedImage("i1", "shot.jpg")))

        rule.setContent {
            val reply by composer.state.collectAsStateWithLifecycle()
            val layers = remember { persona.core.designsystem.InWindowLayers() }
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(LARK_ATTACHMENTS_FEATURE),
                persona.core.designsystem.LocalInWindowLayers provides layers,
            ) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    Box {
                        LarkConversationBottomBar(
                            repository = repo,
                            route = LarkRoute("oc_chat", null),
                            title = "Team Chat",
                            conversation = LarkConversation(title = "Team Chat", isGroup = true, verified = true),
                            record = null,
                            composer = composer,
                            composers = composers,
                            reply = reply,
                            navigator = navigator,
                            refreshing = false,
                            error = null,
                            readRetry = null,
                            onReadRetryChange = {},
                            onDraft = {},
                            onHandOff = {},
                            onEditingDraftChange = {},
                            onRefresh = {},
                            attachmentController = attachments,
                        )
                        persona.core.designsystem.InWindowLayerHost(layers)
                    }
                }
            }
        }
        rule.waitUntil(3_000) { !composer.state.value.loading }
        rule.waitForIdle()
        // Open picker sheet via + button
        rule.onNodeWithTag("lark.attach.button").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Photos").assertExists()
        rule.onNodeWithText("Files").assertExists()
        val sent = kotlinx.coroutines.runBlocking {
            attachments.sendAll(
                repo, "oc_chat", LarkAttachmentRoute(), setOf(LARK_ATTACHMENTS_FEATURE), false,
                androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>().resources,
            )
        }
        assertEquals(false, sent)
        rule.waitForIdle()
        rule.onNodeWithTag("lark.attach.item.i1").assertExists()
        rule.onNodeWithText("Update the Persona server and Lark extension to send images and files.").assertExists()
    }

    @Test fun render360dpLightAndDarkScreenshots() {
        val directory = File(System.getProperty("persona.shots") ?: "build/lark-attachment-shots").also { it.mkdirs() }
        val repo = RecordingInboxRepo()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        val composers = ReplyComposers(repo, scope)
        val composer = composers.get(ReplyTarget.Lark("oc_shots"))
        composer.update("Sharing the updated architecture sketch and review PDF.")

        val stagedController = LarkAttachmentDraftController().apply {
            addStaged(listOf(stagedImage("s1", "sketch.jpg"), stagedFile("s2", "Q4-Architecture-Review.pdf", 2_457_600L)))
        }
        val sendingState = LarkAttachmentDraftState(
            items = listOf(
                stagedImage("u1", "sketch.jpg", sending = true),
                stagedFile("u2", "Q4-Architecture-Review.pdf", 2_457_600L, sending = false),
            ),
            sending = true,
        )
        val errorState = LarkAttachmentDraftState(
            items = listOf(
                stagedImage("e1", "sketch.jpg"),
                stagedFile(
                    "e2", "Q4-Architecture-Review.pdf", 2_457_600L,
                    error = "Not sure whether “Q4-Architecture-Review.pdf” was sent. Check the chat before sending it again.",
                    outcomeUnknown = true,
                ),
            ),
            notice = "Not sure whether “Q4-Architecture-Review.pdf” was sent. Check the chat before sending it again.",
        )

        val readyReply = ReplyComposerState(
            draft = ReplyDraft("Sharing the updated architecture sketch and review PDF."),
            loading = false,
        )
        var dark by mutableStateOf(false)
        var scene by mutableStateOf("staged")

        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(LARK_ATTACHMENTS_FEATURE, LARK_ATTACHMENT_REPLY_FEATURE)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .testTag("larkAttachShot")
                            .width(360.dp)
                            .background(PersonaTheme.palette.background),
                    ) {
                        when (scene) {
                            "staged" -> LarkConversationBottomBar(
                                repository = repo,
                                route = LarkRoute("oc_shots", null),
                                title = "Design Review",
                                conversation = LarkConversation(title = "Design Review", isGroup = true, verified = true),
                                record = null,
                                composer = composer,
                                composers = composers,
                                reply = readyReply,
                                navigator = navigator,
                                refreshing = false,
                                error = null,
                                readRetry = null,
                                onReadRetryChange = {},
                                onDraft = {},
                                onHandOff = {},
                                onEditingDraftChange = {},
                                onRefresh = {},
                                attachmentController = stagedController,
                            )
                            "sending" -> ReplyComposerField(
                                state = readyReply,
                                onUpdate = {},
                                onSend = {},
                                placeholder = "Reply to Design Review",
                                sendEnabled = false,
                                leading = {
                                    LarkAttachmentPickerButton(
                                        controller = stagedController,
                                        route = LarkAttachmentRoute(),
                                        enabled = false,
                                        alternateSender = false,
                                    )
                                },
                                hasAttachments = true,
                                sendingOverride = true,
                                accessory = {
                                    LarkAttachmentAccessory(
                                        state = sendingState,
                                        alternateSender = false,
                                        onRemove = {},
                                        onDismissNotice = {},
                                        onCheckChat = {},
                                    )
                                },
                            )
                            "error" -> ReplyComposerField(
                                state = readyReply,
                                onUpdate = {},
                                onSend = {},
                                placeholder = "Reply to Design Review",
                                sendEnabled = true,
                                leading = {
                                    LarkAttachmentPickerButton(
                                        controller = stagedController,
                                        route = LarkAttachmentRoute(),
                                        enabled = true,
                                        alternateSender = false,
                                    )
                                },
                                hasAttachments = true,
                                sendingOverride = false,
                                accessory = {
                                    LarkAttachmentAccessory(
                                        state = errorState,
                                        alternateSender = false,
                                        onRemove = {},
                                        onDismissNotice = {},
                                        onCheckChat = {},
                                    )
                                },
                            )
                        }
                    }
                }
            }
        }

        for (targetScene in listOf("staged", "sending", "error")) {
            for (night in listOf(false, true)) {
                scene = targetScene
                dark = night
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("larkAttachShot").captureToImage().asAndroidBitmap()
                val file = File(directory, "composer-$targetScene-${if (night) "dark" else "light"}.png")
                file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }
    }

    @Test fun renderPickerSheet360dpLightAndDarkScreenshots() {
        val directory = File(System.getProperty("persona.shots") ?: "build/lark-attachment-shots").also { it.mkdirs() }
        var dark by mutableStateOf(false)
        rule.setContent {
            val layers = remember { persona.core.designsystem.InWindowLayers() }
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(persona.core.designsystem.LocalInWindowLayers provides layers) {
                    Box(
                        Modifier
                            .testTag("pickerShot")
                            .width(360.dp)
                            .height(420.dp)
                            .background(PersonaTheme.palette.background),
                    ) {
                        LarkAttachmentPickerSheet(onDismiss = {}, onPickPhotos = {}, onPickFiles = {})
                        persona.core.designsystem.InWindowLayerHost(layers)
                    }
                }
            }
        }
        for (night in listOf(false, true)) {
            dark = night
            rule.waitForIdle()
            rule.onNodeWithText("Photos").assertExists()
            rule.onNodeWithText("Files").assertExists()
            val bitmap = rule.onNodeWithTag("pickerShot").captureToImage().asAndroidBitmap()
            val file = File(directory, "picker-sheet-${if (night) "dark" else "light"}.png")
            file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    private class RecordingInboxRepo(private val failWith: Exception? = null) : InboxRepository {
        val uploads = mutableListOf<Pair<String, LarkAttachmentUpload>>()
        val textReplies = mutableListOf<ReplyRequest>()
        var latestRefreshes = 0

        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(InboxSnapshot())
        override val connectionState = flowOf(ConnectionState.Online)
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation(title = "Chat", verified = true))
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun latestConversation(feedId: String) { latestRefreshes++ }
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) { textReplies += request }
        override suspend fun downloadFile(file: LarkPart.File): String = error("unused")
        override suspend fun sendLarkAttachment(feedId: String, upload: LarkAttachmentUpload): LarkAttachmentReceipt {
            failWith?.let { throw it }
            uploads += feedId to upload
            return LarkAttachmentReceipt("om_sent_${uploads.size}")
        }
    }
}
