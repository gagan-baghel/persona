package persona.core.domain.rewind

import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.UndeliveredReason
import persona.core.domain.sort.ownQueued

/** Edit action label resolved by the shared rewind/edit eligibility contract (`spec/fixtures/rewind-edit/eligibility.json`). */
enum class EditActionLabel(val wire: String) {
    Edit("edit"),
    EditAsNew("edit_as_new"),
    None("none"),
}

/** Reason why in-place edit or rewind is blocked or degraded (`spec/fixtures/rewind-edit/eligibility.json`). */
enum class EditBlockReason(val wire: String) {
    Archived("archived"),
    ReadOnly("read_only"),
    Guest("guest"),
    NonUserItem("non_user_item"),
    Unsupported("unsupported"),
    RetiredSegment("retired_segment"),
    BeforeCompact("before_compact"),
    Offline("offline"),
    Switching("switching"),
    NeedsYou("needs_you"),
    Working("working"),
    Queued("queued"),
    ImageOnly("image_only"),
    ImagesUnsupported("images_unsupported"),
}

/** Confirmation notice variant selected by the eligibility contract (`spec/fixtures/rewind-edit/eligibility.json`). */
enum class RewindConfirmNotice(val wire: String) {
    AgentConversation("agent_conversation"),
    AssistantBaseline("assistant_baseline"),
}

/** Contract-neutral input matching `spec/fixtures/rewind-edit/eligibility.json`. */
data class RewindEligibilityInput(
    val viewerRole: String = "full",
    val sessionId: String,
    val assistant: Boolean,
    val agent: String? = null,
    val sourceKind: String? = null,
    val isSubagent: Boolean = false,
    val guest: Boolean = false,
    val archived: Boolean = false,
    val readOnly: Boolean = false,
    val state: String = "idle",
    val starting: Boolean = false,
    val pendingInteractions: Int = 0,
    val hasQueuedMessages: Boolean = false,
    val hasPendingInput: Boolean = false,
    val switching: Boolean = false,
    val localSending: Boolean = false,
    val capabilities: SessionCapabilities? = null,
    val itemRole: String,
    val itemKind: String,
    val itemHasImages: Boolean = false,
    val itemImageOnly: Boolean = false,
    val itemQueued: Boolean = false,
    val itemWake: Boolean = false,
    val itemFrom: String = "",
    val itemInjected: Boolean = false,
    val itemSourceKind: String = "",
    val itemBeforeCompact: Boolean = false,
    val itemRetiredSegment: Boolean = false,
    val itemWithdrawn: Boolean = false,
)

/** Per-message edit and rewind eligibility (#18238). */
data class RewindEligibility(
    val showEditAction: Boolean,
    val actionLabel: EditActionLabel,
    val canEditInPlace: Boolean,
    val canRewind: Boolean,
    val canRewindCode: Boolean,
    val blockReason: EditBlockReason? = null,
    val confirmNotice: RewindConfirmNotice? = null,
) {
    /** True when the session supports rewind in general, but is temporarily busy/offline/switching/queued. */
    val isTransientBlock: Boolean get() = blockReason in TRANSIENT_BLOCKS

    /** True when the Edit action should remain labeled "Edit" but disabled with a reason hint. */
    val isEditDisabled: Boolean get() = showEditAction && actionLabel == EditActionLabel.Edit && !canEditInPlace

    /** True when "Edit as new" (load into bottom composer) should be offered instead of in-place edit. */
    val isEditAsNew: Boolean get() = showEditAction && actionLabel == EditActionLabel.EditAsNew

    companion object {
        private val TRANSIENT_BLOCKS = setOf(
            EditBlockReason.Offline,
            EditBlockReason.Switching,
            EditBlockReason.NeedsYou,
            EditBlockReason.Working,
            EditBlockReason.Queued,
        )
    }
}

internal fun evaluateEligibility(input: RewindEligibilityInput): RewindEligibility = evaluateEligibility(
    input,
    transientRewindBlock(
        assistant = input.assistant,
        state = input.state,
        starting = input.starting,
        switching = input.switching,
        pendingInteractions = input.pendingInteractions,
        working = input.localSending,
        queued = input.hasQueuedMessages || input.hasPendingInput,
    )?.editReason,
)

