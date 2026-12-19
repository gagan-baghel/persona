package persona.feature.chat

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SessionFiles
import persona.core.designsystem.LocalHubFeatures
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import persona.core.contracts.ImageLimits
import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.Machine
import persona.core.contracts.api.OutboxMessage
import persona.core.chatlist.ChatListState
import persona.core.designsystem.StatusLineState
import persona.core.domain.lines.ChatLine
import persona.core.navigation.MessageJumps
import persona.feature.chat.media.ChatImageViewer

/** The overlays above an already composed chat page. Kept as one focused UI region so ChatPage itself stays
 * below the ART method limit; these are the same state objects and callbacks, in the same order as before. */
@Composable
internal fun ChatPageOverlays(
    pushedDetail: TaskSheet?,
    taskHost: AssistantTaskHost?,
    search: ChatSearchState,
    searchableItems: List<Item>,
    turnCount: Int,
    hasOlder: Boolean,
    repository: ChatRepository,
    key: SessionKey,
    history: String?,
    terminalHelp: MutableState<Boolean>,
    activitySheet: MutableState<BackgroundPanelRequest?>,
    session: Session?,
    readOnly: Boolean,
    canSend: Boolean,
    send: (String?) -> Unit,
    onOpenPath: ((String, Int?) -> Unit)?,
    statusSheet: MutableState<Boolean>,
    status: StatusLineState,
    messages: List<OutboxMessage>,
    deliveryActions: ChatDeliveryActions,
    onDeliveryAction: ((OutboxMessage, DeliveryAction) -> Unit)?,
    replacement: Session?,
    onOpenSession: ((SessionKey) -> Unit)?,
    onConnectionDetails: (() -> Unit)?,
    terminal: (() -> Unit)?,
    turnDurationSeconds: Long?,
    notice: String?,
    recovery: ChatStatusRecovery,
    machine: Machine?,
    draftSaveError: String?,
    fullText: MutableState<String?>,
    sheetPlan: MutableState<LinePlan?>,
    planSheet: MutableState<Boolean>,
    renderStyle: ChatRenderStyle,
    composer: ChatComposerState,
    messageMenu: MessageMenuState,
    quoteTarget: (MessageTarget) -> Unit,
    onContext: (String) -> Unit,
    onNotice: (String) -> Unit,
    onFork: ((String) -> Unit)?,
    rewindMenu: RewindMenu?,
    onDelete: (MessageTarget) -> Unit,
    onEditPending: ((MessageTarget) -> Unit)? = null,
    viewer: MutableState<ViewerRequest?>,
    chatListState: ChatListState,
    backgroundActions: ChatActions?,
    backgroundConnection: HubConnection?,
    backgroundFiles: SessionFiles?,
    imageLimits: ImageLimits = persona.core.designsystem.LocalHubImageLimits.current.forAgent(session?.agent),
    canUploadPhotos: Boolean = true,
    eligibilityOf: ((MessageTarget) -> persona.core.domain.rewind.RewindEligibility?)? = null,
    onEditTarget: ((MessageTarget) -> Unit)? = null,
    viewingHistory: Boolean = false,
    contextInspector: MutableState<ContextInspection?>? = null,
    onInspectContext: (() -> Unit)? = null,
    timeline: List<Item> = emptyList(),
    turns: List<persona.core.domain.lines.ChatTurn> = emptyList(),
    textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
    canonicalIds: Map<String, String> = emptyMap(),
    lines: List<ChatLine> = emptyList(),
    covered: Boolean = false,
) {
    pushedDetail?.let { open ->
        val host = taskHost ?: return@let
        Box(Modifier.fillMaxSize()) { AssistantTaskPage(open, host, onDismiss = { host.sheet.value = null }) }
    }
    if (search.visible) ChatSearchScreen(search, searchableItems, turnCount, hasOlder,
        repository, key, history, onClose = { search.close(chatListState) })
    if (terminalHelp.value) TerminalHelpDialog { terminalHelp.value = false }
    val request = activitySheet.value
    val owned = request != null && session != null && session.key == request.session && session.manager == request.manager && !session.assistant
    LaunchedEffect(request, owned) { if (request != null && !owned) activitySheet.value = null }
    if (owned && request != null && session != null) BackgroundTasksPanel(
        request, session, backgroundActions, backgroundConnection, "sessions_lookup" in LocalHubFeatures.current,
        backgroundFiles, onStopLoop = if (readOnly || !canSend) null else ({ send(ChatActivity.STOP_LOOP) }),
        onOpenFile = onOpenPath?.let { open -> { path -> activitySheet.value = null; open(path, null) } },
        onOpenAgent = onOpenSession?.takeUnless { readOnly }?.let { open -> { target -> activitySheet.value = null; open(target) } },
        onDismiss = { activitySheet.value = null },
    )
    if (statusSheet.value) ChatStatusSheet(status, session, messages, deliveryActions.busyIds,
        onAction = onDeliveryAction, onDismiss = { statusSheet.value = false },
        replacement = replacement,
        onOpenReplacement = if (replacement != null && onOpenSession != null) {
            { statusSheet.value = false; onOpenSession(replacement.key) }
        } else null,
        onConnectionDetails = onConnectionDetails, terminal = terminal,
        recordedDuration = turnDurationSeconds, notice = notice,
        recovery = recovery, machine = machine, draftSaveError = draftSaveError, readOnly = readOnly,
        onOpenSession = onOpenSession?.let { open -> { target -> statusSheet.value = false; open(target) } },
        onInspectContext = onInspectContext)
    LaunchedEffect(key) { contextInspector?.value = null }
    contextInspector?.value?.let { inspection ->
        ContextInspectorSheet(
            inspection = inspection,
            onDismiss = { contextInspector.value = null },
            onJumpToMessage = { itemId ->
                contextInspector.value = null
                MessageJumps.request(key.machineId, key.sessionId, itemId)
            },
        )
    }
    fullText.value?.let { FullTextReader(it, onDismiss = { fullText.value = null }) }
    sheetPlan.value?.takeIf { planSheet.value }?.let { PlanSheet(it, onDismiss = { planSheet.value = false }) }
    ChatMessageActions(key, session, machine, renderStyle, repository, readOnly, composer, messageMenu,
        quoteTarget = quoteTarget, onContext = onContext, onNotice = onNotice, onFork = onFork, rewindMenu = rewindMenu,
        onDelete = onDelete, onEditPending = onEditPending, imageLimits = imageLimits, eligibilityOf = eligibilityOf, onEditTarget = onEditTarget,
        viewingHistory = viewingHistory, timeline = timeline, turns = turns, textUpdates = textUpdates, canonicalIds = canonicalIds)
    val context = LocalContext.current
    val resources = LocalResources.current
    viewer.value?.let { request ->
        val canSpill = canSend && canUploadPhotos
        ChatImageViewer(request.images, request.index, onDismiss = { viewer.value = null },
            onAdmitEdited = if (readOnly) null else ({ attachment ->
                admitViewerEditedPhoto(context, composer, attachment, imageLimits, canSpill = canSpill,
                    resources = resources, onNotice = onNotice)
            }),
            photoLimitReached = !composerCanAddPhoto(composer.attachments, imageLimits, canSpill = canSpill),
            imageLimits = imageLimits)
    }
    ChatScreenshotBannerHost(
        key = key,
        session = session,
        machine = machine,
        renderStyle = renderStyle,
        repository = repository,
        chatListState = chatListState,
        lines = lines,
        timeline = timeline,
        textUpdates = textUpdates,
        canonicalIds = canonicalIds,
        blocked = covered ||
            pushedDetail != null ||
            search.visible ||
            viewer.value != null ||
            messageMenu.forwardPick.exportOpen ||
            fullText.value != null,
    )
}

@Composable
internal fun ChatRouteAttachmentDialog(
    promptState: MutableState<TaskRouteAttachmentPrompt?>,
    taskHost: AssistantTaskHost?,
    res: android.content.res.Resources,
) {
    val prompt = promptState.value ?: return
    persona.core.designsystem.JDialog(
        onDismiss = { promptState.value = null },
        title = res.getString(R.string.chat_tasks_route_attachment_title, prompt.title),
        text = res.getString(R.string.chat_tasks_route_attachment_body),
        confirm = res.getString(R.string.chat_tasks_route_attachment_persona) to prompt.sendToPersona,
        dismiss = res.getString(R.string.chat_tasks_route_attachment_task) to {
            promptState.value = null
            openTaskChatOrDetail(taskHost, prompt.todoId)
        },
    )
}
