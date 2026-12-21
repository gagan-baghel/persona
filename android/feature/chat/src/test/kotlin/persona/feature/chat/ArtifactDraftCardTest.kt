package persona.feature.chat

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.ArtifactConfirmCardPayload
import persona.core.contracts.ArtifactDraft
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactDraftJsonRequest
import persona.core.contracts.ArtifactDraftPublishRequest
import persona.core.contracts.ArtifactDraftStatus
import persona.core.contracts.ArtifactLinkResponse
import persona.core.contracts.ArtifactListResponse
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactOwnerSessionResponse
import persona.core.contracts.ArtifactPreviewTokenResponse
import persona.core.contracts.ArtifactSourceKind
import persona.core.contracts.ArtifactStatus
import persona.core.contracts.ArtifactUpdateRequest
import persona.core.contracts.ArtifactVersion
import persona.core.contracts.ArtifactWarning
import persona.core.contracts.ArtifactsApiException
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.WEB_PUBLISH_TOOL
import persona.core.contracts.api.ArtifactsApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JCard
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ArtifactDraftCardTest {
    @get:Rule val rule = createComposeRule()

    @Test
    fun previewsOnlyOnDedicatedOriginAndPublishesWithBindingAfter409Reload() {
        val fakeApi = FakeChatArtifactsApi(failFirstPublishWith409 = true)
        val openedUrls = mutableListOf<String>()
        val interaction = Interaction(
            id = "ix_pub_1",
            kind = "question",
            toolName = WEB_PUBLISH_TOOL,
            toolInput = Json.parseToJsonElement(
                """
                {
                  "draft_id": "drf_1",
                  "revision": 1,
                  "content_sha256": "sha_v1",
                  "preview_url": "https://pages.example.com/p/prev_v1/",
                  "title": "Q4 Launch Brief",
                  "summary": "Executive summary page",
                  "network_level": "open",
                  "allow_downloads": true,
                  "suggested_expiry_days": 7,
                  "allow_auto_update_opt_in": true,
                  "file_count": 3,
                  "total_bytes": 18432,
                  "warnings": [
                    { "kind": "secret_suspected", "file": "config.js", "line": 12, "snippet": "token=***" }
                  ],
                  "source_kind": "agent_session",
                  "source_machine_name": "Studio",
                  "source_session_title": "Launch prep"
                }
                """.trimIndent(),
            ),
        )
        val host = ArtifactsChatHost(
            api = fakeApi,
            hubOrigin = "https://hub.example.com",
            publishingOrigin = "https://pages.example.com",
            onOpenExternalUrl = { openedUrls += it },
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalArtifactsChatHost provides host) {
                    InteractionPanel(
                        requests = listOf(interaction),
                        machine = null,
                        maxHeight = 640.dp,
                        busyId = null,
                        uncertainIds = emptySet(),
                        onResolve = { _, _ -> },
                        onTerminal = null,
                        onOverlay = {},
                    )
                }
            }
        }

        rule.onNodeWithText("Q4 Launch Brief").assertIsDisplayed()
        rule.onNodeWithTag("artifact-warnings-box").assertIsDisplayed()

        // Preview opens strictly on the publishing origin.
        rule.onNodeWithTag("artifact-draft-preview").performScrollTo().performClick()
        assertEquals(listOf("https://pages.example.com/p/prev_v1/"), openedUrls)

        // Choose 30 days and enable auto-update, then publish -> hits 409 draft_changed first.
        rule.onNodeWithTag("artifact-expiry-30").performScrollTo().performClick()
        rule.onNodeWithTag("artifact-draft-auto-update").performScrollTo().performClick()
        rule.onNodeWithTag("artifact-draft-publish").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("artifact-draft-changed-notice").performScrollTo().assertIsDisplayed()
        assertEquals(1, fakeApi.publishRequests.size)
        assertEquals(1L, fakeApi.publishRequests[0].expectedRevision)
        assertEquals("sha_v1", fakeApi.publishRequests[0].contentSha256)
        assertEquals(true, fakeApi.publishRequests[0].confirmed)
        assertEquals(30, fakeApi.publishRequests[0].expiresInDays)
        assertEquals(true, fakeApi.publishRequests[0].autoUpdate)

        // Second publish uses reloaded revision=2 and sha_v2!
        rule.onNodeWithTag("artifact-draft-publish").performClick()
        rule.waitForIdle()

        assertEquals(2, fakeApi.publishRequests.size)
        assertEquals(2L, fakeApi.publishRequests[1].expectedRevision)
        assertEquals("sha_v2", fakeApi.publishRequests[1].contentSha256)
        rule.onNodeWithTag("artifact-draft-published").assertIsDisplayed()
    }

    @Test
    fun refusesSameOriginPreviewUrl() {
        val fakeApi = FakeChatArtifactsApi()
        val openedUrls = mutableListOf<String>()
        val payload = ArtifactConfirmCardPayload(
            draftId = "drf_bad",
            revision = 1,
            contentSha256 = "sha_1",
            previewUrl = "https://hub.example.com/p/same_origin/",
            title = "Bad Origin Draft",
        )
        val host = ArtifactsChatHost(
            api = fakeApi,
            hubOrigin = "https://hub.example.com",
            onOpenExternalUrl = { openedUrls += it },
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactDraftCard(
                    interactionId = "ix_bad",
                    initialPayload = payload,
                    hostOverride = host,
                )
            }
        }

        rule.onNodeWithTag("artifact-draft-preview").performClick()
        rule.waitForIdle()

        assertTrue(openedUrls.isEmpty())
        rule.onNodeWithTag("artifact-draft-error").assertIsDisplayed()
    }

    @Test
    fun declinesDraftCleanly() {
        val fakeApi = FakeChatArtifactsApi()
        val payload = ArtifactConfirmCardPayload(
            draftId = "drf_dec",
            revision = 4,
            contentSha256 = "sha_4",
            previewUrl = "https://pages.example.com/p/p4/",
            title = "Decline Me",
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactDraftCard(
                    interactionId = "ix_dec",
                    initialPayload = payload,
                    hostOverride = ArtifactsChatHost(api = fakeApi, hubOrigin = "https://hub.example.com"),
                )
            }
        }

        rule.onNodeWithTag("artifact-draft-decline").performClick()
        rule.waitForIdle()

        assertEquals(listOf("drf_dec" to 4L), fakeApi.declined)
        rule.onNodeWithTag("artifact-draft-declined").assertIsDisplayed()
    }

    @Test
    fun lazilyResolvesGroupPublishingOriginAndBlocksAlternateHubOrigin() {
        val hubBApi = FakeChatArtifactsApi(publicOrigin = "https://pages-b.example.com")
        val openedUrls = mutableListOf<String>()
        var currentPayload by mutableStateOf(
            ArtifactConfirmCardPayload(
                draftId = "drf_b_ok",
                revision = 1,
                contentSha256 = "sha_b",
                previewUrl = "https://pages-b.example.com/p/b_tok/",
                title = "Hub B Draft",
            ),
        )
        // Simulate merged-mode Hub B: publishingOrigin is empty (not inherited from Hub A),
        // and hubOrigins lists both Hub B's public and LAN addresses.
        val hostB = ArtifactsChatHost(
            api = hubBApi,
            hubOrigins = { setOf("https://hub-b.example.com", "https://hub-b-alt.example.net:8080") },
            hubScopePath = "hub-b",
            publishingOrigin = "",
            onOpenExternalUrl = { openedUrls += it },
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactDraftCard(
                    interactionId = currentPayload.draftId,
                    initialPayload = currentPayload,
                    hostOverride = hostB,
                )
            }
        }
        rule.waitForIdle()

        // Hub B's own publishing origin is allowed via lazy getConfig().
        rule.onNodeWithTag("artifact-draft-preview").performClick()
        rule.waitForIdle()
        assertEquals(listOf("https://pages-b.example.com/p/b_tok/"), openedUrls)

        // Hub B's alternate address must be rejected even when preview path looks valid.
        rule.runOnIdle {
            currentPayload = currentPayload.copy(
                draftId = "drf_b_alt",
                previewUrl = "https://hub-b-alt.example.net:8080/p/b_tok/",
            )
        }
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-draft-preview").performClick()
        rule.waitForIdle()
        assertEquals(1, openedUrls.size)
        rule.onNodeWithTag("artifact-draft-error").assertIsDisplayed()

        // Hub A's publishing origin must also be rejected for Hub B's draft.
        rule.runOnIdle {
            currentPayload = currentPayload.copy(
                draftId = "drf_a_origin",
                previewUrl = "https://pages-a.example.com/p/a_tok/",
            )
        }
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-draft-preview").performClick()
        rule.waitForIdle()
        assertEquals(1, openedUrls.size)
        rule.onNodeWithTag("artifact-draft-error").assertIsDisplayed()
    }

    @Test
    fun updateCardPreservesExpiryShowsChangeNoteAndInheritedSummary() {
        val fakeApi = FakeChatArtifactsApi()
        val payload = ArtifactConfirmCardPayload(
            draftId = "drf_upd_card",
            revision = 3,
            contentSha256 = "sha_v3",
            previewUrl = "https://pages.example.com/p/upd_tok/",
            title = "Release Notes",
            summary = "Inherited live page summary",
            targetArtifactId = "art_live_9",
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            suggestedExpiryDays = -1,
            currentExpiresAt = "2026-12-25T12:00:00Z",
            currentExpiryLongTerm = false,
            fileCount = 2,
            totalBytes = 4_096L,
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactDraftCard(
                    interactionId = "ix_upd_card",
                    initialPayload = payload,
                    hostOverride = ArtifactsChatHost(
                        api = fakeApi,
                        hubOrigin = "https://hub.example.com",
                        publishingOrigin = "https://pages.example.com",
                    ),
                    previewRenderer = { _, _, onLoaded, _, mod ->
                        androidx.compose.runtime.LaunchedEffect(Unit) { onLoaded() }
                        Box(mod)
                    },
                )
            }
        }
        rule.waitForIdle()

        // Inherited summary and Keep current note are shown by default.
        rule.onNodeWithText("Inherited live page summary").assertIsDisplayed()
        rule.onNodeWithTag("artifact-expiry-keep").assertIsDisplayed()
        rule.onNodeWithTag("artifact-expiry-note-keep").assertIsDisplayed()

        // Selecting 30 days displays the explicit "Expiry changes from X to Y" notice.
        rule.onNodeWithTag("artifact-expiry-30").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-expiry-note-change").performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("Expiry changes from", substring = true).assertIsDisplayed()

        // Switching back to Keep current omits expires_in_days (null) on publish.
        rule.onNodeWithTag("artifact-expiry-keep").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-expiry-note-keep").assertIsDisplayed()

        rule.onNodeWithTag("artifact-draft-publish").performClick()
        rule.waitForIdle()
        assertEquals(1, fakeApi.publishRequests.size)
        assertNull(fakeApi.publishRequests.single().expiresInDays)
        rule.onNodeWithTag("artifact-draft-published").assertIsDisplayed()
    }

    @Test
    fun previewLoadFailureFallbackOffersOpenInBrowserAndRetry() {
        val fakeApi = FakeChatArtifactsApi()
        val openedUrls = mutableListOf<String>()
        val attemptsSeen = mutableListOf<Int>()
        val payload = ArtifactConfirmCardPayload(
            draftId = "drf_prev_err",
            revision = 1,
            contentSha256 = "sha_1",
            previewUrl = "https://pages.example.com/p/err_tok/",
            title = "Preview Fallback Page",
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactDraftCard(
                    interactionId = "ix_prev_err",
                    initialPayload = payload,
                    hostOverride = ArtifactsChatHost(
                        api = fakeApi,
                        hubOrigin = "https://hub.example.com",
                        publishingOrigin = "https://pages.example.com",
                        onOpenExternalUrl = { openedUrls += it },
                    ),
                    previewRenderer = { _, attempt, onLoaded, onFailed, mod ->
                        androidx.compose.runtime.LaunchedEffect(attempt) {
                            attemptsSeen += attempt
                            if (attempt == 0) onFailed() else onLoaded()
                        }
                        Box(mod)
                    },
                )
            }
        }
        rule.waitForIdle()

        // Fallback panel renders with Open in browser and Retry actions; Publish remains clickable.
        rule.onNodeWithTag("artifact-preview-error").performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("Preview couldn't load").assertIsDisplayed()
        rule.onNodeWithTag("artifact-preview-open-browser").performScrollTo().performClick()
        assertEquals(listOf("https://pages.example.com/p/err_tok/"), openedUrls)

        // Retry increments attempt and recovers cleanly when the second load succeeds.
        rule.onNodeWithTag("artifact-preview-retry").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(listOf(0, 1), attemptsSeen)
        rule.onNodeWithTag("artifact-preview-error").assertDoesNotExist()
        rule.onNodeWithTag("artifact-preview-frame").performScrollTo().assertIsDisplayed()
    }

    @Test
    fun chatWebPublishCardNeverDuplicatesRawMarkdownMetadataExpandedOrFolded() {
        val fakeApi = FakeChatArtifactsApi()
        val rawMarkdownSentinel = "RAW_MARKDOWN_METADATA_LINE"
        val interaction = Interaction(
            id = "ix_dedupe_1",
            kind = "question",
            toolName = WEB_PUBLISH_TOOL,
            questions = listOf(
                Question(
                    question = "**Publish web page**\n- Network: standard\n- $rawMarkdownSentinel",
                ),
            ),
            toolInput = Json.parseToJsonElement(
                """
                {
                  "draft_id": "drf_dedupe",
                  "revision": 1,
                  "content_sha256": "sha_dedupe",
                  "preview_url": "https://pages.example.com/p/dedupe/",
                  "title": "Clean Card Title",
                  "summary": "Concise structured summary",
                  "network_level": "standard",
                  "allow_downloads": false,
                  "suggested_expiry_days": 7,
                  "file_count": 1,
                  "total_bytes": 1024
                }
                """.trimIndent(),
            ),
        )
        val folds = RequestFolds()
        val host = ArtifactsChatHost(
            api = fakeApi,
            hubOrigin = "https://hub.example.com",
            publishingOrigin = "https://pages.example.com",
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalArtifactsChatHost provides host) {
                    InteractionPanel(
                        requests = listOf(interaction),
                        machine = null,
                        maxHeight = 640.dp,
                        busyId = null,
                        uncertainIds = emptySet(),
                        onResolve = { _, _ -> },
                        onTerminal = null,
                        onOverlay = {},
                        folds = folds,
                    )
                }
            }
        }
        rule.waitForIdle()

        // Expanded card shows structured fields and never duplicates raw markdown question lines.
        rule.onNodeWithText("Clean Card Title").assertIsDisplayed()
        rule.onNodeWithText("Concise structured summary").assertIsDisplayed()
        rule.onNodeWithText(rawMarkdownSentinel, substring = true).assertDoesNotExist()

        // Folded card uses the structured summary preview instead of raw markdown lines.
        rule.runOnIdle { folds.set("ix_dedupe_1", true) }
        rule.waitForIdle()
        rule.onNodeWithText(rawMarkdownSentinel, substring = true).assertDoesNotExist()
        rule.onNodeWithText("Concise structured summary", substring = true).assertIsDisplayed()
    }

    @Test
    fun captureUpdateCardAndPreviewFallback360dpShotsWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_26443_SHOTS_DIR") ?: System.getProperty("PERSONA_26443_SHOTS_DIR"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).apply { mkdirs() }
        val payload = ArtifactConfirmCardPayload(
            draftId = "drf_upd_shot",
            revision = 4,
            contentSha256 = "sha_upd_shot",
            previewUrl = "https://pages.example.com/p/upd_shot/",
            title = "Q4 Product Roadmap v2",
            summary = "Updated milestone timeline keeping the same public link.",
            targetArtifactId = "art_live_1",
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            suggestedExpiryDays = 30,
            currentExpiresAt = "2026-12-22T18:00:00Z",
            currentExpiryLongTerm = false,
            allowAutoUpdateOptIn = false,
            fileCount = 6,
            totalBytes = 58_400L,
        )
        val fakeApi = FakeChatArtifactsApi()
        val configs = listOf(
            Triple("en", Locale.ENGLISH, false),
            Triple("en", Locale.ENGLISH, true),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, false),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, true),
            Triple("ja", Locale.JAPANESE, false),
            Triple("ja", Locale.JAPANESE, true),
        )
        var active by mutableStateOf(configs.first())
        rule.setContent {
            val (tag, locale, dark) = active
            val suffix = if (dark) "dark" else "light"
            val baseCtx = LocalContext.current
            val cfg = Configuration(baseCtx.resources.configuration).apply { setLocale(locale) }
            val localizedCtx = baseCtx.createConfigurationContext(cfg)
            key(tag, dark) {
                CompositionLocalProvider(
                    LocalContext provides localizedCtx,
                    LocalConfiguration provides cfg,
                    LocalResources provides localizedCtx.resources,
                ) {
                    PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                        Box(
                            Modifier
                                .width(360.dp)
                                .background(PersonaTheme.palette.background)
                                .padding(Tokens.Space.m)
                                .testTag("shot-update-card"),
                        ) {
                            JCard(modifier = Modifier.fillMaxWidth()) {
                                ArtifactDraftCard(
                                    interactionId = "ix_upd_$tag-$suffix",
                                    initialPayload = payload,
                                    hostOverride = ArtifactsChatHost(
                                        api = fakeApi,
                                        hubOrigin = "https://hub.example.com",
                                        publishingOrigin = "https://pages.example.com",
                                    ),
                                    initialPreviewState = ArtifactPreviewState.Error,
                                )
                            }
                        }
                    }
                }
            }
        }
        for (entry in configs) {
            val (tag, _, dark) = entry
            val suffix = if (dark) "dark" else "light"
            rule.runOnIdle { active = entry }
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot-update-card").captureToImage().asAndroidBitmap()
            val file = File(outDir, "update_confirm_card_360dp_${tag}_$suffix.png")
            file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            assertTrue(file.length() > 0L)
        }
    }

    @Test
    fun captureDraftCard360dpLightDarkLocalesWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_24820_SHOTS_DIR") ?: System.getProperty("PERSONA_24820_SHOTS_DIR"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).apply { mkdirs() }
        val payload = ArtifactConfirmCardPayload(
            draftId = "drf_shot",
            revision = 2,
            contentSha256 = "sha_shot",
            previewUrl = "https://pages.example.com/p/shot_tok/",
            title = "Q4 Product Roadmap & Metrics",
            summary = "Interactive static report with milestone charts and release timeline.",
            networkLevel = ArtifactNetworkLevel.Open,
            allowDownloads = true,
            suggestedExpiryDays = 7,
            allowAutoUpdateOptIn = true,
            fileCount = 5,
            totalBytes = 42_500L,
            warnings = listOf(
                ArtifactWarning(
                    kind = "secret_suspected",
                    file = "assets/env.js",
                    line = 8,
                    snippet = "API_TOKEN=\"pk_test_...\"",
                ),
            ),
            sourceKind = ArtifactSourceKind.AgentSession,
            sourceMachineName = "Workstation",
            sourceSessionTitle = "Roadmap Builder",
        )
        val fakeApi = FakeChatArtifactsApi()
        val configs = listOf(
            Triple("en", Locale.ENGLISH, false),
            Triple("en", Locale.ENGLISH, true),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, false),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, true),
            Triple("ja", Locale.JAPANESE, false),
            Triple("ja", Locale.JAPANESE, true),
        )
        var active by mutableStateOf(configs.first())
        rule.setContent {
            val (tag, locale, dark) = active
            val suffix = if (dark) "dark" else "light"
            val baseCtx = LocalContext.current
            val cfg = Configuration(baseCtx.resources.configuration).apply { setLocale(locale) }
            val localizedCtx = baseCtx.createConfigurationContext(cfg)
            key(tag, dark) {
                CompositionLocalProvider(
                    LocalContext provides localizedCtx,
                    LocalConfiguration provides cfg,
                    LocalResources provides localizedCtx.resources,
                ) {
                    PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                        Box(
                            Modifier
                                .width(360.dp)
                                .background(PersonaTheme.palette.background)
                                .padding(Tokens.Space.m)
                                .testTag("shot-root"),
                        ) {
                            JCard(modifier = Modifier.fillMaxWidth()) {
                                ArtifactDraftCard(
                                    interactionId = "ix_$tag-$suffix",
                                    initialPayload = payload,
                                    hostOverride = ArtifactsChatHost(
                                        api = fakeApi,
                                        hubOrigin = "https://hub.example.com",
                                        publishingOrigin = "https://pages.example.com",
                                    ),
                                )
                            }
                        }
                    }
                }
            }
        }
        for (entry in configs) {
            val (tag, _, dark) = entry
            val suffix = if (dark) "dark" else "light"
            rule.runOnIdle { active = entry }
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
            val file = File(outDir, "draft_card_360dp_${tag}_$suffix.png")
            file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            assertTrue(file.length() > 0L)
        }
    }

    private class FakeChatArtifactsApi(
        private var failFirstPublishWith409: Boolean = false,
        private val publicOrigin: String = "https://pages.example.com",
    ) : ArtifactsApi {
        val publishRequests = mutableListOf<ArtifactDraftPublishRequest>()
        val declined = mutableListOf<Pair<String, Long>>()

        override suspend fun getConfig() = ArtifactConfig(enabled = true, publicOrigin = publicOrigin)
        override suspend fun listArtifacts() = ArtifactListResponse()
        override suspend fun getArtifactLink(id: String) = ArtifactLinkResponse("https://pages.example.com/s/$id/")
        override suspend fun mintPreviewToken(id: String) = ArtifactPreviewTokenResponse("https://pages.example.com/p/$id/")
        override suspend fun updateArtifact(id: String, patch: ArtifactUpdateRequest) = Artifact(artifactId = id)
        override suspend fun listVersions(id: String) = emptyList<ArtifactVersion>()
        override suspend fun restoreVersion(id: String, version: Int, expectedRevision: Long) = Artifact(artifactId = id)
        override suspend fun revokeArtifact(id: String, expectedRevision: Long) = Artifact(artifactId = id)
        override suspend fun republishArtifact(id: String, expectedRevision: Long, expiresInDays: Int) = Artifact(artifactId = id)
        override suspend fun listDrafts() = emptyList<ArtifactDraft>()

        override suspend fun getDraft(draftId: String): ArtifactDraftDetailResponse = ArtifactDraftDetailResponse(
            draft = ArtifactDraft(
                draftId = draftId,
                title = "Q4 Launch Brief",
                summary = "Executive summary page (updated)",
                status = ArtifactDraftStatus.Pending,
                revision = 2,
                contentSha256 = "sha_v2",
                networkLevel = ArtifactNetworkLevel.Open,
                allowDownloads = true,
                allowAutoUpdateOptIn = true,
                fileCount = 3,
                totalBytes = 19_000L,
            ),
            previewUrl = "https://pages.example.com/p/prev_v2/",
        )

        override suspend fun createDraftJson(request: ArtifactDraftJsonRequest) = throw UnsupportedOperationException()
        override suspend fun createDraftUpload(
            bytes: ByteArray,
            contentType: String,
            title: String,
            summary: String?,
            networkLevel: ArtifactNetworkLevel?,
            allowDownloads: Boolean?,
            expiresInDays: Int?,
            targetArtifactId: String?,
            draftId: String?,
        ) = throw UnsupportedOperationException()

        override suspend fun publishDraft(draftId: String, request: ArtifactDraftPublishRequest): Artifact {
            publishRequests += request
            if (failFirstPublishWith409) {
                failFirstPublishWith409 = false
                throw ArtifactsApiException("draft_changed", "Draft changed after preview", 409)
            }
            return Artifact(
                artifactId = "art_live_1",
                title = "Q4 Launch Brief",
                status = ArtifactStatus.Active,
                currentVersion = 1,
                revision = 1,
                url = "https://pages.example.com/s/live_tok/",
            )
        }

        override suspend fun declineDraft(draftId: String, expectedRevision: Long): ArtifactDraft {
            declined += draftId to expectedRevision
            return ArtifactDraft(draftId = draftId, status = ArtifactDraftStatus.Declined, revision = expectedRevision + 1)
        }

        override suspend fun mintOwnerSession(artifactId: String) = ArtifactOwnerSessionResponse(
            publicUrl = "https://pages.example.com/s/$artifactId/",
            claimUrl = "https://pages.example.com/s/$artifactId/__persona/claim?c=code",
        )
    }
}
