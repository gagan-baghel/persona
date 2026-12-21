package persona.feature.chat

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.designsystem.UiText
import java.time.Instant
import java.time.temporal.ChronoUnit

internal fun syntheticShare(
    status: String = "active",
    publicUrl: String? = if (status == "active") "https://share.example.test/share/${"a".repeat(64)}" else null,
) = ShareMetadata(
    shareId = "sealed",
    revision = 1,
    contentVersion = 1,
    selection = ShareSelectionSummary("all", 4),
    includeFuture = false,
    showTools = false,
    openAt = "start",
    createdAt = Instant.now().toString(),
    updatedAt = Instant.now().toString(),
    expiresAt = Instant.now().plus(3, ChronoUnit.DAYS).toString(),
    status = status,
    publicationStatus = "frozen",
    pauseReason = null,
    publicUrl = publicUrl,
)

internal open class ShareModelApi : AgentShares {
    override var targetKind: ShareTargetKind = ShareTargetKind.Agent
    var current = true
    var createCount = 0
    var claimCount = 0
    var issueLinkCount = 0
    var previewRequests = mutableListOf<SharePreviewRequest>()
    var updateRequest: ShareUpdateRequest? = null
    var canWiden = true
    var widenReason: String? = null
    var failCreate = false
    var createError: AgentShareFailure? = null
    var listError: AgentShareFailure? = null
    var catalogError: AgentShareFailure? = null
    var insecureTransport = false
    var createRequest: ShareCreateRequest? = null
    var previewGate: CompletableDeferred<Unit>? = null
    var share = syntheticShare()
    var liveShares: List<ShareMetadata> = listOf(share)
    var catalogResponse: ShareCatalog? = null
    var catalogPageResponse: ShareCatalog? = null
    var previewHandler: ((SharePreviewRequest) -> SharePreview)? = null
    var previewPageHandler: ((String, String) -> SharePreview)? = null
    var messagesHandler: (suspend (String, String?) -> ShareMessages)? = null
    var detailHandler: ((String) -> ShareDetail)? = null
    var hubUrl: String? = null
    var siteResponse: SharingSite? = null
    var savedOrigins = mutableListOf<String>()
    var setSiteError: AgentShareFailure? = null
    var publicOriginForCreate: String? = null
    var listCalls = 0
    var catalogCalls = 0
    var siteCalls = 0

    override val connectedHubUrl: String? get() = hubUrl
    override fun requireCurrent() { if (!current) throw AgentShareFailure("authority_changed") }

    override suspend fun catalog(snapshotId: String?, cursor: String?): ShareCatalog {
        catalogCalls++
        catalogError?.let { throw it }
        if (cursor != null) catalogPageResponse?.let { return it }
        catalogResponse?.let { return it }
        return ShareCatalog(
            canShare = true,
            canIncludeFuture = true,
            snapshotId = "snapshot",
            snapshotVersion = "v1",
            expiresAt = "2099-01-01T00:00:00Z",
            complete = true,
            totalMessages = 4,
            omittedMessages = 1,
            omissions = listOf("unknown_provenance"),
            omissionCounts = mapOf("unknown_provenance" to 1),
            firstMessageAt = "2026-11-10T10:00:00Z",
            lastMessageAt = "2026-11-10T10:15:00Z",
            recentMessages = listOf(
                ShareMessage("m1", "user", "Check `render_markdown` and ~/dir"),
                ShareMessage("m2", "assistant", "Updated **render_markdown** in `~/dir`."),
            ),
            agentLabel = if (targetKind == ShareTargetKind.Assistant) "Persona" else null,
            requiresInsecureTransportAck = insecureTransport,
            transportWarning = if (insecureTransport) "HTTP sends the link without encryption." else null,
            messages = listOf(
                ShareCatalogMessage(if (cursor == null) "recent" else "older", "user", "Check render_markdown in ~/dir", true),
            ),
            nextCursor = if (cursor == null) "older-page" else null,
        )
    }

