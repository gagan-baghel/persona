package persona.core.domain.artifacts

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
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
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ArtifactsApi
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.HubConnection

class ArtifactsDomainTest {
    @Test
    fun enforcesDedicatedPublishingOriginForPreviewsAndClaims() {
        assertTrue(
            ArtifactOriginSecurity.isSafePreviewUrl(
                rawUrl = "https://pages.example.com/p/tok_123/",
                hubOrigin = "https://app.example.com",
                allowedPublishingOrigin = "https://pages.example.com",
            ),
        )
        assertTrue(
            ArtifactOriginSecurity.isSafePreviewUrl(
                rawUrl = "https://pages.example.com/s/tok_123/index.html",
                hubOrigin = "https://app.example.com",
            ),
        )
        // Must NEVER allow App/Hub origin
        assertFalse(
            ArtifactOriginSecurity.isSafePreviewUrl(
                rawUrl = "https://app.example.com/p/tok_123/",
                hubOrigin = "https://app.example.com",
            ),
        )
        // Reject mismatched publishing origin
        assertFalse(
            ArtifactOriginSecurity.isSafePreviewUrl(
                rawUrl = "https://evil.example.net/p/tok_123/",
                hubOrigin = "https://app.example.com",
                allowedPublishingOrigin = "https://pages.example.com",
            ),
        )
        // Reject dangerous schemes, userinfo, traversal
        assertFalse(ArtifactOriginSecurity.isSafePreviewUrl("javascript:alert(1)"))
        assertFalse(ArtifactOriginSecurity.isSafePreviewUrl("data:text/html,<h1>x</h1>"))
        assertFalse(ArtifactOriginSecurity.isSafePreviewUrl("https://user:pass@pages.example.com/p/tok/"))
        assertFalse(ArtifactOriginSecurity.isSafePreviewUrl("https://pages.example.com/p/../s/tok/"))
        assertFalse(ArtifactOriginSecurity.isSafePreviewUrl("https://pages.example.com/p/%2e%2e/tok/"))
        assertFalse(ArtifactOriginSecurity.isSafePreviewUrl("https://pages.example.com/api/v1/artifacts"))

        assertTrue(
            ArtifactOriginSecurity.isSafeClaimUrl(
                rawUrl = "https://pages.example.com/s/tok_1/__persona/claim?c=abc123",
                hubOrigin = "https://app.example.com",
                allowedPublishingOrigin = "https://pages.example.com",
            ),
        )
        assertFalse(
            ArtifactOriginSecurity.isSafeClaimUrl(
                rawUrl = "https://app.example.com/s/tok_1/__persona/claim?c=abc123",
                hubOrigin = "https://app.example.com",
            ),
        )
    }

    @Test
    fun formatsBytesInfersUploadTypesAndFiltersArtifacts() {
        assertEquals("0 B", formatArtifactBytes(0))
        assertEquals("512 B", formatArtifactBytes(512))
        assertEquals("1.5 KB", formatArtifactBytes(1536))
        assertEquals("12 KB", formatArtifactBytes(12 * 1024))
        assertEquals("2.0 MB", formatArtifactBytes(2L * 1024 * 1024))

        assertEquals("text/html", inferUploadContentType("report.html", null))
        assertEquals("application/zip", inferUploadContentType("site.zip", null))
        assertEquals("application/zip", inferUploadContentType("archive", "application/zip"))
        assertNull(inferUploadContentType("notes.pdf", "application/pdf"))

        val active = Artifact(artifactId = "a1", title = "Travel Guide", status = ArtifactStatus.Active, expired = false)
        val expired = Artifact(artifactId = "a2", title = "Old Event", status = ArtifactStatus.Active, expired = true)
        val revoked = Artifact(artifactId = "a3", title = "Secret Draft", status = ArtifactStatus.Revoked, revokedByKind = "admin")
        val all = listOf(active, expired, revoked)

        val counts = countArtifactsByStatus(all)
        assertEquals(ArtifactStatusCounts(all = 3, active = 1, expired = 1, revoked = 1), counts)
        assertEquals(listOf(active), filterArtifacts(all, ArtifactFilter.Active, ""))
        assertEquals(listOf(expired), filterArtifacts(all, ArtifactFilter.Expired, ""))
        assertEquals(listOf(revoked), filterArtifacts(all, ArtifactFilter.Revoked, ""))
        assertEquals(listOf(active), filterArtifacts(all, ArtifactFilter.All, "travel"))
        assertEquals(ArtifactEffectiveStatus.ForcedOffline, effectiveStatusOf(revoked))
    }

    @Test
    fun availabilityStoreDegradesCleanlyOn404AndEnablesWhenConfigured() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            val oldHubApi = FakeArtifactsApi(configFailure = ArtifactsApiException("not_found", "Not found", 404))
            val oldStore = ArtifactsAvailabilityStore(oldHubApi, connection = null, scope = scope)
            oldStore.refresh()
            assertTrue(oldStore.state.value.loaded)
            assertFalse(oldStore.state.value.enabled)

