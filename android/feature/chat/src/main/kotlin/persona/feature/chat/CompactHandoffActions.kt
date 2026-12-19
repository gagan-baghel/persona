package persona.feature.chat

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.GroupKeys
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.api.TodoHandoffRequest
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.JAction
import persona.core.designsystem.JLoading
import persona.core.designsystem.JMenu
import persona.core.designsystem.JSelectableText
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.operationFeedback
import persona.core.designsystem.resolve
import java.util.UUID

private enum class HandoffChoice { Role, Engine }
private data class HandoffTarget(val id: String, val label: String)

@Composable
internal fun CompactHandoffActions(todo: String, targetMachine: String?, host: CompactHandoffHost) {
    val api = host.management ?: return
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    val machine = targetMachine?.takeIf(String::isNotBlank) ?: GroupKeys.raw(host.session.machineId)
    var choice by remember { mutableStateOf<HandoffChoice?>(null) }
    var targets by remember { mutableStateOf(emptyList<HandoffTarget>()) }
    var target by remember { mutableStateOf<HandoffTarget?>(null) }
    var menu by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var draft by remember { mutableStateOf<TodoHandoffRequest?>(null) }
    var preview by remember { mutableStateOf<TodoContextHandoff?>(null) }
    var outcome by remember { mutableStateOf<TodoContextHandoff?>(null) }
    var failure by remember { mutableStateOf<String?>(null) }
    var confirmationUncertain by remember { mutableStateOf(false) }

    fun choose(kind: HandoffChoice) {
        if (busy || confirmationUncertain) return
        choice = kind
        target = null
        targets = emptyList()
        draft = null
        preview = null
        failure = null
        busy = true
        scope.launch {
            try {
                targets = when (kind) {
                    HandoffChoice.Role -> api.modelRoles().roles.entries.sortedBy { it.key }.map { (id, role) ->
                        val handle = res.getString(R.string.chat_source_label, id)
                        val name = role.tier.displayName?.takeIf { it.isNotBlank() && it != id }
                        HandoffTarget(id, listOfNotNull(handle, name).joinToString(" · "))
                    }
                    HandoffChoice.Engine -> api.launchers(host.machine(machine)).map { HandoffTarget(it.name, it.title) }
                }
                menu = targets.isNotEmpty()
            } catch (error: CancellationException) {
                throw error
            } catch (error: Exception) {
                failure = hubReason(error) ?: operationFeedback(error).text.resolve(res)
            } finally {
                busy = false
            }
        }
    }

    fun submit() {
        val request = draft ?: return
        if (busy) return
        val review = preview == null
        busy = true
        failure = null
        scope.launch {
            try {
                val result = host.tasks.requestHandoff(todo, host.manager, request.copy(preview = review))
                if (review) preview = result else outcome = result
            } catch (error: CancellationException) {
                throw error
            } catch (error: Exception) {
                failure = hubReason(error) ?: operationFeedback(error).text.resolve(res)
                val status = hubCodedFailure(error)?.status
                confirmationUncertain = !review && (status == null || status !in 400..499)
            } finally {
                busy = false
            }
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        val delivered = outcome
        if (delivered != null) {
            if (delivered.deliveryStatus == null) HandoffText(stringResource(R.string.chat_handoff_requested))
            HandoffDelivery(delivered)
            return@Column
        }
        val canChoose = !busy && !confirmationUncertain
        JTextButton(stringResource(R.string.chat_handoff_choose_role), { choose(HandoffChoice.Role) }, enabled = canChoose)
        JTextButton(stringResource(R.string.chat_handoff_choose_engine), { choose(HandoffChoice.Engine) }, enabled = canChoose)
        if (choice != null && !busy && targets.isEmpty() && failure == null) HandoffText(stringResource(R.string.chat_handoff_no_targets))
        if (targets.isNotEmpty()) Box {
            JTextButton(target?.label ?: stringResource(R.string.chat_handoff_choose_target), { menu = true }, enabled = canChoose)
            JMenu(menu, { menu = false }, targets.map { option ->
                JAction(option.label, checked = option == target) {
                    target = option
                    preview = null
                    failure = null
                    val id = UUID.randomUUID().toString()
                    draft = if (choice == HandoffChoice.Role) TodoHandoffRequest(id, tier = option.id, rerun = true)
                        else TodoHandoffRequest(id, machine = machine, launcher = option.id)
                    menu = false
                }
            }, multilineActions = true)
        }
        preview?.summary?.takeIf(String::isNotBlank)?.let {
            JSelectableText(it, PersonaTheme.type.body, PersonaTheme.palette.ink)
        }
        if (target != null) JTextButton(stringResource(when {
            preview == null -> R.string.chat_handoff_preview
            choice == HandoffChoice.Role -> R.string.chat_handoff_confirm_rerun
            else -> R.string.chat_handoff_confirm_engine
        }), ::submit, enabled = !busy)
        if (busy) JLoading()
        failure?.let { HandoffText(it) }
    }
}