    override suspend fun preview(request: SharePreviewRequest): SharePreview {
        previewRequests += request
        previewGate?.await()
        previewHandler?.let { return it(request) }
        return SharePreview(
            previewId = "preview-${previewRequests.size}",
            expiresAt = "2099-01-01T00:00:00Z",
            policyVersion = 1,
            canCreate = true,
            selectedCount = 4,
            omittedCount = 1,
            agentLabel = if (targetKind == ShareTargetKind.Assistant) "Persona" else null,
            messages = listOf(ShareMessage("public-local", "assistant", "Updated **render_markdown** in `~/dir`.")),
            nextCursor = "next-preview",
            requiresInsecureTransportAck = insecureTransport,
            transportWarning = if (insecureTransport) "HTTP sends the link without encryption." else null,
        )
    }

    override suspend fun previewPage(previewId: String, cursor: String): SharePreview {
        previewPageHandler?.let { return it(previewId, cursor) }
        return SharePreview(
            previewId = previewId,
            expiresAt = "2099-01-01T00:00:00Z",
            policyVersion = 1,
            canCreate = true,
            selectedCount = 4,
            omittedCount = 1,
            messages = listOf(ShareMessage("public-old", "user", "Check render_markdown in ~/dir")),
            requiresInsecureTransportAck = insecureTransport,
            transportWarning = if (insecureTransport) "HTTP sends the link without encryption." else null,
        )
    }

    override suspend fun create(request: ShareCreateRequest): ShareCreated {
        createCount++
        createRequest = request
        createError?.let { throw it }
        if (failCreate) throw AgentShareFailure("request_failed")
        val origin = publicOriginForCreate ?: "${if (insecureTransport) "http" else "https"}://share.example.test"
        val url = "$origin/share/${"a".repeat(64)}"
        val made = share.copy(
            shareId = "created-$createCount",
            showTools = request.showTools,
            includeFuture = request.includeFuture,
            openAt = request.openAt,
            publicUrl = url,
        )
        return ShareCreated(made, url)
    }

    override suspend fun list(): ShareList {
        listCalls++
        listError?.let { throw it }
        return ShareList(liveShares)
    }

    override suspend fun site(): SharingSite? {
        siteCalls++
        return siteResponse
    }

    override suspend fun setSite(origin: String): SharingSite {
        savedOrigins += origin
        setSiteError?.let { throw it }
        val next = if (origin.isEmpty()) {
            val def = siteResponse?.defaultOrigin.orEmpty()
            SharingSite(
                origin = def,
                defaultOrigin = def,
                source = if (def.isNotEmpty()) SharingSite.SOURCE_DEFAULT else "",
                ready = def.isNotEmpty(),
                http = def.startsWith("http://"),
                privateNetwork = def.isEmpty(),
                canEdit = true,
            )
        } else {
            SharingSite(
                origin = origin,
                defaultOrigin = siteResponse?.defaultOrigin.orEmpty(),
                source = SharingSite.SOURCE_SETTINGS,
                ready = true,
                http = origin.startsWith("http://"),
                privateNetwork = false,
                canEdit = true,
            )
        }
        siteResponse = next
        return next
    }

    override suspend fun claimConfirm(): ShareOwnershipClaim {
        claimCount++
        catalogResponse = null
        return ShareOwnershipClaim("sub-1", 1, "inc-1", "aud-1")
    }

    override suspend fun issueLink(shareId: String): ShareCreated {
        issueLinkCount++
        val url = "https://share.example.test/share/${"e".repeat(64)}"
        val updated = liveShares.first { it.shareId == shareId }.copy(publicUrl = url)
        return ShareCreated(updated, url)
    }

    override suspend fun get(shareId: String): ShareDetail {
        detailHandler?.let { return it(shareId) }
        return ShareDetail(
            share = liveShares.firstOrNull { it.shareId == shareId } ?: share,
            canWiden = canWiden,
            reason = widenReason,
            requiresInsecureTransportAck = insecureTransport,
        )
    }

    override suspend fun messages(shareId: String, cursor: String?): ShareMessages {
        messagesHandler?.let { return it(shareId, cursor) }
        val current = liveShares.firstOrNull { it.shareId == shareId } ?: share
        return ShareMessages(
            revision = current.revision,
            contentVersion = current.contentVersion,
            messages = listOf(ShareMessage(if (cursor == null) "editor-recent" else "editor-old", "user", "Synthetic sealed input")),
            nextCursor = if (cursor == null) "older-sealed" else null,
            agentLabel = if (targetKind == ShareTargetKind.Assistant) "Persona" else null,
        )
    }

