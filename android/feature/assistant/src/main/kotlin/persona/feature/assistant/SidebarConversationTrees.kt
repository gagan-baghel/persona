package persona.feature.assistant

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.contracts.Direction
import persona.core.contracts.DirectionTaskState
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.designsystem.JSpinner
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaFace
import persona.core.designsystem.PersonaState
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SpinnerTokens
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens

@Composable
internal fun sidebarConversationTreeEnabled(): Boolean =
    LocalAppStyleStore.current?.sidebarConversationTreeEnabled?.collectAsStateWithLifecycle()?.value == true

internal data class MainSidebarActivity(
    val running: Boolean,
    val needsYou: Int,
    val stuck: Int,
    val review: Int,
    val userCheck: Int,
) {
    val pending: Int get() = needsYou + stuck + review + userCheck

    @Composable
    fun pendingLabel(): String = listOfNotNull(
        needsYou.takeIf { it > 0 }?.let { stringResource(R.string.assistant_leader_needs_you, it) },
        stuck.takeIf { it > 0 }?.let { stringResource(R.string.assistant_sidebar_tree_stuck_count, it) },
        review.takeIf { it > 0 }?.let { stringResource(R.string.assistant_sidebar_tree_review_count, it) },
        userCheck.takeIf { it > 0 }?.let { stringResource(R.string.assistant_sidebar_tree_verify_count, it) },
    ).joinToString(" · ")
}

/** Count each confirmed task once. A scalar from an older feed has no identities to join against the tree. */
internal fun mainSidebarActivity(
    main: Session?,
    mainKey: SessionKey?,
    secretary: Direction?,
    conversationHomes: List<Direction>,
    requests: List<Interaction>,
): MainSidebarActivity {
    val counts = secretary?.counts
    val needsYou = counts?.needsYou ?: 0
    val related = requests.filter { request ->
        mainKey != null && (request.sessionKey == mainKey || request.homeKey == mainKey ||
            (request.machineId == mainKey.machineId && request.foldedSide == mainKey.sessionId))
    }
    val direct = if (related.isEmpty() || (needsYou > 0 && secretary?.tasks.isNullOrEmpty())) {
        maxOf(needsYou, main?.pendingInteractions ?: 0)
    } else {
        val placedAgents = buildSet {
            val countedTasks = secretary?.tasks.orEmpty().filter {
                it.state == DirectionTaskState.NeedsYou || it.state == DirectionTaskState.Stuck || it.state == DirectionTaskState.Review
            }
            val sidebarAgents = countedTasks.flatMap { it.agents } + conversationHomes.flatMap { home ->
                home.tasks.flatMap { it.agents } + home.sessions
            }
            sidebarAgents.flatMap { it.flatten() }.forEach { add(it.key) }
        }
        val represented = requests.asSequence().filter { it.sessionKey in placedAgents }
            .map(Interaction::sidebarRequestIdentity).toHashSet()
        needsYou + related.asSequence()
            .filter { it.countsForSidebar() && it.sidebarRequestIdentity() !in represented }
            .distinctBy(Interaction::sidebarRequestIdentity)
            .count()
    }
    val review = counts?.review ?: 0
    val verify = (counts?.userCheck ?: 0).coerceIn(0, review)
    return MainSidebarActivity(
        running = secretary?.running == true || main?.conversationStatus() == Status.Working,
        needsYou = direct,
        stuck = counts?.stuck ?: 0,
        review = review - verify,
        userCheck = verify,
    )
}

private fun Interaction.sidebarRequestIdentity() =
    manager to (mirrorOf?.takeIf(String::isNotBlank) ?: id)

private fun Interaction.countsForSidebar(): Boolean =
    !delegating && !answerLocked && (kind == "question" || kind == "elicitation" || delegate != null ||
        (kind == "permission" && (ownerProposal == true || secret == true || !fields.isNullOrEmpty())))

@Composable
internal fun MainSidebarAvatar(running: Boolean) {
    val working = Status.Working.localizedLabel
    Box(
        Modifier.size(Tokens.Size.wellXS).clearAndSetSemantics {
            if (running) contentDescription = working
        },
        contentAlignment = Alignment.Center,
    ) {
        PersonaFace(PersonaState.Idle, size = Tokens.Size.iconXS)
        if (running) {
            JSpinner(
                Modifier.size(Tokens.Size.wellXS).testTag("sidebar-main-progress"),
                color = PersonaTheme.palette.status(Status.Working).dot,
                stroke = SpinnerTokens.compactStroke,
            )
        }
    }
}
