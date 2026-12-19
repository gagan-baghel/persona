package persona.feature.chat

import androidx.compose.runtime.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.api.*
import persona.core.designsystem.UiText
import java.time.Instant
import java.time.temporal.ChronoUnit
import java.util.UUID

enum class SharePhase { Checking, Ready }

enum class ShareStage { Home, Edit }

enum class ShareOpenAt(val wire: String) {
    Start("start"),
    Latest("latest");

    companion object {
        fun fromWire(value: String?): ShareOpenAt = if (value == "latest") Latest else Start
    }
}

/** One prerequisite standing between the owner and a share link (DESIGN_SYSTEM.md §4.9). */
enum class ShareMissingCode {
    Device,
    Site,
    Claim,
    Ownership,
    Assistant,
    Offline,
    Outdated,
    Mesh,
    Empty,
    NotOwner,
    Unsupported,
    Unavailable,
}

data class ShareMissing(val code: ShareMissingCode, val reason: String? = null)

/** Why the primary Create / Save button is disabled; shown beside the button. */
enum class ShareBlocker {
    Incomplete,
    Stale,
    Unselected,
    PickFrom,
    Unchanged,
    CannotWiden,
    Empty,
}

sealed interface ShareExpiryChoice {
    data object Keep : ShareExpiryChoice
    data class Days(val days: Int) : ShareExpiryChoice
}

internal val SHARE_EXPIRY_DAYS = listOf(1, 3, 7, 30)
private const val SHARE_MAX_LIFETIME_DAYS = 30L
private const val SHARE_MAX_INDIVIDUAL = 1000
private const val SHARE_MAX_PAGES_ITEMS = 10000

/** Codes returned by list/catalog that belong in the prerequisite list rather than a failure alert. */
private val SHARE_PREREQUISITE_CODES = setOf(
    "owner_enrollment_required",
    "ownership_unbound",
    "manager_owner_unbound",
    "machine_offline",
    "node_outdated",
    "mesh_machine_unsupported",
    "empty_after_filter",
    "not_owner",
    "source_unsupported",
    "source_incomplete",
    "source_limit",
    "conversation_cleared",
    "conversation_archived",
    "authority_unavailable",
    "manager_unsupported",
    "public_origin_unavailable",
    "member_hub",
)

internal fun missingForCode(code: String, canClaim: Boolean = false): ShareMissing = when (code) {
    "owner_enrollment_required" -> ShareMissing(ShareMissingCode.Device)
    "public_origin_unavailable" -> ShareMissing(ShareMissingCode.Site)
    "ownership_unbound" -> ShareMissing(if (canClaim) ShareMissingCode.Claim else ShareMissingCode.Ownership)
    "manager_owner_unbound" -> ShareMissing(ShareMissingCode.Assistant)
    "machine_offline" -> ShareMissing(ShareMissingCode.Offline)
    "node_outdated" -> ShareMissing(ShareMissingCode.Outdated)
    "mesh_machine_unsupported" -> ShareMissing(ShareMissingCode.Mesh)
    "empty_after_filter" -> ShareMissing(ShareMissingCode.Empty)
    "not_owner" -> ShareMissing(ShareMissingCode.NotOwner)
    "source_unsupported", "source_incomplete", "source_limit", "conversation_cleared", "conversation_archived" ->
        ShareMissing(ShareMissingCode.Unsupported, reason = code)
    else -> ShareMissing(ShareMissingCode.Unavailable, reason = code)
}

/** Remembers the last chosen opening position across Share sheet openings in this session. */
private object LastShareOpenAt {
    @Volatile
    var value: ShareOpenAt = ShareOpenAt.Start
}

/**
 * Sheet-local, non-persistent controller for conversation & Agent session sharing (#26554, DESIGN_SYSTEM.md §4.9).
 *
 * Reads links, catalog and sharing site concurrently on [open], lists every missing prerequisite together with its fix,
 * hides the create form until a link can be made, and keeps preview optional with direct HTTP acknowledgement.
 */