    override suspend fun update(shareId: String, request: ShareUpdateRequest): ShareResult {
        updateRequest = request
        val current = liveShares.firstOrNull { it.shareId == shareId } ?: share
        return ShareResult(current.copy(revision = current.revision + 1))
    }

    override suspend fun revoke(shareId: String, expectedRevision: Long): ShareRevoked {
        val current = liveShares.firstOrNull { it.shareId == shareId } ?: share
        assertEquals(current.revision, expectedRevision)
        liveShares = liveShares.map { if (it.shareId == shareId) it.copy(status = "revoked", revision = it.revision + 1, publicUrl = null) else it }
        return ShareRevoked(shareId, current.revision + 1, "revoked")
    }
}

@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
class AgentShareModelTest {
    @Test fun listDescribesOnlyActiveLiveFuturePublicationNotTheRetainedPreference() {
        for (status in listOf("active", "revoked", "expired")) {
            for (publication in listOf("live", "paused", "frozen")) {
                for (future in listOf(false, true)) {
                    val share = syntheticShare(status).copy(includeFuture = future, publicationStatus = publication)
                    assertEquals(
                        "$status / $publication / $future",
                        status == "active" && publication == "live" && future,
                        publishesFutureMessages(share),
                    )
                }
            }
        }
    }

    @Test fun openReadsListCatalogAndSiteTogetherAndHidesFormUntilAllPrerequisitesPass() = runTest {
        // Fresh hub with private network: only sharing site missing.
        val freshApi = ShareModelApi().apply {
            liveShares = emptyList()
            hubUrl = "https://proxy.example.com"
            siteResponse = SharingSite(origin = "", ready = false, privateNetwork = true, canEdit = true)
        }
        val freshModel = AgentShareModel(freshApi, SessionKey("machine", "session"), this)
        freshModel.open()
        runCurrent()
        assertEquals(1, freshApi.listCalls)
        assertEquals(1, freshApi.catalogCalls)
        assertEquals(1, freshApi.siteCalls)
        assertEquals(SharePhase.Ready, freshModel.phase)
        assertEquals(listOf(ShareMissing(ShareMissingCode.Site)), freshModel.missing)
        assertFalse(freshModel.canCreate)
        assertFalse(freshModel.showForm)

        // Saving the sharing address satisfies the prerequisite and reveals the form immediately.
        freshModel.useSuggestedSite()
        runCurrent()
        assertEquals(listOf("https://proxy.example.com"), freshApi.savedOrigins)
        assertTrue(freshModel.missing.isEmpty())
        assertTrue(freshModel.canCreate)
        assertTrue(freshModel.showForm)
        freshModel.close()
    }

    @Test fun multiPersonHubListsDeviceFirstAlongsideMissingSiteAndNeverShowsForm() = runTest {
        val api = ShareModelApi().apply {
            liveShares = emptyList()
            listError = AgentShareFailure("owner_enrollment_required", 403)
            catalogError = AgentShareFailure("owner_enrollment_required", 403)
            siteResponse = SharingSite(origin = "", ready = false, privateNetwork = true, canEdit = false, reason = "needs_admin")
        }
        val model = AgentShareModel(api, SessionKey("machine", "session"), this)
        model.open()
        runCurrent()
        assertEquals(SharePhase.Ready, model.phase)
        assertNull(model.errorCode)
        assertEquals(
            listOf(ShareMissing(ShareMissingCode.Device), ShareMissing(ShareMissingCode.Site)),
            model.missing,
        )
        assertFalse(model.canCreate)
        assertFalse(model.showForm)
        model.close()
    }

