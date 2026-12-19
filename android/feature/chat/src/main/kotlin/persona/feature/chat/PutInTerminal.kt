package persona.feature.chat

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import persona.core.contracts.Machine
import persona.core.contracts.api.HomeShellFailureKind
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.TerminalPanes
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.RichTextTokens
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.PendingPaste
import persona.core.navigation.PendingTerminalPaste
import persona.core.designsystem.R as DesignR

/**
 * Chat-scoped Put in terminal controller provided only by active chats (`ChatScreen`, non-history-read-only).
 * External markdown surfaces (Inbox, previews, waiting cards, share pictures) leave this null so they never
 * offer Put in terminal.
 */
internal val LocalCodeTerminal = staticCompositionLocalOf<CodeTerminalController?> { null }

/** Shared per-process listing cache so multiple shell code blocks in a chat share one panes read per computer. */
internal val SharedPutInTerminalReadsCache = PutInTerminalReadsCache()

@Stable
internal class CodeTerminalController(
    val assistant: Boolean,
    val chatMachineId: String,
    val sessionCwd: String?,
    val machines: List<Machine>,
    val panes: TerminalPanes,
    val onOpenHomeTerminal: (machineId: String?, terminalId: String?) -> Unit,
    val settingEnabled: Boolean,
    val readsCache: PutInTerminalReadsCache = SharedPutInTerminalReadsCache,
    val readRecency: () -> PutInTerminalRecency,
    val appScope: CoroutineScope,
    val feedback: AppFeedback?,
    val copyToClipboard: (String) -> Unit,
    val resources: Resources,
    val clockMs: () -> Long = { System.currentTimeMillis() },
) {
    /**
     * Eligible computers for this chat:
     * - Agent chat: strictly the Agent's own computer (never another computer).
     * - Assistant chat: all machines available to this chat.
     */
    val eligibleMachines: List<Machine> =
        if (assistant) machines else machines.filter { it.id == chatMachineId }

    val onlineEligibleIds: List<String> =
        eligibleMachines.filter { it.online && panes.supportsHomeSpace(it.id) && panes.canWrite(it.id) }.map { it.id }

    fun computerName(machineId: String): String =
        machines.firstOrNull { it.id == machineId }?.displayName?.takeIf(String::isNotBlank) ?: machineId

    fun isOffered(): Boolean {
        val hasHub = eligibleMachines.any { panes.supportsHomeSpace(it.id) }
        val hasWrite = eligibleMachines.any { panes.canWrite(it.id) }
        val capableCount = onlineEligibleIds.count { mid ->
            homeCapableHost(readsCache.listingOf(mid)) != null
        }
        return offersPutInTerminal(
            PutInTerminalOfferFacts(
                hubSupported = hasHub,
                fullDevice = hasWrite,
                settingEnabled = settingEnabled,
                capableCount = capableCount,
            ),
        )
    }

    fun handToTerminal(
        machineId: String,
        terminalId: String,
        fresh: Boolean,
        prepared: PreparedTerminalText.Ready,
    ) {
        val computer = computerName(machineId)
        val paste = PendingPaste(
            machineId = machineId,
            terminalId = terminalId,
            text = prepared.text,
            lines = prepared.lines,
            computerName = computer,
            fresh = fresh,
            expiresAtMs = clockMs() + PendingPaste.PASTE_WAIT_MS,
        )
        PendingTerminalPaste.set(paste) { expired ->
            copyToClipboard(expired.text)
            feedback?.notice(
                resources.getString(R.string.chat_put_in_terminal_timeout, expired.computerName),
                FeedbackStyle.Info,
            )
        }
        onOpenHomeTerminal(machineId, terminalId)
    }
}

/** Inline notice shown directly below the code block header bar when Put in terminal cannot complete directly. */
internal sealed interface PutInTerminalNotice {
    data object Empty : PutInTerminalNotice
    data object TooLong : PutInTerminalNotice
    data object Choose : PutInTerminalNotice
    data class Offline(val computer: String) : PutInTerminalNotice
    data class Unable(val computer: String) : PutInTerminalNotice
    data class UnableOutdated(val computer: String) : PutInTerminalNotice
    data class Lines(val computer: String) : PutInTerminalNotice
    data class Failed(val computer: String, val error: String, val retry: () -> Unit) : PutInTerminalNotice
}

