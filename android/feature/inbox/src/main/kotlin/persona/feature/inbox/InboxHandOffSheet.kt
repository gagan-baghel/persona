package persona.feature.inbox

import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource

import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import kotlinx.coroutines.flow.first
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.designsystem.*
import persona.core.designsystem.icons.PhIcons
import persona.core.navigation.AppTab
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.Navigator
import persona.core.navigation.RouteSource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.inbox.*

/** Keep the instruction and filing choice in this sheet while the shared picker is open. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun InboxHandOffSheet(
    repository: InboxRepository,
    record: InboxRecord,
    navigator: Navigator?,
    onDismiss: () -> Unit,
    context: String? = null,
    onHandedOff: (HandOffTarget?) -> Unit = {},
) {
    val shared = (repository as? PinnedInboxRepository)?.base ?: repository
    val fixed = if (shared is InboxHandOffBarOwner) {
        val bars by shared.handOffBars.collectAsStateWithLifecycle()
        val available = bars ?: return
        val initial = remember { available }
        if (initial !== bars) {
            LaunchedEffect(Unit) { onDismiss() }
            return
        }
        initial.repository
    } else repository
    val focus = LocalFocusManager.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()
    val itemId = record.item.id
    var instruction by rememberSaveable(itemId) { mutableStateOf("") }
    var targetKey by rememberSaveable(itemId) { mutableStateOf<String?>(null) }
    var doneChoice by rememberSaveable(itemId) { mutableStateOf<Boolean?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var uncertain by rememberSaveable(itemId) { mutableStateOf<String?>(null) }
    val attempt = remember(itemId) { HandOffAttempt() }
    val res = LocalResources.current
    val presets = handoffPresets(res)
    val memoryKey = InboxHandOffMemory.key(record)
    var picking by rememberSaveable(itemId) { mutableStateOf(false) }
    var target by remember(itemId) { mutableStateOf<HandOffTarget?>(null) }
    var checking by remember(itemId) { mutableStateOf(true) }
    var lastTime by remember(itemId) { mutableStateOf(false) }
    var lastGone by remember(itemId) { mutableStateOf(false) }
    LaunchedEffect(fixed, itemId) {
        try {
            val stored = targetKey ?: memoryKey?.let { InboxHandOffMemory.recall(fixed.handOffMemory.first(), it) }
            val resolved = fixed.restoreHandOff(record, stored, res)
            if (checking) {
                target = resolved
                lastTime = targetKey == null && stored != null
            }
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { if (checking) lastGone = true }
        finally { checking = false }
    }
    val markDone = handOffMarkDone(target, doneChoice)
    val palette = PersonaTheme.palette
    val canSend = !busy && !checking && !lastGone
    fun send() {
        if (!canSend) return
        busy = true
        error = null
        scope.launch {
            try {
                val text = if (uncertain != null) "" else handoffPrompt(res, handOffItem(record, context ?: fixed.personaContext(itemId)?.text), instruction)
                val operation = uncertain ?: attempt.operationId(text, target)
                val session = try { fixed.deliverHandOff(record, target, text, operation, uncertain != null) }
                catch (_: HandOffUnknown) {
                    targetKey = target?.stored
                    uncertain = operation
                    return@launch
                }
                uncertain = null
                attempt.done()
                memoryKey?.let { key ->
                    try {
                        fixed.saveHandOffMemory(InboxHandOffMemory.remember(fixed.handOffMemory.first(), key, target?.stored ?: InboxHandOffMemory.MAIN))
                    } catch (e: CancellationException) { throw e }
                    catch (_: Exception) { feedback?.notice(res.getString(R.string.inbox_handoff_memory_failed)) }
                }
                if (markDone && !record.item.isDone) {
                    try { fixed.setDone(itemId, true) }
                    catch (e: CancellationException) { throw e }
                    catch (_: Exception) { feedback?.notice(res.getString(R.string.inbox_handoff_done_failed)) }
                }
                onDismiss()
                onHandedOff(target)
                val agent = target?.takeIf { it.kind == HandOffKind.Agent }
                if (agent == null) {
                    if (session != null) navigator?.navigate(ChatRoute(session.machineId, session.sessionId, ConversationKind.Assistant,
                        source = RouteSource.InboxItem(itemId)))
                    else navigator?.selectTab(AppTab.Persona)
                } else navigator?.navigate(ChatRoute(agent.machineId, agent.sessionId, ConversationKind.Agent,
                    source = RouteSource.InboxItem(itemId)))
            } catch (e: CancellationException) { throw e }
            catch (e: HandOffUnavailable) { uncertain = null; error = res.getString(e.reason.label) }
            catch (e: Exception) { error = res.getString(R.string.inbox_handoff_failed, failureReason(e).resolve(res)) }
            finally { busy = false }
        }
    }
    JSheet(onDismiss = onDismiss, title = stringResource(R.string.inbox_hand_to_ai), dismissible = !busy, scrollable = true) {
        Column(Modifier.fillMaxWidth().imePadding()) {
            JSectionHeader(stringResource(R.string.inbox_handoff_what))
            JTextField(instruction, { instruction = it }, placeholder = presets[0], minLines = 2, maxLines = 5, enabled = !busy)
            Spacer(Modifier.height(Tokens.Space.s))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                presets.forEach { preset ->
                    JChip(preset, selected = instruction.trim() == preset, onClick = { if (!busy) instruction = preset })
                }
            }
            JSectionHeader(stringResource(R.string.inbox_handoff_who))
            val name = when {
                checking -> stringResource(R.string.inbox_handoff_checking)
                lastGone -> stringResource(R.string.inbox_handoff_choose)
                else -> target?.title?.ifBlank { stringResource(R.string.inbox_handoff_untitled) }
                    ?: stringResource(R.string.inbox_handoff_main_chat)
            }
            JGroupItem(GroupPosition.Single) {
                JRow(name, Modifier.testTag("sheet-handoff-target"),
                    subtitle = target?.machine?.takeIf { target?.kind == HandOffKind.Agent },
                    leadingIcon = if (target?.kind == HandOffKind.Agent) PhIcons.Robot else PhIcons.Sparkle,
                    enabled = !busy, onClick = { focus.clearFocus(); picking = true }, chevron = true,
                    trailing = if (lastTime) ({ JTag(stringResource(R.string.inbox_handoff_last_time), Tone.Neutral) }) else null)
            }
            if (lastGone) {
                Spacer(Modifier.height(Tokens.Space.s))
                Text(stringResource(R.string.inbox_handoff_last_gone), style = PersonaTheme.type.caption, color = palette.status(Status.NeedsYou).text)
            }
            if (!record.item.isDone) {
                Spacer(Modifier.height(Tokens.Space.l))
                JGroupItem(GroupPosition.Single) { JSwitchRow(stringResource(R.string.inbox_handoff_mark_done), markDone, { if (!busy) doneChoice = it }) }
            }
            if (uncertain != null) JNotice(stringResource(R.string.inbox_handoff_unknown), status = Status.NeedsYou)
            error?.let {
                Spacer(Modifier.height(Tokens.Space.m))
                JNotice(it, status = Status.NeedsYou)
            }
            Spacer(Modifier.height(Tokens.Space.section))
            JButton(stringResource(if (uncertain != null) R.string.inbox_handoff_check else R.string.inbox_send), ::send, Modifier.fillMaxWidth(), icon = PhIcons.PaperPlaneTilt, enabled = canSend, loading = busy, loadingText = stringResource(R.string.inbox_handoff_sending))
        }
    }
    if (picking) InboxHandOffPicker(fixed, record, target, unavailable = checking || lastGone, onSelect = {
        if (it?.stored != target?.stored) uncertain = null
        target = it
        targetKey = it?.stored ?: InboxHandOffMemory.MAIN
        checking = false
        lastGone = false
        lastTime = false
        error = null
        picking = false
    }, dismiss = { picking = false }, newAgent = navigator?.let { nav ->
        {
            picking = false
            nav.navigate(newAgentForInbox(record, instruction, context))
        }
    })
}