    @Test fun saveSiteMapsEveryHubSiteErrorCode() = runTest {
        val cases = listOf(
            "site_invalid" to R.string.chat_agent_share_site_invalid,
            "site_private_address" to R.string.chat_agent_share_site_private_address,
            "site_same_as_app" to R.string.chat_agent_share_site_same_as_app,
            "site_conflict" to R.string.chat_agent_share_site_conflict,
            "site_private_network" to R.string.chat_agent_share_site_private_network,
            "site_config" to R.string.chat_agent_share_site_config,
            "site_member_hub" to R.string.chat_agent_share_site_member_hub,
            "site_needs_admin" to R.string.chat_agent_share_site_needs_admin,
            "unknown_code" to R.string.chat_agent_share_site_failure,
        )
        for ((code, expectedRes) in cases) {
            val api = ShareModelApi().apply {
                siteResponse = SharingSite(origin = "", ready = false, privateNetwork = true, canEdit = true)
                setSiteError = AgentShareFailure(code, 400)
            }
            val model = AgentShareModel(api, SessionKey("m", "s"), this)
            model.open()
            runCurrent()
            model.updateSiteDraft("https://share.example.com")
            model.saveDraftSite()
            runCurrent()
            assertEquals("Failed mapping for $code", UiText.Res(expectedRes), model.siteError)
            model.close()
        }
    }

    @Test fun directHttpCreateSendsInsecureTransportAcknowledgementWithoutPreviewOrCheckbox() = runTest {
        val api = ShareModelApi().apply {
            liveShares = emptyList()
            insecureTransport = true
            siteResponse = SharingSite(origin = "http://share.example.test", ready = true, http = true, canEdit = true)
        }
        val model = AgentShareModel(api, SessionKey("machine", "session"), this, shareTitle = { "Release plan" })
        model.open()
        runCurrent()
        assertTrue(model.showForm)
        assertTrue(model.requiresTransportAck)
        assertTrue(model.canSave)
        assertTrue(api.previewRequests.isEmpty())

        // Pressing Create link directly sends acknowledgement.insecure_transport = true and auto-tracks createdId.
        model.toggleTools(true)
        model.selectDays(7)
        model.selectOpenAt(ShareOpenAt.Latest)
        model.save()
        runCurrent()
        assertEquals(1, api.createCount)
        val req = requireNotNull(api.createRequest)
        assertEquals("Release plan", req.title)
        assertTrue(req.showTools)
        assertEquals(7, req.expiresInDays)
        assertEquals("latest", req.openAt)
        assertEquals(ShareAcknowledgement.insecureTransportOnly(), req.acknowledgement)
        assertEquals("created-1", model.createdId)
        assertFalse(model.creating)
        assertTrue(model.activeShares.first().publicUrl!!.startsWith("http://"))
        model.close()
    }

    @Test fun assistantShareSupportsShowToolsAndOmitsAcknowledgementOnHttps() = runTest {
        val api = ShareModelApi().apply {
            targetKind = ShareTargetKind.Assistant
            liveShares = emptyList()
            siteResponse = SharingSite(origin = "https://persona.example.com", source = SharingSite.SOURCE_DEFAULT, ready = true, http = false)
        }
        val model = AgentShareModel(api, SessionKey("machine", "asst-session"), this)
        model.open()
        runCurrent()
        assertEquals(ShareTargetKind.Assistant, model.targetKind)
        assertFalse(model.requiresTransportAck)
        model.toggleTools(true)
        model.toggleFuture(true)
        model.save()
        runCurrent()
        val req = requireNotNull(api.createRequest)
        assertNull(req.title)
        assertTrue(req.showTools)
        assertTrue(req.includeFuture)
        assertNull(req.acknowledgement)
        model.close()
    }