@Composable
internal fun rememberCodeTerminalController(
    assistant: Boolean,
    chatMachineId: String,
    sessionCwd: String?,
    machines: List<Machine>,
    panes: TerminalPanes?,
    onOpenHomeTerminal: ((String?, String?) -> Unit)?,
    historyReadOnly: Boolean,
    readsCache: PutInTerminalReadsCache = SharedPutInTerminalReadsCache,
): CodeTerminalController? {
    if (historyReadOnly || panes == null || onOpenHomeTerminal == null) return null
    val styleStore = LocalAppStyleStore.current
    val settingEnabled by (styleStore?.putInTerminalEnabled ?: remember { MutableStateFlow(true) })
        .collectAsStateWithLifecycle()
    val context = LocalContext.current.applicationContext
    val resources = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()

    val controller = remember(
        assistant,
        chatMachineId,
        sessionCwd,
        machines,
        panes,
        onOpenHomeTerminal,
        settingEnabled,
        readsCache,
        feedback,
        resources,
        context,
    ) {
        CodeTerminalController(
            assistant = assistant,
            chatMachineId = chatMachineId,
            sessionCwd = sessionCwd,
            machines = machines,
            panes = panes,
            onOpenHomeTerminal = onOpenHomeTerminal,
            settingEnabled = settingEnabled,
            readsCache = readsCache,
            readRecency = { readDeviceHomeRecency(context) },
            appScope = scope,
            feedback = feedback,
            copyToClipboard = { text -> copyPlainText(context, text) },
            resources = resources,
        )
    }

    val homeAvailable by panes.homeSpaceAvailable.collectAsStateWithLifecycle(initialValue = false)
    val onlineKey = remember(controller.onlineEligibleIds) { controller.onlineEligibleIds.joinToString("\n") }
    LaunchedEffect(settingEnabled, homeAvailable, onlineKey) {
        if (!settingEnabled || onlineKey.isEmpty()) return@LaunchedEffect
        val ids = onlineKey.split('\n').filter(String::isNotEmpty)
        readsCache.readListings(ids, PutInTerminalReadsCache.LISTING_CACHE_MS) { mid ->
            panes.panes(mid)
        }
    }
    return controller
}

private fun readDeviceHomeRecency(context: Context): PutInTerminalRecency {
    val prefs = context.getSharedPreferences("persona-terminal", Context.MODE_PRIVATE)
    return PutInTerminalRecency.decode(prefs.getString("home_recency", null))
}

private fun copyPlainText(context: Context, text: String) {
    val clipboard = context.getSystemService(ClipboardManager::class.java) ?: return
    clipboard.setPrimaryClip(ClipData.newPlainText("command", text))
}

/**
 * State holder for one shell code block's "Put in terminal" button and inline notice below [CodeBar].
 */
@Stable
internal class CodeBlockTerminalState(
    val visible: Boolean,
    val busy: Boolean,
    val notice: PutInTerminalNotice?,
    val copyableText: String,
    val onPut: () -> Unit,
    val onDismissNotice: () -> Unit,
    val onOpenTerminalPicker: () -> Unit,
)

