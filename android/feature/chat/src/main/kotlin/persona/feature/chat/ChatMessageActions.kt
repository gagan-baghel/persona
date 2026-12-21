package persona.feature.chat

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.res.Resources
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.ImageLimits
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalHubImageLimits
import persona.core.designsystem.LocalPersonaName
import persona.core.domain.lines.ChatTurn

/**
 * Intent-only message actions and the forward sheet. Keeping these out of the already-large ChatPage composable lets
 * ART compile the page, while the draft and its complete-text lookup stay scoped to this interaction.
 */
@Composable
internal fun ChatMessageActions(
    key: SessionKey,
    session: Session?,
    machine: Machine?,
    renderStyle: ChatRenderStyle,
    repository: ChatRepository,
    readOnly: Boolean,
    composer: ChatComposerState,
    messageMenu: MessageMenuState,
    quoteTarget: (MessageTarget) -> Unit,
    onContext: (String) -> Unit,
    onNotice: (String) -> Unit,
    onFork: ((String) -> Unit)?,
    rewindMenu: RewindMenu?,
    onDelete: (MessageTarget) -> Unit,
    onEditPending: ((MessageTarget) -> Unit)? = null,
    imageLimits: ImageLimits = LocalHubImageLimits.current.forAgent(session?.agent),
    eligibilityOf: ((MessageTarget) -> persona.core.domain.rewind.RewindEligibility?)? = null,
    onEditTarget: ((MessageTarget) -> Unit)? = null,
    viewingHistory: Boolean = false,
    timeline: List<Item> = emptyList(),
    turns: List<ChatTurn> = emptyList(),
    textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
    canonicalIds: Map<String, String> = emptyMap(),
) {
    val resources = LocalResources.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val forwarding = LocalChatForwarding.current
    val photoReader = LocalChatRowActions.current?.photos
    val feedback = LocalAppFeedback.current
    val starredStore = LocalStarredMessagesStore.current
    val starredChat = LocalStarredChatContext.current
    val starredState = starredStore?.state?.collectAsState()?.value
    fun starFor(target: MessageTarget): Boolean? {
        if (target.pending != null || starredState?.canWrite != true) return null
        val item = target.starItem ?: return null
        val source = starredChat?.source(item) ?: return null
        return when {
            starredState.isPending(source) -> null
            starredState.referenceId(source) != null -> true
            item.fullSize != null || target.text.isNotBlank() -> false
            else -> null
        }
    }
    val onStar: ((MessageTarget, Boolean) -> Unit)? = if (starredStore != null && starredChat != null) {
        { target, currentlyStarred ->
            val item = target.starItem
            val source = starredChat.source(item)
            if (item != null && source != null) {
                scope.launch {
                    if (currentlyStarred) {
                        val result = starredStore.remove(source)
                        result.onSuccess { removed ->
                            val msg = resources.getString(R.string.chat_starred_removed)
                            if (removed != null) {
                                val undo = FeedbackAction(resources.getString(R.string.chat_starred_undo)) {
                                    scope.launch {
                                        starredStore.add(removed).onFailure {
                                            onNotice(resources.getString(R.string.chat_starred_failed))
                                        }
                                    }
                                }
                                if (feedback?.notice(msg, undo) != true) onNotice(msg)
                            } else if (feedback?.notice(msg, FeedbackStyle.Success) != true) {
                                onNotice(msg)
                            }
                        }.onFailure {
                            onNotice(resources.getString(R.string.chat_starred_failed))
                        }
                    } else {
                        val draft = starredChat.draft(item, target) ?: return@launch
                        val loadText: (suspend () -> String)? = if (item.fullSize != null) {
                            {
                                val raw = repository.fullText(key, source.itemId)
                                if (target.user) messageModel(raw, item.from, user = true).plain else raw
                            }
                        } else null
                        starredStore.add(draft, loadText = loadText).onSuccess {
                            val msg = resources.getString(R.string.chat_starred_saved)
                            if (feedback?.notice(msg, FeedbackStyle.Success) != true) onNotice(msg)
                        }.onFailure {
                            onNotice(resources.getString(R.string.chat_starred_failed))
                        }
                    }
                }
            }
        }
    } else null
    val pick = messageMenu.forwardPick
    val focus = LocalFocusManager.current
    val personaName = LocalPersonaName.current
    val exportPrefs = remember(context) { SharedPreferencesChatExportPreferences(context) }
    LaunchedEffect(pick, turns, timeline) {
        pick.updateQuestions(PickQuestions.map(turns, timeline))
    }
    val menuWrites = messageMenuWrites(readOnly, session)
    val currentComposer by rememberUpdatedState(composer)
    val currentFork by rememberUpdatedState(onFork)
    val currentEditTarget by rememberUpdatedState(onEditTarget)
    val currentEligibility by rememberUpdatedState(eligibilityOf)
    val hasFork = onFork != null
    LaunchedEffect(messageMenu, menuWrites, hasFork, viewingHistory, onEditTarget != null, eligibilityOf != null) {
        messageMenu.edit = if (menuWrites && !viewingHistory) ({ text -> currentComposer.edit(text) }) else null
        messageMenu.editTarget = if (menuWrites && !viewingHistory && onEditTarget != null) {
            { target -> currentEditTarget?.invoke(target) }
        } else null
        messageMenu.editEligibility = if (eligibilityOf != null) ({ target -> currentEligibility?.invoke(target) }) else null
        messageMenu.fork = if (hasFork && !viewingHistory) ({ itemId -> currentFork?.invoke(itemId) }) else null
    }
    MessageMenuSheet(messageMenu, menuWrites,
        onQuote = quoteTarget, onEdit = composer::edit,
        onContext = onContext, onForward = forwarding?.let { pick::open },
        onNotice = onNotice, onFork = onFork, rewind = rewindMenu, onDelete = onDelete, onEditPending = onEditPending,
        share = shareCardSource(session, personaName),
        starFor = ::starFor, onStar = onStar,
        onEditTarget = onEditTarget, eligibilityOf = eligibilityOf, viewingHistory = viewingHistory,
        onSelectMessages = { target ->
            focus.clearFocus()
            pick.updateQuestions(PickQuestions.map(turns, timeline))
            pick.start(target, exportPrefs)
        })
    if (pick.exportOpen) {
        val header = remember(session, renderStyle, forwarding, personaName, resources) {
            exportHeaderMeta(
                session = session,
                style = renderStyle,
                forwarding = forwarding,
                personaName = personaName,
                fallbackTitle = resources.getString(R.string.chat_screen_untitled),
            )
        }
        ChatExportPage(
            title = header.title,
            agent = header.agent,
            offersQuestions = pick.offersQuestions,
            includeQuestions = pick.includeQuestions,
            onToggleIncludeQuestions = { enabled -> pick.setIncludeQuestions(enabled, exportPrefs) },
            loadMessages = { include ->
                val resolved = pick.resolvedTargets(
                    timeline = timeline,
                    textUpdates = textUpdates,
                    canonicalIds = canonicalIds,
                    resources = resources,
                    includeOverride = include,
                )
                resolveExportMessages(
                    targets = resolved,
                    key = key,
                    session = session,
                    machine = machine,
                    style = renderStyle,
                    repository = repository,
                    resources = resources,
                    personaName = personaName,
                )
            },
            photos = photoReader,
            preferences = exportPrefs,
            onDismiss = pick::dismissExport,
        )
    }
    val targets = pick.sheet ?: return
    if (forwarding == null) return
    val drafts = remember(targets, key, session, machine, renderStyle, forwarding, imageLimits) {
        targets.map { forwardDraftOf(it, key, session, machine, renderStyle, forwarding, maxPhotos = imageLimits.perMessage) }
    }
    ForwardSheet(drafts, forwarding,
        complete = {
            val limit = ForwardMessage.limit(drafts.size)
            // Read all clipped text before staging any photos: a failed read leaves the picker ready to retry.
            val refs = drafts.map { draft ->
                val raw = draft.cut?.let { repository.fullText(key, it) } ?: draft.raw
                ForwardMessage.ref(raw, draft.source, resources, limit = limit)
            }
            val completed = mutableListOf<ForwardPlacement>()
            try {
                var remainingPhotos = imageLimits.perMessage
                for ((index, draft) in drafts.withIndex()) {
                    val paths = draft.photos.take(remainingPhotos)
                    val restored = when {
                        paths.isEmpty() -> RestoredPhotos()
                        photoReader == null -> RestoredPhotos(lost = paths.size)
                        else -> forwardedPhotos(context, paths, photoReader::payload, limits = imageLimits)
                    }
                    remainingPhotos -= restored.attachments.size
                    completed += ForwardPlacement(refs[index], restored.copy(lost = restored.lost + draft.photos.size - paths.size))
                }
                completed
            } catch (failure: Throwable) {
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) {
                    completed.forEach { discardForwardedPhotos(context, it.photos) }
                }
                throw failure
            }
        },
        onSelectMessages = if (pick.selected != null) null else ({
            focus.clearFocus()
            pick.updateQuestions(PickQuestions.map(turns, timeline))
            pick.start(exportPrefs)
        }),
        onDismiss = pick::dismiss,
        onPicked = { target, completed ->
            pick.end()
            deliverForward(target, completed, key, forwarding, resources,
                onDuplicate = { handoff -> scope.launch { discardForwardedPhotos(context, handoff) } })
        })
}

/** Loads full text for any hub-cut targets and converts them into [ExportMessage]s for Copy or Export image. */
internal suspend fun resolveExportMessages(
    targets: List<MessageTarget>,
    key: SessionKey,
    session: Session?,
    machine: Machine?,
    style: ChatRenderStyle,
    repository: ChatRepository,
    resources: Resources,
    personaName: String,
): List<ExportMessage> = targets.map { target ->
    val raw = target.cut?.let { repository.fullText(key, it) } ?: target.raw
    exportMessageOf(
        target = target,
        raw = raw,
        session = session,
        machine = machine,
        style = style,
        resources = resources,
        personaName = personaName,
    )
}

/** Copies formatted picked messages to the system clipboard; returns true on success. */
internal fun copyExportTextToClipboard(context: Context, text: String): Boolean {
    if (text.isBlank()) return false
    return try {
        val clipboard = context.getSystemService(ClipboardManager::class.java) ?: return false
        clipboard.setPrimaryClip(ClipData.newPlainText(context.getString(R.string.chat_export_copy), text))
        true
    } catch (_: Exception) {
        false
    }
}