    @Test fun selectionBlockersAndEditThirtyDayExpiryCapAreEnforced() = runTest {
        val fixedNow = Instant.parse("2026-12-10T12:00:00Z")
        val oldShare = syntheticShare().copy(
            createdAt = fixedNow.minus(25, ChronoUnit.DAYS).toString(),
            expiresAt = fixedNow.plus(2, ChronoUnit.DAYS).toString(),
        )
        val api = ShareModelApi().apply {
            share = oldShare
            liveShares = listOf(oldShare)
            siteResponse = SharingSite(origin = "https://persona.example.com", ready = true)
        }
        val model = AgentShareModel(api, SessionKey("m", "s"), this, nowProvider = { fixedNow })
        model.open()
        runCurrent()

        // New link selection blockers: From without pick -> PickFrom; Individual without picks -> Unselected.
        model.newLink()
        model.mode("from")
        assertEquals(ShareBlocker.PickFrom, model.blocker)
        assertFalse(model.canSave)
        model.select("recent")
        assertNull(model.blocker)
        assertTrue(model.canSave)

        model.mode("individual")
        assertEquals(ShareBlocker.Unselected, model.blocker)
        assertFalse(model.canSave)
        model.select("recent")
        assertNull(model.blocker)
        assertTrue(model.canSave)
        model.cancelNewLink()

        // Edit mode: created 25 days ago -> only 5 days remain under the 30-day cap!
        // Keep, 1 day, 3 days allowed; 7 days and 30 days disabled!
        model.edit(oldShare.shareId)
        runCurrent()
        assertEquals(ShareStage.Edit, model.stage)
        assertEquals(ShareExpiryChoice.Keep, model.expiry)
        assertEquals(ShareBlocker.Unchanged, model.blocker)
        assertTrue(model.expiryAllowed(ShareExpiryChoice.Keep))
        assertTrue(model.expiryAllowed(ShareExpiryChoice.Days(1)))
        assertTrue(model.expiryAllowed(ShareExpiryChoice.Days(3)))
        assertFalse(model.expiryAllowed(ShareExpiryChoice.Days(7)))
        assertFalse(model.expiryAllowed(ShareExpiryChoice.Days(30)))

        model.selectExpiry(ShareExpiryChoice.Days(3))
        assertNull(model.blocker)
        assertTrue(model.canSave)
        model.save()
        runCurrent()
        assertNotNull(api.updateRequest?.expiresAt)
        assertEquals(ShareStage.Home, model.stage)
        model.close()
    }

    @Test fun revokeStopsActiveLinkImmediatelyAndClaimConfirmsExternalSession() = runTest {
        val active = syntheticShare()
        val api = ShareModelApi().apply {
            share = active
            liveShares = listOf(active)
            catalogResponse = ShareCatalog(canShare = false, reason = "ownership_unbound", canClaim = true, claimKind = "single_owner")
            siteResponse = SharingSite(origin = "https://persona.example.com", ready = true)
        }
        val model = AgentShareModel(api, SessionKey("m", "s"), this)
        model.open()
        runCurrent()
        assertEquals(listOf(ShareMissing(ShareMissingCode.Claim)), model.missing)
        assertFalse(model.showForm)

        // Claiming confirms ownership and reloads catalog.
        model.claim()
        runCurrent()
        assertEquals(1, api.claimCount)
        assertTrue(model.missing.isEmpty())
        assertTrue(model.canCreate)

        // Stopping an active share moves it to pastShares and clears activeShares.
        var stoppedCalled = false
        model.revoke(model.activeShares.single()) { stoppedCalled = true }
        runCurrent()
        assertTrue(stoppedCalled)
        assertTrue(model.activeShares.isEmpty())
        assertEquals(1, model.pastShares.size)
        assertEquals("revoked", model.pastShares.single().status)
        assertNull(model.pastShares.single().publicUrl)
        model.close()
    }

    @Test fun legacyHashOnlyLinkCanIssueCopyableUrl() = runTest {
        val legacy = syntheticShare(publicUrl = null)
        val api = ShareModelApi().apply {
            share = legacy
            liveShares = listOf(legacy)
            siteResponse = SharingSite(origin = "https://persona.example.com", ready = true)
        }
        val model = AgentShareModel(api, SessionKey("m", "s"), this)
        model.open()
        runCurrent()
        assertNull(model.activeShares.single().publicUrl)
        model.issueLink(legacy.shareId)
        runCurrent()
        assertEquals(1, api.issueLinkCount)
        assertTrue(model.activeShares.single().publicUrl!!.endsWith("e".repeat(64)))
        assertTrue(legacy.shareId in model.issuedLinks)
        model.close()
    }