            val enabledApi = FakeArtifactsApi(
                config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            )
            val conn = FakeConnection()
            val liveStore = ArtifactsAvailabilityStore(enabledApi, connection = conn, scope = scope)
            liveStore.refresh()
            assertTrue(liveStore.state.value.enabled)
            assertEquals("https://pages.example.com", liveStore.state.value.publicOrigin)
        } finally {
            scope.cancel()
        }
    }

    @Test
    fun publishedPagesStoreHandlesMutationsAnd409DraftChanged() = runBlocking {
        val fake = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(
                Artifact(
                    artifactId = "art_1",
                    title = "Dashboard",
                    status = ArtifactStatus.Active,
                    currentVersion = 2,
                    revision = 3,
                    autoUpdateEnabled = true,
                ),
            ),
            drafts = mutableListOf(
                ArtifactDraft(
                    draftId = "drf_1",
                    title = "Draft Page",
                    status = ArtifactDraftStatus.Pending,
                    revision = 1,
                    contentSha256 = "sha_old",
                ),
            ),
            failFirstPublishWithDraftChanged = true,
        )
        val store = PublishedPagesStore(fake)
        store.load()
        assertTrue(store.state.value.enabled)
        assertEquals(1, store.state.value.artifacts.size)

        val art0 = store.state.value.artifacts.single()
        val off = store.disableAutoUpdate(art0)
        assertFalse(off.autoUpdateEnabled)

        val revoked = store.revoke(off)
        assertEquals(ArtifactStatus.Revoked, revoked.status)

        val republished = store.republish(revoked, expiresInDays = 30)
        assertEquals(ArtifactStatus.Active, republished.status)
        assertEquals("https://pages.example.com/s/repub_tok/", store.state.value.republishedLinks[republished.artifactId])

        val draft = store.state.value.pendingDrafts.single()
        val outcome1 = store.publishDraft(draft, expiryChoice = 7, autoUpdate = false)
        assertTrue(outcome1 is DraftPublishOutcome.DraftChanged)
        val refreshed = (outcome1 as DraftPublishOutcome.DraftChanged).refreshed!!
        assertEquals(2L, refreshed.draft.revision)
        assertEquals("sha_new", refreshed.draft.contentSha256)

        val outcome2 = store.publishDraft(refreshed.draft, expiryChoice = 7, autoUpdate = false)
        assertTrue(outcome2 is DraftPublishOutcome.Published)
        assertTrue(store.state.value.pendingDrafts.isEmpty())
    }

    @Test
    fun originSecurityRejectsAllAlternateHubOrigins() {
        val hubOrigins = setOf("https://hub.example.com", "https://hub-alt.example.net:8443")
        assertFalse(
            ArtifactOriginSecurity.isSafePreviewUrl(
                "https://hub-alt.example.net:8443/p/tok/",
                hubOrigins = hubOrigins,
            ),
        )
        assertFalse(
            ArtifactOriginSecurity.isSafeClaimUrl(
                "https://hub-alt.example.net:8443/s/tok/__persona/claim?c=abc",
                hubOrigins = hubOrigins,
            ),
        )
        assertTrue(
            ArtifactOriginSecurity.isSafePreviewUrl(
                "https://pages.example.com/p/tok/",
                hubOrigins = hubOrigins,
                allowedPublishingOrigin = "https://pages.example.com",
            ),
        )
    }

    @Test
    fun storePropagatesCancellationAndPairingExpiredInsteadOfSwallowing() = runBlocking {
        val expiredFailure = object : java.io.IOException("PairingExpired"), HubCodedFailure {
            override val status: Int = 401
            override val code: String = "unauthorized"
        }
        val expiredApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            ownerSessionFailure = expiredFailure,
        )
        val store = PublishedPagesStore(expiredApi)
        try {
            store.fetchOwnerOpenUrl(Artifact(artifactId = "art_1", title = "Demo"))
            fail("Expected 401 HubCodedFailure to propagate")
        } catch (expected: java.io.IOException) {
            assertEquals(401, (expected as? HubCodedFailure)?.status)
        }

        val cancellingOwnerApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            ownerSessionFailure = CancellationException("cancelled"),
        )
        try {
            PublishedPagesStore(cancellingOwnerApi).fetchOwnerOpenUrl(Artifact(artifactId = "art_1", title = "Demo"))
            fail("Expected CancellationException")
        } catch (_: CancellationException) {
            // Expected structured cancellation propagation.
        }

        val cancellingDraftsApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            listDraftsFailure = CancellationException("cancelled drafts"),
        )
        try {
            PublishedPagesStore(cancellingDraftsApi).load()
            fail("Expected CancellationException from listDrafts")
        } catch (_: CancellationException) {
            // Expected structured cancellation propagation.
        }

        val fallbackApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            ownerSessionFailure = ArtifactsApiException("not_found", "Older hub", 404),
        )
        assertEquals(
            "https://pages.example.com/s/art_1/",
            PublishedPagesStore(fallbackApi).fetchOwnerOpenUrl(Artifact(artifactId = "art_1", title = "Demo")),
        )
    }

    @Test
    fun loadDegradesNon401TransientListDraftsFailuresButPropagates401() = runBlocking {
        val sampleArtifact = Artifact(artifactId = "art_live", title = "Live Page", status = ArtifactStatus.Active)

        // Network IOException on listDrafts() degrades to empty drafts without failing published pages load.
        val ioFailureApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(sampleArtifact),
            listDraftsFailure = java.io.IOException("socket timeout"),
        )
        val ioStore = PublishedPagesStore(ioFailureApi)
        ioStore.load()
        assertNull(ioStore.state.value.error)
        assertEquals(listOf(sampleArtifact), ioStore.state.value.artifacts)
        assertTrue(ioStore.state.value.pendingDrafts.isEmpty())

        // Serialization / parsing failure on listDrafts() also degrades cleanly.
        val parseFailureApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(sampleArtifact),
            listDraftsFailure = IllegalArgumentException("unexpected draft payload"),
        )
        val parseStore = PublishedPagesStore(parseFailureApi)
        parseStore.load()
        assertNull(parseStore.state.value.error)
        assertEquals(listOf(sampleArtifact), parseStore.state.value.artifacts)
        assertTrue(parseStore.state.value.pendingDrafts.isEmpty())

        // 401 HubCodedFailure on listDrafts() must NOT be swallowed into emptyList().
        val expiredDraftsFailure = object : java.io.IOException("PairingExpired"), HubCodedFailure {
            override val status: Int = 401
            override val code: String = "unauthorized"
        }
        val unauthorizedApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(sampleArtifact),
            listDraftsFailure = expiredDraftsFailure,
        )
        val unauthorizedStore = PublishedPagesStore(unauthorizedApi)
        unauthorizedStore.load()
        assertEquals("PairingExpired", unauthorizedStore.state.value.error)
        assertTrue(unauthorizedStore.state.value.artifacts.isEmpty())
    }

    @Test
    fun reusesDraftIdsFallsBackOnStaleDraftAndDiscardsUncommittedOwnerDrafts() = runBlocking {
        val fake = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(
                Artifact(artifactId = "art_live", title = "Guide", status = ArtifactStatus.Active, currentVersion = 1, revision = 1),
            ),
        )
        val store = PublishedPagesStore(fake)
        store.load()

        // First JSON draft targeting an existing page preserves empty summary and keeps current expiry (null).
        val first = store.createJsonDraft(
            html = "<h1>v2</h1>",
            title = "Guide",
            summary = "",
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            suggestedExpiryDays = null,
            targetArtifactId = "art_live",
            draftId = null,
        )
        assertEquals("drf_created_1", first.draft.draftId)
        assertEquals("art_live", fake.jsonRequests.last().targetArtifactId)
        assertEquals("", fake.jsonRequests.last().summary)
        assertNull(fake.jsonRequests.last().suggestedExpiryDays)

        // Reuse the same draft_id when revisiting the form.
        val reused = store.createJsonDraft(
            html = "<h1>v2 revised</h1>",
            title = "Guide",
            summary = "Updated note",
            networkLevel = ArtifactNetworkLevel.Offline,
            allowDownloads = false,
            suggestedExpiryDays = 30,
            targetArtifactId = "art_live",
            draftId = first.draft.draftId,
        )
        assertEquals("drf_created_1", reused.draft.draftId)
        assertEquals("drf_created_1", fake.jsonRequests.last().draftId)

        // When reuse returns 404 not_found, transparently falls back to creating a fresh draft without draft_id.
        fake.failNextReuseWithNotFound = true
        val recreated = store.createUploadDraft(
            bytes = "<h1>binary</h1>".toByteArray(),
            contentType = "text/html",
            title = "Guide",
            summary = "",
            networkLevel = ArtifactNetworkLevel.Standard,
            allowDownloads = false,
            expiresInDays = null,
            targetArtifactId = "art_live",
            draftId = "drf_stale",
        )
        assertEquals("drf_created_2", recreated.draft.draftId)
        assertEquals(listOf("drf_stale", null), fake.uploadDraftIds)

        // Discarding an uncommitted owner draft calls declineDraft and removes it from pendingDrafts.
        store.discardOwnerDraft(recreated.draft.draftId, recreated.draft.revision)
        assertEquals(listOf("drf_created_2" to recreated.draft.revision), fake.declinedDrafts)
        assertTrue(store.state.value.pendingDrafts.none { it.draftId == "drf_created_2" })

        // CancellationException must never be swallowed during discardOwnerDraft.
        fake.declineFailure = CancellationException("cancelled decline")
        try {
            store.discardOwnerDraft("drf_created_1", 2L)
            fail("Expected CancellationException to propagate")
        } catch (_: CancellationException) {
            // Expected structured cancellation propagation.
        }
    }

    @Test
    fun ownerSignInNeverLeaksClaimUrlToShareAndSupportsRevokeAllAndPermanentDelete() = runBlocking {
        val activeArt = Artifact(
            artifactId = "art_live",
            title = "Live App",
            status = ArtifactStatus.Active,
            revision = 3,
            stateBytes = 256,
            stateKeyCount = 2,
        )
        val revokedArt = Artifact(
            artifactId = "art_revoked",
            title = "Old App",
            status = ArtifactStatus.Revoked,
            revision = 4,
            stateBytes = 512,
            stateKeyCount = 3,
        )
        val fake = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(activeArt, revokedArt),
            drafts = mutableListOf(
                ArtifactDraft(draftId = "drf_revoked", targetArtifactId = "art_revoked", status = ArtifactDraftStatus.Pending),
            ),
        )
        val store = PublishedPagesStore(fake)
        store.load()

        // Open as owner uses claim_url and redacts toString(), never persisting claim_url in store state.
        val openTarget = store.fetchOwnerOpenTarget(activeArt)
        assertTrue(openTarget.isClaimUrl)
        assertEquals("https://pages.example.com/s/art_live/__persona/claim?c=code1", openTarget.url)
        assertFalse(openTarget.toString().contains("code1"))
        assertFalse(store.state.value.toString().contains("code1"))
        assertEquals(1, fake.ownerSessionCalls)

        // Share / copy link always uses /link public_url and NEVER touches mintOwnerSession.
        val shareUrl = store.fetchShareLink(activeArt.artifactId)
        assertEquals("https://pages.example.com/s/art_live/", shareUrl)
        assertFalse(shareUrl.contains("__persona/claim"))
        assertEquals(1, fake.ownerSessionCalls)

        // Non-404 owner-session failure (e.g. 409 not_active) propagates instead of silently returning /link.
        val notActiveApi = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            ownerSessionFailure = ArtifactsApiException("not_active", "Not active", 409),
        )
        try {
            PublishedPagesStore(notActiveApi).fetchOwnerOpenTarget(activeArt)
            fail("Expected 409 not_active to propagate")
        } catch (ex: ArtifactsApiException) {
            assertTrue(ex.isNotActive)
        }

        // Revoke all owner sessions.
        assertEquals(2L, store.revokeAllOwnerSessions())
        assertEquals(1, fake.revokeAllCalls)

        // Permanent delete removes the artifact and any pending drafts targeting it.
        val deleted = store.permanentDelete(revokedArt)
        assertTrue(deleted.deleted)
        assertTrue(store.state.value.artifacts.none { it.artifactId == "art_revoked" })
        assertTrue(store.state.value.pendingDrafts.none { it.targetArtifactId == "art_revoked" })
    }

    @Test
    fun pageDataStoreHandlesScopesPagingInspectionDeletionLockClearAndExport() = runBlocking {
        val art = Artifact(
            artifactId = "art_data",
            title = "Habit Tracker",
            status = ArtifactStatus.Active,
            revision = 2,
            stateBytes = 128,
            stateKeyCount = 2,
            ownerStateLocked = false,
            guestAppendEnabled = true,
        )
        val fake = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(art),
        )
        fake.stateByScope[ArtifactStateScope.Mine] = mutableListOf(
            ArtifactStateItem(
                key = "day/1",
                scope = ArtifactStateScope.Mine,
                value = Json.parseToJsonElement("""{"done":true}"""),
                rev = 2,
                bytes = 13,
                updatedBy = ArtifactStateWriter.OwnerPage,
            ),
            ArtifactStateItem(
                key = "day/2",
                scope = ArtifactStateScope.Mine,
                value = Json.parseToJsonElement("""{"done":false}"""),
                rev = 1,
                bytes = 14,
                updatedBy = ArtifactStateWriter.Assistant,
            ),
        )
        fake.stateByScope[ArtifactStateScope.PublicRead] = mutableListOf(
            ArtifactStateItem(
                key = "summary",
                scope = ArtifactStateScope.PublicRead,
                value = Json.parseToJsonElement("""{"streak":5}"""),
                rev = 3,
                bytes = 12,
                updatedBy = ArtifactStateWriter.OwnerApp,
            ),
        )
        fake.stateByScope[ArtifactStateScope.GuestAppend] = mutableListOf(
            ArtifactStateItem(
                key = "msg/001",
                scope = ArtifactStateScope.GuestAppend,
                value = Json.parseToJsonElement("""{"name":"Sam","text":"Nice!"}"""),
                rev = 1,
                bytes = 28,
                updatedBy = ArtifactStateWriter.Guest,
                by = ArtifactStateEntryAuthor.Guest,
            ),
        )
        fake.pageSizeForState = 1

        var latestSummary: Triple<Long, Int, Boolean>? = null
        val store = ArtifactPageDataStore(
            api = fake,
            initialArtifact = art,
            onUsageChanged = { _, bytes, keys, locked -> latestSummary = Triple(bytes, keys, locked) },
        )

        // Initial load fetches page 1 with cursor.
        store.load()
        assertEquals(listOf("day/1"), store.state.value.items.map { it.key })
        assertEquals("day/1", store.state.value.nextCursor)
        assertEquals(4, store.state.value.pageKeys)
        assertTrue(store.state.value.guestShown)
        assertEquals(Triple(67L, 4, false), latestSummary)

        // Load more appends page 2 and clears nextCursor.
        store.load(append = true)
        assertEquals(listOf("day/1", "day/2"), store.state.value.items.map { it.key })
        assertNull(store.state.value.nextCursor)

        // Inspect loads full item detail and caches it.
        store.inspectItem(store.state.value.items.first().copy(value = null))
        assertEquals("day/1", store.state.value.selectedItemDetail?.key)
        assertEquals(1, fake.getStateItemCalls)

        // Prefix validation rejects invalid characters / '..' and accepts valid prefixes.
        assertFalse(store.updatePrefixInput("bad..prefix"))
        assertFalse(store.state.value.prefixValid)
        assertTrue(store.updatePrefixInput("day/2"))
        store.applyPrefix("day/2")
        assertEquals(listOf("day/2"), store.state.value.items.map { it.key })
        store.applyPrefix("")

        // Delete single item passes If-Match revision and refreshes list.
        val toDelete = store.state.value.items.first()
        assertTrue(store.deleteItem(toDelete))
        assertEquals(listOf("day/1" to 2L), fake.deletedStateItems)
        assertEquals(listOf("day/2"), store.state.value.items.map { it.key })

        // Switch scope to GuestAppend requests includeValues=true.
        store.selectScope(ArtifactStateScope.GuestAppend)
        assertTrue(fake.lastListIncludeValues)
        assertEquals(listOf("msg/001"), store.state.value.items.map { it.key })

        // Toggle read-only lock is reversible.
        val locked = store.toggleLock(true)
        assertTrue(locked.ownerStateLocked)
        assertTrue(store.state.value.locked)
        val unlocked = store.toggleLock(false)
        assertFalse(unlocked.ownerStateLocked)
        assertFalse(store.state.value.locked)

        // Export returns JSON bytes and filename.
        val export = store.exportData(ArtifactStateScopeTarget.All)
        assertEquals("page-data-art_data.json", export.filename)
        assertTrue(export.bytes.isNotEmpty())

        // Clear all deletes every scope.
        val cleared = store.clearData(ArtifactStateScopeTarget.All)
        assertEquals(3, cleared)
        assertEquals(0, store.state.value.pageKeys)
    }

    @Test
    fun pageDataStoreRetriesFailedInspectAndNotifiesOnLockRevisionConflict() = runBlocking {
        val art = Artifact(
            artifactId = "art_retry",
            title = "Notes",
            status = ArtifactStatus.Active,
            revision = 2,
            stateBytes = 20,
            stateKeyCount = 1,
        )
        val fake = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(art),
        )
        fake.stateByScope[ArtifactStateScope.Mine] = mutableListOf(
            ArtifactStateItem(
                key = "k/1",
                scope = ArtifactStateScope.Mine,
                value = Json.parseToJsonElement("""{"ok":true}"""),
                rev = 1,
                bytes = 11,
                updatedBy = ArtifactStateWriter.OwnerPage,
            ),
        )
        fake.failNextGetStateItem = java.io.IOException("transient timeout")
        var revisionConflictNotified = 0
        val store = ArtifactPageDataStore(
            api = fake,
            initialArtifact = art,
            onRevisionConflict = { revisionConflictNotified++ },
        )
        store.load()

        // First inspect fails and preserves loadError; retryInspect succeeds and clears error.
        store.inspectItem(store.state.value.items.single())
        assertTrue(store.state.value.detailLoadError is java.io.IOException)
        assertNull(store.state.value.selectedItemDetail?.value)

        store.retryInspect()
        assertNull(store.state.value.detailLoadError)
        assertNull(store.state.value.detailError)
        assertEquals("{\"ok\":true}", store.state.value.selectedItemDetail?.value.toString())

        // Lock revision conflict notifies parent callback so stale Artifact.revision refreshes.
        fake.failNextUpdateWithRevisionConflict = true
        try {
            store.toggleLock(true)
            fail("Expected revision_conflict")
        } catch (ex: ArtifactsApiException) {
            assertTrue(ex.isRevisionConflict)
        }
        assertEquals(1, revisionConflictNotified)
    }

    @Test
    fun staleDetailFetchCannotOverwriteNewerCachedSelection() = runBlocking {
        val art = Artifact(artifactId = "art_race", title = "Race Test", status = ArtifactStatus.Active, revision = 1)
        val itemA = ArtifactStateItem(
            key = "key/a",
            scope = ArtifactStateScope.Mine,
            value = Json.parseToJsonElement("""{"from":"A"}"""),
            rev = 1,
            bytes = 12,
            updatedBy = ArtifactStateWriter.OwnerPage,
        )
        val itemB = ArtifactStateItem(
            key = "key/b",
            scope = ArtifactStateScope.Mine,
            value = Json.parseToJsonElement("""{"from":"B"}"""),
            rev = 1,
            bytes = 12,
            updatedBy = ArtifactStateWriter.Assistant,
        )
        val fake = FakeArtifactsApi(
            config = ArtifactConfig(enabled = true, publicOrigin = "https://pages.example.com"),
            artifacts = mutableListOf(art),
        )
        fake.stateByScope[ArtifactStateScope.Mine] = mutableListOf(itemA, itemB)
        val store = ArtifactPageDataStore(api = fake, initialArtifact = art)
        store.load()

        // Prime cache for key/b first, then dismiss.
        store.inspectItem(store.state.value.items.first { it.key == "key/b" })
        assertEquals("{\"from\":\"B\"}", store.state.value.selectedItemDetail?.value.toString())
        store.dismissInspector()

        // Start a slow fetch for key/a, then immediately select the cached key/b before key/a returns.
        val gateA = CompletableDeferred<Unit>()
        val startedA = CompletableDeferred<Unit>()
        fake.onBeforeGetStateItem = { key ->
            if (key == "key/a") {
                val _ = startedA.complete(Unit)
                gateA.await()
            }
        }
        val jobA = launch {
            store.inspectItem(store.state.value.items.first { it.key == "key/a" })
        }
        startedA.await()

        // Select cached key/b while key/a is still in flight.
        store.inspectItem(store.state.value.items.first { it.key == "key/b" })
        assertEquals("key/b", store.state.value.selectedItemKey)
        assertEquals("{\"from\":\"B\"}", store.state.value.selectedItemDetail?.value.toString())

        // Complete the stale key/a fetch and verify key/b stays displayed.
        val _ = gateA.complete(Unit)
        jobA.join()
        assertEquals("key/b", store.state.value.selectedItemKey)
        assertEquals("key/b", store.state.value.selectedItemDetail?.key)
        assertEquals("{\"from\":\"B\"}", store.state.value.selectedItemDetail?.value.toString())
        assertFalse(store.state.value.detailLoading)
    }

    @Test
    fun presentationHelpersFormatJsonQuotasAndGuestSummaries() {
        assertTrue(isValidArtifactStatePrefix(""))
        assertTrue(isValidArtifactStatePrefix("notes/2026:a_b-c.d"))
        assertFalse(isValidArtifactStatePrefix("bad..key"))
        assertFalse(isValidArtifactStatePrefix("has space"))

        assertEquals(0f, artifactQuotaRatio(0, 100))
        assertEquals("< 1%", formatArtifactQuotaPercent(10, 10_000))
        assertEquals("50%", formatArtifactQuotaPercent(50, 100))
        assertEquals(ArtifactQuotaLevel.Normal, artifactQuotaLevel(0.5f))
        assertEquals(ArtifactQuotaLevel.Warning, artifactQuotaLevel(0.85f))
        assertEquals(ArtifactQuotaLevel.Critical, artifactQuotaLevel(0.96f))

        val formatted = formatArtifactStateJson(Json.parseToJsonElement("""{"a":1,"b":"ok"}"""))
        assertTrue(formatted.contains("\n  \"a\": 1"))
        assertEquals("null", formatArtifactStateJson(null))

        assertEquals(
            "name: Alex · text: Hello",
            formatGuestEntrySummary(Json.parseToJsonElement("""{"name":"Alex","text":"Hello"}""")),
        )
        assertEquals("plain text", formatGuestEntrySummary(Json.parseToJsonElement("\"plain text\"")))

        val visitorEntry = ArtifactStateItem(
            key = "g/1",
            scope = ArtifactStateScope.GuestAppend,
            by = ArtifactStateEntryAuthor.Guest,
        )
        val ownerEntry = ArtifactStateItem(
            key = "g/2",
            scope = ArtifactStateScope.GuestAppend,
            by = ArtifactStateEntryAuthor.Owner,
        )
        assertTrue(isVisitorGuestEntry(visitorEntry))
        assertFalse(isVisitorGuestEntry(ownerEntry))
    }

    private class FakeConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 4)
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    private class FakeArtifactsApi(
        private val config: ArtifactConfig = ArtifactConfig(),
        private val configFailure: Throwable? = null,
        private val listDraftsFailure: Throwable? = null,
        private val ownerSessionFailure: Throwable? = null,
        private val artifacts: MutableList<Artifact> = mutableListOf(),
        private val drafts: MutableList<ArtifactDraft> = mutableListOf(),
        private var failFirstPublishWithDraftChanged: Boolean = false,
    ) : ArtifactsApi {
        val jsonRequests = mutableListOf<ArtifactDraftJsonRequest>()
        val uploadDraftIds = mutableListOf<String?>()
        val declinedDrafts = mutableListOf<Pair<String, Long>>()
        val deletedStateItems = mutableListOf<Pair<String, Long?>>()
        val stateByScope = mutableMapOf<ArtifactStateScope, MutableList<ArtifactStateItem>>()
        var pageSizeForState: Int = 50
        var lastListIncludeValues: Boolean = false
        var ownerSessionCalls: Int = 0
        var revokeAllCalls: Int = 0
        var getStateItemCalls: Int = 0
        var failNextGetStateItem: Throwable? = null
        var onBeforeGetStateItem: (suspend (String) -> Unit)? = null
        var failNextUpdateWithRevisionConflict: Boolean = false
        var failNextReuseWithNotFound: Boolean = false
        var declineFailure: Throwable? = null
        private var nextDraftSeq = 0
        override suspend fun getConfig(): ArtifactConfig {
            configFailure?.let { throw it }
            return config
        }

        override suspend fun listArtifacts(): ArtifactListResponse = ArtifactListResponse(artifacts = artifacts.toList())

        override suspend fun getArtifactLink(id: String): ArtifactLinkResponse =
            ArtifactLinkResponse("https://pages.example.com/s/$id/")

        override suspend fun mintPreviewToken(id: String): ArtifactPreviewTokenResponse =
            ArtifactPreviewTokenResponse("https://pages.example.com/p/$id/")

        override suspend fun updateArtifact(id: String, patch: ArtifactUpdateRequest): Artifact {
            if (failNextUpdateWithRevisionConflict) {
                failNextUpdateWithRevisionConflict = false
                throw ArtifactsApiException("revision_conflict", "Stale revision", 409)
            }
            val current = artifacts.first { it.artifactId == id }
            val updated = current.copy(
                revision = current.revision + 1,
                autoUpdateEnabled = patch.autoUpdateEnabled ?: current.autoUpdateEnabled,
                ownerStateLocked = patch.ownerStateLocked ?: current.ownerStateLocked,
            )
            artifacts[artifacts.indexOfFirst { it.artifactId == id }] = updated
            return updated
        }

        override suspend fun listVersions(id: String): List<ArtifactVersion> = emptyList()

        override suspend fun restoreVersion(id: String, version: Int, expectedRevision: Long): Artifact {
            val current = artifacts.first { it.artifactId == id }
            val updated = current.copy(currentVersion = current.currentVersion + 1, revision = current.revision + 1, autoUpdateEnabled = false)
            artifacts[artifacts.indexOfFirst { it.artifactId == id }] = updated
            return updated
        }

        override suspend fun revokeArtifact(id: String, expectedRevision: Long): Artifact {
            val current = artifacts.first { it.artifactId == id }
            val updated = current.copy(status = ArtifactStatus.Revoked, revision = current.revision + 1)
            artifacts[artifacts.indexOfFirst { it.artifactId == id }] = updated
            return updated
        }

        override suspend fun republishArtifact(id: String, expectedRevision: Long, expiresInDays: Int): Artifact {
            val current = artifacts.first { it.artifactId == id }
            val updated = current.copy(
                status = ArtifactStatus.Active,
                expired = false,
                revision = current.revision + 1,
                url = "https://pages.example.com/s/repub_tok/",
            )
            artifacts[artifacts.indexOfFirst { it.artifactId == id }] = updated
            return updated
        }

        override suspend fun listDrafts(): List<ArtifactDraft> {
            listDraftsFailure?.let { throw it }
            return drafts.toList()
        }

        override suspend fun getDraft(draftId: String): ArtifactDraftDetailResponse {
            val updated = drafts.first { it.draftId == draftId }.copy(revision = 2, contentSha256 = "sha_new")
            drafts[drafts.indexOfFirst { it.draftId == draftId }] = updated
            return ArtifactDraftDetailResponse(updated, "https://pages.example.com/p/new_prev/")
        }

        override suspend fun createDraftJson(request: ArtifactDraftJsonRequest): ArtifactDraftDetailResponse {
            jsonRequests += request
            val id = request.draftId ?: "drf_created_${++nextDraftSeq}"
            val existing = drafts.firstOrNull { it.draftId == id }
            val nextRev = (existing?.revision ?: 0L) + 1L
            val created = ArtifactDraft(
                draftId = id,
                title = request.title,
                summary = request.summary,
                targetArtifactId = request.targetArtifactId,
                status = ArtifactDraftStatus.Pending,
                revision = nextRev,
                contentSha256 = "sha_$nextRev",
                networkLevel = request.networkLevel ?: ArtifactNetworkLevel.Standard,
                allowDownloads = request.allowDownloads == true,
                suggestedExpiryDays = request.suggestedExpiryDays ?: -1,
            )
            drafts.removeAll { it.draftId == id }
            drafts.add(created)
            return ArtifactDraftDetailResponse(created, "https://pages.example.com/p/$id/")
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
        ): ArtifactDraftDetailResponse {
            uploadDraftIds += draftId
            if (draftId != null && failNextReuseWithNotFound) {
                failNextReuseWithNotFound = false
                throw ArtifactsApiException("not_found", "Draft expired", 404)
            }
            val id = draftId ?: "drf_created_${++nextDraftSeq}"
            val existing = drafts.firstOrNull { it.draftId == id }
            val nextRev = (existing?.revision ?: 0L) + 1L
            val created = ArtifactDraft(
                draftId = id,
                title = title,
                summary = summary,
                targetArtifactId = targetArtifactId,
                status = ArtifactDraftStatus.Pending,
                revision = nextRev,
                contentSha256 = "sha_up_$nextRev",
                networkLevel = networkLevel ?: ArtifactNetworkLevel.Standard,
                allowDownloads = allowDownloads == true,
                suggestedExpiryDays = expiresInDays ?: -1,
            )
            drafts.removeAll { it.draftId == id }
            drafts.add(created)
            return ArtifactDraftDetailResponse(created, "https://pages.example.com/p/$id/")
        }

        override suspend fun publishDraft(draftId: String, request: ArtifactDraftPublishRequest): Artifact {
            if (failFirstPublishWithDraftChanged) {
                failFirstPublishWithDraftChanged = false
                throw ArtifactsApiException("draft_changed", "Draft changed", 409)
            }
            val d = drafts.first { it.draftId == draftId }
            drafts.removeAll { it.draftId == draftId }
            return Artifact(
                artifactId = "art_from_$draftId",
                title = d.title,
                status = ArtifactStatus.Active,
                currentVersion = 1,
                revision = 1,
                url = "https://pages.example.com/s/pub_tok/",
            )
        }

        override suspend fun declineDraft(draftId: String, expectedRevision: Long): ArtifactDraft {
            declineFailure?.let { throw it }
            declinedDrafts += draftId to expectedRevision
            val existing = drafts.firstOrNull { it.draftId == draftId }
            val d = (existing ?: ArtifactDraft(draftId = draftId)).copy(status = ArtifactDraftStatus.Declined)
            drafts.removeAll { it.draftId == draftId }
            return d
        }

        override suspend fun mintOwnerSession(artifactId: String): ArtifactOwnerSessionResponse {
            ownerSessionCalls++
            ownerSessionFailure?.let { throw it }
            return ArtifactOwnerSessionResponse(
                publicUrl = "https://pages.example.com/s/$artifactId/",
                claimUrl = "https://pages.example.com/s/$artifactId/__persona/claim?c=code1",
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
            artifacts.removeAll { it.artifactId == id }
            return ArtifactPermanentDeleteResponse(artifactId = id, deleted = true, auditId = "aud_1")
        }

        override suspend fun listArtifactState(
            id: String,
            scope: ArtifactStateScope,
            prefix: String?,
            limit: Int?,
            cursor: String?,
            includeValues: Boolean,
        ): ArtifactStateListResponse {
            lastListIncludeValues = includeValues
            val allInScope = stateByScope[scope].orEmpty()
                .sortedBy { it.key }
                .filter { prefix.isNullOrEmpty() || it.key.startsWith(prefix) }
                .filter { cursor.isNullOrEmpty() || it.key > cursor }
            val cap = minOf(limit ?: pageSizeForState, pageSizeForState)
            val page = allInScope.take(cap).map { item ->
                if (includeValues) item else item.copy(value = null)
            }
            val next = if (allInScope.size > cap && page.isNotEmpty()) page.last().key else null
            val mine = stateByScope[ArtifactStateScope.Mine].orEmpty()
            val pub = stateByScope[ArtifactStateScope.PublicRead].orEmpty()
            val guest = stateByScope[ArtifactStateScope.GuestAppend].orEmpty()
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
            getStateItemCalls++
            onBeforeGetStateItem?.invoke(key)
            failNextGetStateItem?.let {
                failNextGetStateItem = null
                throw it
            }
            return stateByScope[scope].orEmpty().first { it.key == key }
        }

        override suspend fun deleteArtifactStateItem(
            id: String,
            scope: ArtifactStateScope,
            key: String,
            ifMatchRevision: Long?,
        ): Boolean {
            deletedStateItems += key to ifMatchRevision
            return stateByScope[scope]?.removeAll { it.key == key } == true
        }

        override suspend fun clearArtifactState(id: String, scope: ArtifactStateScopeTarget): Int {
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
            var removed = 0
            for (sc in scopes) {
                val list = stateByScope[sc] ?: continue
                removed += list.size
                list.clear()
            }
            return removed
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