@Composable
internal fun rememberCodeBlockTerminalState(
    code: String,
    language: String,
    enabledForBlock: Boolean,
): CodeBlockTerminalState? {
    val controller = LocalCodeTerminal.current ?: return null
    if (!enabledForBlock || !isShellFenceLanguage(language)) return null
    // Subscribe to listing cache updates so the button appears once capabilities arrive.
    val cacheVersion by controller.readsCache.version.collectAsStateWithLifecycle()

    var busy by remember(code, language) { mutableStateOf(false) }
    var notice by remember(code, language) { mutableStateOf<PutInTerminalNotice?>(null) }
    var copyable by remember(code, language) { mutableStateOf(code.trimEnd('\n', '\r')) }
    var alive by remember { mutableStateOf(true) }
    DisposableEffect(Unit) {
        alive = true
        onDispose { alive = false }
    }

    val offered = remember(controller, cacheVersion) { controller.isOffered() }
    // Keep mounted while an action is in flight or an inline notice is visible.
    if (!offered && !busy && notice == null) return null

    val scope = rememberCoroutineScope()

    fun openNewTab(machineId: String, cwd: String?, prepared: PreparedTerminalText.Ready) {
        notice = null
        busy = true
        val computer = controller.computerName(machineId)
        controller.appScope.launch {
            try {
                val created = controller.panes.openHomeShell(machineId, reuse = false, cwd = cwd)
                val terminalId = TerminalAddress.key(machineId, created.terminal.ifEmpty { created.pane }).sessionId
                if (!alive) {
                    val readyMsg = controller.resources.getString(R.string.chat_put_in_terminal_ready, computer)
                    val openAction = FeedbackAction(controller.resources.getString(R.string.chat_put_in_terminal_open)) {
                        controller.handToTerminal(machineId, terminalId, fresh = true, prepared = prepared)
                    }
                    if (controller.feedback?.notice(readyMsg, openAction, FeedbackStyle.Info) != true) {
                        controller.feedback?.notice(readyMsg, FeedbackStyle.Info)
                    }
                    return@launch
                }
                controller.handToTerminal(machineId, terminalId, fresh = true, prepared = prepared)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (!alive) return@launch
                notice = when (HomeShellFailureKind.from(e)) {
                    HomeShellFailureKind.NodeOutdated -> PutInTerminalNotice.UnableOutdated(computer)
                    HomeShellFailureKind.Forbidden -> PutInTerminalNotice.Failed(
                        computer = computer,
                        error = controller.resources.getString(R.string.chat_put_in_terminal_forbidden),
                        retry = { openNewTab(machineId, cwd, prepared) },
                    )
                    HomeShellFailureKind.Other -> PutInTerminalNotice.Failed(
                        computer = computer,
                        error = e.message.orEmpty().ifBlank { e.javaClass.simpleName },
                        retry = { openNewTab(machineId, cwd, prepared) },
                    )
                }
            } finally {
                if (alive) busy = false
            }
        }
    }

    fun onPress() {
        if (busy) return
        notice = null
        val prepared = prepareTerminalText(code, language)
        copyable = when (prepared) {
            is PreparedTerminalText.Ready -> prepared.text
            is PreparedTerminalText.Refused -> code.trimEnd('\n', '\r')
        }
        if (prepared is PreparedTerminalText.Refused) {
            notice = when (prepared.reason) {
                PrepareRefusal.Empty -> PutInTerminalNotice.Empty
                PrepareRefusal.TooLong -> PutInTerminalNotice.TooLong
            }
            return
        }
        val ready = prepared as PreparedTerminalText.Ready
        val ids = controller.onlineEligibleIds
        busy = true
        scope.launch {
            try {
                if (ids.isNotEmpty()) {
                    withTimeoutOrNull(PutInTerminalReadsCache.PRESS_WAIT_MS) {
                        controller.readsCache.readListings(ids, PutInTerminalReadsCache.PRESS_FRESH_MS) { mid ->
                            controller.panes.panes(mid)
                        }
                    }
                }
            } finally {
                if (alive) busy = false
            }
            if (!alive) return@launch

            val computers = controller.eligibleMachines.map { m ->
                PutTargetComputer(
                    id = m.id,
                    online = m.online,
                    supportsHomeSpace = controller.panes.supportsHomeSpace(m.id) && controller.panes.canWrite(m.id),
                )
            }
            val listings = computers.associate { it.id to controller.readsCache.listingOf(it.id) }
            val target = selectPutTarget(
                PutTargetInput(
                    assistant = controller.assistant,
                    chatMachineId = controller.chatMachineId,
                    sessionCwd = controller.sessionCwd,
                    computers = computers,
                    listings = listings,
                    recency = controller.readRecency(),
                    lines = ready.lines,
                ),
            )
            when (target) {
                is PutTarget.ExistingShell ->
                    controller.handToTerminal(target.machineId, target.terminalId, fresh = false, prepared = ready)
                is PutTarget.NewTab ->
                    openNewTab(target.machineId, target.cwd, ready)
                PutTarget.Choose ->
                    notice = PutInTerminalNotice.Choose
                is PutTarget.Copy -> {
                    val computer = controller.computerName(target.machineId)
                    notice = when (target.reason) {
                        CopyInsteadReason.Offline -> PutInTerminalNotice.Offline(computer)
                        CopyInsteadReason.Unable -> PutInTerminalNotice.Unable(computer)
                        CopyInsteadReason.UnableOutdated -> PutInTerminalNotice.UnableOutdated(computer)
                        CopyInsteadReason.Lines -> PutInTerminalNotice.Lines(computer)
                    }
                }
            }
        }
    }

    return CodeBlockTerminalState(
        visible = offered || busy || notice != null,
        busy = busy,
        notice = notice,
        copyableText = copyable,
        onPut = ::onPress,
        onDismissNotice = { notice = null },
        onOpenTerminalPicker = {
            notice = null
            controller.onOpenHomeTerminal(null, null)
        },
    )
}