    @Test fun publicUrlValidationAcceptsSameOriginAndSeparateDomainHttpAndHttps() {
        val token = "a".repeat(64)
        assertTrue(isValidSharePublicUrl("https://persona.example.com/share/$token", allowHttp = false))
        assertTrue(isValidSharePublicUrl("https://share.example.com:8443/share/$token", allowHttp = false))
        assertFalse(isValidSharePublicUrl("http://share.example.com/share/$token", allowHttp = false))
        assertTrue(isValidSharePublicUrl("http://share.example.com:8080/share/$token", allowHttp = true))
        assertFalse(isValidSharePublicUrl("https://persona.example.com/share/short", allowHttp = true))
        assertFalse(isValidSharePublicUrl("https://user:pass@persona.example.com/share/$token", allowHttp = true))
        assertFalse(isValidSharePublicUrl("https://persona.example.com/share/$token?x=1", allowHttp = true))
    }

    @Test fun speakerLabelNamesAssistantWithFrozenLabelOrPersonaFallbackAndKeepsAgentGeneric() {
        // Named assistant (including trimmed whitespace)
        assertEquals("Nova", resolveShareSpeakerLabel(ShareTargetKind.Assistant, "assistant", "Nova", "You", "Agent", "Persona"))
        assertEquals("Nova", resolveShareSpeakerLabel(ShareTargetKind.Assistant, "assistant", "  Nova\n", "You", "Agent", "Persona"))
        // Unnamed / blank assistant falls back to untranslated Persona
        assertEquals("Persona", resolveShareSpeakerLabel(ShareTargetKind.Assistant, "assistant", null, "You", "Agent", "Persona"))
        assertEquals("Persona", resolveShareSpeakerLabel(ShareTargetKind.Assistant, "assistant", "   ", "You", "Agent", "Persona"))
        // Agent session always keeps generic Agent label, even when agent_label is populated
        assertEquals("Agent", resolveShareSpeakerLabel(ShareTargetKind.Agent, "assistant", "Claude Code", "You", "Agent", "Persona"))
        assertEquals("Agent", resolveShareSpeakerLabel(ShareTargetKind.Agent, "assistant", null, "You", "Agent", "Persona"))
        // Localized agent word stays localized while Persona brand stays untranslated
        assertEquals("Persona", resolveShareSpeakerLabel(ShareTargetKind.Assistant, "assistant", null, "あなた", "エージェント", "Persona"))
        assertEquals("エージェント", resolveShareSpeakerLabel(ShareTargetKind.Agent, "assistant", "Claude Code", "あなた", "エージェント", "Persona"))
        // Owner is always You
        assertEquals("You", resolveShareSpeakerLabel(ShareTargetKind.Assistant, "user", "Nova", "You", "Agent", "Persona"))
        assertEquals("You", resolveShareSpeakerLabel(ShareTargetKind.Agent, "user", "Claude Code", "You", "Agent", "Persona"))

        // Response target_kind overrides handle kind when explicit; empty/unknown fail safe to Agent; null falls back to handle.
        assertEquals(ShareTargetKind.Assistant, resolveShareTargetKind(null, ShareTargetKind.Assistant))
        assertEquals(ShareTargetKind.Agent, resolveShareTargetKind(null, ShareTargetKind.Agent))
        assertEquals(ShareTargetKind.Assistant, resolveShareTargetKind("assistant", ShareTargetKind.Agent))
        assertEquals(ShareTargetKind.Agent, resolveShareTargetKind("agent", ShareTargetKind.Assistant))
        assertEquals(ShareTargetKind.Agent, resolveShareTargetKind("", ShareTargetKind.Assistant))
        assertEquals(ShareTargetKind.Agent, resolveShareTargetKind("unknown", ShareTargetKind.Assistant))
    }