private fun evaluateEligibility(input: RewindEligibilityInput, transientReason: EditBlockReason?): RewindEligibility {
    if (input.archived) {
        return RewindEligibility(
            showEditAction = false,
            actionLabel = EditActionLabel.None,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.Archived,
        )
    }
    val caps = input.capabilities
    if (input.viewerRole != "full" || input.readOnly || (caps != null && !caps.send)) {
        return RewindEligibility(
            showEditAction = false,
            actionLabel = EditActionLabel.None,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.ReadOnly,
        )
    }
    if (input.guest) {
        return RewindEligibility(
            showEditAction = true,
            actionLabel = EditActionLabel.EditAsNew,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.Guest,
        )
    }
    val isUser = input.itemRole == "user" &&
        !input.itemWithdrawn &&
        !input.itemQueued &&
        !input.itemWake &&
        input.itemFrom.isEmpty() &&
        !input.itemInjected &&
        input.itemSourceKind.isEmpty() &&
        (input.itemKind == "text" || input.itemImageOnly)
    if (!isUser) {
        return RewindEligibility(
            showEditAction = false,
            actionLabel = EditActionLabel.None,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.NonUserItem,
        )
    }
    val rewindSupported = when {
        input.isSubagent || '@' in input.sessionId -> false
        input.assistant -> caps?.rewind == true
        caps?.rewind != null -> caps.rewind == true
        else -> input.sourceKind == null && (input.agent.isNullOrEmpty() || input.agent == "claude")
    }
    if (!rewindSupported) {
        return RewindEligibility(
            showEditAction = !input.itemImageOnly,
            actionLabel = if (input.itemImageOnly) EditActionLabel.None else EditActionLabel.EditAsNew,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.Unsupported,
        )
    }
    if (input.itemRetiredSegment) {
        return RewindEligibility(
            showEditAction = !input.itemImageOnly,
            actionLabel = if (input.itemImageOnly) EditActionLabel.None else EditActionLabel.EditAsNew,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.RetiredSegment,
        )
    }
    if (input.itemBeforeCompact) {
        return RewindEligibility(
            showEditAction = !input.itemImageOnly,
            actionLabel = if (input.itemImageOnly) EditActionLabel.None else EditActionLabel.EditAsNew,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.BeforeCompact,
        )
    }
    if (transientReason != null) {
        return RewindEligibility(
            showEditAction = !input.itemImageOnly,
            actionLabel = if (input.itemImageOnly) EditActionLabel.None else EditActionLabel.Edit,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = transientReason,
        )
    }
    val canCode = if (input.assistant) {
        false
    } else {
        caps?.rewindCode ?: (caps?.rewind != true)
    }
    val notice = if (input.assistant) RewindConfirmNotice.AssistantBaseline else RewindConfirmNotice.AgentConversation
    val editInPlace = caps?.editInPlace == true
    if (input.itemImageOnly) {
        return RewindEligibility(
            showEditAction = false,
            actionLabel = EditActionLabel.None,
            canEditInPlace = false,
            canRewind = editInPlace,
            canRewindCode = if (editInPlace) canCode else false,
            blockReason = EditBlockReason.ImageOnly,
            confirmNotice = if (editInPlace) notice else null,
        )
    }
    if (input.itemHasImages && !editInPlace) {
        return RewindEligibility(
            showEditAction = true,
            actionLabel = EditActionLabel.EditAsNew,
            canEditInPlace = false,
            canRewind = true,
            canRewindCode = canCode,
            blockReason = EditBlockReason.ImagesUnsupported,
            confirmNotice = notice,
        )
    }
    return RewindEligibility(
        showEditAction = true,
        actionLabel = EditActionLabel.Edit,
        canEditInPlace = true,
        canRewind = true,
        canRewindCode = canCode,
        blockReason = null,
        confirmNotice = notice,
    )
}

private fun transientRewindBlock(
    assistant: Boolean,
    state: String,
    starting: Boolean,
    switching: Boolean,
    pendingInteractions: Int,
    working: Boolean,
    queued: Boolean,
): Rewind.Block? = when {
    // A headless Assistant can rewind after it releases its idle process (#22489, #22457).
    !assistant && (state == "offline" || starting) -> Rewind.Block.Offline
    switching -> Rewind.Block.Switching
    state == "needs_you" || pendingInteractions > 0 -> Rewind.Block.NeedsYou
    state == "working" || working || (assistant && starting) -> Rewind.Block.Working
    queued -> Rewind.Block.Queued
    else -> null
}

internal fun Session.liveRewindBlock(
    assistant: Boolean,
    localSending: Boolean,
    localQueued: Boolean,
    switching: Boolean = false,
): Rewind.Block? = transientRewindBlock(
    assistant = assistant,
    state = agentState.wire,
    starting = starting,
    switching = switching || this.switching ||
        undelivered?.any { it.state == "waiting" && it.reason == UndeliveredReason.SWITCH_PENDING } == true,
    pendingInteractions = pendingInteractions,
    working = localSending || compaction?.running == true,
    queued = localQueued || ownQueued > 0 || pendingInput || undelivered?.any { it.state == "waiting" } == true,
)

internal fun evaluateLiveEligibility(
    session: Session?,
    item: Item,
    viewerRole: String,
    readOnly: Boolean,
    localSending: Boolean,
    switching: Boolean,
    hasImages: Boolean,
    imageOnly: Boolean,
    assistant: Boolean,
    localQueued: Boolean,
): RewindEligibility {
    if (session == null) {
        return RewindEligibility(
            showEditAction = false,
            actionLabel = EditActionLabel.None,
            canEditInPlace = false,
            canRewind = false,
            canRewindCode = false,
            blockReason = EditBlockReason.ReadOnly,
        )
    }
    val effectiveImageOnly = imageOnly || (item.kind == "image" && item.text.isNullOrBlank())
    val effectiveHasImages = hasImages || item.kind == "image"
    return evaluateEligibility(
        RewindEligibilityInput(
            viewerRole = viewerRole,
            sessionId = session.sessionId,
            assistant = assistant,
            agent = session.agent,
            sourceKind = session.sourceKind,
            isSubagent = session.isSubagent,
            guest = session.guest || session.origin == "guest" || session.space == "guest",
            archived = session.archived,
            readOnly = readOnly || session.readOnlyReason != null,
            capabilities = session.capabilities,
            itemRole = item.role,
            itemKind = item.kind,
            itemHasImages = effectiveHasImages,
            itemImageOnly = effectiveImageOnly,
            itemQueued = item.queued == true,
            itemWake = item.wake == true,
            itemFrom = item.from.orEmpty(),
            itemInjected = item.injected != null,
            itemSourceKind = item.source?.kind.orEmpty(),
            itemBeforeCompact = item.beforeCompact,
            itemRetiredSegment = item.retiredSegment,
            itemWithdrawn = item.withdrawn,
        ),
        session.liveRewindBlock(assistant, localSending, localQueued, switching)?.editReason,
    )
}