@Composable
internal fun PutInTerminalActionButton(
    busy: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val label = stringResource(R.string.chat_put_in_terminal)
    val hint = stringResource(R.string.chat_put_in_terminal_title)
    JButton(
        text = label,
        onClick = onClick,
        modifier = modifier
            .testTag("code-block-put-in-terminal")
            .semantics { contentDescription = "$label. $hint" },
        kind = JButtonKind.Quiet,
        size = JButtonSize.Small,
        icon = PersonaIcons.terminal,
        loading = busy,
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PutInTerminalInlineNotice(
    notice: PutInTerminalNotice,
    copyableText: String,
    onCopy: (String) -> Unit,
    onOpenTerminal: () -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val message = when (notice) {
        PutInTerminalNotice.Empty -> stringResource(R.string.chat_put_in_terminal_empty)
        PutInTerminalNotice.TooLong -> stringResource(R.string.chat_put_in_terminal_too_long)
        PutInTerminalNotice.Choose -> stringResource(R.string.chat_put_in_terminal_choose)
        is PutInTerminalNotice.Offline -> stringResource(R.string.chat_put_in_terminal_offline, notice.computer)
        is PutInTerminalNotice.Unable -> stringResource(R.string.chat_put_in_terminal_unable, notice.computer)
        is PutInTerminalNotice.UnableOutdated -> stringResource(R.string.chat_put_in_terminal_unable_outdated, notice.computer)
        is PutInTerminalNotice.Lines -> stringResource(R.string.chat_put_in_terminal_lines, notice.computer)
        is PutInTerminalNotice.Failed -> stringResource(R.string.chat_put_in_terminal_failed, notice.computer, notice.error)
    }
    val isFailure = notice is PutInTerminalNotice.Failed
    val liveMode = if (isFailure) LiveRegionMode.Assertive else LiveRegionMode.Polite
    Column(
        modifier = modifier
            .fillMaxWidth()
            .background(palette.codeHeader)
            .testTag("code-block-put-notice")
            .semantics { liveRegion = liveMode },
    ) {
        if (palette.codeBorder.alpha > 0f) {
            Box(Modifier.fillMaxWidth().height(RichTextTokens.codeHeaderDivider).background(palette.codeBorder))
        }
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JIcon(
                    icon = if (isFailure) PersonaIcons.error else PersonaIcons.info,
                    contentDescription = null,
                    size = Tokens.Size.iconXS,
                    tint = if (isFailure) palette.danger.text else palette.ink3,
                    decorative = true,
                )
                Text(
                    text = message,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    modifier = Modifier.weight(1f),
                )
                JIconButton(
                    icon = PersonaIcons.close,
                    contentDescription = stringResource(DesignR.string.designsystem_close),
                    onClick = onDismiss,
                    modifier = Modifier.testTag("code-block-put-notice-close"),
                )
            }
            if (notice !is PutInTerminalNotice.Empty) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (notice is PutInTerminalNotice.Failed) {
                        JButton(
                            text = stringResource(R.string.chat_put_in_terminal_retry),
                            onClick = {
                                onDismiss()
                                notice.retry()
                            },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.retry,
                            modifier = Modifier.testTag("code-block-put-notice-retry"),
                        )
                    }
                    if (notice is PutInTerminalNotice.Choose) {
                        JButton(
                            text = stringResource(R.string.chat_put_in_terminal_open_terminal),
                            onClick = onOpenTerminal,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.terminal,
                            modifier = Modifier.testTag("code-block-put-notice-open-terminal"),
                        )
                    } else {
                        JButton(
                            text = stringResource(R.string.chat_content_copy),
                            onClick = {
                                onDismiss()
                                onCopy(copyableText)
                            },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.copy,
                            modifier = Modifier.testTag("code-block-put-notice-copy"),
                        )
                    }
                }
            }
        }
    }
}