    @Test fun existingShareEditPreviewSendsTargetVersionAndPreservesFrozenAssistantNameAcrossPagination() = runTest {
        val savedShare = syntheticShare().copy(shareId = "saved-1", revision = 3L, contentVersion = 4L)
        val otherShare = syntheticShare().copy(shareId = "saved-2", revision = 1L, contentVersion = 1L)
        val latePageGate = CompletableDeferred<ShareMessages>()
        val api = ShareModelApi().apply {
            targetKind = ShareTargetKind.Assistant
            share = savedShare
            liveShares = listOf(savedShare, otherShare)
            siteResponse = SharingSite(origin = "https://persona.example.com", ready = true)
            catalogResponse = ShareCatalog(
                canShare = true,
                canIncludeFuture = true,
                snapshotId = "snap-current",
                snapshotVersion = "ver-current",
                expiresAt = "2099-01-01T00:00:00Z",
                complete = true,
                totalMessages = 2,
                agentLabel = "Today",
                messages = listOf(ShareCatalogMessage("c-1", "assistant", "Current reply", true)),
                nextCursor = "cat-page-2",
            )
            // Continuation page omits agent_label: pagination must preserve "Today".
            catalogPageResponse = ShareCatalog(
                canShare = true,
                canIncludeFuture = true,
                snapshotId = "snap-current",
                snapshotVersion = "ver-current",
                expiresAt = "2099-01-01T00:00:00Z",
                complete = true,
                totalMessages = 2,
                agentLabel = null,
                messages = listOf(ShareCatalogMessage("c-2", "user", "Earlier prompt", true)),
                nextCursor = null,
            )
            messagesHandler = { id, cursor ->
                when {
                    id == "saved-1" && cursor == null -> ShareMessages(
                        revision = 3L,
                        contentVersion = 4L,
                        messages = listOf(ShareMessage("s-1", "assistant", "Historical reply")),
                        nextCursor = "sealed-2",
                        agentLabel = "Nova",
                    )
                    id == "saved-1" && cursor == "sealed-2" -> latePageGate.await()
                    else -> ShareMessages(
                        revision = 1L,
                        contentVersion = 1L,
                        messages = listOf(ShareMessage("o-1", "assistant", "Legacy unnamed reply")),
                        nextCursor = null,
                        agentLabel = null,
                    )
                }
            }
            previewHandler = { req ->
                val label = if (req.snapshotId != null) "Today" else "Nova"
                SharePreview(
                    previewId = "pv-${previewRequests.size}",
                    expiresAt = "2099-01-01T00:00:00Z",
                    policyVersion = 1,
                    canCreate = true,
                    selectedCount = 1,
                    omittedCount = 0,
                    agentLabel = label,
                    messages = listOf(ShareMessage("p-1", "assistant", "Preview reply")),
                    nextCursor = "pv-older",
                )
            }
            // Continuation preview page omits agent_label: must preserve "Nova".
            previewPageHandler = { pid, _ ->
                SharePreview(
                    previewId = pid,
                    expiresAt = "2099-01-01T00:00:00Z",
                    policyVersion = 1,
                    canCreate = true,
                    selectedCount = 1,
                    omittedCount = 0,
                    agentLabel = null,
                    messages = listOf(ShareMessage("p-0", "user", "Preview prompt")),
                    nextCursor = null,
                )
            }
        }
        val model = AgentShareModel(api, SessionKey("machine", "asst-session"), this)
        model.open()
        runCurrent()
        assertEquals("Today", model.catalog?.agentLabel)
        model.moreCatalog()
        runCurrent()
        assertEquals("Today", model.catalog?.agentLabel)
        assertEquals(listOf("c-1", "c-2"), model.catalogMessages.map { it.messageId })

        // Open edit on a renamed frozen share ("Nova"): canPreview is immediately true and sends share_id + revision + content_version.
        model.edit("saved-1")
        runCurrent()
        assertEquals("Nova", model.sealedAgentLabel)
        assertTrue(model.canPreview)
        assertFalse(model.canSave)

        model.preparePreview()
        runCurrent()
        val editPreviewReq = api.previewRequests.last()
        assertEquals("update", editPreviewReq.operation)
        assertEquals("saved-1", editPreviewReq.shareId)
        assertEquals(3L, editPreviewReq.expectedRevision)
        assertEquals(4L, editPreviewReq.expectedContentVersion)
        assertNull(editPreviewReq.snapshotId)
        assertEquals("Nova", model.preview?.agentLabel)

        // Loading older preview page without agent_label preserves "Nova".
        model.morePreview()
        runCurrent()
        assertEquals("Nova", model.preview?.agentLabel)
        assertEquals(listOf("p-0", "p-1"), model.previewMessages.map { it.messageId })

        // Non-widening edit (openAt) still sends expectedContentVersion = 4L on preview.
        model.selectOpenAt(ShareOpenAt.Latest)
        assertTrue(model.canPreview)
        model.preparePreview()
        runCurrent()
        val nonWideningReq = api.previewRequests.last()
        assertEquals(3L, nonWideningReq.expectedRevision)
        assertEquals(4L, nonWideningReq.expectedContentVersion)
        assertEquals("Nova", model.preview?.agentLabel)

        // Replacing selection previews with the current catalog snapshot ("Today") while preserving sealedAgentLabel ("Nova").
        model.replaceSelection()
        runCurrent()
        model.preparePreview()
        runCurrent()
        val replaceReq = api.previewRequests.last()
        assertEquals("snap-current", replaceReq.snapshotId)
        assertEquals(3L, replaceReq.expectedRevision)
        assertEquals(4L, replaceReq.expectedContentVersion)
        assertEquals("Today", model.preview?.agentLabel)
        assertEquals("Nova", model.sealedAgentLabel)

        // Switching to a legacy unnamed share drops any late continuation page and resets sealedAgentLabel to null.
        model.edit("saved-1")
        runCurrent()
        model.moreSealed()
        runCurrent()
        model.edit("saved-2")
        runCurrent()
        latePageGate.complete(
            ShareMessages(
                revision = 3L,
                contentVersion = 4L,
                messages = listOf(ShareMessage("stale-1", "assistant", "Stale reply")),
                nextCursor = null,
                agentLabel = "Nova",
            ),
        )
        runCurrent()
        assertEquals(listOf("o-1"), model.sealedMessages.map { it.messageId })
        assertNull(model.sealedAgentLabel)

        // Closing edit clears sealed state cleanly.
        model.closeEdit()
        assertNull(model.sealedAgentLabel)
        assertTrue(model.sealedMessages.isEmpty())
        model.close()
    }

