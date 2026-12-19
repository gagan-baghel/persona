package persona.feature.assistant.artifacts

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import kotlinx.serialization.json.Json
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction
import kotlinx.coroutines.flow.MutableStateFlow
import persona.core.contracts.Artifact
import persona.core.contracts.ArtifactConfig
import persona.core.contracts.ArtifactDraft
import persona.core.contracts.ArtifactDraftDetailResponse
import persona.core.contracts.ArtifactDraftJsonRequest
import persona.core.contracts.ArtifactDraftPublishRequest
import persona.core.contracts.ArtifactDraftStatus
import persona.core.contracts.ArtifactLinkResponse
import persona.core.contracts.ArtifactListResponse
import persona.core.contracts.ArtifactNetworkLevel
import persona.core.contracts.ArtifactOwnerSessionResponse
import persona.core.contracts.ArtifactOwnerSessionsRevokeAllResponse
import persona.core.contracts.ArtifactPermanentDeleteResponse
import persona.core.contracts.ArtifactPreviewTokenResponse
import persona.core.contracts.ArtifactSourceKind
import persona.core.contracts.ArtifactStateEntryAuthor
import persona.core.contracts.ArtifactStateExportResult
import persona.core.contracts.ArtifactStateItem
import persona.core.contracts.ArtifactStateLimits
import persona.core.contracts.ArtifactStateListResponse
import persona.core.contracts.ArtifactStateScope
import persona.core.contracts.ArtifactStateScopeTarget
import persona.core.contracts.ArtifactStateUsage
import persona.core.contracts.ArtifactStateWriter
import persona.core.contracts.ArtifactStatus
import persona.core.contracts.ArtifactUpdateRequest
import persona.core.contracts.ArtifactVersion
import persona.core.contracts.ArtifactsApiException
import persona.core.contracts.api.ArtifactsApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.ByteArrayInputStream
import java.io.File
import java.util.Locale
import persona.core.contracts.ArtifactLimits
import persona.core.contracts.ArtifactWarning
import persona.core.domain.artifacts.ArtifactPageDataState
import persona.core.domain.artifacts.DraftPublishOutcome
import persona.feature.chat.ArtifactPreviewFrame
import persona.feature.chat.ArtifactPreviewState
import persona.core.designsystem.R as DesignR

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class PublishedPagesScreenTest {
    @get:Rule val rule = createComposeRule()

    @Test
    fun supportsCopyExtendAutoUpdateOffVersionsRollbackRevokeAndRepublish() {
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(
                Artifact(
                    artifactId = "art_1",
                    title = "Team Handbook",
                    summary = "Onboarding guide and runbooks",
                    status = ArtifactStatus.Active,
                    expired = false,
                    currentVersion = 2,
                    revision = 5,
                    networkLevel = ArtifactNetworkLevel.Standard,
                    allowDownloads = false,
                    fileCount = 4,
                    totalBytes = 24_576L,
                    viewCount = 17,
                    autoUpdateEnabled = true,
                    canToggleAutoUpdate = true,
                    expiresAt = "2026-12-25T12:00:00Z",
                ),
            ),
            versions = listOf(
                ArtifactVersion(version = 2, title = "Team Handbook", byKind = "owner", fileCount = 4, totalBytes = 24_576L),
                ArtifactVersion(version = 1, title = "Team Handbook v1", byKind = "assistant_confirmed", fileCount = 3, totalBytes = 18_000L),
            ),
        )
        val openedUrls = mutableListOf<String>()

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                PublishedPagesScreen(
                    api = fakeApi,
                    hubOrigin = "https://hub.example.com",
                    onOpenExternalUrl = { openedUrls += it },
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithText("Team Handbook").assertIsDisplayed()

        // Copy link calls /link
        rule.onNodeWithTag("artifact-copy-art_1").performClick()
        rule.waitForIdle()
        assertEquals(listOf("art_1"), fakeApi.copiedLinks)

        // Preview mints preview token, opens embedded preview sheet, and opens browser on publishing origin
        rule.onNodeWithTag("artifact-preview-art_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-preview-sheet").assertIsDisplayed()
        rule.onNodeWithTag("artifact-draft-preview").performClick()
        rule.waitForIdle()
        assertEquals(listOf("https://pages.example.com/p/prev_art_1/"), openedUrls)
        rule.onNodeWithTag("artifact-preview-close").performClick()
        rule.waitForIdle()

        // Turn off auto-update
        rule.onNodeWithTag("artifact-auto-off-art_1").performClick()
        rule.waitForIdle()
        assertFalse(fakeApi.artifacts.single().autoUpdateEnabled)

        // Extend expiry to 30 days
        rule.onNodeWithTag("artifact-extend-art_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-extend-choice-30").performClick()
        rule.waitForIdle()
        assertTrue(fakeApi.patches.any { it.expiresInDays == 30 })

        // View version history & roll back to v1 with confirmation dialog
        rule.onNodeWithTag("artifact-versions-art_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-version-restore-1").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Restore v1").performClick()
        rule.waitForIdle()
        assertEquals(listOf("art_1" to 1), fakeApi.restored)
        assertEquals(3, fakeApi.artifacts.single().currentVersion)

        // Revoke with confirmation dialog
        rule.onNodeWithTag("artifact-revoke-art_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Confirm revoke").performClick()
        rule.waitForIdle()
        assertEquals(ArtifactStatus.Revoked, fakeApi.artifacts.single().status)

        // Republish with new link
        rule.onNodeWithTag("artifact-republish-art_1").performClick()
        rule.waitForIdle()
        assertEquals(ArtifactStatus.Active, fakeApi.artifacts.single().status)
        rule.onNodeWithText("https://pages.example.com/s/repub_art_1/").assertIsDisplayed()
    }

    @Test
    fun oldHub404DegradesCleanlyToDisabledState() {
        val oldHub = FakeAssistantArtifactsApi(
            configError = ArtifactsApiException("not_found", "Not found", 404),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                PublishedPagesScreen(api = oldHub)
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Web publishing is not configured").assertIsDisplayed()
    }

    @Test
    fun boundedUploadReaderRejectsOversizedStreamsAndComputesLimit() {
        val small = ByteArray(1024) { 42 }
        val read = readBoundedBytes(ByteArrayInputStream(small), 1024L)
        assertEquals(1024, read?.size)

        val tooBig = ByteArray(1025) { 42 }
        assertEquals(null, readBoundedBytes(ByteArrayInputStream(tooBig), 1024L))

        assertEquals(DEFAULT_MAX_UPLOAD_BYTES, effectiveUploadLimitBytes(ArtifactConfig()))
        assertEquals(5_000_000L, effectiveUploadLimitBytes(ArtifactConfig(limits = ArtifactLimits(maxSiteBytes = 5_000_000L))))
        assertEquals(
            HARD_MAX_UPLOAD_BYTES,
            effectiveUploadLimitBytes(ArtifactConfig(limits = ArtifactLimits(maxSiteBytes = 999_000_000L))),
        )
    }

    @Test
    fun pendingDraftReviewSheetSupportsAutoUpdateOptIn() {
        var publishedAutoUpdate: Boolean? = null
        val detail = ArtifactDraftDetailResponse(
            draft = ArtifactDraft(
                draftId = "drf_opt_1",
                title = "Live Metrics",
                status = ArtifactDraftStatus.Pending,
                revision = 1,
                contentSha256 = "sha_1",
                networkLevel = ArtifactNetworkLevel.Standard,
                allowAutoUpdateOptIn = true,
                sourceKind = ArtifactSourceKind.AgentSession,
                sourceMachineName = "Workstation",
                sourceSessionTitle = "Metrics Runner",
            ),
            previewUrl = "https://pages.example.com/p/opt_1/",
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                PendingDraftReviewSheet(
                    initialDetail = detail,
                    onOpenPreview = {},
                    onPublish = { _, _, autoUpdate ->
                        publishedAutoUpdate = autoUpdate
                        DraftPublishOutcome.Published(Artifact(artifactId = "art_opt_1", title = "Live Metrics"))
                    },
                    onDecline = {},
                    onPublished = {},
                    onDeclined = {},
                    onDismiss = {},
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-draft-auto-update").assertIsDisplayed().performClick()
        rule.onNodeWithText("Publish").performClick()
        rule.waitForIdle()
        assertEquals(true, publishedAutoUpdate)
    }

    @Test
    fun uploadNewVersionActionVisibleOnlyForActivePagesAndPublishesInPlaceWithRollback() {
        val activeArt = Artifact(
            artifactId = "art_active",
            title = "Team Guide",
            summary = "Existing onboarding docs",
            status = ArtifactStatus.Active,
            expired = false,
            currentVersion = 2,
            revision = 4,
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            fileCount = 2,
            totalBytes = 8_192L,
            expiresAt = "2026-12-25T12:00:00Z",
            url = "https://pages.example.com/s/same_public_link/",
        )
        val expiredArt = Artifact(
            artifactId = "art_expired",
            title = "Expired Page",
            status = ArtifactStatus.Active,
            expired = true,
            currentVersion = 1,
            revision = 1,
        )
        val revokedArt = Artifact(
            artifactId = "art_revoked",
            title = "Revoked Page",
            status = ArtifactStatus.Revoked,
            expired = false,
            currentVersion = 1,
            revision = 2,
        )
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(activeArt, expiredArt, revokedArt),
            versions = listOf(
                ArtifactVersion(version = 2, title = "Team Guide", byKind = "owner", fileCount = 2, totalBytes = 8_192L),
                ArtifactVersion(version = 1, title = "Team Guide", byKind = "assistant_confirmed", fileCount = 1, totalBytes = 4_096L),
            ),
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                PublishedPagesScreen(
                    api = fakeApi,
                    hubOrigin = "https://hub.example.com",
                )
            }
        }
        rule.waitForIdle()

        // Only the active page exposes "Upload new version"; expired & revoked hide it.
        rule.onNodeWithTag("artifact-upload-new-version-art_active").assertIsDisplayed()
        rule.onNodeWithTag("artifact-upload-new-version-art_expired").assertDoesNotExist()
        rule.onNodeWithTag("artifact-upload-new-version-art_revoked").assertDoesNotExist()

        // Open Upload new version for the active page: prefilled metadata + Keep current expiry + missing content hint.
        rule.onNodeWithTag("artifact-upload-new-version-art_active").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-upload-update-hint").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("artifact-expiry-keep").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("artifact-expiry-note-keep").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("artifact-upload-missing-hint").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("artifact-upload-publish").performScrollTo().assertIsNotEnabled()
        rule.onNodeWithTag("artifact-upload-preview").performScrollTo().assertIsNotEnabled()

        // Paste HTML and publish directly in one step keeping the same public link and current expiry.
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("artifact-upload-html-input")))
            .performScrollTo()
            .performTextInput("<h1>Version 3</h1>")
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-upload-missing-hint").assertDoesNotExist()
        rule.onNodeWithTag("artifact-upload-publish").performScrollTo().assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, fakeApi.jsonDraftRequests.size)
        val jsonReq = fakeApi.jsonDraftRequests.single()
        assertEquals("art_active", jsonReq.targetArtifactId)
        assertEquals("Team Guide", jsonReq.title)
        assertEquals("Existing onboarding docs", jsonReq.summary)
        assertNull(jsonReq.suggestedExpiryDays)

        assertEquals(1, fakeApi.publishRequests.size)
        assertNull(fakeApi.publishRequests.single().expiresInDays)

        rule.onNodeWithTag("artifact-upload-published-step").assertIsDisplayed()
        rule.onNodeWithText("Version v3 is live under the same public link.").assertIsDisplayed()
        rule.onNodeWithText("https://pages.example.com/s/same_public_link/").assertIsDisplayed()
        rule.onNodeWithTag("artifact-upload-done").performClick()
        rule.waitForIdle()

        // Version history shows owner-published v3 and supports rollback to v2.
        rule.onNodeWithTag("artifact-versions-art_active").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-versions-restore-hint").assertIsDisplayed()
        rule.onNodeWithTag("artifact-version-row-3").assertIsDisplayed()
        rule.onNodeWithTag("artifact-version-restore-2").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Restore v2").performClick()
        rule.waitForIdle()
        assertEquals(listOf("art_active" to 2), fakeApi.restored)
    }

    @Test
    fun uploadSheetReusesDraftOnBackDeclinesOnCancelHandlesWarningsAndSurfaces409NotActive() {
        val activeArt = Artifact(
            artifactId = "art_live",
            title = "Status Page",
            summary = "Ops dashboard",
            status = ArtifactStatus.Active,
            currentVersion = 1,
            revision = 2,
            networkLevel = ArtifactNetworkLevel.Standard,
            expiresAt = "2026-12-25T12:00:00Z",
        )
        val fileDraftCalls = mutableListOf<Triple<String?, String?, Int?>>() // (targetId, draftId, expiresInDays)
        val discardedDrafts = mutableListOf<Pair<String, Long>>()
        var nextRev = 0L
        var returnWarnings = false
        var failWithNotActive = false

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactUploadSheet(
                    config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
                    targetArtifact = activeArt,
                    initialPickedFile = PickedUploadFile(
                        displayName = "site.zip",
                        contentType = "application/zip",
                        bytes = byteArrayOf(0x50, 0x4b, 0x03, 0x04),
                    ),
                    onCreateFileDraft = { _, _, title, summary, network, allowDownloads, expiresInDays, targetId, draftId ->
                        if (failWithNotActive) {
                            throw ArtifactsApiException("not_active", "Member hub says not active", 409)
                        }
                        fileDraftCalls += Triple(targetId, draftId, expiresInDays)
                        val id = draftId ?: "drf_owner_1"
                        nextRev += 1L
                        ArtifactDraftDetailResponse(
                            draft = ArtifactDraft(
                                draftId = id,
                                title = title,
                                summary = summary,
                                targetArtifactId = targetId,
                                status = ArtifactDraftStatus.Pending,
                                revision = nextRev,
                                contentSha256 = "sha_$nextRev",
                                networkLevel = network,
                                allowDownloads = allowDownloads,
                                suggestedExpiryDays = expiresInDays ?: -1,
                                currentExpiresAt = activeArt.expiresAt,
                                fileCount = 3,
                                totalBytes = 1024L,
                                warnings = if (returnWarnings) {
                                    listOf(ArtifactWarning(kind = "secret_suspected", file = "app.js", line = 3))
                                } else {
                                    emptyList()
                                },
                            ),
                            previewUrl = "https://pages.example.com/p/$id/",
                        )
                    },
                    onCreateJsonDraft = { _, _, _, _, _, _, _, _ -> throw UnsupportedOperationException() },
                    onPublishDraft = { _, _ -> throw AssertionError("Should not publish while reviewing or cancelling") },
                    onDiscardDraft = { draftId, revision -> discardedDrafts += draftId to revision },
                    onOpenUrl = {},
                    onCopyUrl = {},
                    onShareUrl = { _, _ -> },
                    onPublished = {},
                    onDismiss = {},
                    previewRenderer = { _, _, _, _, mod -> Box(mod) },
                )
            }
        }
        rule.waitForIdle()

        // First Preview creates drf_owner_1 with target_artifact_id and keep-current expiry (null).
        rule.onNodeWithTag("artifact-upload-preview").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(listOf(Triple("art_live", null, null)), fileDraftCalls)
        // Publish button in Preview step is immediately enabled without waiting for preview load or checkbox.
        rule.onNodeWithTag("artifact-upload-confirm-publish").performScrollTo().assertIsEnabled()

        // Navigate Back to form -> draft_id is preserved; direct Publish with warnings opens Preview reusing drf_owner_1!
        rule.onNodeWithTag("artifact-upload-back").performScrollTo().performClick()
        rule.waitForIdle()
        returnWarnings = true
        rule.onNodeWithTag("artifact-expiry-30").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-expiry-note-change").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("artifact-upload-publish").performScrollTo().performClick()
        rule.waitForIdle()

        // Warnings routed direct publish into Preview step and reused drf_owner_1 with expiresInDays=30.
        assertEquals(Triple("art_live", "drf_owner_1", 30), fileDraftCalls.last())
        rule.onNodeWithTag("artifact-warnings-box").performScrollTo().assertIsDisplayed()

        // Navigate Back and verify 409 not_active shows a localized message with no hub-role jargon.
        rule.onNodeWithTag("artifact-upload-back").performScrollTo().performClick()
        rule.waitForIdle()
        failWithNotActive = true
        rule.onNodeWithTag("artifact-upload-preview").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-upload-error").performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("This published page is no longer active", substring = true).assertIsDisplayed()
        rule.onNodeWithText("member hub", substring = true, ignoreCase = true).assertDoesNotExist()

        // Cancelling without publishing declines the uncommitted owner draft.
        rule.onNodeWithTag("artifact-upload-cancel").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(listOf("drf_owner_1" to 2L), discardedDrafts)
    }

    @Test
    fun versionHistoryHidesRestoreForRevokedAndExpiredPagesAndShowsFullConfirmationForActive() {
        val versions = listOf(
            ArtifactVersion(version = 2, title = "Doc", byKind = "owner", fileCount = 2, totalBytes = 2048L),
            ArtifactVersion(version = 1, title = "Doc", byKind = "assistant_confirmed", fileCount = 1, totalBytes = 1024L),
        )
        var target by mutableStateOf(
            Artifact(artifactId = "art_rev", title = "Revoked Doc", status = ArtifactStatus.Revoked, currentVersion = 2),
        )

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                key(target.artifactId) {
                    ArtifactVersionsSheet(
                        artifact = target,
                        loadVersions = { versions },
                        onRestore = { _, _ -> },
                        onDismiss = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Revoked page hides Restore and restore hint.
        rule.onNodeWithTag("artifact-versions-restore-hint").assertDoesNotExist()
        rule.onNodeWithTag("artifact-version-restore-1").assertDoesNotExist()

        // Expired page also hides Restore and restore hint.
        rule.runOnIdle {
            target = Artifact(artifactId = "art_exp", title = "Expired Doc", status = ArtifactStatus.Active, expired = true, currentVersion = 2)
        }
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-versions-restore-hint").assertDoesNotExist()
        rule.onNodeWithTag("artifact-version-restore-1").assertDoesNotExist()

        // Active page shows hint, Restore button, and full rollback confirmation dialog.
        rule.runOnIdle {
            target = Artifact(artifactId = "art_act", title = "Active Doc", status = ArtifactStatus.Active, expired = false, currentVersion = 2)
        }
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-versions-restore-hint").assertIsDisplayed()
        rule.onNodeWithTag("artifact-version-restore-1").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Restore version v1?").assertIsDisplayed()
        rule.onNodeWithText("v3", substring = true).assertIsDisplayed()
        rule.onNodeWithText("same public link", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Auto-update will turn off", substring = true).assertIsDisplayed()
        rule.onNodeWithText("saved page data stays unchanged", substring = true).assertIsDisplayed()
    }

    @Test
    fun previewSheetShowsFailureFallbackWithOpenInBrowserAndRetry() {
        val opened = mutableListOf<String>()
        val attempts = mutableListOf<Int>()
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                ArtifactPreviewSheet(
                    title = "Landing Preview",
                    previewUrl = "https://pages.example.com/p/sheet_tok/",
                    safeToEmbed = true,
                    onOpenInBrowser = { opened += it },
                    onDismiss = {},
                    previewRenderer = { _, attempt, onLoaded, onFailed, mod ->
                        androidx.compose.runtime.LaunchedEffect(attempt) {
                            attempts += attempt
                            if (attempt == 0) onFailed() else onLoaded()
                        }
                        Box(mod)
                    },
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-preview-error").assertIsDisplayed()
        rule.onNodeWithText("Preview couldn't load").assertIsDisplayed()
        rule.onNodeWithTag("artifact-preview-open-browser").performClick()
        assertEquals(listOf("https://pages.example.com/p/sheet_tok/"), opened)

        rule.onNodeWithTag("artifact-preview-retry").performClick()
        rule.waitForIdle()
        assertEquals(listOf(0, 1), attempts)
        rule.onNodeWithTag("artifact-preview-error").assertDoesNotExist()
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Config(sdk = [35], qualifiers = "en-w360dp-h1100dp-xhdpi")
    @Test
    fun captureNewVersionAndRollback360dpShotsWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_26443_SHOTS_DIR") ?: System.getProperty("PERSONA_26443_SHOTS_DIR"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).apply { mkdirs() }
        val configs = listOf(
            Triple("en", Locale.ENGLISH, false),
            Triple("en", Locale.ENGLISH, true),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, false),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, true),
            Triple("ja", Locale.JAPANESE, false),
            Triple("ja", Locale.JAPANESE, true),
        )
        val activeArt = Artifact(
            artifactId = "art_live",
            title = "Tokyo Travel Itinerary",
            summary = "Day-by-day schedule, transit map, and restaurant picks",
            status = ArtifactStatus.Active,
            expired = false,
            currentVersion = 3,
            revision = 4,
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            fileCount = 6,
            totalBytes = 128_400L,
            viewCount = 42,
            autoUpdateEnabled = true,
            canToggleAutoUpdate = true,
            expiresAt = "2026-12-22T18:00:00Z",
        )
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(
                activeArt,
                Artifact(
                    artifactId = "art_rev",
                    title = "Old Demo Landing",
                    status = ArtifactStatus.Revoked,
                    currentVersion = 1,
                    revision = 2,
                    networkLevel = ArtifactNetworkLevel.Offline,
                    fileCount = 1,
                    totalBytes = 8_192L,
                ),
            ),
        )

        var mode by mutableStateOf("list")
        var active by mutableStateOf(configs.first())

        rule.setContent {
            val (tag, locale, dark) = active
            val baseCtx = LocalContext.current
            val cfg = Configuration(baseCtx.resources.configuration).apply { setLocale(locale) }
            val localizedCtx = baseCtx.createConfigurationContext(cfg)
            key(mode, tag, dark) {
                CompositionLocalProvider(
                    LocalContext provides localizedCtx,
                    LocalConfiguration provides cfg,
                    LocalResources provides localizedCtx.resources,
                ) {
                    PersonaTheme(darkTheme = dark, style = AppStyle.Glass) {
                        val rootModifier = when (mode) {
                            "list" -> Modifier.width(360.dp).height(780.dp)
                            else -> Modifier
                                .width(360.dp)
                                .background(PersonaTheme.palette.background)
                                .padding(Tokens.Space.m)
                        }
                        Box(rootModifier.testTag("shot-surface")) {
                            when (mode) {
                                "list" -> PublishedPagesScreen(
                                    api = fakeApi,
                                    hubOrigin = "https://hub.example.com",
                                    onBack = {},
                                )
                                "upload_new_version" -> JCard(modifier = Modifier.fillMaxWidth(), padding = Tokens.Space.m) {
                                    UploadFormStep(
                                        isUpdate = true,
                                        picked = PickedUploadFile(
                                            displayName = "tokyo-itinerary-v4.zip",
                                            contentType = "application/zip",
                                            bytes = ByteArray(48_200),
                                        ),
                                        htmlText = "",
                                        title = activeArt.title,
                                        summary = activeArt.summary.orEmpty(),
                                        network = activeArt.networkLevel,
                                        allowDownloads = activeArt.allowDownloads,
                                        expiryChoice = 30,
                                        currentExpiresAt = activeArt.expiresAt,
                                        currentExpiryLongTerm = false,
                                        busyAction = null,
                                        error = null,
                                        onPickFile = {},
                                        onRemoveFile = {},
                                        onHtmlChange = {},
                                        onTitleChange = {},
                                        onSummaryChange = {},
                                        onNetworkChange = {},
                                        onAllowDownloadsChange = {},
                                        onExpiryChange = {},
                                        onCancel = {},
                                        onPreview = {},
                                        onDirectPublish = {},
                                    )
                                }
                                "rollback_confirm" -> JCard(modifier = Modifier.fillMaxWidth(), padding = Tokens.Space.l) {
                                    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                                        Text(
                                            text = stringResource(DesignR.string.designsystem_web_publishing_restore_confirm_title, 1),
                                            style = PersonaTheme.type.headline,
                                            color = PersonaTheme.palette.ink,
                                        )
                                        Text(
                                            text = stringResource(
                                                DesignR.string.designsystem_web_publishing_restore_confirm_body,
                                                activeArt.currentVersion + 1,
                                                1,
                                            ),
                                            style = PersonaTheme.type.callout,
                                            color = PersonaTheme.palette.ink2,
                                        )
                                        FlowRow(
                                            modifier = Modifier.fillMaxWidth(),
                                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                                        ) {
                                            JButton(
                                                text = stringResource(DesignR.string.designsystem_web_publishing_cancel),
                                                onClick = {},
                                                kind = JButtonKind.Quiet,
                                                size = JButtonSize.Medium,
                                            )
                                            JButton(
                                                text = stringResource(DesignR.string.designsystem_web_publishing_restore_confirm_action, 1),
                                                onClick = {},
                                                kind = JButtonKind.Primary,
                                                size = JButtonSize.Medium,
                                            )
                                        }
                                    }
                                }
                                "preview_error" -> JCard(modifier = Modifier.fillMaxWidth(), padding = Tokens.Space.m) {
                                    ArtifactPreviewFrame(
                                        previewUrl = "https://pages.example.com/p/shot_err/",
                                        title = activeArt.title,
                                        safeToEmbed = true,
                                        enabled = true,
                                        onOpenInBrowser = {},
                                        compact = false,
                                        initialState = ArtifactPreviewState.Error,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        for (targetMode in listOf("list", "upload_new_version", "rollback_confirm", "preview_error")) {
            for (entry in configs) {
                val (tag, _, dark) = entry
                val suffix = if (dark) "dark" else "light"
                rule.runOnIdle {
                    mode = targetMode
                    active = entry
                }
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("shot-surface").captureToImage().asAndroidBitmap()
                val file = File(outDir, "${targetMode}_360dp_${tag}_$suffix.png")
                file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
                assertTrue(file.length() > 0L)
            }
        }
    }

    @Test
    fun capturePublishedPages360dpLightDarkLocalesWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_24820_SHOTS_DIR") ?: System.getProperty("PERSONA_24820_SHOTS_DIR"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).apply { mkdirs() }
        val configs = listOf(
            Triple("en", Locale.ENGLISH, false),
            Triple("en", Locale.ENGLISH, true),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, false),
            Triple("zh", Locale.SIMPLIFIED_CHINESE, true),
            Triple("ja", Locale.JAPANESE, false),
            Triple("ja", Locale.JAPANESE, true),
        )
        val fakeApi = FakeAssistantArtifactsApi(
            globallyPaused = false,
            artifacts = mutableListOf(
                Artifact(
                    artifactId = "art_live",
                    title = "Tokyo Travel Itinerary",
                    summary = "Day-by-day schedule, transit map, and restaurant picks",
                    status = ArtifactStatus.Active,
                    expired = false,
                    currentVersion = 3,
                    revision = 4,
                    networkLevel = ArtifactNetworkLevel.Standard,
                    allowDownloads = false,
                    fileCount = 6,
                    totalBytes = 128_400L,
                    viewCount = 42,
                    autoUpdateEnabled = true,
                    canToggleAutoUpdate = true,
                    sourceKind = ArtifactSourceKind.AgentSession,
                    sourceMachineName = "MacBook",
                    sourceSessionTitle = "Trip Planner",
                    expiresAt = "2026-12-22T18:00:00Z",
                ),
                Artifact(
                    artifactId = "art_rev",
                    title = "Old Demo Landing",
                    status = ArtifactStatus.Revoked,
                    expired = false,
                    currentVersion = 1,
                    revision = 2,
                    networkLevel = ArtifactNetworkLevel.Offline,
                    fileCount = 1,
                    totalBytes = 8_192L,
                    viewCount = 5,
                ),
            ),
        )
        var active by mutableStateOf(configs.first())
        rule.setContent {
            val (tag, locale, dark) = active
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
                        Box(Modifier.width(360.dp).height(780.dp).testTag("shot-pages")) {
                            PublishedPagesScreen(
                                api = fakeApi,
                                hubOrigin = "https://hub.example.com",
                                onBack = {},
                            )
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
            val bitmap = rule.onNodeWithTag("shot-pages").captureToImage().asAndroidBitmap()
            val file = File(outDir, "published_pages_360dp_${tag}_$suffix.png")
            file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            assertTrue(file.length() > 0L)
        }
    }

    @Test
    fun openPageAsOwnerUsesClaimUrlAndCustomTabsWhileShareCopyNeverLeaksClaimUrl() {
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(
                Artifact(
                    artifactId = "art_owner",
                    title = "Budget Sheet",
                    status = ArtifactStatus.Active,
                    currentVersion = 2,
                    revision = 3,
                    stateBytes = 1_536L,
                    stateKeyCount = 3,
                    ownerStateLocked = true,
                ),
            ),
        )
        val ownerUrls = mutableListOf<String>()
        val otherExternalUrls = mutableListOf<String>()

        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                PublishedPagesScreen(
                    api = fakeApi,
                    hubOrigin = "https://hub.example.com",
                    onOpenExternalUrl = { otherExternalUrls += it },
                    onOpenOwnerUrl = { ownerUrls += it },
                )
            }
        }
        rule.waitForIdle()

        // Card displays saved data summary & read-only badge.
        rule.onNodeWithTag("artifact-data-summary-art_owner").assertIsDisplayed()
        rule.onNodeWithTag("artifact-state-locked-art_owner").assertIsDisplayed()

        // Open page mints owner session and opens claim_url via owner handler.
        rule.onNodeWithTag("artifact-open-art_owner").performClick()
        rule.waitForIdle()
        assertEquals(listOf("https://pages.example.com/s/art_owner/__persona/claim?c=code"), ownerUrls)
        assertTrue(otherExternalUrls.isEmpty())
        assertEquals(1, fakeApi.ownerSessionRequests.size)

        // Copy link calls /link only (public_url) and NEVER touches mintOwnerSession.
        rule.onNodeWithTag("artifact-copy-art_owner").performClick()
        rule.waitForIdle()
        assertEquals(listOf("art_owner"), fakeApi.copiedLinks)
        assertEquals(1, fakeApi.ownerSessionRequests.size)

        // Verify Custom Tabs intent sets session extra & SHARE_STATE_OFF to avoid leaking claim_url.
        val intent = buildCustomTabsIntent(
            url = "https://pages.example.com/s/art_owner/__persona/claim?c=secret_tok",
            toolbarColor = 0xFF111111.toInt(),
            disableShare = true,
        )
        assertTrue(intent.hasExtra(EXTRA_CUSTOM_TABS_SESSION))
        assertEquals(CUSTOM_TABS_SHARE_STATE_OFF, intent.getIntExtra(EXTRA_CUSTOM_TABS_SHARE_STATE, -1))
        assertEquals(0xFF111111.toInt(), intent.getIntExtra(EXTRA_CUSTOM_TABS_TOOLBAR_COLOR, 0))

        // Unsafe same-origin claim_url is rejected and never opened.
        fakeApi.overrideClaimUrl = "https://hub.example.com/s/art_owner/__persona/claim?c=evil"
        rule.onNodeWithTag("artifact-open-art_owner").performClick()
        rule.waitForIdle()
        assertEquals(1, ownerUrls.size)
        rule.onNodeWithText("The sign-in destination address could not be verified.").assertIsDisplayed()
    }

    @Test
    fun signOutOfAllPagesConfirmsAndRevokesOwnerSessions() {
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(
                Artifact(artifactId = "art_1", title = "Daily Notes", status = ArtifactStatus.Active, revision = 1),
            ),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                PublishedPagesScreen(api = fakeApi, hubOrigin = "https://hub.example.com")
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("published-pages-revoke-all").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Sign out of all published pages?").assertIsDisplayed()
        rule.onNodeWithText("Sign out everywhere").performClick()
        rule.waitForIdle()
        assertEquals(1, fakeApi.revokeAllCalls)
    }

    private fun pagePlacement(action: SecondaryAction, visibility: UIPlacementVisibility = UIPlacementVisibility.Pinned): UIPlacementEditorState {
        val region = action.surface.region.id
        val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), region, entries = listOf(
            UIPlacementEntry(action.id, UIPlacementBinding(hosts = listOf("android")), action.defaultVisibility),
        )))
        val choice = UIPlacementBucket(UIPlacementScope("android:compact"), region,
            entries = listOf(UIPlacementEntry(action.id, visibility = visibility)))
        return UIPlacementEditorState(
            UIPlacementSnapshot(UIPlacementLayout(baseline = baseline, overrides = listOf(choice)),
                UIPlacementRecommendation("layout", baseline)),
            UIPlacementAccess.Ready,
        )
    }

    @Test
    fun pageDataSheetWorksForActiveExpiredAndRevokedWithQuotasScopesPagingJsonDeleteLockClearExport() {
        val activeArt = Artifact(
            artifactId = "art_active",
            title = "Habit Tracker",
            status = ArtifactStatus.Active,
            revision = 2,
            stateBytes = 200L,
            stateKeyCount = 3,
        )
        val expiredArt = Artifact(
            artifactId = "art_expired",
            title = "Archived Trip",
            status = ArtifactStatus.Active,
            expired = true,
            revision = 1,
            stateBytes = 64L,
            stateKeyCount = 1,
        )
        val revokedArt = Artifact(
            artifactId = "art_revoked",
            title = "Taken Down Page",
            status = ArtifactStatus.Revoked,
            revision = 4,
            stateBytes = 128L,
            stateKeyCount = 2,
        )
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(activeArt, expiredArt, revokedArt),
        )
        fakeApi.statePageSize = 1
        fakeApi.stateByArtifact["art_active"] = mutableMapOf(
            ArtifactStateScope.Mine to mutableListOf(
                ArtifactStateItem(
                    key = "prefs/theme",
                    scope = ArtifactStateScope.Mine,
                    value = Json.parseToJsonElement("""{"mode":"dark","accent":"teal"}"""),
                    rev = 2,
                    bytes = 30,
                    updatedAt = "2026-12-15T01:00:00Z",
                    updatedBy = ArtifactStateWriter.OwnerPage,
                ),
                ArtifactStateItem(
                    key = "prefs/streak",
                    scope = ArtifactStateScope.Mine,
                    value = Json.parseToJsonElement("""{"days":14}"""),
                    rev = 1,
                    bytes = 12,
                    updatedAt = "2026-12-15T01:05:00Z",
                    updatedBy = ArtifactStateWriter.Assistant,
                ),
            ),
            ArtifactStateScope.PublicRead to mutableListOf(
                ArtifactStateItem(
                    key = "public/summary",
                    scope = ArtifactStateScope.PublicRead,
                    value = Json.parseToJsonElement("""{"total":14}"""),
                    rev = 3,
                    bytes = 14,
                    updatedAt = "2026-12-15T01:10:00Z",
                    updatedBy = ArtifactStateWriter.OwnerApp,
                ),
            ),
        )
        val exportedFiles = mutableListOf<ArtifactStateExportResult>()

        val placement = MutableStateFlow(UIPlacementEditorState())
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides placement) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                    PublishedPagesScreen(
                        api = fakeApi,
                        hubOrigin = "https://hub.example.com",
                        onExportJsonFile = { result ->
                            exportedFiles += result
                            true
                        },
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("artifact-preview-art_active").assertExists()
        rule.onNodeWithTag("artifact-data-art_active").assertDoesNotExist()
        rule.onNodeWithTag("artifact-more-art_active").assertDoesNotExist()
        rule.runOnIdle { placement.value = pagePlacement(SecondaryAction.PageData) }

        // Data action is available for active, expired, and revoked pages.
        rule.onNodeWithTag("published-filter-expired").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-data-art_expired").assertIsDisplayed()

        rule.onNodeWithTag("published-filter-revoked").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-data-art_revoked").assertIsDisplayed()
        rule.onNodeWithTag("artifact-permanent-delete-art_revoked").assertDoesNotExist()

        rule.onNodeWithTag("published-filter-active").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("artifact-data-art_active").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-sheet").assertIsDisplayed()
        rule.onNodeWithTag("page-data-quota-page").assertIsDisplayed()
        rule.onNodeWithTag("page-data-quota-owner").assertIsDisplayed()

        // Cursor paging loads second key.
        rule.onNodeWithTag("page-data-key-row-prefs/streak").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("page-data-load-more").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-key-row-prefs/theme").performScrollTo().assertIsDisplayed()

        // Inspect key opens formatted JSON viewer with plain writer wording (never raw enum token).
        rule.onNodeWithTag("page-data-key-row-prefs/streak").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-json-viewer").assertIsDisplayed()
        rule.onNodeWithText("Last changed by Assistant").assertIsDisplayed()
        rule.onNodeWithTag("page-data-copy-json").performScrollTo().assertIsEnabled().performClick()
        rule.waitForIdle()

        // Delete single key from viewer with confirmation.
        rule.onNodeWithTag("page-data-viewer-delete").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Delete").performClick()
        rule.waitForIdle()
        assertEquals(listOf("prefs/streak" to 1L), fakeApi.deletedStateItems)

        // Toggle read-only lock ON and then OFF (reversible).
        rule.onNodeWithTag("page-data-lock-switch").performScrollTo().performClick()
        rule.waitForIdle()
        assertTrue(fakeApi.artifacts.first { it.artifactId == "art_active" }.ownerStateLocked)
        rule.onNodeWithTag("page-data-lock-switch").performScrollTo().performClick()
        rule.waitForIdle()
        assertFalse(fakeApi.artifacts.first { it.artifactId == "art_active" }.ownerStateLocked)

        // Switch scope to Public and verify public key & App attribution.
        rule.onNodeWithTag("page-data-scope-public-read").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-key-row-public/summary").performScrollTo().assertIsDisplayed()

        // Export JSON calls export endpoint & passes payload to file saver.
        rule.onNodeWithTag("page-data-export").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(1, exportedFiles.size)
        assertEquals("page-data-art_active.json", exportedFiles.single().filename)

        // Clear all data with confirmation.
        rule.onNodeWithTag("page-data-clear").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-clear-scope-all").performClick()
        rule.onNodeWithText("Clear now").performClick()
        rule.waitForIdle()
        assertEquals(listOf("art_active" to ArtifactStateScopeTarget.All), fakeApi.clearedStateCalls)
    }

    @Test
    fun permanentDeleteShowsSavedDataWarningWithExportFirstAndRemovesPage() {
        val revokedWithData = Artifact(
            artifactId = "art_rev_data",
            title = "Event Registration",
            status = ArtifactStatus.Revoked,
            revision = 5,
            stateBytes = 4_096L,
            stateKeyCount = 6,
        )
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(revokedWithData),
        )
        val exportedFiles = mutableListOf<ArtifactStateExportResult>()

        val placement = MutableStateFlow(UIPlacementEditorState())
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides placement) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                    PublishedPagesScreen(
                        api = fakeApi,
                        hubOrigin = "https://hub.example.com",
                        onExportJsonFile = { result ->
                            exportedFiles += result
                            true
                        },
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("artifact-permanent-delete-art_rev_data").assertDoesNotExist()
        rule.onNodeWithTag("artifact-more-art_rev_data").assertDoesNotExist()
        rule.runOnIdle { placement.value = pagePlacement(SecondaryAction.PageDelete, UIPlacementVisibility.More) }
        rule.onNodeWithTag("artifact-permanent-delete-art_rev_data").assertDoesNotExist()
        rule.onNodeWithTag("artifact-more-art_rev_data").performScrollTo().assertIsDisplayed().performClick()
        rule.onNodeWithTag("artifact-permanent-delete-art_rev_data").assertIsDisplayed().performClick()
        rule.onNodeWithTag("permanent-delete-data-warning").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.onNodeWithTag("permanent-delete-data-warning").assertDoesNotExist()
        rule.runOnIdle { placement.value = pagePlacement(SecondaryAction.PageDelete) }
        rule.onNodeWithTag("artifact-data-art_rev_data").assertDoesNotExist()
        rule.onNodeWithTag("artifact-permanent-delete-art_rev_data").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("permanent-delete-data-warning").assertIsDisplayed()
        rule.onNodeWithText("This page has 6 saved items (4.0 KB) that will also be permanently deleted.").assertIsDisplayed()

        // Export first works inside the confirmation dialog and marks as exported.
        rule.onNodeWithTag("permanent-delete-export-first").performClick()
        rule.waitForIdle()
        assertEquals(1, exportedFiles.size)
        rule.onNodeWithTag("permanent-delete-exported-note").assertIsDisplayed()

        // Confirm permanent delete removes the page.
        rule.onNode(hasText("Delete permanently") and hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertEquals(listOf("art_rev_data" to 5L), fakeApi.permanentDeleted)
        assertTrue(fakeApi.artifacts.isEmpty())
    }

    @Test
    fun pageDataViewerRetriesOnDetailErrorAndLocalizesExportErrorsAndHidesEmptyOnLoadError() {
        val art = Artifact(
            artifactId = "art_err",
            title = "Tracker",
            status = ArtifactStatus.Active,
            revision = 1,
            stateBytes = 32L,
            stateKeyCount = 1,
        )
        val fakeApi = FakeAssistantArtifactsApi(artifacts = mutableListOf(art))
        fakeApi.stateByArtifact["art_err"] = mutableMapOf(
            ArtifactStateScope.Mine to mutableListOf(
                ArtifactStateItem(
                    key = "prefs/mode",
                    scope = ArtifactStateScope.Mine,
                    value = Json.parseToJsonElement("""{"theme":"dark"}"""),
                    rev = 1,
                    bytes = 16,
                    updatedBy = ArtifactStateWriter.OwnerPage,
                ),
            ),
        )
        fakeApi.failNextListState = java.io.IOException("network dropped")
        fakeApi.failNextGetStateItem = java.io.IOException("detail timeout")

        rule.setContent {
            val baseCtx = LocalContext.current
            val zhCfg = Configuration(baseCtx.resources.configuration).apply { setLocale(Locale.SIMPLIFIED_CHINESE) }
            val zhCtx = baseCtx.createConfigurationContext(zhCfg)
            CompositionLocalProvider(
                LocalContext provides zhCtx,
                LocalConfiguration provides zhCfg,
                LocalResources provides zhCtx.resources,
            ) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass) {
                    PublishedPageDataSheet(
                        api = fakeApi,
                        artifact = art,
                        onArtifactUpdated = {},
                        onUsageChanged = { _, _, _, _ -> },
                        onExportJson = { throw java.io.IOException("raw english io message") },
                        onDismiss = {},
                    )
                }
            }
        }
        rule.waitForIdle()

        // Initial load error shows retry notice without misleading empty state.
        rule.onNodeWithTag("page-data-error").assertIsDisplayed()
        rule.onNodeWithTag("page-data-empty").assertDoesNotExist()
        rule.onNodeWithText("重试").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-key-row-prefs/mode").assertIsDisplayed()

        // Local IO export error renders localized Chinese fallback instead of raw English IOException message.
        rule.onNodeWithTag("page-data-export").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("未能保存导出的 JSON 文件。").assertIsDisplayed()

        // Detail load failure offers Retry inside JSON viewer and succeeds on retry.
        rule.onNodeWithTag("page-data-key-row-prefs/mode").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-viewer-error").assertIsDisplayed()
        rule.onNode(hasText("重试") and hasAnyAncestor(hasTestTag("page-data-viewer-error"))).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("page-data-json-content").assertIsDisplayed()
    }

    @Test
    fun captureOwnerSignInAndPageData360dpShotsWhenRequested() {
        val outDirPath = (System.getenv("PERSONA_26634_SHOTS_DIR") ?: System.getProperty("PERSONA_26634_SHOTS_DIR"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(outDirPath).apply { mkdirs() }

        val activeArt = Artifact(
            artifactId = "art_live",
            title = "Habit Tracker & Notes",
            summary = "Daily checklist with cloud sync and owner sign-in",
            status = ArtifactStatus.Active,
            expired = false,
            currentVersion = 3,
            revision = 5,
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            fileCount = 4,
            totalBytes = 42_000L,
            viewCount = 28,
            autoUpdateEnabled = true,
            canToggleAutoUpdate = true,
            expiresAt = "2026-12-30T18:00:00Z",
            stateBytes = 12_288L,
            stateKeyCount = 8,
            ownerStateLocked = true,
        )
        val revokedArt = Artifact(
            artifactId = "art_rev",
            title = "Retired Event RSVP",
            status = ArtifactStatus.Revoked,
            expired = false,
            currentVersion = 2,
            revision = 4,
            networkLevel = ArtifactNetworkLevel.Offline,
            fileCount = 2,
            totalBytes = 14_336L,
            viewCount = 19,
            stateBytes = 4_096L,
            stateKeyCount = 6,
            ownerStateLocked = false,
        )
        val fakeApi = FakeAssistantArtifactsApi(
            artifacts = mutableListOf(activeArt, revokedArt),
        )
        val sampleItems = listOf(
            ArtifactStateItem(
                key = "prefs/theme",
                scope = ArtifactStateScope.Mine,
                value = Json.parseToJsonElement("""{"mode":"dark","compact":false,"accent":"teal"}"""),
                rev = 3,
                bytes = 47,
                updatedAt = "2026-12-15T01:15:00Z",
                updatedBy = ArtifactStateWriter.OwnerPage,
            ),
            ArtifactStateItem(
                key = "summary/week-50",
                scope = ArtifactStateScope.Mine,
                value = Json.parseToJsonElement("""{"completed":18,"streak":6}"""),
                rev = 2,
                bytes = 28,
                updatedAt = "2026-12-15T01:20:00Z",
                updatedBy = ArtifactStateWriter.Assistant,
            ),
            ArtifactStateItem(
                key = "settings/export",
                scope = ArtifactStateScope.Mine,
                value = Json.parseToJsonElement("""{"autoBackup":true}"""),
                rev = 1,
                bytes = 19,
                updatedAt = "2026-12-15T01:25:00Z",
                updatedBy = ArtifactStateWriter.OwnerApp,
            ),
        )
        val samplePageDataState = ArtifactPageDataState(
            artifact = activeArt,
            scope = ArtifactStateScope.Mine,
            items = sampleItems,
            nextCursor = "c2V0dGluZ3MvZXhwb3J0",
            usage = ArtifactStateUsage(
                mineBytes = 9_216L,
                mineKeys = 6,
                publicReadBytes = 3_072L,
                publicReadKeys = 2,
            ),
            ownerBytes = 24_576L,
            limits = ArtifactStateLimits(
                maxValueBytes = 262_144,
                maxPageBytes = 10_485_760L,
                maxPageKeys = 5_000,
                maxOwnerBytes = 104_857_600L,
            ),
            locked = true,
            loading = false,
        )

        data class ShotVariant(
            val name: String,
            val mode: String,
            val locale: Locale,
            val dark: Boolean,
            val style: AppStyle,
        )

        val variants = listOf(
            ShotVariant("list_en_light_glass", "list", Locale.ENGLISH, false, AppStyle.Glass),
            ShotVariant("list_en_dark_glass", "list", Locale.ENGLISH, true, AppStyle.Glass),
            ShotVariant("list_zh_light_brief", "list", Locale.SIMPLIFIED_CHINESE, false, AppStyle.Brief),
            ShotVariant("list_ja_dark_board", "list", Locale.JAPANESE, true, AppStyle.Board),
            ShotVariant("page_data_en_light_glass", "page_data", Locale.ENGLISH, false, AppStyle.Glass),
            ShotVariant("page_data_en_dark_glass", "page_data", Locale.ENGLISH, true, AppStyle.Glass),
            ShotVariant("page_data_zh_light_brief", "page_data", Locale.SIMPLIFIED_CHINESE, false, AppStyle.Brief),
            ShotVariant("page_data_ja_dark_board", "page_data", Locale.JAPANESE, true, AppStyle.Board),
            ShotVariant("json_viewer_en_light", "json_viewer", Locale.ENGLISH, false, AppStyle.Glass),
            ShotVariant("json_viewer_zh_dark", "json_viewer", Locale.SIMPLIFIED_CHINESE, true, AppStyle.Glass),
            ShotVariant("perm_delete_en_light", "perm_delete", Locale.ENGLISH, false, AppStyle.Glass),
            ShotVariant("perm_delete_zh_dark", "perm_delete", Locale.SIMPLIFIED_CHINESE, true, AppStyle.Glass),
        )

        var active by mutableStateOf(variants.first())
        rule.setContent {
            val v = active
            val baseCtx = LocalContext.current
            val cfg = Configuration(baseCtx.resources.configuration).apply { setLocale(v.locale) }
            val localizedCtx = baseCtx.createConfigurationContext(cfg)
            key(v.name) {
                CompositionLocalProvider(
                    LocalContext provides localizedCtx,
                    LocalConfiguration provides cfg,
                    LocalResources provides localizedCtx.resources,
                ) {
                    PersonaTheme(darkTheme = v.dark, style = v.style) {
                        Box(
                            modifier = Modifier
                                .width(360.dp)
                                .height(780.dp)
                                .background(PersonaTheme.palette.background)
                                .testTag("shot-26634"),
                        ) {
                            when (v.mode) {
                                "list" -> PublishedPagesScreen(
                                    api = fakeApi,
                                    hubOrigin = "https://hub.example.com",
                                    onBack = {},
                                )
                                "page_data" -> Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .padding(Tokens.Space.m),
                                ) {
                                    PublishedPageDataSheetContent(
                                        state = samplePageDataState,
                                        onSelectScope = {},
                                        onPrefixChange = {},
                                        onLoadMore = {},
                                        onInspectItem = {},
                                        onDismissInspector = {},
                                        onDeleteItem = {},
                                        onToggleLock = { activeArt },
                                        onClearData = {},
                                        onExportData = { ArtifactStateExportResult(ByteArray(0), "page-data.json") },
                                        onExportJson = { true },
                                        onRetry = {},
                                        onDismiss = {},
                                    )
                                }
                                "json_viewer" -> ArtifactStateValueSheet(
                                    item = sampleItems.first(),
                                    loading = false,
                                    error = null,
                                    deleting = false,
                                    onCopyJson = {},
                                    onRequestDelete = {},
                                    onDismiss = {},
                                )
                                "perm_delete" -> PermanentDeleteArtifactDialog(
                                    artifact = revokedArt,
                                    deleteBusy = false,
                                    exportBusy = false,
                                    exported = true,
                                    error = null,
                                    onExportFirst = {},
                                    onConfirmDelete = {},
                                    onDismiss = {},
                                )
                            }
                        }
                    }
                }
            }
        }

        for (v in variants) {
            rule.runOnIdle { active = v }
            rule.waitForIdle()
            val bitmap = when (v.mode) {
                "list" -> rule.onNodeWithTag("shot-26634").captureToImage().asAndroidBitmap()
                "page_data" -> {
                    rule.onNodeWithTag("page-data-sheet").assertIsDisplayed()
                    rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
                }
                "json_viewer" -> {
                    rule.onNodeWithTag("page-data-json-viewer").assertIsDisplayed()
                    rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
                }
                else -> {
                    rule.onNodeWithTag("permanent-delete-data-warning").assertIsDisplayed()
                    rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
                }
            }
            val file = File(outDir, "${v.name}_360dp.png")
            file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            assertTrue(file.length() > 0L)
        }
    }

    private class FakeAssistantArtifactsApi(
        private val configError: Throwable? = null,
        private val globallyPaused: Boolean = false,
        val artifacts: MutableList<Artifact> = mutableListOf(),
        private val versions: List<ArtifactVersion> = emptyList(),
    ) : ArtifactsApi {
        val copiedLinks = mutableListOf<String>()
        val patches = mutableListOf<ArtifactUpdateRequest>()
        val restored = mutableListOf<Pair<String, Int>>()
        val jsonDraftRequests = mutableListOf<ArtifactDraftJsonRequest>()
        val publishRequests = mutableListOf<ArtifactDraftPublishRequest>()
        val ownerSessionRequests = mutableListOf<String>()
        val permanentDeleted = mutableListOf<Pair<String, Long>>()
        val deletedStateItems = mutableListOf<Pair<String, Long?>>()
        val clearedStateCalls = mutableListOf<Pair<String, ArtifactStateScopeTarget>>()
        val stateByArtifact = mutableMapOf<String, MutableMap<ArtifactStateScope, MutableList<ArtifactStateItem>>>()
        var revokeAllCalls: Int = 0
        var statePageSize: Int = 50
        var overrideClaimUrl: String? = null
        var failNextListState: Throwable? = null
        var failNextGetStateItem: Throwable? = null
        private val mutableVersions = versions.toMutableList()
        private val pendingDrafts = mutableMapOf<String, ArtifactDraft>()

        override suspend fun getConfig(): ArtifactConfig {
            configError?.let { throw it }
            return ArtifactConfig(
                enabled = true,
                publicOrigin = "https://pages.example.com",
                globallyPaused = globallyPaused,
            )
        }

        override suspend fun listArtifacts() = ArtifactListResponse(artifacts.toList(), globallyPaused)

        override suspend fun getArtifactLink(id: String): ArtifactLinkResponse {
            copiedLinks += id
            return ArtifactLinkResponse("https://pages.example.com/s/link_$id/")
        }

        override suspend fun mintPreviewToken(id: String) =
            ArtifactPreviewTokenResponse("https://pages.example.com/p/prev_$id/")

        override suspend fun updateArtifact(id: String, patch: ArtifactUpdateRequest): Artifact {
            patches += patch
            val idx = artifacts.indexOfFirst { it.artifactId == id }
            val updated = artifacts[idx].copy(
                revision = artifacts[idx].revision + 1,
                autoUpdateEnabled = patch.autoUpdateEnabled ?: artifacts[idx].autoUpdateEnabled,
                ownerStateLocked = patch.ownerStateLocked ?: artifacts[idx].ownerStateLocked,
            )
            artifacts[idx] = updated
            return updated
        }

        override suspend fun listVersions(id: String) = mutableVersions.toList()

        override suspend fun restoreVersion(id: String, version: Int, expectedRevision: Long): Artifact {
            restored += id to version
            val idx = artifacts.indexOfFirst { it.artifactId == id }
            val updated = artifacts[idx].copy(
                currentVersion = artifacts[idx].currentVersion + 1,
                revision = artifacts[idx].revision + 1,
                autoUpdateEnabled = false,
            )
            artifacts[idx] = updated
            return updated
        }

        override suspend fun revokeArtifact(id: String, expectedRevision: Long): Artifact {
            val idx = artifacts.indexOfFirst { it.artifactId == id }
            val updated = artifacts[idx].copy(status = ArtifactStatus.Revoked, revision = artifacts[idx].revision + 1)
            artifacts[idx] = updated
            return updated
        }

        override suspend fun republishArtifact(id: String, expectedRevision: Long, expiresInDays: Int): Artifact {
            val idx = artifacts.indexOfFirst { it.artifactId == id }
            val updated = artifacts[idx].copy(
                status = ArtifactStatus.Active,
                expired = false,
                revision = artifacts[idx].revision + 1,
                url = "https://pages.example.com/s/repub_$id/",
            )
            artifacts[idx] = updated
            return updated
        }

        override suspend fun listDrafts() = pendingDrafts.values.toList()
        override suspend fun getDraft(draftId: String) = ArtifactDraftDetailResponse()
        override suspend fun createDraftJson(request: ArtifactDraftJsonRequest): ArtifactDraftDetailResponse {
            jsonDraftRequests += request
            val id = request.draftId ?: "drf_json_${jsonDraftRequests.size}"
            val draft = ArtifactDraft(
                draftId = id,
                title = request.title,
                summary = request.summary,
                targetArtifactId = request.targetArtifactId,
                status = ArtifactDraftStatus.Pending,
                revision = 1L,
                contentSha256 = "sha_json_${jsonDraftRequests.size}",
                networkLevel = request.networkLevel ?: ArtifactNetworkLevel.Standard,
                allowDownloads = request.allowDownloads == true,
                suggestedExpiryDays = request.suggestedExpiryDays ?: -1,
                fileCount = 1,
                totalBytes = request.html.toByteArray().size.toLong(),
            )
            pendingDrafts[id] = draft
            return ArtifactDraftDetailResponse(draft, "https://pages.example.com/p/$id/")
        }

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
        ) = ArtifactDraftDetailResponse()

        override suspend fun publishDraft(draftId: String, request: ArtifactDraftPublishRequest): Artifact {
            publishRequests += request
            val draft = pendingDrafts.remove(draftId)
            val targetId = draft?.targetArtifactId
            if (targetId != null) {
                val idx = artifacts.indexOfFirst { it.artifactId == targetId }
                val existing = artifacts[idx]
                val nextVersion = existing.currentVersion + 1
                val updated = existing.copy(
                    title = draft.title.ifBlank { existing.title },
                    summary = draft.summary,
                    currentVersion = nextVersion,
                    revision = existing.revision + 1,
                    url = existing.url ?: "https://pages.example.com/s/same_public_link/",
                )
                artifacts[idx] = updated
                mutableVersions.add(
                    0,
                    ArtifactVersion(
                        version = nextVersion,
                        title = updated.title,
                        byKind = "owner",
                        fileCount = draft.fileCount,
                        totalBytes = draft.totalBytes,
                    ),
                )
                return updated
            }
            return Artifact(
                artifactId = "art_new_$draftId",
                title = draft?.title.orEmpty(),
                status = ArtifactStatus.Active,
                currentVersion = 1,
                revision = 1,
                url = "https://pages.example.com/s/new_$draftId/",
            )
        }
        override suspend fun declineDraft(draftId: String, expectedRevision: Long) = ArtifactDraft(draftId = draftId, status = ArtifactDraftStatus.Declined)
        override suspend fun mintOwnerSession(artifactId: String): ArtifactOwnerSessionResponse {
            ownerSessionRequests += artifactId
            return ArtifactOwnerSessionResponse(
                publicUrl = "https://pages.example.com/s/$artifactId/",
                claimUrl = overrideClaimUrl ?: "https://pages.example.com/s/$artifactId/__persona/claim?c=code",
            )
        }

        override suspend fun revokeAllOwnerSessions(): ArtifactOwnerSessionsRevokeAllResponse {
            revokeAllCalls++
            return ArtifactOwnerSessionsRevokeAllResponse(revoked = 2L)
        }

        override suspend fun permanentDeleteArtifact(
            id: String,
            expectedRevision: Long,
        ): ArtifactPermanentDeleteResponse {
            permanentDeleted += id to expectedRevision
            artifacts.removeAll { it.artifactId == id }
            return ArtifactPermanentDeleteResponse(artifactId = id, deleted = true, auditId = "aud_ui_1")
        }

        override suspend fun listArtifactState(
            id: String,
            scope: ArtifactStateScope,
            prefix: String?,
            limit: Int?,
            cursor: String?,
            includeValues: Boolean,
        ): ArtifactStateListResponse {
            failNextListState?.let {
                failNextListState = null
                throw it
            }
            val scopesMap = stateByArtifact[id].orEmpty()
            val allInScope = scopesMap[scope].orEmpty()
                .sortedBy { it.key }
                .filter { prefix.isNullOrEmpty() || it.key.startsWith(prefix) }
                .filter { cursor.isNullOrEmpty() || it.key > cursor }
            val cap = minOf(limit ?: statePageSize, statePageSize)
            val page = allInScope.take(cap).map { item ->
                if (includeValues) item else item.copy(value = null)
            }
            val next = if (allInScope.size > cap && page.isNotEmpty()) page.last().key else null
            val mine = scopesMap[ArtifactStateScope.Mine].orEmpty()
            val pub = scopesMap[ArtifactStateScope.PublicRead].orEmpty()
            val guest = scopesMap[ArtifactStateScope.GuestAppend].orEmpty()
            val usage = ArtifactStateUsage(
                mineBytes = mine.sumOf { it.bytes.toLong() },
                mineKeys = mine.size,
                publicReadBytes = pub.sumOf { it.bytes.toLong() },
                publicReadKeys = pub.size,
                guestAppendBytes = guest.sumOf { it.bytes.toLong() },
                guestAppendKeys = guest.size,
            )
            val art = artifacts.firstOrNull { it.artifactId == id }
            return ArtifactStateListResponse(
                items = page,
                nextCursor = next,
                usage = usage,
                ownerBytes = usage.totalBytes,
                limits = ArtifactStateLimits(),
                locked = art?.ownerStateLocked == true,
            )
        }

        override suspend fun getArtifactStateItem(
            id: String,
            scope: ArtifactStateScope,
            key: String,
        ): ArtifactStateItem {
            failNextGetStateItem?.let {
                failNextGetStateItem = null
                throw it
            }
            return stateByArtifact[id].orEmpty()[scope].orEmpty().first { it.key == key }
        }

        override suspend fun deleteArtifactStateItem(
            id: String,
            scope: ArtifactStateScope,
            key: String,
            ifMatchRevision: Long?,
        ): Boolean {
            deletedStateItems += key to ifMatchRevision
            return stateByArtifact[id]?.get(scope)?.removeAll { it.key == key } == true
        }

        override suspend fun clearArtifactState(id: String, scope: ArtifactStateScopeTarget): Int {
            clearedStateCalls += id to scope
            val scopesMap = stateByArtifact[id] ?: return 0
            val scopes = when (scope) {
                ArtifactStateScopeTarget.All -> listOf(
                    ArtifactStateScope.Mine,
                    ArtifactStateScope.PublicRead,
                    ArtifactStateScope.GuestAppend,
                )
                ArtifactStateScopeTarget.Mine -> listOf(ArtifactStateScope.Mine)
                ArtifactStateScopeTarget.PublicRead -> listOf(ArtifactStateScope.PublicRead)
                ArtifactStateScopeTarget.GuestAppend -> listOf(ArtifactStateScope.GuestAppend)
                ArtifactStateScopeTarget.Unknown -> emptyList()
            }
            var count = 0
            for (sc in scopes) {
                val list = scopesMap[sc] ?: continue
                count += list.size
                list.clear()
            }
            return count
        }

        override suspend fun exportArtifactState(
            id: String,
            scope: ArtifactStateScopeTarget,
        ): ArtifactStateExportResult = ArtifactStateExportResult(
            bytes = """{"format":"persona.artifact.state.v1","artifact_id":"$id"}""".encodeToByteArray(),
            filename = "page-data-$id.json",
        )
    }
}
