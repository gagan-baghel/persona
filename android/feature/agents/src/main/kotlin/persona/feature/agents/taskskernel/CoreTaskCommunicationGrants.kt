package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.GroupKeys
import persona.core.contracts.Machine
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.designsystem.AgentCommunicationGrantCard
import persona.core.designsystem.AgentCommunicationRevokeDialog
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.Tokens
import persona.core.domain.answer.AgentCommunicationGrants
import persona.core.designsystem.R as DesignR

@Stable
internal class CoreTaskCommunicationGrantsState(
    private val todoId: String,
    private val source: StandingAuthorizationsSource?,
    private val scope: CoroutineScope,
) {
    var grants by mutableStateOf<List<StandingAuthorization>>(emptyList())
        private set
    var confirming by mutableStateOf<StandingAuthorization?>(null)
        private set
    var revokingId by mutableStateOf<String?>(null)
        private set
    var revokeError by mutableStateOf<String?>(null)
        private set

    private var loadSeq = 0

    suspend fun load() {
        val currentSource = source ?: run {
            grants = emptyList()
            return
        }
        val seq = ++loadSeq
        try {
            val list = currentSource.list()
            if (seq != loadSeq) return
            grants = AgentCommunicationGrants.forTask(list.authorizations, todoId, includeExpired = true)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Older hubs (404/405/501) or devices without full access (403) degrade silently with no empty placeholder.
            if (seq == loadSeq && grants.isEmpty()) grants = emptyList()
        }
    }

    fun requestRevoke(grant: StandingAuthorization) {
        if (revokingId != null) return
        revokeError = null
        confirming = grant
    }

    fun dismissRevoke() {
        if (revokingId != null) return
        confirming = null
        revokeError = null
    }

    fun confirmRevoke(failureMessage: String, onRevoked: () -> Unit) {
        val currentSource = source ?: return
        val target = confirming ?: return
        if (revokingId != null) return
        revokingId = target.id
        revokeError = null
        scope.launch {
            try {
                currentSource.revoke(target.id)
                grants = grants.filterNot { it.id == target.id }
                confirming = null
                revokeError = null
                onRevoked()
                load()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                revokeError = failureMessage
            } finally {
                revokingId = null
            }
        }
    }
}

@Composable
internal fun rememberCoreTaskCommunicationGrants(
    todoId: String,
    source: StandingAuthorizationsSource?,
    refreshNonce: Int,
): CoreTaskCommunicationGrantsState {
    val scope = rememberCoroutineScope()
    val pinned = remember(source) { source?.pinned() }
    val state = remember(todoId, pinned) { CoreTaskCommunicationGrantsState(todoId, pinned, scope) }
    LaunchedEffect(state, refreshNonce) {
        state.load()
    }
    return state
}

internal fun LazyListScope.coreTaskCommunicationGrantsSection(
    state: CoreTaskCommunicationGrantsState,
    machines: List<Machine>,
) {
    val grants = state.grants
    if (grants.isEmpty()) return
    item(key = "core-detail-agent-comm-header") {
        JSectionHeader(
            title = stringResource(DesignR.string.designsystem_agent_comm_section_title),
            count = grants.size,
            modifier = Modifier.testTag("core-detail-agent-comm-header"),
        )
    }
    grants.forEachIndexed { index, grant ->
        item(key = "core-detail-agent-comm-${grant.id}") {
            if (index > 0) Spacer(Modifier.height(Tokens.Space.s))
            AgentCommunicationGrantCard(
                grant = grant,
                machineDisplayName = taskGrantMachineName(grant, machines),
                busy = state.revokingId != null,
                revoking = state.revokingId == grant.id,
                onRevokeClick = { state.requestRevoke(grant) },
            )
        }
    }
}

@Composable
internal fun CoreTaskCommunicationGrantsDialog(
    state: CoreTaskCommunicationGrantsState,
    machines: List<Machine>,
) {
    val target = state.confirming ?: return
    val feedback = LocalAppFeedback.current
    val failureText = stringResource(DesignR.string.designsystem_agent_comm_revoke_failed)
    val revokedToast = stringResource(DesignR.string.designsystem_agent_comm_revoked_toast)
    AgentCommunicationRevokeDialog(
        grant = target,
        machineDisplayName = taskGrantMachineName(target, machines),
        busy = state.revokingId == target.id,
        errorText = state.revokeError,
        onDismiss = { state.dismissRevoke() },
        onConfirm = {
            state.confirmRevoke(failureText) {
                feedback?.notice(revokedToast, FeedbackStyle.Success)
            }
        },
    )
}

private fun taskGrantMachineName(grant: StandingAuthorization, machines: List<Machine>): String? {
    val machineId = grant.messages?.delegation?.machineId?.trim()?.takeIf(String::isNotEmpty) ?: return null
    machines.firstOrNull { it.id == machineId }?.let { return it.displayName }
    val raw = GroupKeys.raw(machineId)
    return machines.firstOrNull { GroupKeys.raw(it.id) == raw }?.displayName ?: raw
}
