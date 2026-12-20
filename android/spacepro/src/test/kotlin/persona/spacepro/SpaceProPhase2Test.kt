package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CoreText
import persona.core.contracts.HubScope
import persona.core.contracts.ImageLimits
import persona.core.contracts.ImageLimitsTable
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.MachineComputer
import persona.core.contracts.MachineSystem
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatComposerService
import persona.core.contracts.api.ComputerOs
import persona.core.contracts.api.ComposerDelivery
import persona.core.contracts.api.ComposerOperationException
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.domain.messageText
import persona.spacepro.hooks.AppFunctionDispatcher
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.photo.CameraPermissionPolicy
import persona.spacepro.photo.PendingPhoto
import persona.spacepro.photo.PhotoAttachmentReducer
import persona.spacepro.photo.PhotoEvent
import persona.spacepro.photo.PhotoFailure
import persona.spacepro.photo.PhotoMessage
import persona.spacepro.photo.PhotoSizingPolicy
import persona.spacepro.photo.PhotoState
import persona.spacepro.photo.SendGate
import persona.spacepro.remote.ScreenKeysyms
import persona.spacepro.remote.ScreenPageEvent
import persona.spacepro.remote.ScreenPageEvents
import persona.spacepro.remote.ScreenPageScripts
import persona.spacepro.remote.ScreenPhase
import persona.spacepro.state.OptimisticMessage
import persona.spacepro.state.OptimisticStatus
import persona.spacepro.state.RemoteScreenCredentials
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.RemoteScreenTargets
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.projectTranscriptRows
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.ui.SpatialAccents
import persona.spacepro.voice.OrbColor
import persona.spacepro.voice.OrbPart
import persona.spacepro.voice.OrbRepeat
import persona.spacepro.voice.OrbTargetKind
import persona.spacepro.voice.OrbTrack
import persona.spacepro.voice.OrbTween
import persona.spacepro.voice.OrbVisual
import persona.spacepro.voice.VoiceOrbState
import persona.spacepro.voice.VoiceOrbVisuals
import java.io.File
import javax.xml.parsers.DocumentBuilderFactory