@Stable
class AgentShareModel(
    private val api: AgentShares,
    private val session: SessionKey,
    parentScope: CoroutineScope,
    private val shareTitle: () -> String = { "" },
    private val nowProvider: () -> Instant = Instant::now,
) {
    private val lifetime = kotlinx.coroutines.SupervisorJob(parentScope.coroutineContext[kotlinx.coroutines.Job])
    private val scope = CoroutineScope(parentScope.coroutineContext + lifetime)

    val targetKind: ShareTargetKind get() = api.targetKind

    var phase by mutableStateOf(SharePhase.Checking); private set
    var stage by mutableStateOf(ShareStage.Home); private set
    var busy by mutableStateOf(false); private set
    var errorCode by mutableStateOf<String?>(null); private set
    val errorText: UiText? get() = errorCode?.let(::sharingErrorText)
    var notice by mutableStateOf<UiText?>(null); private set

    var site by mutableStateOf<SharingSite?>(null); private set
    var siteDraft by mutableStateOf(""); private set
    var siteBusy by mutableStateOf(false); private set
    var siteError by mutableStateOf<UiText?>(null); private set
    var manualSiteEntry by mutableStateOf(false); private set

    private var blockedCodes by mutableStateOf<List<String>>(emptyList())
    var shares by mutableStateOf<List<ShareMetadata>>(emptyList()); private set
    var catalog by mutableStateOf<ShareCatalog?>(null); private set
    var catalogMessages by mutableStateOf<List<ShareCatalogMessage>>(emptyList()); private set
    var loadingMoreCatalog by mutableStateOf(false); private set

    var creating by mutableStateOf(false); private set
    var createdId by mutableStateOf<String?>(null); private set
    var issuingLinkId by mutableStateOf<String?>(null); private set
    var issuedLinks by mutableStateOf<Set<String>>(emptySet()); private set

    var target by mutableStateOf<ShareMetadata?>(null); private set
    var canWiden by mutableStateOf(false); private set
    var widenReason by mutableStateOf<String?>(null); private set
    var sealedMessages by mutableStateOf<List<ShareMessage>>(emptyList()); private set
    var sealedCursor by mutableStateOf<String?>(null); private set
    var sealedAgentLabel by mutableStateOf<String?>(null); private set
    private var sealedTargetKindWire by mutableStateOf<String?>(null)
    var loadingMoreSealed by mutableStateOf(false); private set
    var removed by mutableStateOf<Set<String>>(emptySet()); private set
    var replacing by mutableStateOf(false); private set

    var selection by mutableStateOf<ShareSelection>(ShareSelection.All); private set
    var includeFuture by mutableStateOf(false); private set
    var showTools by mutableStateOf(false); private set
    var openAt by mutableStateOf(LastShareOpenAt.value); private set
    var days by mutableIntStateOf(3); private set
    var expiry by mutableStateOf<ShareExpiryChoice>(ShareExpiryChoice.Keep); private set

    var preview by mutableStateOf<SharePreview?>(null); private set
    var previewMessages by mutableStateOf<List<ShareMessage>>(emptyList()); private set
    var loadingOlderPreview by mutableStateOf(false); private set

    var requiresInsecureTransportAck by mutableStateOf(false); private set
    var transportWarning by mutableStateOf<String?>(null); private set

    private var listVerified = false
    private var epoch = 0L
    private var sealedGeneration = 0L
    private val seenCatalogCursors = mutableSetOf<String>()
    private val seenSealedCursors = mutableSetOf<String>()
    private val seenPreviewCursors = mutableSetOf<String>()

    /** Authoritative share kind for each surface: honors response `target_kind` when present, else this handle's kind. */
    val catalogTargetKind: ShareTargetKind get() = resolveShareTargetKind(catalog?.targetKind, targetKind)
    val previewTargetKind: ShareTargetKind get() = resolveShareTargetKind(preview?.targetKind, targetKind)
    val sealedTargetKind: ShareTargetKind get() = resolveShareTargetKind(sealedTargetKindWire ?: target?.targetKind, targetKind)

    val suggestedPublicOrigin: String? get() = SharingSiteOrigin.publicOrigin(api.connectedHubUrl)
    val canSaveSite: Boolean get() = !siteBusy && site?.canEdit == true && siteDraft.trim().isNotEmpty()

    val activeShares: List<ShareMetadata> get() = shares.filter { it.status == "active" }
    val pastShares: List<ShareMetadata> get() = shares.filter { it.status != "active" }

    /** Everything standing between the owner and a new link, deduplicated with Device first. */
    val missing: List<ShareMissing>
        get() {
            val out = mutableListOf<ShareMissing>()
            fun add(item: ShareMissing) {
                if (out.none { it.code == item.code }) out += item
            }
            for (code in blockedCodes) add(missingForCode(code))
            val currentSite = site
            if (currentSite != null && !currentSite.ready) add(ShareMissing(ShareMissingCode.Site))
            val currentCatalog = catalog
            if (currentCatalog != null && !currentCatalog.canShare) {
                add(missingForCode(currentCatalog.reason ?: "unavailable", canClaim = currentCatalog.canClaim))
            }
            return out.sortedBy { if (it.code == ShareMissingCode.Device) 0 else 1 }
        }

    /** True only when nothing is missing and the conversation can be shared. */
    val canCreate: Boolean
        get() = phase == SharePhase.Ready && missing.isEmpty() && catalog?.canShare == true

    /** Whether the create form is shown right now (never while prerequisites are missing). */
    val showForm: Boolean
        get() = canCreate && stage == ShareStage.Home && (activeShares.isEmpty() || creating)

    val editing: Boolean get() = stage == ShareStage.Edit

    val editable: Boolean get() = target?.status == "active"

    val selectedCount: Int?
        get() {
            val current = catalog ?: return null
            return when (val picked = selection) {
                ShareSelection.All -> current.totalMessages.takeIf { it > 0 } ?: catalogMessages.size
                is ShareSelection.Individual -> picked.messageIds.size
                is ShareSelection.From -> {
                    if (picked.fromMessageId.isBlank()) null
                    else catalogMessages.indexOfFirst { it.messageId == picked.fromMessageId }
                        .takeIf { it >= 0 }
                        ?.let { idx ->
                            val total = current.totalMessages.takeIf { it >= catalogMessages.size } ?: catalogMessages.size
                            (total - idx).coerceAtLeast(0)
                        }
                }
            }
        }

    val validSelection: Boolean
        get() = when (val picked = selection) {
            ShareSelection.All -> true
            is ShareSelection.From -> picked.fromMessageId.isNotBlank()
            is ShareSelection.Individual -> picked.messageIds.isNotEmpty() && picked.messageIds.size <= SHARE_MAX_INDIVIDUAL
        }

    /** Whether an edit expiry option fits within 30 days of the link's creation time. */
    fun expiryAllowed(choice: ShareExpiryChoice): Boolean {
        val current = target ?: return true
        if (choice is ShareExpiryChoice.Keep) return true
        val addDays = (choice as ShareExpiryChoice.Days).days.toLong()
        val created = parseInstantOrNull(current.createdAt) ?: return false
        val proposed = nowProvider().plus(addDays, ChronoUnit.DAYS)
        val cap = created.plus(SHARE_MAX_LIFETIME_DAYS, ChronoUnit.DAYS)
        return !proposed.isAfter(cap)
    }

    private fun computedEditExpiry(): Instant? {
        val current = target ?: return null
        return when (val choice = expiry) {
            ShareExpiryChoice.Keep -> parseInstantOrNull(current.expiresAt)
            is ShareExpiryChoice.Days -> nowProvider().plus(choice.days.toLong(), ChronoUnit.DAYS)
        }
    }

    private fun isUpdateWidening(
        newSelection: Boolean,
        newShowTools: Boolean?,
        newIncludeFuture: Boolean?,
        newExpiresAt: Instant?,
    ): Boolean {
        val current = target ?: return false
        val oldExpiry = parseInstantOrNull(current.expiresAt)
        return newSelection ||
            (newShowTools == true && !current.showTools) ||
            (newIncludeFuture == true && (!current.includeFuture || current.publicationStatus == "paused")) ||
            (newExpiresAt != null && oldExpiry != null && newExpiresAt.isAfter(oldExpiry))
    }

    internal fun buildUpdateRequest(acknowledgement: ShareAcknowledgement? = null): ShareUpdateRequest? {
        val current = target ?: return null
        if (current.status != "active") return null
        val created = parseInstantOrNull(current.createdAt) ?: return null
        val proposedExpiry = computedEditExpiry() ?: return null
        val now = nowProvider()
        if (!proposedExpiry.isAfter(now) || proposedExpiry.isAfter(created.plus(SHARE_MAX_LIFETIME_DAYS, ChronoUnit.DAYS))) {
            return null
        }

        val currentCatalog = catalog
        if (replacing) {
            if (!isCatalogUsable(currentCatalog, now) || !validSelection || (includeFuture && currentCatalog?.canIncludeFuture != true)) {
                return null
            }
        }

        val nextIncludeFuture = if (includeFuture != current.includeFuture || (includeFuture && current.publicationStatus == "paused")) {
            includeFuture
        } else {
            null
        }
        val nextShowTools = if (showTools != current.showTools) showTools else null
        val targetOpenAt = ShareOpenAt.fromWire(current.openAt)
        val nextOpenAt = if (openAt != targetOpenAt) openAt.wire else null
        val oldExpiry = parseInstantOrNull(current.expiresAt)
        val nextExpiresAt = if (expiry != ShareExpiryChoice.Keep && proposedExpiry != oldExpiry) proposedExpiry else null
        val nextRemove = if (!replacing && removed.isNotEmpty()) removed.toList() else null
        val hasNewSelection = replacing && currentCatalog?.snapshotId != null && currentCatalog.snapshotVersion != null

        val widening = isUpdateWidening(hasNewSelection, nextShowTools, nextIncludeFuture, nextExpiresAt)
        if (widening && (!canWiden || removed.isNotEmpty())) return null

        val hasAnyChange = nextIncludeFuture != null ||
            nextShowTools != null ||
            nextOpenAt != null ||
            nextExpiresAt != null ||
            hasNewSelection ||
            nextRemove != null
        if (!hasAnyChange) return null

        return ShareUpdateRequest(
            expectedRevision = current.revision,
            expectedContentVersion = if (widening) current.contentVersion else null,
            removeMessageIds = nextRemove,
            snapshotId = if (hasNewSelection) currentCatalog.snapshotId else null,
            snapshotVersion = if (hasNewSelection) currentCatalog.snapshotVersion else null,
            selection = if (hasNewSelection) selection else null,
            showTools = nextShowTools,
            includeFuture = nextIncludeFuture,
            openAt = nextOpenAt,
            expiresAt = nextExpiresAt?.toString(),
            acknowledgement = acknowledgement,
        )
    }

    /**
     * Builds the `operation = "update"` preview request for an active existing share.
     * Always binds `share_id`, `expected_revision`, and `expected_content_version` so the hub resolves
     * the sealed share's frozen `agent_label` and messages even for unchanged or non-widening previews.
     */
    internal fun buildUpdatePreviewRequest(): SharePreviewRequest? {
        val current = target ?: return null
        if (current.status != "active") return null
        if (removed.isNotEmpty()) return null
        val created = parseInstantOrNull(current.createdAt) ?: return null
        val proposedExpiry = computedEditExpiry() ?: return null
        val now = nowProvider()
        if (!proposedExpiry.isAfter(now) || proposedExpiry.isAfter(created.plus(SHARE_MAX_LIFETIME_DAYS, ChronoUnit.DAYS))) {
            return null
        }

        val currentCatalog = catalog
        if (replacing) {
            if (!isCatalogUsable(currentCatalog, now) || !validSelection || (includeFuture && currentCatalog?.canIncludeFuture != true)) {
                return null
            }
        }

        val nextIncludeFuture = if (includeFuture != current.includeFuture || (includeFuture && current.publicationStatus == "paused")) {
            includeFuture
        } else {
            null
        }
        val nextShowTools = if (showTools != current.showTools) showTools else null
        val oldExpiry = parseInstantOrNull(current.expiresAt)
        val nextExpiresAt = if (expiry != ShareExpiryChoice.Keep && proposedExpiry != oldExpiry) proposedExpiry else null
        val hasNewSelection = replacing && currentCatalog?.snapshotId != null && currentCatalog.snapshotVersion != null

        val widening = isUpdateWidening(hasNewSelection, nextShowTools, nextIncludeFuture, nextExpiresAt)
        if (widening && !canWiden) return null

        return SharePreviewRequest(
            operation = "update",
            snapshotId = if (hasNewSelection) currentCatalog.snapshotId else null,
            snapshotVersion = if (hasNewSelection) currentCatalog.snapshotVersion else null,
            selection = if (hasNewSelection) selection else null,
            includeFuture = includeFuture,
            showTools = showTools,
            shareId = current.shareId,
            expectedRevision = current.revision,
            expectedContentVersion = current.contentVersion,
            expiresAt = nextExpiresAt?.toString(),
        )
    }

    private fun isCatalogUsable(currentCatalog: ShareCatalog?, now: Instant): Boolean {
        if (currentCatalog == null || !currentCatalog.canShare || !currentCatalog.complete) return false
        if (currentCatalog.snapshotId.isNullOrBlank() || currentCatalog.snapshotVersion.isNullOrBlank()) return false
        val expiresAt = parseInstantOrNull(currentCatalog.expiresAt) ?: return false
        return expiresAt.isAfter(now)
    }

    val canCreatePolicy: Boolean
        get() {
            if (stage != ShareStage.Home) return false
            val currentCatalog = catalog
            if (!isCatalogUsable(currentCatalog, nowProvider())) return false
            if (!validSelection) return false
            if (includeFuture && currentCatalog?.canIncludeFuture != true) return false
            return true
        }

    val isWidening: Boolean
        get() {
            if (stage == ShareStage.Home) return true
            val update = buildUpdateRequest() ?: return false
            return isUpdateWidening(
                newSelection = update.selection != null,
                newShowTools = update.showTools,
                newIncludeFuture = update.includeFuture,
                newExpiresAt = parseInstantOrNull(update.expiresAt),
            )
        }

    /** True when links travel over HTTP; warning is shown beside the submit button with no checkbox. */
    val insecureTransport: Boolean
        get() = (site?.http == true) || requiresInsecureTransportAck || (preview?.requiresInsecureTransportAck == true)

    val requiresTransportAck: Boolean
        get() = insecureTransport && isWidening

    /** Effective localized transport warning text (clamped to <= 1000 chars), or null to use the built-in copy. */
    val effectiveTransportWarning: String?
        get() = (preview?.transportWarning ?: transportWarning)?.takeIf { it.isNotBlank() && it.length <= 1000 }

    val blocker: ShareBlocker?
        get() {
            if (busy) return null
            val now = nowProvider()
            if (stage == ShareStage.Home || replacing) {
                val currentCatalog = catalog ?: return null
                if (!currentCatalog.complete) return ShareBlocker.Incomplete
                val expiresAt = parseInstantOrNull(currentCatalog.expiresAt)
                if (expiresAt != null && !expiresAt.isAfter(now)) return ShareBlocker.Stale
                if (selection is ShareSelection.Individual && (selection as ShareSelection.Individual).messageIds.isEmpty()) {
                    return ShareBlocker.Unselected
                }
                if (selection is ShareSelection.From && (selection as ShareSelection.From).fromMessageId.isBlank()) {
                    return ShareBlocker.PickFrom
                }
            }
            if (stage == ShareStage.Edit) {
                val current = target ?: return null
                if (current.status != "active") return null
                if (buildUpdateRequest() == null) {
                    val wantsWiden = isUpdateWidening(
                        newSelection = replacing,
                        newShowTools = if (showTools != current.showTools) showTools else null,
                        newIncludeFuture = if (includeFuture != current.includeFuture || (includeFuture && current.publicationStatus == "paused")) includeFuture else null,
                        newExpiresAt = if (expiry != ShareExpiryChoice.Keep) computedEditExpiry() else null,
                    )
                    return if (wantsWiden && !canWiden) ShareBlocker.CannotWiden else ShareBlocker.Unchanged
                }
            }
            val currentPreview = preview
            if (currentPreview != null && (currentPreview.canCreate == false || currentPreview.reason == "empty_after_filter")) {
                return ShareBlocker.Empty
            }
            return null
        }

    val canPreview: Boolean
        get() {
            if (busy) return false
            return if (stage == ShareStage.Home) canCreatePolicy else buildUpdatePreviewRequest() != null
        }

    val canSave: Boolean
        get() {
            if (busy || blocker != null) return false
            return if (stage == ShareStage.Home) canCreatePolicy else buildUpdateRequest() != null
        }

    private fun run(block: suspend () -> Unit) {
        if (busy) return
        busy = true
        errorCode = null
        val captured = epoch
        scope.launch {
            try {
                checkCurrent()
                block()
                checkCurrent()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (captured == epoch) {
                    invalidatePreview()
                    val code = (error as? HubCodedFailure)?.code ?: "failure"
                    errorCode = code
                    if (code == "authority_changed") clearContent()
                }
            } finally {
                if (captured == epoch) busy = false
            }
        }
    }

    private fun checkCurrent() {
        lifetime.ensureActive()
        api.requireCurrent()
    }

    fun close() {
        epoch++
        lifetime.cancel()
        clearContent()
    }

    private fun clearContent() {
        invalidatePreview()
        shares = emptyList()
        catalog = null
        catalogMessages = emptyList()
        target = null
        clearSealedState()
        site = null
        siteError = null
        siteBusy = false
        blockedCodes = emptyList()
        createdId = null
        issuingLinkId = null
        issuedLinks = emptySet()
        requiresInsecureTransportAck = false
        transportWarning = null
    }

    private fun clearSealedState(advanceGeneration: Boolean = true) {
        if (advanceGeneration) sealedGeneration++
        sealedMessages = emptyList()
        sealedCursor = null
        sealedAgentLabel = null
        sealedTargetKindWire = null
        loadingMoreSealed = false
        seenSealedCursors.clear()
    }

    private fun invalidatePreview() {
        preview = null
        previewMessages = emptyList()
        loadingOlderPreview = false
        seenPreviewCursors.clear()
    }

    private fun applyTransportMeta(requiresAck: Boolean, warning: String?) {
        if (requiresAck) requiresInsecureTransportAck = true
        if (warning != null) transportWarning = warning
    }

    /**
     * Reads shares list, share catalog, and `GET /api/v1/sharing/site` concurrently on open (or Check again),
     * merging every missing prerequisite into [missing].
     */
    fun open() = run {
        openInternal()
    }

    private suspend fun openInternal() {
        blockedCodes = emptyList()
        catalog = null
        catalogMessages = emptyList()
        creating = false
        stage = ShareStage.Home
        target = null
        clearSealedState()
        removed = emptySet()
        replacing = false
        selection = ShareSelection.All
        includeFuture = false
        showTools = false
        openAt = LastShareOpenAt.value
        days = 3
        expiry = ShareExpiryChoice.Keep
        requiresInsecureTransportAck = false
        transportWarning = null
        siteError = null
        notice = null
        invalidatePreview()
        seenCatalogCursors.clear()
        seenSealedCursors.clear()

        val collectedBlocked = mutableListOf<String>()
        var fatalError: Exception? = null
        var loadedShares: List<ShareMetadata> = emptyList()
        var sharesVerified = false
        var loadedCatalog: ShareCatalog? = null
        var loadedSite: SharingSite? = null

        coroutineScope {
            val siteDeferred = async {
                try {
                    Result.success(api.site())
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    Result.failure(error)
                }
            }
            val listDeferred = async {
                try {
                    Result.success(api.list())
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    Result.failure(error)
                }
            }
            val catalogDeferred = async {
                try {
                    Result.success(api.catalog())
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    Result.failure(error)
                }
            }

            val siteResult = siteDeferred.await()
            val listResult = listDeferred.await()
            val catalogResult = catalogDeferred.await()

            siteResult.onSuccess { loadedSite = it }.onFailure { err ->
                val code = (err as? HubCodedFailure)?.code
                if (code == "authority_changed") {
                    fatalError = err as Exception
                }
                // Older hubs without /api/v1/sharing/site or transient site read issues degrade gracefully.
            }

            listResult.onSuccess { list ->
                loadedShares = list.shares.map(::sanitizeShare)
                sharesVerified = true
            }.onFailure { err ->
                val code = (err as? HubCodedFailure)?.code
                if (code != null && code in SHARE_PREREQUISITE_CODES) {
                    collectedBlocked += code
                } else if (fatalError == null) {
                    fatalError = err as? Exception ?: AgentShareFailure("failure")
                }
            }

            catalogResult.onSuccess { cat ->
                loadedCatalog = cat
            }.onFailure { err ->
                val code = (err as? HubCodedFailure)?.code
                if (code != null && code in SHARE_PREREQUISITE_CODES) {
                    collectedBlocked += code
                } else if (fatalError == null && collectedBlocked.isEmpty()) {
                    fatalError = err as? Exception ?: AgentShareFailure("failure")
                }
            }
        }

        checkCurrent()
        site = loadedSite
        shares = loadedShares
        listVerified = sharesVerified
        catalog = loadedCatalog
        catalogMessages = loadedCatalog?.messages.orEmpty()
        loadedCatalog?.let { applyTransportMeta(it.requiresInsecureTransportAck, it.transportWarning) }
        blockedCodes = collectedBlocked.distinct()
        phase = SharePhase.Ready

        fatalError?.let { throw it }
    }

    fun updateSiteDraft(value: String) {
        if (!siteBusy) {
            siteDraft = value
            siteError = null
        }
    }

    fun useManualSiteEntry(manual: Boolean) {
        if (!siteBusy) {
            manualSiteEntry = manual
            siteError = null
        }
    }

    fun useSuggestedSite() {
        val suggested = suggestedPublicOrigin ?: return
        saveSite(suggested)
    }

    fun saveDraftSite() {
        if (canSaveSite) saveSite(siteDraft.trim())
    }

    fun saveSite(origin: String) {
        if (siteBusy) return
        siteBusy = true
        siteError = null
        val captured = epoch
        scope.launch {
            try {
                checkCurrent()
                val updated = api.setSite(origin.trim())
                checkCurrent()
                site = updated
                if (updated.ready) {
                    siteDraft = ""
                    manualSiteEntry = false
                    blockedCodes = blockedCodes.filterNot { it == "public_origin_unavailable" }
                    if (catalog == null || !listVerified) {
                        openInternal()
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (captured == epoch) {
                    val code = (error as? HubCodedFailure)?.code
                    siteError = siteFailureText(code)
                    if (code == "authority_changed") clearContent()
                }
            } finally {
                if (captured == epoch) siteBusy = false
            }
        }
    }

    /** "It's mine": confirms ownership of an external Agent session, then reloads catalog. */
    fun claim() = run {
        api.claimConfirm()
        checkCurrent()
        invalidatePreview()
        selection = ShareSelection.All
        val reloaded = api.catalog()
        checkCurrent()
        catalog = reloaded
        catalogMessages = reloaded.messages
        seenCatalogCursors.clear()
        applyTransportMeta(reloaded.requiresInsecureTransportAck, reloaded.transportWarning)
        blockedCodes = blockedCodes.filterNot { it == "ownership_unbound" }
    }

    fun newLink() {
        if (busy || !canCreate) return
        creating = true
        stage = ShareStage.Home
        target = null
        clearSealedState()
        removed = emptySet()
        replacing = false
        selection = ShareSelection.All
        includeFuture = false
        showTools = false
        days = 3
        createdId = null
        errorCode = null
        invalidatePreview()
    }

    fun cancelNewLink() {
        if (busy) return
        creating = false
        invalidatePreview()
    }

    fun mode(value: String) {
        if (busy) return
        selection = when (value) {
            "from" -> ShareSelection.From("")
            "individual" -> ShareSelection.Individual(emptyList())
            else -> ShareSelection.All
        }
        invalidatePreview()
    }

    fun select(id: String) {
        if (busy || catalogMessages.none { it.messageId == id && it.selectable }) return
        selection = when (val old = selection) {
            is ShareSelection.From -> ShareSelection.From(id)
            is ShareSelection.Individual -> {
                val ids = old.messageIds.toMutableList()
                if (!ids.remove(id)) {
                    if (ids.size >= SHARE_MAX_INDIVIDUAL) {
                        notice = UiText.Res(R.string.chat_agent_share_selection_limit)
                        return
                    }
                    ids += id
                }
                ShareSelection.Individual(ids)
            }
            ShareSelection.All -> return
        }
        invalidatePreview()
    }

    fun toggleTools(value: Boolean) {
        if (busy) return
        if (editing && value && !showTools && (!canWiden || removed.isNotEmpty())) return
        showTools = value
        invalidatePreview()
    }

    fun toggleFuture(value: Boolean) {
        if (busy) return
        val futureUnavailable = if (!editing || replacing) catalog?.canIncludeFuture != true else !canWiden
        if (value && !includeFuture && (futureUnavailable || removed.isNotEmpty())) return
        includeFuture = value
        invalidatePreview()
    }

    fun selectDays(value: Int) {
        if (busy || value !in SHARE_EXPIRY_DAYS) return
        days = value
        invalidatePreview()
    }

    fun selectExpiry(choice: ShareExpiryChoice) {
        if (busy || !expiryAllowed(choice)) return
        expiry = choice
        invalidatePreview()
    }

    fun selectOpenAt(value: ShareOpenAt) {
        if (busy) return
        openAt = value
        LastShareOpenAt.value = value
        invalidatePreview()
    }

    fun toggleRemove(id: String) {
        if (busy || !editable || replacing) return
        if (sealedMessages.none { it.messageId == id }) return
        if (id !in removed && removed.size >= SHARE_MAX_INDIVIDUAL) {
            notice = UiText.Res(R.string.chat_agent_share_selection_limit)
            return
        }
        removed = if (id in removed) removed - id else removed + id
        invalidatePreview()
    }

    fun edit(shareId: String) = run {
        val result = api.get(shareId)
        checkCurrent()
        val share = sanitizeShare(result.share)
        stage = ShareStage.Edit
        creating = false
        target = share
        canWiden = result.canWiden
        widenReason = result.reason
        includeFuture = share.includeFuture
        showTools = share.showTools
        openAt = ShareOpenAt.fromWire(share.openAt)
        expiry = ShareExpiryChoice.Keep
        replacing = false
        removed = emptySet()
        clearSealedState()
        applyTransportMeta(result.requiresInsecureTransportAck, result.transportWarning)
        invalidatePreview()

        val page = api.messages(shareId)
        checkCurrent()
        if (page.revision != share.revision || page.contentVersion != share.contentVersion) {
            throw AgentShareFailure("revision_conflict")
        }
        sealedMessages = page.messages
        sealedCursor = page.nextCursor
        sealedAgentLabel = page.agentLabel?.takeIf { it.isNotBlank() }
            ?: result.agentLabel?.takeIf { it.isNotBlank() }
            ?: share.agentLabel?.takeIf { it.isNotBlank() }
        sealedTargetKindWire = page.targetKind ?: result.targetKind ?: share.targetKind
        seenSealedCursors.clear()
    }

    fun closeEdit() {
        if (busy) return
        stage = ShareStage.Home
        target = null
        clearSealedState()
        removed = emptySet()
        replacing = false
        selection = ShareSelection.All
        includeFuture = false
        showTools = false
        expiry = ShareExpiryChoice.Keep
        invalidatePreview()
    }

    fun replaceSelection() = run {
        if (!canWiden || removed.isNotEmpty()) return@run
        replacing = true
        removed = emptySet()
        selection = ShareSelection.All
        invalidatePreview()
        val loaded = api.catalog()
        checkCurrent()
        catalog = loaded
        catalogMessages = loaded.messages
        seenCatalogCursors.clear()
        applyTransportMeta(loaded.requiresInsecureTransportAck, loaded.transportWarning)
    }

    fun moreCatalog() {
        val base = catalog ?: return
        val cursor = base.nextCursor ?: return
        if (busy || loadingMoreCatalog || base.snapshotId.isNullOrBlank()) return
        if (!seenCatalogCursors.add(cursor) || catalogMessages.size >= SHARE_MAX_PAGES_ITEMS) {
            errorCode = "source_limit"
            return
        }
        loadingMoreCatalog = true
        errorCode = null
        val captured = epoch
        scope.launch {
            try {
                checkCurrent()
                val page = api.catalog(base.snapshotId, cursor)
                checkCurrent()
                if (captured != epoch || catalog !== base) return@launch
                if (page.snapshotId != base.snapshotId || page.snapshotVersion != base.snapshotVersion) {
                    throw AgentShareFailure("revision_conflict")
                }
                val merged = (catalogMessages + page.messages).distinctBy { it.messageId }
                catalog = base.copy(
                    nextCursor = page.nextCursor,
                    firstMessageAt = page.firstMessageAt ?: base.firstMessageAt,
                    lastMessageAt = page.lastMessageAt ?: base.lastMessageAt,
                    recentMessages = base.recentMessages.ifEmpty { page.recentMessages },
                    agentLabel = base.agentLabel?.takeIf { it.isNotBlank() } ?: page.agentLabel?.takeIf { it.isNotBlank() },
                    targetKind = base.targetKind ?: page.targetKind,
                    messages = merged,
                )
                catalogMessages = merged
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (captured == epoch) errorCode = (error as? HubCodedFailure)?.code ?: "failure"
            } finally {
                if (captured == epoch) loadingMoreCatalog = false
            }
        }
    }

    fun moreSealed() {
        val current = target ?: return
        val cursor = sealedCursor ?: return
        if (busy || loadingMoreSealed) return
        if (!seenSealedCursors.add(cursor) || sealedMessages.size >= SHARE_MAX_PAGES_ITEMS) {
            errorCode = "source_limit"
            return
        }
        loadingMoreSealed = true
        errorCode = null
        val captured = epoch
        val capturedSealedGen = sealedGeneration
        scope.launch {
            try {
                checkCurrent()
                val page = api.messages(current.shareId, cursor)
                checkCurrent()
                if (captured != epoch ||
                    capturedSealedGen != sealedGeneration ||
                    target?.shareId != current.shareId ||
                    target?.revision != current.revision ||
                    target?.contentVersion != current.contentVersion
                ) {
                    return@launch
                }
                if (page.revision != current.revision || page.contentVersion != current.contentVersion) {
                    clearSealedState(advanceGeneration = false)
                    removed = emptySet()
                    throw AgentShareFailure("revision_conflict")
                }
                sealedMessages = (sealedMessages + page.messages).distinctBy { it.messageId }
                sealedCursor = page.nextCursor
                sealedAgentLabel = sealedAgentLabel?.takeIf { it.isNotBlank() } ?: page.agentLabel?.takeIf { it.isNotBlank() }
                sealedTargetKindWire = sealedTargetKindWire ?: page.targetKind
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (captured == epoch && capturedSealedGen == sealedGeneration) {
                    errorCode = (error as? HubCodedFailure)?.code ?: "failure"
                }
            } finally {
                if (captured == epoch && capturedSealedGen == sealedGeneration) loadingMoreSealed = false
            }
        }
    }

    fun preparePreview() {
        if (!canPreview) return
        run {
            invalidatePreview()
            val request = if (stage == ShareStage.Home) {
                val currentCatalog = catalog ?: throw AgentShareFailure("source_incomplete")
                SharePreviewRequest(
                    operation = "create",
                    snapshotId = currentCatalog.snapshotId,
                    snapshotVersion = currentCatalog.snapshotVersion,
                    selection = selection,
                    includeFuture = includeFuture,
                    showTools = showTools,
                    expiresInDays = days,
                )
            } else {
                buildUpdatePreviewRequest() ?: return@run
            }
            val first = api.preview(request)
            checkCurrent()
            preview = first
            previewMessages = first.messages
            applyTransportMeta(first.requiresInsecureTransportAck, first.transportWarning)
        }
    }

    fun morePreview() {
        val base = preview ?: return
        val cursor = base.nextCursor ?: return
        if (busy || loadingOlderPreview) return
        if (!seenPreviewCursors.add(cursor) || previewMessages.size >= SHARE_MAX_PAGES_ITEMS) {
            errorCode = "source_limit"
            return
        }
        loadingOlderPreview = true
        errorCode = null
        val captured = epoch
        scope.launch {
            try {
                checkCurrent()
                val page = api.previewPage(base.previewId, cursor)
                checkCurrent()
                if (captured != epoch || preview !== base) return@launch
                if (page.previewId != base.previewId ||
                    page.policyVersion != base.policyVersion ||
                    page.expiresAt != base.expiresAt ||
                    page.requiresInsecureTransportAck != base.requiresInsecureTransportAck
                ) {
                    invalidatePreview()
                    throw AgentShareFailure("revision_conflict")
                }
                preview = base.copy(
                    nextCursor = page.nextCursor,
                    agentLabel = base.agentLabel?.takeIf { it.isNotBlank() } ?: page.agentLabel?.takeIf { it.isNotBlank() },
                    targetKind = base.targetKind ?: page.targetKind,
                )
                // Preview pages arrive newest-batch-first when descending, or older batches next; dedupe preserves order.
                previewMessages = (page.messages + previewMessages).distinctBy { it.messageId }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (captured == epoch) errorCode = (error as? HubCodedFailure)?.code ?: "failure"
            } finally {
                if (captured == epoch) loadingOlderPreview = false
            }
        }
    }

    /** Creates a new link or saves edits; sends `acknowledgement.insecure_transport` directly on HTTP. */
    fun save() {
        if (!canSave) return
        run {
            val ack = if (requiresTransportAck) ShareAcknowledgement.insecureTransportOnly() else null
            if (stage == ShareStage.Home) {
                val currentCatalog = catalog ?: throw AgentShareFailure("source_incomplete")
                val request = ShareCreateRequest(
                    clientRequestId = UUID.randomUUID().toString(),
                    machine = session.machineId,
                    sessionId = session.sessionId,
                    title = shareTitle().trim().takeIf { it.isNotEmpty() },
                    snapshotId = requireNotNull(currentCatalog.snapshotId),
                    snapshotVersion = requireNotNull(currentCatalog.snapshotVersion),
                    selection = selection,
                    includeFuture = includeFuture,
                    showTools = showTools,
                    openAt = openAt.wire,
                    expiresInDays = days,
                    acknowledgement = ack,
                )
                try {
                    val created = api.create(request)
                    checkCurrent()
                    val allowHttp = ack?.insecureTransport == true || insecureTransport
                    if (!isValidSharePublicUrl(created.publicUrl, allowHttp = allowHttp)) {
                        throw AgentShareFailure("invalid_response")
                    }
                    val made = sanitizeShare(created.share.copy(publicUrl = created.publicUrl))
                    shares = listOf(made) + shares.filterNot { it.shareId == made.shareId }
                    createdId = made.shareId
                    creating = false
                    invalidatePreview()
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    invalidatePreview()
                    val code = (error as? HubCodedFailure)?.code
                    if (code == "public_origin_unavailable") {
                        blockedCodes = (blockedCodes + code).distinct()
                        runCatching { api.site() }.getOrNull()?.let { site = it }
                        return@run
                    }
                    if (code != null && code in PRE_COMMIT_KNOWN_CODES) {
                        throw error
                    }
                    throw AgentShareFailure("lost")
                }
            } else {
                val current = target ?: return@run
                val request = buildUpdateRequest(acknowledgement = ack) ?: return@run
                val updated = api.update(current.shareId, request)
                checkCurrent()
                val sanitized = sanitizeShare(updated.share)
                shares = shares.map { if (it.shareId == sanitized.shareId) sanitized else it }
                stage = ShareStage.Home
                target = null
                clearSealedState()
                removed = emptySet()
                replacing = false
                expiry = ShareExpiryChoice.Keep
                invalidatePreview()
                notice = UiText.Res(R.string.chat_agent_share_saved)
            }
        }
    }

    /** Recovers or issues a copyable link for a legacy hash-only active share. */
    fun issueLink(shareId: String) = run {
        issuingLinkId = shareId
        try {
            val result = api.issueLink(shareId)
            checkCurrent()
            if (!isValidSharePublicUrl(result.publicUrl, allowHttp = true)) {
                throw AgentShareFailure("invalid_response")
            }
            val updated = sanitizeShare(result.share.copy(publicUrl = result.publicUrl))
            shares = shares.map { if (it.shareId == shareId) updated else it }
            if (target?.shareId == shareId) target = updated
            issuedLinks = issuedLinks + shareId
        } finally {
            if (issuingLinkId == shareId) issuingLinkId = null
        }
    }

    /** Stops sharing an active link immediately (called after single confirmation dialog). */
    fun revoke(share: ShareMetadata, onStopped: () -> Unit = {}) {
        if (share.status != "active") return
        run {
            val result = api.revoke(share.shareId, share.revision)
            checkCurrent()
            if (result.shareId != share.shareId || result.status != "revoked" || result.revision != share.revision + 1) {
                throw AgentShareFailure("invalid_response")
            }
            val revoked = sanitizeShare(share.copy(status = "revoked", revision = result.revision, publicUrl = null))
            shares = shares.map { if (it.shareId == revoked.shareId) revoked else it }
            if (target?.shareId == share.shareId) {
                stage = ShareStage.Home
                target = null
                clearSealedState()
                removed = emptySet()
                replacing = false
            }
            if (createdId == share.shareId) createdId = null
            invalidatePreview()
            notice = UiText.Res(R.string.chat_agent_share_stopped)
            onStopped()
        }
    }

    fun copyUrl(url: String, copy: (String) -> Unit): Boolean = try {
        checkCurrent()
        if (url.isNotBlank()) {
            copy(url)
            true
        } else {
            false
        }
    } catch (_: Exception) {
        clearContent()
        errorCode = "authority_changed"
        false
    }
}

/** Resolves a response's optional `target_kind` wire field against the handle's kind. */
internal fun resolveShareTargetKind(wire: String?, fallback: ShareTargetKind): ShareTargetKind =
    if (wire == null) fallback else ShareTargetKind.fromWire(wire)

private val PRE_COMMIT_KNOWN_CODES = setOf(
    "revision_conflict",
    "owner_enrollment_required",
    "manager_owner_unbound",
    "empty_after_filter",
    "conversation_cleared",
    "conversation_archived",
    "not_owner",
    "authority_changed",
    "scope_changed",
    "source_unsupported",
    "source_incomplete",
    "source_limit",
    "node_outdated",
    "machine_offline",
    "mesh_machine_unsupported",
    "manager_unsupported",
    "insecure_transport_ack_required",
)

private val SharePublicTokenPath = Regex("/share/[A-Za-z0-9_-]{64}")

/** Validates returned public share URLs, accepting both same-origin and separate-domain HTTP(S) links. */
internal fun isValidSharePublicUrl(raw: String, allowHttp: Boolean): Boolean {
    val uri = runCatching { java.net.URI(raw) }.getOrNull() ?: return false
    val scheme = uri.scheme?.lowercase(java.util.Locale.ROOT) ?: return false
    if (scheme != "https" && !(scheme == "http" && allowHttp)) return false
    if (uri.rawUserInfo != null || uri.host.isNullOrBlank()) return false
    if (uri.port != -1 && uri.port !in 1..65535) return false
    if (uri.rawQuery != null || uri.rawFragment != null) return false
    val path = uri.rawPath ?: return false
    return SharePublicTokenPath.matches(path)
}

internal fun sanitizeShare(share: ShareMetadata): ShareMetadata {
    val validUrl = if (share.status == "active") {
        share.publicUrl?.takeIf { isValidSharePublicUrl(it, allowHttp = true) }
    } else {
        null
    }
    return if (validUrl == share.publicUrl) share else share.copy(publicUrl = validUrl)
}

/** Whether a share actively publishes new messages right now (not just retained preference). */
internal fun publishesFutureMessages(share: ShareMetadata): Boolean =
    share.status == "active" && share.publicationStatus == "live" && share.includeFuture

private fun parseInstantOrNull(raw: String?): Instant? =
    raw?.takeIf { it.isNotBlank() }?.let { runCatching { Instant.parse(it) }.getOrNull() }

/** Plain-language mapping for `PUT /api/v1/sharing/site` error codes (preserving `site_same_as_app` for older hubs). */
internal fun siteFailureText(code: String?): UiText = UiText.Res(when (code) {
    "site_invalid" -> R.string.chat_agent_share_site_invalid
    "site_private_address" -> R.string.chat_agent_share_site_private_address
    "site_same_as_app" -> R.string.chat_agent_share_site_same_as_app
    "site_conflict" -> R.string.chat_agent_share_site_conflict
    "site_private_network" -> R.string.chat_agent_share_site_private_network
    "site_config" -> R.string.chat_agent_share_site_config
    "site_member_hub" -> R.string.chat_agent_share_site_member_hub
    "site_needs_admin" -> R.string.chat_agent_share_site_needs_admin
    "authority_changed" -> R.string.chat_agent_share_authority
    else -> R.string.chat_agent_share_site_failure
})

/** Plain-language mapping for sharing request failure codes (never exposing internal jargon or raw bodies). */
internal fun sharingErrorText(code: String?): UiText = UiText.Res(when (code) {
    "lost", "creation_uncertain", "creation_already_committed", "idempotency_conflict" -> R.string.chat_agent_share_lost
    "source_changed" -> R.string.chat_agent_share_source_changed
    "ownership_conflict" -> R.string.chat_agent_share_ownership_conflict
    "member_hub" -> R.string.chat_agent_share_member_hub
    "share_link_unrecoverable" -> R.string.chat_agent_share_link_unrecoverable
    "authority_changed", "scope_changed", "session_conflict", "manager_selector_conflict" -> R.string.chat_agent_share_authority
    "insecure_transport_ack_required" -> R.string.chat_agent_share_insecure_transport_ack_required
    "revision_conflict", "share_changed", "snapshot_changed", "not_found", "invalid_expiry" -> R.string.chat_agent_share_conflict
    else -> if (code != null && Regex("conflict|expired|changed|stale").containsMatchIn(code)) {
        R.string.chat_agent_share_conflict
    } else {
        R.string.chat_agent_share_failed
    }
})