    @Test fun moreSealedVersionMismatchClearsSealedStateAndSurfacesRevisionConflict() = runTest {
        val cases = listOf(
            "revision mismatch" to Pair(4L, 4L),
            "contentVersion mismatch" to Pair(3L, 5L),
        )
        for ((label, conflictVersion) in cases) {
            val saved = syntheticShare().copy(shareId = "saved-conflict", revision = 3L, contentVersion = 4L)
            val api = ShareModelApi().apply {
                targetKind = ShareTargetKind.Assistant
                share = saved
                liveShares = listOf(saved)
                siteResponse = SharingSite(origin = "https://persona.example.com", ready = true)
                messagesHandler = { _, cursor ->
                    if (cursor == null) {
                        ShareMessages(
                            revision = 3L,
                            contentVersion = 4L,
                            messages = listOf(ShareMessage("m-1", "assistant", "Frozen reply")),
                            nextCursor = "page-2",
                            agentLabel = "Nova",
                        )
                    } else {
                        ShareMessages(
                            revision = conflictVersion.first,
                            contentVersion = conflictVersion.second,
                            messages = listOf(ShareMessage("m-2", "assistant", "Conflicting page")),
                            nextCursor = null,
                            agentLabel = "Other",
                        )
                    }
                }
            }
            val model = AgentShareModel(api, SessionKey("machine", "asst-session"), this)
            model.open()
            runCurrent()
            model.edit("saved-conflict")
            runCurrent()
            model.toggleRemove("m-1")
            assertEquals(setOf("m-1"), model.removed)
            assertEquals("Nova", model.sealedAgentLabel)
            assertEquals("page-2", model.sealedCursor)

            model.moreSealed()
            runCurrent()

            assertEquals("Expected revision_conflict for $label", "revision_conflict", model.errorCode)
            assertEquals(UiText.Res(R.string.chat_agent_share_conflict), model.errorText)
            assertFalse("Expected loadingMoreSealed=false for $label", model.loadingMoreSealed)
            assertTrue("Expected sealedMessages cleared for $label", model.sealedMessages.isEmpty())
            assertNull("Expected sealedCursor cleared for $label", model.sealedCursor)
            assertNull("Expected sealedAgentLabel cleared for $label", model.sealedAgentLabel)
            assertTrue("Expected removed cleared for $label", model.removed.isEmpty())
            model.close()
        }
    }
}