/** Phase 2 of the PICO Space Pro client (#21529). Plain JVM: nothing here may load `android.*` or PICO engine classes. */
@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProPhase2Test {

    // region orb

    private val allOrbStates: List<VoiceOrbState> = listOf(
        VoiceOrbState.Idle,
        VoiceOrbState.Starting,
        VoiceOrbState.Listening(""),
        VoiceOrbState.Listening("hi"),
        VoiceOrbState.Dispatching("x"),
        VoiceOrbState.Unavailable(VoiceOrbState.Reason.Recognizer),
        VoiceOrbState.Unavailable(VoiceOrbState.Reason.Permission),
        VoiceOrbState.Unavailable(VoiceOrbState.Reason.NotConnected),
        VoiceOrbState.Error(7),
    )

    private fun OrbColor.inRange() = listOf(r, g, b, a).all { it in 0f..1f }

    private fun OrbVisual.colors() = listOf(coreColor, shellColor, shellEmissive, lightColor) +
        tweens.flatMap { listOfNotNull(it.fromColor, it.toColor) }

    private fun OrbVisual.scaleTween(): OrbTween = tweens.single { it.kind == OrbTargetKind.Scale }

    @Test
    fun orbVisualsStayInRangeForEveryState() {
        for (state in allOrbStates) {
            val visual = VoiceOrbVisuals.of(state)
            assertTrue("$state core inside shell", visual.coreRadiusMeters < visual.shellRadiusMeters)
            assertTrue("$state colours", visual.colors().all { it.inRange() })
            assertTrue("$state shell opacity", visual.shellOpacity in 0f..1f)
            assertTrue("$state root opacity", visual.rootOpacity in 0f..1f)
            assertTrue("$state light", visual.lightIntensity >= 0f)
            for (tween in visual.tweens) {
                assertTrue("$state tween duration", tween.durationSeconds > 0f)
                if (tween.kind == OrbTargetKind.Opacity) {
                    assertTrue(listOfNotNull(tween.fromScalar, tween.toScalar).all { it in 0f..1f })
                }
                if (tween.kind == OrbTargetKind.EmissiveColor) {
                    assertTrue(tween.fromColor != null && tween.toColor != null)
                }
                if (tween.kind == OrbTargetKind.Scale) {
                    assertTrue(tween.fromScalar != null && tween.toScalar != null)
                }
            }
        }
    }

    @Test
    fun orbShellFitsTheVolume() {
        for (side in listOf(0.1f, 0.2f, 0.36f, 1f)) {
            assertTrue(VoiceOrbVisuals.shellRadius(side) <= side / 2f)
        }
        assertEquals(VoiceOrbVisuals.SHELL_RADIUS_M, VoiceOrbVisuals.shellRadius(0.36f), 0f)
        assertEquals(0f, VoiceOrbVisuals.shellRadius(-1f), 0f)
        assertTrue(VoiceOrbVisuals.CORE_RADIUS_M < VoiceOrbVisuals.SHELL_RADIUS_M)
    }

    @Test
    fun listeningStatesBreatheForeverAndFasterThanIdle() {
        for (state in allOrbStates.filter { it.isListening }) {
            val scale = VoiceOrbVisuals.of(state).scaleTween()
            assertTrue("$state breathes", scale.isInfinite && scale.repeat == OrbRepeat.Reverse)
        }
        val idle = VoiceOrbVisuals.of(VoiceOrbState.Idle).scaleTween()
        val listening = VoiceOrbVisuals.of(VoiceOrbState.Listening("")).scaleTween()
        assertTrue(idle.isInfinite && idle.repeat == OrbRepeat.Reverse)
        assertTrue(idle.durationSeconds > listening.durationSeconds)
    }

    @Test
    fun onlyDispatchingSpins() {
        for (state in allOrbStates) {
            val spins = VoiceOrbVisuals.of(state).spinDegreesPerSecond > 0f
            assertEquals("$state", state is VoiceOrbState.Dispatching, spins)
        }
        assertEquals(90f, VoiceOrbVisuals.of(VoiceOrbState.Dispatching("x")).spinDegreesPerSecond, 0f)
        assertEquals(180f, VoiceOrbVisuals.spinAngle(90f, 2f), 0f)
        assertEquals(0f, VoiceOrbVisuals.spinAngle(90f, 4f), 0f)
        assertEquals(90f, VoiceOrbVisuals.spinAngle(90f, 5f), 0f)
        assertEquals(270f, VoiceOrbVisuals.spinAngle(-90f, 1f), 0f)
        for (t in 0..20) assertTrue(VoiceOrbVisuals.spinAngle(90f, t * 0.7f) in 0f..<360f)
    }

    @Test
    fun unavailableAndErrorSettleDown() {
        val unavailable = allOrbStates.filterIsInstance<VoiceOrbState.Unavailable>()
        for (state in unavailable + VoiceOrbState.Error(7)) {
            assertTrue("$state", VoiceOrbVisuals.of(state).tweens.none { it.isInfinite })
        }
        for (state in unavailable) assertTrue(VoiceOrbVisuals.of(state).rootOpacity < 1f)
        assertTrue(VoiceOrbVisuals.of(VoiceOrbState.Error(7)).tweens.isNotEmpty())
        assertNotEquals(
            VoiceOrbVisuals.of(VoiceOrbState.Unavailable(VoiceOrbState.Reason.NotConnected)).coreColor,
            VoiceOrbVisuals.of(VoiceOrbState.Unavailable(VoiceOrbState.Reason.Permission)).coreColor,
        )
    }

    @Test
    fun partialSpeechAddsTheEmissiveAcknowledgement() {
        val quiet = VoiceOrbVisuals.of(VoiceOrbState.Listening(""))
        val speaking = VoiceOrbVisuals.of(VoiceOrbState.Listening("hi"))
        assertTrue(quiet.tweens.none { it.kind == OrbTargetKind.EmissiveColor })
        assertEquals(1, speaking.tweens.count { it.kind == OrbTargetKind.EmissiveColor })
        assertEquals(quiet.scaleTween(), speaking.scaleTween())
        assertEquals(quiet.coreColor, speaking.coreColor)
    }

    @Test
    fun levelOnlyWidensTheListeningBreath() {
        val state = VoiceOrbState.Listening("")
        val calm = VoiceOrbVisuals.of(state, level = 0f)
        val loud = VoiceOrbVisuals.of(state, level = 1f)
        assertEquals(calm.copy(tweens = emptyList()), loud.copy(tweens = emptyList()))
        val calmScale = calm.scaleTween()
        val loudScale = loud.scaleTween()
        assertTrue(
            loudScale.toScalar!! - loudScale.fromScalar!! > calmScale.toScalar!! - calmScale.fromScalar!!,
        )
        assertEquals(calmScale.durationSeconds, loudScale.durationSeconds, 0f)
        assertEquals(loud, VoiceOrbVisuals.of(state, level = 5f))
        assertEquals(calm, VoiceOrbVisuals.of(state, level = -1f))
        assertEquals(VoiceOrbVisuals.of(VoiceOrbState.Idle, 0f), VoiceOrbVisuals.of(VoiceOrbState.Idle, 1f))
    }

    @Test
    fun orbColoursComeFromTheSpatialAccents() {
        val tokens = listOf(
            SpatialAccents.UnreadBlue, SpatialAccents.UserBlue, SpatialAccents.AttentionAmber, SpatialAccents.HighlightAmber,
            SpatialAccents.WorkingGreen, SpatialAccents.DangerRed, SpatialAccents.UnavailableGrey, SpatialAccents.UnavailableAmber,
        ).map { OrbColor(it.red, it.green, it.blue) }.toSet()
        for (state in allOrbStates) {
            val visual = VoiceOrbVisuals.of(state)
            assertTrue("core of $state", visual.coreColor in tokens)
            assertTrue("shell of $state", visual.shellColor in tokens)
        }
        assertEquals(OrbColor(SpatialAccents.UnreadBlue.red, SpatialAccents.UnreadBlue.green, SpatialAccents.UnreadBlue.blue),
            VoiceOrbVisuals.of(VoiceOrbState.Idle).coreColor)
        assertEquals(
            OrbColor(SpatialAccents.UnavailableGrey.red, SpatialAccents.UnavailableGrey.green, SpatialAccents.UnavailableGrey.blue),
            VoiceOrbVisuals.of(VoiceOrbState.Unavailable(VoiceOrbState.Reason.NotConnected)).coreColor,
        )
    }

    @Test
    fun orbVisualsAreDeterministic() {
        for (state in allOrbStates) assertEquals(VoiceOrbVisuals.of(state), VoiceOrbVisuals.of(state))
        assertFalse(VoiceOrbVisuals.of(VoiceOrbState.Idle) == VoiceOrbVisuals.of(VoiceOrbState.Starting))
        assertEquals(OrbColor(1f, 0f, 0f), OrbColor.rgb(0xFF0000))
        assertEquals(OrbColor(0.5f, 0f, 0f, 0.5f), OrbColor(1f, 0f, 0f, 0.5f).scaled(0.5f))
    }

    @Test
    fun theLightSitsOutsideTheShellAtItsLargestBreath() {
        for (state in allOrbStates) {
            val visual = VoiceOrbVisuals.of(state)
            val offset = VoiceOrbVisuals.lightOffsetMeters(visual.shellRadiusMeters)
            val distance = kotlin.math.sqrt(2f * offset * offset)
            val largest = visual.tweens.filter { it.kind == OrbTargetKind.Scale }
                .flatMap { listOfNotNull(it.fromScalar, it.toScalar) }.maxOrNull() ?: 1f
            // The light is a child of the root, so the root's scale moves it out along with the shell.
            assertTrue("$state", distance > visual.shellRadiusMeters * largest)
        }
    }

    @Test
    fun eachOrbEntityPlaysItsTracksAsOneGroup() {
        val dispatching = VoiceOrbVisuals.tracksByPart(VoiceOrbVisuals.of(VoiceOrbState.Dispatching("x")))
        // The one-shot shrink and the spin share the root: one grouped play keeps the shrink.
        val root = dispatching.getValue(OrbPart.Root)
        assertEquals(2, root.size)
        assertEquals(1, root.count { it is OrbTrack.Spin })
        assertEquals(0.9f, (root.filterIsInstance<OrbTrack.Tween>().single().tween.toScalar)!!, 0f)
        assertNull(dispatching[OrbPart.Shell])
        val speaking = VoiceOrbVisuals.tracksByPart(VoiceOrbVisuals.of(VoiceOrbState.Listening("hi")))
        assertEquals(1, speaking.getValue(OrbPart.Root).size)
        assertEquals(OrbTargetKind.EmissiveColor, (speaking.getValue(OrbPart.Shell).single() as OrbTrack.Tween).tween.kind)
        assertTrue(VoiceOrbVisuals.tracksByPart(VoiceOrbVisuals.of(VoiceOrbState.Unavailable(VoiceOrbState.Reason.NotConnected))).isEmpty())
        for (state in allOrbStates) {
            val visual = VoiceOrbVisuals.of(state)
            val tracks = VoiceOrbVisuals.tracksByPart(visual).values.flatten()
            assertEquals("$state", visual.tweens.size + if (visual.spinDegreesPerSecond > 0f) 1 else 0, tracks.size)
        }
    }

    // endregion

    // region photo

    private val photoSession = SessionKey("mac-a", "assistant-1")
    private val remotePath = "/Users/me/uploads/2026-12-03/photo-1.jpg"

    @Test
    fun photoSizingNeverEnlargesAndKeepsTheAspect() {
        assertEquals(800 to 600, PhotoSizingPolicy.targetSize(800, 600, 1600))
        assertEquals(1600 to 1200, PhotoSizingPolicy.targetSize(4000, 3000, 1600))
        assertEquals(900 to 1600, PhotoSizingPolicy.targetSize(1800, 3200, 1600))
        assertEquals(1600 to 1, PhotoSizingPolicy.targetSize(10_000, 2, 1600))
    }

    @Test
    fun photoLadderFollowsThePhoneComposer() {
        val standard = PhotoSizingPolicy.ladder(ImageLimits.Standard)
        assertEquals(listOf(1600 to 75, 1600 to 60, 1280 to 60), standard.map { it.maxSide to it.quality })
        assertEquals(1000, PhotoSizingPolicy.ladder(ImageLimits(maxSide = 1000)).last().maxSide)
        assertTrue(PhotoSizingPolicy.fits(ImageLimits.DEFAULT_IMAGE_BYTES, ImageLimits.Standard))
        assertFalse(PhotoSizingPolicy.fits(ImageLimits.DEFAULT_IMAGE_BYTES + 1, ImageLimits.Standard))
        assertEquals(1, PhotoSizingPolicy.roomFor(0, ImageLimits.Standard))
        assertEquals(0, PhotoSizingPolicy.roomFor(1, ImageLimits.Standard))
        assertEquals(0, PhotoSizingPolicy.roomFor(0, ImageLimits(perMessage = 0)))
    }

    @Test
    fun photoReducerWalksCaptureToReady() {
        var list = PhotoAttachmentReducer.reduce(emptyList(), PhotoEvent.CaptureStarted("p", "p.jpg"))
        assertEquals(PhotoState.Capturing, list.single().state)
        list = PhotoAttachmentReducer.reduce(list, PhotoEvent.Captured("p", "/cache/camera-p.jpg"))
        assertEquals(PhotoState.Staging, list.single().state)
        list = PhotoAttachmentReducer.reduce(list, PhotoEvent.Staged("p", "/cache/upload-p.jpg"))
        assertEquals(PendingPhoto("p", "/cache/upload-p.jpg", "p.jpg", PhotoState.Uploading), list.single())
        list = PhotoAttachmentReducer.reduce(list, PhotoEvent.Uploaded("p", remotePath))
        assertEquals(PhotoState.Ready(remotePath), list.single().state)
        assertEquals(emptyList<PendingPhoto>(), PhotoAttachmentReducer.reduce(list, PhotoEvent.Removed("p")))
    }

    @Test
    fun photoReducerFailuresAndRetries() {
        val uploading = listOf(PendingPhoto("p", "/cache/upload-p.jpg", "p.jpg", PhotoState.Uploading))
        val tooLarge = PhotoAttachmentReducer.reduce(uploading, PhotoEvent.UploadFailed("p", PhotoFailure.UploadTooLarge, false))
        assertEquals(PhotoState.Failed(PhotoFailure.UploadTooLarge, false), tooLarge.single().state)
        assertEquals(tooLarge, PhotoAttachmentReducer.reduce(tooLarge, PhotoEvent.RetryRequested("p")))
        assertFalse(PhotoFailure.UploadTooLarge.retryable)

        // An outdated hub or computer fails the same way on every retry: the tile offers no Retry and keeps its state.
        assertFalse(PhotoFailure.UploadUnsupported.retryable)
        val unsupported = PhotoAttachmentReducer.reduce(
            uploading,
            PhotoEvent.UploadFailed("p", PhotoFailure.UploadUnsupported, PhotoFailure.UploadUnsupported.retryable),
        )
        assertEquals(PhotoState.Failed(PhotoFailure.UploadUnsupported, false), unsupported.single().state)
        assertEquals(unsupported, PhotoAttachmentReducer.reduce(unsupported, PhotoEvent.RetryRequested("p")))

        val failed = PhotoAttachmentReducer.reduce(uploading, PhotoEvent.UploadFailed("p", PhotoFailure.UploadFailed, true))
        assertEquals(PhotoState.Uploading, PhotoAttachmentReducer.reduce(failed, PhotoEvent.RetryRequested("p")).single().state)

        val started = PhotoAttachmentReducer.reduce(emptyList(), PhotoEvent.CaptureStarted("c", "c.jpg"))
        assertEquals(emptyList<PendingPhoto>(), PhotoAttachmentReducer.reduce(started, PhotoEvent.CaptureCancelled("c")))
        assertEquals(emptyList<PendingPhoto>(), PhotoAttachmentReducer.reduce(started, PhotoEvent.CaptureFailed("c", PhotoFailure.Cancelled)))
        val noApp = PhotoAttachmentReducer.reduce(started, PhotoEvent.CaptureFailed("c", PhotoFailure.NoCameraApp))
        assertEquals(PhotoState.Failed(PhotoFailure.NoCameraApp, false), noApp.single().state)
        val captureFailed = PhotoAttachmentReducer.reduce(started, PhotoEvent.CaptureFailed("c", PhotoFailure.CaptureFailed))
        // Nothing was kept from a failed capture: retrying opens the camera again.
        assertEquals(PhotoState.Capturing, PhotoAttachmentReducer.reduce(captureFailed, PhotoEvent.RetryRequested("c")).single().state)

        assertEquals(uploading, PhotoAttachmentReducer.reduce(uploading, PhotoEvent.Uploaded("unknown", remotePath)))
    }

    @Test
    fun uploadFailuresMapToPhotoWords() {
        assertEquals(PhotoFailure.UploadOffline, PhotoAttachmentReducer.uploadFailureFor(CoreText.Key.ComposerUploadOffline))
        assertEquals(PhotoFailure.UploadTooLarge, PhotoAttachmentReducer.uploadFailureFor(CoreText.Key.ComposerFileTooLarge))
        assertEquals(PhotoFailure.UploadTooLarge, PhotoAttachmentReducer.uploadFailureFor(CoreText.Key.UploadTooLarge))
        assertEquals(PhotoFailure.UploadUnsupported, PhotoAttachmentReducer.uploadFailureFor(CoreText.Key.UploadHubUnsupported))
        assertEquals(PhotoFailure.UploadUnsupported, PhotoAttachmentReducer.uploadFailureFor(CoreText.Key.UploadNodeOutdated))
        assertEquals(PhotoFailure.UploadFailed, PhotoAttachmentReducer.uploadFailureFor(CoreText.Key.UploadFailed))
        val unrelated = CoreText.Key.entries.first { it !in mappedUploadKeys && it != CoreText.Key.UploadFailed }
        assertEquals(PhotoFailure.UploadFailed, PhotoAttachmentReducer.uploadFailureFor(unrelated))
    }

    private val mappedUploadKeys = setOf(
        CoreText.Key.ComposerUploadOffline, CoreText.Key.ComposerFileTooLarge, CoreText.Key.UploadTooLarge,
        CoreText.Key.UploadHubUnsupported, CoreText.Key.UploadNodeOutdated,
    )

    @Test
    fun photoMessageRoundTripsThroughTheSharedReader() {
        val composed = PhotoMessage.compose("look", listOf(remotePath), "Please look at the image")
        assertTrue(composed.endsWith("\n\n<attached_images>\n$remotePath\n</attached_images>"))
        assertEquals("look", PhotoMessage.shown(composed).text)
        assertEquals(listOf(remotePath), PhotoMessage.shown(composed).images)
        assertEquals(messageText(composed, files = false), PhotoMessage.shown(composed))

        val photoOnly = PhotoMessage.compose("  ", listOf(remotePath), "请看图片") // i18n-ignore: wire data
        assertTrue(photoOnly.startsWith("请看图片\n\n<attached_images>")) // i18n-ignore: wire data
        assertEquals("look", PhotoMessage.compose("look", emptyList(), "unused"))
    }

    @Test
    fun anEchoedClaudeCodeMessageKeepsItsPhotoCount() {
        val second = "/Users/me/uploads/2026-12-03/photo-2.jpg"
        // What the node sends Claude Code (keepImagePaths), and what its transcript keeps once the bare lines became pictures.
        val sent = "look\n\n<attached_images>\n$remotePath\npath:$remotePath\n$second\npath:$second\n</attached_images>"
        val echoed = "look\n\n<attached_images>\npath:$remotePath\npath:$second\n</attached_images>"
        assertEquals(listOf(remotePath, second), PhotoMessage.echoedPaths(sent))
        assertEquals(listOf(remotePath, second), PhotoMessage.echoedPaths(echoed))
        assertEquals(emptyList<String>(), PhotoMessage.echoedPaths("no photos"))

        val optimistic = listOf(OptimisticMessage("cid-1", "look", OptimisticStatus.Processing, photoPaths = listOf(remotePath, second)))
        val echoItems = listOf(
            Item(id = "img-1", seq = 1, role = "user", kind = "image"),
            Item(id = "img-2", seq = 2, role = "user", kind = "image"),
            Item(id = "u1", seq = 3, role = "user", kind = "text", text = echoed, clientMsgId = "cid-1"),
        )
        val row = projectTranscriptRows(echoItems, optimistic).single() as TranscriptRow.MessageRow
        assertEquals("u1", row.stableId)
        assertEquals("look", row.text)
        assertEquals(2, row.imageCount)

        // An older Claude Code dropped the path: lines too: the pictures next to the text count instead.
        val emptied = "请看图片\n\n<attached_images>\n</attached_images>" // i18n-ignore: wire data
        val bare = projectTranscriptRows(
            listOf(
                Item(id = "u2", seq = 1, role = "user", kind = "text", text = emptied),
                Item(id = "img-3", seq = 2, role = "user", kind = "image"),
                Item(id = "a1", seq = 3, role = "assistant", kind = "image"),
            ),
            emptyList(),
        ).single() as TranscriptRow.MessageRow
        assertEquals(1, bare.imageCount)
        // A message without a photo block never borrows a neighbour's pictures.
        val plain = projectTranscriptRows(
            listOf(
                Item(id = "img-4", seq = 1, role = "user", kind = "image"),
                Item(id = "u3", seq = 2, role = "user", kind = "text", text = "hello"),
            ),
            emptyList(),
        ).single() as TranscriptRow.MessageRow
        assertEquals(0, plain.imageCount)
    }

    /** Literal copies of `ChatComposerState.composerPhotoStandIns`: wire data the phone and web match, not interface copy. */
    private val phonePhotoStandIns = setOf(
        "Please look at the image", "Please look at the images", "Please look at the photos", "See the images",
        "请看图片", // i18n-ignore: wire data
        "画像を見てください", // i18n-ignore: wire data
    )

    @Test
    fun photoOnlyWordsAreStandInsTheOtherClientsRecognise() {
        val res = File("src/main/res")
        assertTrue("run from the module directory", res.isDirectory)
        val factory = DocumentBuilderFactory.newInstance()
        for (dir in listOf("values", "values-zh", "values-ja")) {
            val doc = factory.newDocumentBuilder().parse(File(res, "$dir/strings.xml"))
            val strings = doc.getElementsByTagName("string")
            val value = (0 until strings.length).map { strings.item(it) }
                .single { it.attributes.getNamedItem("name").nodeValue == "spacepro_photo_only_text" }.textContent
            assertTrue("$dir: $value", value in phonePhotoStandIns)
        }
        assertTrue(PhotoMessage.ENGLISH_PHOTO_ONLY in phonePhotoStandIns)
    }

    @Test
    fun sendGateWaitsForPhotos() {
        fun photo(state: PhotoState) = PendingPhoto("p", "", "p.jpg", state)
        assertEquals(SendGate.Empty, PhotoMessage.canSend(" ", emptyList()))
        assertEquals(SendGate.Ready, PhotoMessage.canSend("hi", emptyList()))
        assertEquals(SendGate.Ready, PhotoMessage.canSend("", listOf(photo(PhotoState.Ready(remotePath)))))
        assertEquals(SendGate.Ready, PhotoMessage.canSend("hi", listOf(photo(PhotoState.Ready(remotePath)))))
        for (busy in listOf(PhotoState.Capturing, PhotoState.Staging, PhotoState.Uploading)) {
            assertEquals(SendGate.PhotosNotReady, PhotoMessage.canSend("hi", listOf(photo(busy))))
        }
        assertEquals(
            SendGate.PhotosNotReady,
            PhotoMessage.canSend("hi", listOf(photo(PhotoState.Failed(PhotoFailure.UploadFailed, true)))),
        )
    }

    private class FakeTransport : MessageTransport {
        val requests = mutableListOf<MessageRequest>()
        var next = CompletableDeferred<MessageTransportResult>()
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = true
        override suspend fun send(request: MessageRequest): MessageTransportResult {
            requests += request
            return next.await()
        }
    }

    private class FakeComposer(private val outcome: () -> String) : ChatComposerService {
        val uploads = mutableListOf<Pair<String, String?>>()
        override val deliveries: StateFlow<Map<String, ComposerDelivery>> = MutableStateFlow(emptyMap())
        override suspend fun upload(session: SessionKey, name: String, file: File): String {
            uploads += name to null
            return outcome()
        }
        override suspend fun upload(session: SessionKey, name: String, file: File, destination: String): String {
            uploads += name to destination
            return outcome()
        }
        override suspend fun interrupt(session: SessionKey) = Unit
        override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): ComposerDelivery =
            throw UnsupportedOperationException()
    }

    private val photoHub = HubScope("hub-1", "gen-1")
    private val stagedFile = File("build/photo-test/upload-photo.jpg")

    /** A controller with one Ready photo in [photoSession]'s composer, uploaded through [composer]. */
    private suspend fun controllerWithReadyPhoto(
        controller: SpatialAppController,
        transport: FakeTransport,
        composer: FakeComposer,
    ): String {
        controller.installLiveTransportsForTest(photoHub, transport, composer)
        val id = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.uploadStagedPhoto(photoSession, id, stagedFile)
        return id
    }

    @Test
    fun sendingAPhotoShowsProcessingAtOnceAndClearsOnAccept() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        val composer = FakeComposer { remotePath }
        val id = controllerWithReadyPhoto(controller, transport, composer)
        assertEquals(listOf("$id.jpg" to "attachment"), composer.uploads)
        assertEquals(PhotoState.Ready(remotePath), controller.state.value.pendingPhotos.getValue(photoSession).single().state)

        controller.updateDraft(photoSession, "what is this?")
        controller.sendMessage(photoSession, "what is this?")
        // Super Rule 5: Processing is on screen before the transport answers.
        val bubble = controller.state.value.optimisticMessages.getValue(photoSession).single()
        assertEquals(OptimisticStatus.Processing, bubble.status)
        assertEquals("what is this?", bubble.text)
        assertEquals(listOf(remotePath), bubble.photoPaths)
        assertNull(controller.state.value.pendingPhotos[photoSession])
        assertEquals("", controller.state.value.drafts[photoSession])

        runCurrent()
        assertEquals(
            "what is this?\n\n<attached_images>\n$remotePath\n</attached_images>",
            transport.requests.single().text,
        )
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()
        val state = controller.state.value
        assertEquals(OptimisticStatus.Delivered, state.optimisticMessages.getValue(photoSession).single().status)
        assertNull(state.pendingPhotos[photoSession])
        assertEquals("", state.drafts[photoSession])
    }

    @Test
    fun anUnsentPhotoMessageComesBackAsWordsAndAReadyPhoto() = runTest {
        for (failure in listOf(MessageTransportResult.NoReceipt, MessageTransportResult.NotSent, MessageTransportResult.HubError(error = "boom"))) {
            val controller = SpatialAppController(backgroundScope)
            val transport = FakeTransport()
            val composer = FakeComposer { remotePath }
            val id = controllerWithReadyPhoto(controller, transport, composer)
            controller.sendMessage(photoSession, "look")
            runCurrent()
            transport.next.complete(failure)
            runCurrent()
            val state = controller.state.value
            assertEquals("$failure", "look", state.drafts[photoSession])
            assertEquals(PendingPhoto(id, "", "$id.jpg", PhotoState.Ready(remotePath)), state.pendingPhotos.getValue(photoSession).single())
            assertEquals(OptimisticStatus.Failed, state.optimisticMessages.getValue(photoSession).single().status)
            assertEquals("no second upload", 1, composer.uploads.size)
        }
    }

    @Test
    fun retryingAnIdenticalPhotoMessageReusesItsId() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        controllerWithReadyPhoto(controller, transport, FakeComposer { remotePath })
        controller.sendMessage(photoSession, "")
        runCurrent()
        transport.next.complete(MessageTransportResult.NoReceipt)
        runCurrent()
        assertEquals("", controller.state.value.drafts[photoSession])

        transport.next = CompletableDeferred()
        controller.sendMessage(photoSession, "")
        runCurrent()
        val (first, second) = transport.requests
        assertEquals(first.text, second.text)
        assertTrue(first.text.startsWith(PhotoMessage.ENGLISH_PHOTO_ONLY + "\n\n<attached_images>"))
        assertEquals(first.clientMessageId, second.clientMessageId)
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()
    }

    @Test
    fun aQuickPromptKeepsTheRestoredDraftsRetryId() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        controllerWithReadyPhoto(controller, transport, FakeComposer { remotePath })
        controller.sendMessage(photoSession, "look")
        runCurrent()
        transport.next.complete(MessageTransportResult.NoReceipt)
        runCurrent()

        // A quick prompt that gets through in between must neither take nor clear the draft's saved id.
        transport.next = CompletableDeferred()
        assertEquals(
            SpatialAppController.SubmitResult.Sent,
            controller.submitMessage(photoSession, "what's new?", withComposer = false),
        )
        runCurrent()
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()

        transport.next = CompletableDeferred()
        controller.sendMessage(photoSession, "look")
        runCurrent()
        val (first, prompt, resend) = transport.requests
        assertEquals(first.text, resend.text)
        assertEquals(first.clientMessageId, resend.clientMessageId)
        assertNotEquals(first.clientMessageId, prompt.clientMessageId)
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()
    }

    @Test
    fun aPhotoStillUploadingHoldsTheMessage() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        controller.installLiveTransportsForTest(photoHub, transport, FakeComposer { remotePath })
        val _ = requireNotNull(controller.beginPhotoCapture(photoSession))
        assertNull("one photo per message", controller.beginPhotoCapture(photoSession))
        controller.sendMessage(photoSession, "wait")
        runCurrent()
        assertTrue(transport.requests.isEmpty())
        assertNull(controller.state.value.optimisticMessages[photoSession])
    }

    @Test
    fun uploadRefusalsBecomeFailedTiles() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val composer = FakeComposer { throw ComposerOperationException(CoreText.of(CoreText.Key.UploadTooLarge)) }
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), composer)
        val id = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.uploadStagedPhoto(photoSession, id, stagedFile)
        assertEquals(
            PhotoState.Failed(PhotoFailure.UploadTooLarge, retryable = false),
            controller.state.value.pendingPhotos.getValue(photoSession).single().state,
        )
    }

    @Test
    fun demoModeTakesNoPhotos() {
        val controller = SpatialAppController()
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), null, WorkspaceMode.Demo)
        assertNull(controller.beginPhotoCapture(photoSession))
        assertEquals(PhotoFailure.DemoMode, controller.state.value.photoNotice)
        assertNull(controller.state.value.pendingPhotos[photoSession])
        controller.dismissBannerNotice()
        assertNull(controller.state.value.photoNotice)
    }

    @Test
    fun aCancelledCaptureLeavesNothingAndAMissingCameraExplainsItself() {
        val controller = SpatialAppController()
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), FakeComposer { remotePath })
        val cancelled = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.onPhotoCaptureFailed(photoSession, cancelled, PhotoFailure.Cancelled)
        assertNull(controller.state.value.pendingPhotos[photoSession])
        assertNull(controller.state.value.photoNotice)

        val missing = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.onPhotoCaptureFailed(photoSession, missing, PhotoFailure.NoCameraApp)
        assertEquals(
            PhotoState.Failed(PhotoFailure.NoCameraApp, retryable = false),
            controller.state.value.pendingPhotos.getValue(photoSession).single().state,
        )
        assertEquals(PhotoFailure.NoCameraApp, controller.state.value.photoNotice)
        controller.removePendingPhoto(photoSession, missing)
        assertNull(controller.state.value.pendingPhotos[photoSession])
    }

    @Test
    fun aRefusedCameraPromptNeverOpensSettings() {
        fun opens(retry: Boolean = true, before: Boolean, after: Boolean, answered: Boolean = true) =
            CameraPermissionPolicy.opensSettings(retry, before, after, answered)
        // Already blocked: Android answered without a prompt, and the person asked to retry.
        assertTrue(opens(before = false, after = false))
        assertFalse("not without a retry", opens(retry = false, before = false, after = false))
        // A second refusal in a real prompt flips the rationale to false only afterwards.
        assertFalse(opens(before = true, after = false))
        assertFalse(opens(before = true, after = true))
        // A first refusal (never asked before) leaves the rationale true.
        assertFalse(opens(before = false, after = true))
        // A dismissed prompt comes back with no result.
        assertFalse(opens(before = false, after = false, answered = false))
    }

    @Test
    fun aCameraNoticeGoesOnceAPhotoIsTakenAndADismissClearsOnlyWhatIsShown() = runTest {
        val controller = SpatialAppController(backgroundScope)
        controller.photoStager = { _, _ -> error("not staged in this test") }
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), FakeComposer { remotePath })
        val denied = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.onPhotoCaptureFailed(photoSession, denied, PhotoFailure.PermissionDenied)
        assertEquals(PhotoFailure.PermissionDenied, controller.state.value.photoNotice)

        // The camera was allowed and the next shot came back: "camera access is off" is no longer true.
        controller.onPhotoCaptured(photoSession, denied, File("build/photo-test/missing-capture.jpg"))
        assertNull(controller.state.value.photoNotice)

        controller.removePendingPhoto(photoSession, denied)
        val missing = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.onPhotoCaptureFailed(photoSession, missing, PhotoFailure.NoCameraApp)
        controller.removePendingPhoto(photoSession, missing)
        assertEquals(PhotoFailure.NoCameraApp, controller.state.value.photoNotice)
        // A new attempt replaces the old notice.
        assertTrue(controller.beginPhotoCapture(photoSession) != null)
        assertNull(controller.state.value.photoNotice)

        // The strip shows the banner first; dismissing it keeps the camera notice behind it for the next look.
        val both = SpatialUiState(bannerNotice = "hub said no", photoNotice = PhotoFailure.NoCamera)
        val afterBanner = both.withShownNoticeDismissed()
        assertNull(afterBanner.bannerNotice)
        assertEquals(PhotoFailure.NoCamera, afterBanner.photoNotice)
        assertNull(afterBanner.withShownNoticeDismissed().photoNotice)
    }

    @Test
    fun aVoiceOrChipPromptGoesAloneAndLeavesTheComposerAlone() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        controller.installLiveTransportsForTest(photoHub, transport, FakeComposer { remotePath })
        val busy = requireNotNull(controller.beginPhotoCapture(photoSession))
        controller.updateDraft(photoSession, "half typed")

        // A typed send waits for the photo; a spoken or chip prompt does not, and is not mistaken for "no hub".
        assertEquals(SpatialAppController.SubmitResult.PhotosNotReady, controller.submitMessage(photoSession, "hi"))
        assertEquals(
            SpatialAppController.SubmitResult.Sent,
            controller.submitMessage(photoSession, "what's new?", withComposer = false),
        )
        runCurrent()
        assertEquals("what's new?", transport.requests.single().text)
        val state = controller.state.value
        assertEquals(busy, state.pendingPhotos.getValue(photoSession).single().id)
        assertEquals("half typed", state.drafts[photoSession])
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()
        assertEquals(busy, controller.state.value.pendingPhotos.getValue(photoSession).single().id)
    }

    @Test
    fun aChipPromptNeverTakesAReadyPhotoAlong() = runTest {
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        val id = controllerWithReadyPhoto(controller, transport, FakeComposer { remotePath })
        controller.sendQuickPrompt(photoSession, "summary")
        runCurrent()
        assertEquals("summary", transport.requests.single().text)
        assertEquals(id, controller.state.value.pendingPhotos.getValue(photoSession).single().id)
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()
    }

    @Test
    fun noHubIsReportedAsNoHub() {
        val controller = SpatialAppController()
        assertEquals(SpatialAppController.SubmitResult.NoHub, controller.submitMessage(photoSession, "hi", withComposer = false))
        assertFalse(controller.dispatchVoicePrompt("hi"))
    }

    @Test
    fun aPhotoBeingSentKeepsItsSlotSoAFailedSendNeverDoublesUp() = runTest {
        for (failure in listOf(MessageTransportResult.NoReceipt, MessageTransportResult.HubError(error = "boom"))) {
            val controller = SpatialAppController(backgroundScope)
            val transport = FakeTransport()
            val id = controllerWithReadyPhoto(controller, transport, FakeComposer { remotePath })
            controller.sendMessage(photoSession, "look")
            runCurrent()
            assertEquals(id, controller.state.value.sendingPhotos.getValue(photoSession).single().id)
            assertNull("no new photo while one is on its way", controller.beginPhotoCapture(photoSession))
            transport.next.complete(failure)
            runCurrent()
            val state = controller.state.value
            assertEquals(listOf(id), state.pendingPhotos.getValue(photoSession).map { it.id })
            assertNull(state.sendingPhotos[photoSession])
        }
        val controller = SpatialAppController(backgroundScope)
        val transport = FakeTransport()
        controllerWithReadyPhoto(controller, transport, FakeComposer { remotePath })
        controller.sendMessage(photoSession, "look")
        runCurrent()
        transport.next.complete(MessageTransportResult.Accepted)
        runCurrent()
        assertNull(controller.state.value.sendingPhotos[photoSession])
        assertTrue("the slot is free again", controller.beginPhotoCapture(photoSession) != null)
    }

    @Test
    fun noHubBeforeCaptureSaysOfflineWithoutPromisingASend() {
        val controller = SpatialAppController()
        assertNull(controller.beginPhotoCapture(photoSession))
        assertEquals(PhotoFailure.Offline, controller.state.value.photoNotice)
        assertTrue(PhotoFailure.Offline.retryable)
        assertFalse(PhotoFailure.Offline.afterCapture)
    }

    @Test
    fun leftoverCapturesAreSweptButHeldOnesKept() = runTest {
        val dir = File("build/photo-test/sweep").apply { deleteRecursively(); mkdirs() }
        val controller = SpatialAppController(backgroundScope)
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), FakeComposer { remotePath })
        val id = requireNotNull(controller.beginPhotoCapture(photoSession))
        val capture = File(dir, "camera-$id.jpg").apply { writeText("raw") }
        val leftover = File(dir, "camera-old.jpg").apply { writeText("x") }
        val staleUpload = File(dir, "upload-camera-old.jpg").apply { writeText("x") }
        controller.photoStager = { source, _ ->
            File(source.parentFile, "upload-${source.nameWithoutExtension}.jpg").also {
                it.writeText("staged")
                source.delete()
            }
        }
        controller.onPhotoCaptured(photoSession, id, capture)
        runCurrent()
        val photo = controller.state.value.pendingPhotos.getValue(photoSession).single()
        assertEquals(PhotoState.Ready(remotePath), photo.state)
        // Just written: the camera may still be writing for a capture that outlived the process.
        controller.sweepPhotoCaptures(dir)
        assertTrue(leftover.exists())
        controller.sweepPhotoCaptures(dir, sweptBefore = Long.MAX_VALUE)
        assertEquals(listOf(File(photo.localPath).name), dir.list()!!.toList())
        assertFalse(leftover.exists())
        assertFalse(staleUpload.exists())
        dir.deleteRecursively()
    }

    @Test
    fun aPhotoNoTileWaitsForSaysItWasLost() = runTest {
        val dir = File("build/photo-test/orphan").apply { deleteRecursively(); mkdirs() }
        val controller = SpatialAppController(backgroundScope)
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), FakeComposer { remotePath })
        // As after Android ended the app while the camera was open: the photo comes back for a tile no longer there.
        val orphan = File(dir, "camera-photo-gone.jpg").apply { writeText("raw") }
        controller.onPhotoCaptured(photoSession, "photo-gone", orphan)
        assertFalse(orphan.exists())
        assertNull(controller.state.value.pendingPhotos[photoSession])
        assertEquals(PhotoFailure.CaptureFailed, controller.state.value.photoNotice)
        dir.deleteRecursively()
    }

    @Test
    fun aCancelledStagingLeavesNoFiles() = runTest {
        val dir = File("build/photo-test/cancel").apply { deleteRecursively(); mkdirs() }
        val controller = SpatialAppController(backgroundScope)
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), FakeComposer { remotePath })
        val id = requireNotNull(controller.beginPhotoCapture(photoSession))
        val capture = File(dir, "camera-$id.jpg").apply { writeText("raw") }
        controller.photoStager = { source, _ ->
            File(source.parentFile, "upload-${source.nameWithoutExtension}.jpg").writeText("staged")
            throw kotlinx.coroutines.CancellationException("workspace gone")
        }
        controller.onPhotoCaptured(photoSession, id, capture)
        runCurrent()
        assertEquals(emptyList<String>(), dir.list()!!.toList())
        dir.deleteRecursively()
    }

    @Test
    fun photosAreSizedForTheSessionAgent() = runTest {
        val codexLimits = ImageLimits(imageBytes = 900_000, maxSide = 900)
        val table = ImageLimitsTable(maxSide = 1600, imageBytes = 3_750_000, agents = mapOf("codex" to codexLimits))
        val codexSession = SessionKey("mac-a", "codex-1")
        val sessions = listOf(
            Session(machineId = "mac-a", sessionId = "codex-1", agent = "codex"),
            Session(machineId = photoSession.machineId, sessionId = photoSession.sessionId, agent = "claude"),
        )
        val controller = SpatialAppController(backgroundScope)
        controller.installLiveTransportsForTest(photoHub, FakeTransport(), FakeComposer { remotePath }, imageLimits = table, sessions = sessions)
        val seen = mutableListOf<ImageLimits>()
        controller.photoStager = { _, limits ->
            seen += limits
            error("only the limits matter here")
        }
        for (key in listOf(codexSession, photoSession)) {
            val id = requireNotNull(controller.beginPhotoCapture(key))
            controller.onPhotoCaptured(key, id, File("build/photo-test/missing-$id.jpg"))
            runCurrent()
        }
        assertEquals(listOf(codexLimits, table.topLevel), seen)

        // An agent whose row allows no photo gets no capture, while another session still can.
        val none = SpatialAppController(backgroundScope)
        none.installLiveTransportsForTest(
            photoHub, FakeTransport(), FakeComposer { remotePath },
            imageLimits = ImageLimitsTable(agents = mapOf("codex" to ImageLimits(perMessage = 0))), sessions = sessions,
        )
        assertNull(none.beginPhotoCapture(codexSession))
        assertTrue(none.beginPhotoCapture(photoSession) != null)
    }

    // endregion

    // region screen

    @Test
    fun copyAndPasteHoldCtrlOnLinuxAndWindows() {
        assertEquals(ScreenKeysyms.SUPER_L, ScreenKeysyms.shortcutModifier(ComputerOs.Mac))
        assertEquals(ScreenKeysyms.SUPER_L, ScreenKeysyms.shortcutModifier(null))
        assertEquals(ScreenKeysyms.CONTROL_L, ScreenKeysyms.shortcutModifier(ComputerOs.Linux))
        assertEquals(ScreenKeysyms.CONTROL_L, ScreenKeysyms.shortcutModifier(ComputerOs.Windows))
        assertEquals(ComputerOs.Mac, RemoteScreenTargets.osOf(Machine(id = "m", os = "darwin")))
        assertEquals(ComputerOs.Linux, RemoteScreenTargets.osOf(Machine(id = "l", os = "", system = MachineSystem(os = "linux"))))
        assertNull(RemoteScreenTargets.osOf(Machine(id = "u")))
        val state = SpatialUiState(
            remoteScreenCredentials = RemoteScreenCredentials(hubUrl = "https://hub.example.com"),
            machines = listOf(Machine(id = "box", os = "windows", online = true)),
        )
        assertEquals(ComputerOs.Windows, RemoteScreenTargets.resolve(state, "box")?.os)
    }

    @Test
    fun keysymsFollowThePagesRule() {
        assertEquals(0x61, ScreenKeysyms.ofCodePoint('a'.code))
        assertEquals(0xe9, ScreenKeysyms.ofCodePoint('é'.code))
        assertEquals(0xff0d, ScreenKeysyms.ofCodePoint('\n'.code))
        assertEquals(0xff0d, ScreenKeysyms.ofCodePoint('\r'.code))
        assertEquals(0xff09, ScreenKeysyms.ofCodePoint('\t'.code))
        assertEquals(0x01004E2D, ScreenKeysyms.ofCodePoint(0x4E2D))
        assertEquals(0x0101F600, ScreenKeysyms.ofCodePoint(0x1F600))
        assertEquals(0x0100007f, ScreenKeysyms.ofCodePoint(0x7f))
        assertArrayEquals(intArrayOf(0x61, 0x62, 0xff0d), ScreenKeysyms.ofText("ab", enter = true))
        assertArrayEquals(intArrayOf(0x61, 0x62), ScreenKeysyms.ofText("ab", enter = false))
        // An astral character is one keysym, not two surrogates.
        assertArrayEquals(intArrayOf(0x0101F600, 0xff0d), ScreenKeysyms.ofText("\uD83D\uDE00", enter = true))
        assertArrayEquals(intArrayOf(0xff0d), ScreenKeysyms.ofText("", enter = true))
    }

    @Test
    fun pageScriptsAreExactAndCarryNumbersOnly() {
        assertEquals("window.personaScreen&&window.personaScreen.setControl(true);", ScreenPageScripts.setControl(true))
        assertEquals("window.personaScreen&&window.personaScreen.setControl(false);", ScreenPageScripts.setControl(false))
        assertEquals(
            "window.personaScreen&&window.personaScreen.focus&&window.personaScreen.focus();",
            ScreenPageScripts.focus(),
        )
        assertEquals(
            "window.personaScreen&&window.personaScreen.signIn&&window.personaScreen.signIn(null);",
            ScreenPageScripts.signInWithForm(),
        )
        val send = ScreenPageScripts.sendKeys(intArrayOf(0xff1b, 0x61))
        assertEquals(
            "window.personaScreen?(window.personaScreen.sendKeys?(window.personaScreen.sendKeys([65307,97]),\"ok\")" +
                ":\"missing\"):\"loading\"",
            send,
        )
        val press = ScreenPageScripts.pressKey(0x63, intArrayOf(0xffeb))
        assertEquals(
            "window.personaScreen?(window.personaScreen.pressKey?(window.personaScreen.pressKey(99,[65515]),\"ok\")" +
                ":\"missing\"):\"loading\"",
            press,
        )
        // Outside the three fixed result words, only identifiers, digits, brackets and punctuation: no user text.
        val shape = Regex("""^[A-Za-z.?():,\[\]0-9]+$""")
        listOf(send, press, ScreenPageScripts.sendKeys(ScreenKeysyms.ofText("\"');alert(1)//", enter = true))).forEach { script ->
            val stripped = script.replace("\"ok\"", "").replace("\"missing\"", "").replace("\"loading\"", "")
            assertTrue(script, shape.matches(stripped))
        }
        assertTrue(ScreenPageScripts.isMissing("\"missing\""))
        assertFalse(ScreenPageScripts.isMissing("\"ok\""))
        assertFalse(ScreenPageScripts.isMissing("\"loading\""))
        assertFalse(ScreenPageScripts.isMissing(null))
        // Only "ok" clears the Type bar; a loading page or no answer keeps the text.
        assertEquals(ScreenPageScripts.KeysResult.Sent, ScreenPageScripts.keysResult("\"ok\""))
        assertEquals(ScreenPageScripts.KeysResult.Missing, ScreenPageScripts.keysResult("\"missing\""))
        assertEquals(ScreenPageScripts.KeysResult.NotReady, ScreenPageScripts.keysResult("\"loading\""))
        assertEquals(ScreenPageScripts.KeysResult.NotReady, ScreenPageScripts.keysResult(null))
        assertEquals(ScreenPageScripts.KeysResult.NotReady, ScreenPageScripts.keysResult("null"))
        assertEquals(
            setOf(ScreenPhase.Live, ScreenPhase.Unknown),
            ScreenPhase.entries.filter { it.takesKeys }.toSet(),
        )
    }

    @Test
    fun pageEventsParseStrictlyAndNeverThrow() {
        mapOf(
            "checking" to ScreenPhase.Checking,
            "blocked" to ScreenPhase.Blocked,
            "connecting" to ScreenPhase.Connecting,
            "signin" to ScreenPhase.SignIn,
            "live" to ScreenPhase.Live,
            "closed" to ScreenPhase.Closed,
            "later" to ScreenPhase.Unknown,
        ).forEach { (kind, phase) ->
            assertEquals(ScreenPageEvent.Phase(phase), ScreenPageEvents.parse("""{"phase":"$kind"}"""))
        }
        assertEquals(ScreenPageEvent.CredentialsWanted, ScreenPageEvents.parse("""{"credentials":"wanted"}"""))
        assertEquals(ScreenPageEvent.Unlock, ScreenPageEvents.parse("""{"credentials":"unlock"}"""))
        assertEquals(ScreenPageEvent.Forget, ScreenPageEvents.parse("""{"credentials":"forget"}"""))
        assertEquals(
            ScreenPageEvent.CredentialsWorked("a", "p"),
            ScreenPageEvents.parse("""{"credentials":"worked","account":"a","password":"p"}"""),
        )
        assertFalse(ScreenPageEvent.CredentialsWorked("a", "secret").toString().contains("secret"))
        listOf(
            null, "", " ", "garbage", "[]", "42", "{", """{"phase":7}""", """{"credentials":"worked","account":"a"}""",
            """{"credentials":"other"}""", """{}""",
        ).forEach { assertNull(it, ScreenPageEvents.parse(it)) }
    }

    @Test
    fun reconnectIsOfferedOnlyWhereThePageStoppedOrNeverSpoke() {
        val offered = ScreenPhase.entries.filter { it.offersReconnect }.toSet()
        assertEquals(setOf(ScreenPhase.Closed, ScreenPhase.Blocked, ScreenPhase.Unknown), offered)
    }

    @Test
    fun remoteScreenPhaseUpdatesOnlyKnownMachines() {
        val credentials = RemoteScreenCredentials(hubUrl = "https://hub.example", bearerToken = "t")
        val explicit = RemoteScreenTarget(machineId = "mac-a", machineName = "Studio A", viewOnly = false)
        val other = RemoteScreenTarget(machineId = "mac-b", machineName = "Studio B")
        val state = SpatialUiState(
            machines = listOf(Machine(id = "mac-a", online = true), Machine(id = "mac-c", name = "Listed", online = true)),
            remoteScreenTargets = mapOf("mac-a" to explicit, "mac-b" to other),
            remoteScreenCredentials = credentials,
        )
        val live = RemoteScreenTargets.withPhase(state, "mac-a", ScreenPhase.Live)
        assertEquals(explicit.copy(phase = ScreenPhase.Live), live.remoteScreenTargets["mac-a"])
        assertEquals(other, live.remoteScreenTargets["mac-b"])
        // A listed machine without an opened target is hydrated, then keeps its phase.
        val hydrated = RemoteScreenTargets.withPhase(state, "mac-c", ScreenPhase.SignIn)
        assertEquals(ScreenPhase.SignIn, hydrated.remoteScreenTargetFor("mac-c")?.phase)
        // A machine this state doesn't know gets nothing.
        assertEquals(state, RemoteScreenTargets.withPhase(state, "ghost", ScreenPhase.Live))
        assertEquals(live, RemoteScreenTargets.withPhase(live, "mac-a", ScreenPhase.Live))

        val controller = SpatialAppController()
        controller.setRemoteScreenPhase("ghost", ScreenPhase.Live)
        assertTrue(controller.state.value.remoteScreenTargets.isEmpty())
    }

    @Test
    fun defaultMachinePrefersScreenSharingThenOnline() {
        val offline = Machine(id = "off", computer = MachineComputer(screenSharing = true))
        val linux = Machine(id = "linux", online = true)
        val mac = Machine(id = "mac", online = true, computer = MachineComputer(screenSharing = true))
        val macOff = Machine(id = "mac-off", online = true, computer = MachineComputer(screenSharing = false))
        assertEquals("mac", RemoteScreenTargets.defaultMachine(listOf(offline, linux, macOff, mac))?.id)
        assertEquals("linux", RemoteScreenTargets.defaultMachine(listOf(offline, linux, macOff))?.id)
        assertEquals("off", RemoteScreenTargets.defaultMachine(listOf(offline))?.id)
        assertNull(RemoteScreenTargets.defaultMachine(emptyList()))
    }

    @Test
    fun aRemoteScreenRequestWithoutAnIdKeepsTheComputerAlreadyChosen() {
        val a = Machine(id = "a", online = true)
        val b = Machine(id = "b", online = true)
        val state = SpatialUiState(machines = listOf(a, b), activeRemoteScreenMachineId = "b")
        assertEquals("b", RemoteScreenTargets.machineForRequest(state, null)?.id)
        assertEquals("a", RemoteScreenTargets.machineForRequest(state, "a")?.id)
        // An unknown explicit id never opens another computer.
        assertNull(RemoteScreenTargets.machineForRequest(state, "gone"))
        // Nothing chosen yet, or the chosen one left the list: the toolbar's default.
        assertEquals("a", RemoteScreenTargets.machineForRequest(state.copy(activeRemoteScreenMachineId = null), null)?.id)
        assertEquals("a", RemoteScreenTargets.machineForRequest(state.copy(activeRemoteScreenMachineId = "gone"), null)?.id)
        assertNull(RemoteScreenTargets.machineForRequest(SpatialUiState(activeRemoteScreenMachineId = "b"), null))
    }

    // endregion

    // region appfunctions

    @Test
    fun everyDeclaredFunctionHasAUniqueLowerCamelMethodName() {
        val ids = PicoOsHooks.declaredFunctions.map { it.id }.toSet()
        assertEquals(AppFunctionDispatcher.methodNames.keys, ids)
        val methods = AppFunctionDispatcher.methodNames.values
        assertEquals(methods.size, methods.toSet().size)
        assertTrue(methods.all { it.matches(Regex("[a-z][a-zA-Z]*")) })
        PicoOsHooks.declaredFunctions.forEach { spec ->
            assertEquals(AppFunctionDispatcher.methodNames.getValue(spec.id), spec.methodName)
            assertEquals(
                "persona.spacepro.hooks.BasePersonaAppFunctionService#${spec.methodName}",
                AppFunctionDispatcher.identifier(spec.id),
            )
        }
        assertNull(AppFunctionDispatcher.identifier("persona.delete_everything"))
    }

    @Test
    fun appFunctionResolveMapsEachIdToItsCommand() {
        val expected = mapOf(
            "persona.open_assistant" to PicoOsHooks.ResolvedIntentCommand.OpenAssistant,
            "persona.open_agents" to PicoOsHooks.ResolvedIntentCommand.OpenAgents,
            "persona.review_needs_you" to PicoOsHooks.ResolvedIntentCommand.ReviewNeedsYou,
            "persona.open_agent_window" to PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow("mac-a", "s1"),
            "persona.open_remote_screen" to PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen("mac-a"),
            "persona.start_qr_pairing" to PicoOsHooks.ResolvedIntentCommand.StartQrPairing,
            "persona.start_voice_input" to PicoOsHooks.ResolvedIntentCommand.StartVoiceInput,
            "persona.enter_demo" to PicoOsHooks.ResolvedIntentCommand.EnterDemo,
        )
        assertEquals(AppFunctionDispatcher.methodNames.keys, expected.keys)
        expected.forEach { (id, command) ->
            val outcome = AppFunctionDispatcher.resolve(id, machineId = "mac-a", sessionId = "s1")
            assertEquals(AppFunctionDispatcher.Outcome.Dispatch(id, command), outcome)
        }
    }

    @Test
    fun appFunctionLaunchCarriesTheSameCommandThroughTheIntent() {
        // What the service starts LaunchActivity with must read back, through the intent path, as the resolved command.
        for (spec in PicoOsHooks.declaredFunctions) {
            for ((machine, session) in listOf("mac-a" to "s1", null to null, "mac-a" to null)) {
                val outcome = AppFunctionDispatcher.resolve(spec.id, machine, session)
                if (outcome !is AppFunctionDispatcher.Outcome.Dispatch) continue
                val launch = requireNotNull(AppFunctionDispatcher.launch(outcome))
                assertEquals(spec.action, launch.action)
                assertEquals(
                    spec.id,
                    outcome.command,
                    PicoOsHooks.commandForAction(
                        launch.action,
                        launch.extras[PicoOsHooks.EXTRA_MACHINE_ID],
                        launch.extras[PicoOsHooks.EXTRA_SESSION_ID],
                    ),
                )
            }
        }
        assertNull(PicoOsHooks.commandForAction("persona.spacepro.ACTION_UNKNOWN", null, null))
    }

    @Test
    fun appFunctionEnterDemoIsRefusedWhileConnected() {
        val id = "persona.enter_demo"
        val refused = AppFunctionDispatcher.resolve(id, connectedToHub = true)
        assertEquals(AppFunctionDispatcher.Outcome.Rejected(id, AppFunctionDispatcher.Reason.ConnectedToHub), refused)
        val result = AppFunctionDispatcher.result(refused, shown = true)
        assertFalse(result.accepted)
        assertEquals(AppFunctionDispatcher.DETAIL_CONNECTED, result.detail)
        assertEquals(
            AppFunctionDispatcher.Outcome.Dispatch(id, PicoOsHooks.ResolvedIntentCommand.EnterDemo),
            AppFunctionDispatcher.resolve(id, connectedToHub = false),
        )
        // Navigation is never refused for being connected.
        assertTrue(AppFunctionDispatcher.resolve("persona.open_agents", connectedToHub = true) is AppFunctionDispatcher.Outcome.Dispatch)
    }

    @Test
    fun appFunctionOptionalIdsArePublishedAsNotRequired() {
        // The compiler marks a parameter without a Kotlin default required, and androidx's request builder then refuses
        // a call that leaves it out; the ids the descriptions say may be left out must stay optional.
        val xml = File("build/generated/ksp/debug/resources/assets/persona_app_functions.xml")
        assertTrue("generated App Functions XML is missing: ${xml.path}", xml.isFile)
        val parameters = DocumentBuilderFactory.newInstance().newDocumentBuilder().parse(xml)
            .getElementsByTagName("parameters")
        val ids = (0 until parameters.length).map { parameters.item(it) as org.w3c.dom.Element }
            .filter { it.childText("name") in setOf("machineId", "sessionId") }
        assertEquals("openAgentWindow's two ids and openRemoteScreen's machineId", 3, ids.size)
        ids.forEach { assertNotEquals("${it.childText("name")} is published as required", "true", it.childText("isRequired")) }
    }

    private fun org.w3c.dom.Element.childText(tag: String): String? =
        (0 until childNodes.length).map { childNodes.item(it) }.firstOrNull { it.nodeName == tag }?.textContent?.trim()

    @Test
    fun appFunctionUnknownIdIsRejected() {
        assertEquals(
            AppFunctionDispatcher.Outcome.Rejected("persona.delete_everything", AppFunctionDispatcher.Reason.UnknownFunction),
            AppFunctionDispatcher.resolve("persona.delete_everything"),
        )
    }

    @Test
    fun appFunctionAgentWindowNeedsBothIdsOrNeither() {
        val id = "persona.open_agent_window"
        val partial = AppFunctionDispatcher.Outcome.Rejected(id, AppFunctionDispatcher.Reason.PartialAgentTarget)
        assertEquals(partial, AppFunctionDispatcher.resolve(id, "mac-a", null))
        assertEquals(partial, AppFunctionDispatcher.resolve(id, null, "s1"))
        assertEquals(partial, AppFunctionDispatcher.resolve(id, "mac-a", " "))
        assertEquals(
            AppFunctionDispatcher.Outcome.Dispatch(id, PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow(null, null)),
            AppFunctionDispatcher.resolve(id, "", " "),
        )
        assertEquals(
            AppFunctionDispatcher.Outcome.Dispatch(id, PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow("mac-a", "s1")),
            AppFunctionDispatcher.resolve(id, "mac-a", "s1"),
        )
    }

    @Test
    fun appFunctionBlankMachineIdBecomesNullAndRejectedNeverAccepted() {
        val id = "persona.open_remote_screen"
        assertEquals(
            AppFunctionDispatcher.Outcome.Dispatch(id, PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen(null)),
            AppFunctionDispatcher.resolve(id, "  "),
        )
        val dispatch = AppFunctionDispatcher.resolve("persona.enter_demo")
        assertEquals(
            AppFunctionDispatcher.Result("persona.enter_demo", true, AppFunctionDispatcher.DETAIL_SHOWN),
            AppFunctionDispatcher.result(dispatch, shown = true),
        )
        assertEquals(
            AppFunctionDispatcher.Result("persona.enter_demo", false, AppFunctionDispatcher.DETAIL_NOT_SHOWN),
            AppFunctionDispatcher.result(dispatch, shown = false),
        )
        val rejected = listOf(
            AppFunctionDispatcher.resolve("persona.nope"),
            AppFunctionDispatcher.resolve("persona.open_agent_window", "mac-a", null),
        )
        rejected.forEach { outcome ->
            assertFalse(AppFunctionDispatcher.result(outcome, shown = true).accepted)
            assertFalse(AppFunctionDispatcher.result(outcome, shown = false).accepted)
        }
    }

    // endregion

    // region 3D orb stage sizing

    @Test
    fun orbStageFitsItsSlotAndIsTheOnlySizeTheOrbUses() {
        val stage = persona.spacepro.ui.SpatialTokens.OrbStage
        val slot = persona.spacepro.ui.SpatialTokens.OrbSlot
        assertTrue(stage.value > 0f)
        assertTrue(stage <= slot)
        // The 3D stage and the flat fallback share one token for width, height and depth; no hard-coded orb size.
        val source = File("src/main/kotlin/persona/spacepro/ui/VoiceOrbVolumeWindow.kt").readText()
        val orbCode = source.substring(source.indexOf("private fun VolumetricAudioOrb("))
            .substringBefore("private fun LiveSpeechWaveformRibbon(")
        assertTrue(orbCode.contains("requiredDepth(SpatialTokens.OrbStage)"))
        assertEquals(2, Regex("""Modifier\.size\(SpatialTokens\.OrbStage\)""").findAll(orbCode).count())
        assertTrue(orbCode.contains(".size(SpatialTokens.OrbSlot)"))
        assertFalse(orbCode.contains("132.dp"))
        assertFalse(orbCode.contains("144.dp"))
    }

    // endregion
}
