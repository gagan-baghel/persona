package persona.spacepro.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Divider
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import persona.core.contracts.Interaction
import persona.core.contracts.ReviewKind
import persona.core.contracts.SESSION_REVIEW_FEATURE
import persona.core.contracts.Session
import persona.core.contracts.SessionReviewOption
import persona.core.contracts.SessionReviewRequest
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.tasks.SessionReviewCardModel
import persona.core.domain.tasks.SessionReviewPresentation
import persona.spacepro.R
import persona.spacepro.state.SpatialSessionReviewState
import persona.spacepro.state.SpatialUiState

/**
 * Formats the SpacePro review card kicker (`ix.summary` prioritized, with `plan`/`decision` kind prefix
 * or findings/blocking counts + reviewer label).
 */
@Composable
internal fun spatialSessionReviewKicker(model: SessionReviewCardModel): String {
    val parts = buildList {
        model.reviewCount?.let { count ->
            add(pluralStringResource(R.plurals.spacepro_review_findings, count, count))
        }
        model.blockingCount?.takeIf { it > 0 }?.let { blocking ->
            add(stringResource(R.string.spacepro_review_blocking, blocking))
        }
        model.reviewerLabel?.takeIf(String::isNotBlank)?.let(::add)
    }
    val base = model.summaryOverride
        ?: if (parts.isNotEmpty()) parts.joinToString(" · ")
        else model.headerFallback.ifBlank { stringResource(R.string.spacepro_review_kicker_default) }
    val kindPrefix = when (model.reviewKind) {
        ReviewKind.Plan -> stringResource(R.string.spacepro_review_kind_plan)
        ReviewKind.Decision -> stringResource(R.string.spacepro_review_kind_decision)
        ReviewKind.Code, ReviewKind.Unknown -> null
    }
    return if (kindPrefix != null) "$kindPrefix · $base" else base
}

/**
 * Wide-screen two-column Spatial Compose card for `persona_session_review` interactions.
 *
 * Left column holds the summary/kicker, metadata tags, neutral `advisory_only` notice (zero green/positive
 * styling), and `spatialHitTarget()` action buttons; right column renders scrollable Markdown findings.
 * Keyed by `model.uid` so consecutive review cards never leak UI state.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SpatialSessionReviewCard(
    interaction: Interaction,
    model: SessionReviewCardModel,
    onResolve: (AnswerAction, AnswerDraft) -> Unit,
    modifier: Modifier = Modifier,
    busy: Boolean = false,
) {
    key(model.uid) {
        val palette = LocalSpatialPalette.current

        fun submit(label: String) {
            if (busy) return
            onResolve(
                AnswerAction.Submit,
                AnswerDraft(picks = mapOf(model.questionKey to setOf(label))),
            )
        }

        Row(
            modifier = modifier
                .fillMaxWidth()
                .readingSurface(fill = palette.readingInset)
                .padding(SpatialTokens.GapRelaxed)
                .testTag("spatial-session-review-card-${interaction.id}"),
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapRelaxed),
            verticalAlignment = Alignment.Top,
        ) {
            Column(
                modifier = Modifier.weight(0.42f),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
            ) {
                Text(
                    text = spatialSessionReviewKicker(model),
                    style = spatialMetaStyle(),
                    color = palette.secondaryInk,
                    modifier = Modifier.testTag("spatial-session-review-kicker"),
                )
                if (model.title.isNotBlank()) {
                    Text(
                        text = model.title,
                        style = spatialSubtitleStyle(),
                        color = palette.primaryInk,
                        modifier = Modifier.testTag("spatial-session-review-title"),
                    )
                }

                val hasMeta = model.reviewCount != null ||
                    (model.blockingCount ?: 0) > 0 ||
                    !model.reviewerLabel.isNullOrBlank()
                if (hasMeta) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                        modifier = Modifier.testTag("spatial-session-review-meta"),
                    ) {
                        model.reviewCount?.let { count ->
                            SpatialReviewPill(
                                text = pluralStringResource(R.plurals.spacepro_review_findings, count, count),
                                background = palette.controlFill,
                                ink = palette.secondaryInk,
                            )
                        }
                        model.blockingCount?.takeIf { it > 0 }?.let { blocking ->
                            SpatialReviewPill(
                                text = stringResource(R.string.spacepro_review_blocking, blocking),
                                background = palette.dangerContainer,
                                ink = palette.dangerAccent,
                            )
                        }
                        model.reviewerLabel?.let { reviewer ->
                            SpatialReviewPill(
                                text = reviewer,
                                background = palette.controlFill,
                                ink = palette.secondaryInk,
                            )
                        }
                    }
                }

                if (model.showAdvisoryNotice) {
                    Text(
                        text = stringResource(R.string.spacepro_review_advisory_only),
                        style = spatialMetaStyle(),
                        color = palette.tertiaryInk,
                        modifier = Modifier.testTag("spatial-session-review-advisory"),
                    )
                }

                Divider(modifier = Modifier.fillMaxWidth())

                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                ) {
                    Button(
                        onClick = { submit(model.sendOption.label) },
                        enabled = !busy,
                        size = ButtonDefaults.Regular,
                        modifier = Modifier
                            .fillMaxWidth()
                            .spatialHitTarget()
                            .testTag("spatial-session-review-send"),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = PicoTheme.colorScheme.fillPrimary,
                            contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                        ),
                    ) {
                        Text(text = model.sendOption.label, style = spatialBodyStyle(), maxLines = 1)
                    }
                    Button(
                        onClick = { submit(model.dismissOption.label) },
                        enabled = !busy,
                        size = ButtonDefaults.Regular,
                        modifier = Modifier
                            .fillMaxWidth()
                            .spatialHitTarget()
                            .testTag("spatial-session-review-dismiss"),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = palette.controlFill,
                            contentColor = palette.primaryInk,
                        ),
                    ) {
                        Text(text = model.dismissOption.label, style = spatialBodyStyle(), maxLines = 1)
                    }
                }
            }

            Column(
                modifier = Modifier.weight(0.58f),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
            ) {
                Text(
                    text = stringResource(R.string.spacepro_review_findings_heading),
                    style = spatialMetaStyle(),
                    color = palette.secondaryInk,
                )
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 160.dp, max = 340.dp)
                        .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
                        .background(palette.terminalSurface)
                        .padding(16.dp)
                        .verticalScroll(rememberScrollState())
                        .testTag("spatial-session-review-report"),
                ) {
                    if (model.reportMarkdown.isNotBlank()) {
                        SpatialMarkdownText(markdown = model.reportMarkdown)
                    } else {
                        Text(
                            text = stringResource(R.string.spacepro_review_empty_report),
                            style = spatialMetaStyle(),
                            color = palette.tertiaryInk,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun SpatialReviewPill(
    text: String,
    background: androidx.compose.ui.graphics.Color,
    ink: androidx.compose.ui.graphics.Color,
) {
    Box(
        modifier = Modifier
            .clip(RoundedCornerShape(SpatialTokens.PillRadius))
            .background(background)
            .padding(horizontal = 12.dp, vertical = 6.dp),
    ) {
        Text(text = text, style = spatialMetaStyle(), color = ink, maxLines = 1)
    }
}

/**
 * Top-bar action button for launching Independent Review on an Agent session when the hub advertises
 * `session_review`. Toggles the per-session review bar & heterogeneous reviewer picker.
 */
@Composable
internal fun SpatialSessionReviewHeaderAction(
    toolbar: AgentToolbar,
    state: SpatialUiState,
    session: Session?,
    onTogglePicker: () -> Unit,
    modifier: Modifier = Modifier,
) {
    if (session == null || !toolbar.canReview(state, session)) return
    val palette = LocalSpatialPalette.current
    val reviewState = state.sessionReviews[session.key]
    val active = reviewState?.pickerOpen == true
    Button(
        onClick = onTogglePicker,
        size = ButtonDefaults.Regular,
        modifier = modifier
            .spatialCompactHitTarget()
            .testTag("spatial-review-header-button"),
        colors = ButtonDefaults.buttonColors(
            containerColor = if (active) palette.selectedSurface else palette.controlFill,
            contentColor = palette.primaryInk,
        ),
    ) {
        Text(
            text = stringResource(R.string.spacepro_review_action),
            style = spatialMetaStyle(),
            maxLines = 1,
        )
    }
}

/**
 * Collapsible top-of-pane panel displaying availability, `"Review this work"`, and the heterogeneous
 * `"Review with…"` reviewer picker for a single session.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SpatialSessionReviewPickerBar(
    state: SpatialUiState,
    session: Session?,
    onRefresh: () -> Unit,
    onStartReview: (SessionReviewRequest) -> Unit,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
) {
    if (session == null ||
        session.assistant ||
        persona.spacepro.state.SpatialSwarmBoardModel.isReadOnlySwarmStub(session) ||
        SESSION_REVIEW_FEATURE !in state.hubFeatures
    ) return
    val reviewState = state.sessionReviews[session.key] ?: return
    if (!reviewState.pickerOpen) return
    val palette = LocalSpatialPalette.current
    val sessionPending = remember(session.key, state.pendingInteractions) {
        state.pendingInteractions.filter { it.sessionKey == session.key }
    }
    val detail = spatialReviewDisabledReason(session, reviewState, sessionPending)
    val enabled = detail == null
    val status = reviewState.status
    val showPicker = enabled && SessionReviewPresentation.showReviewerPicker(status)

    Column(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 20.dp)
            .readingSurface(fill = palette.readingInset)
            .padding(SpatialTokens.GapMin)
            .testTag("spatial-review-picker-bar"),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = stringResource(R.string.spacepro_review_picker_title),
                style = spatialSubtitleStyle(),
                color = palette.primaryInk,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy)) {
                Button(
                    onClick = onRefresh,
                    enabled = !reviewState.loading,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialCompactHitTarget(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = palette.controlFill,
                        contentColor = palette.primaryInk,
                    ),
                ) {
                    Text(text = stringResource(R.string.spacepro_review_refresh), style = spatialMetaStyle(), maxLines = 1)
                }
                Button(
                    onClick = onClose,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialCompactHitTarget(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = palette.controlFill,
                        contentColor = palette.primaryInk,
                    ),
                ) {
                    Text(text = stringResource(R.string.spacepro_close), style = spatialMetaStyle(), maxLines = 1)
                }
            }
        }

        if (detail != null) {
            Text(
                text = detail,
                style = spatialMetaStyle(),
                color = if (reviewState.error != null) palette.dangerAccent else palette.secondaryInk,
                modifier = Modifier.testTag("spatial-review-status-detail"),
            )
        }

        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Button(
                onClick = { onStartReview(SessionReviewRequest()) },
                enabled = enabled,
                size = ButtonDefaults.Regular,
                modifier = Modifier
                    .spatialHitTarget()
                    .testTag("spatial-review-start-default"),
                colors = ButtonDefaults.buttonColors(
                    containerColor = PicoTheme.colorScheme.fillPrimary,
                    contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                ),
            ) {
                Text(text = stringResource(R.string.spacepro_review_this_work), style = spatialBodyStyle(), maxLines = 1)
            }
            if (showPicker) {
                Text(
                    text = stringResource(R.string.spacepro_review_with),
                    style = spatialMetaStyle(),
                    color = palette.secondaryInk,
                )
            }
        }

        if (showPicker && status != null) {
            val defaultLauncher = status.defaultLauncher?.trim().orEmpty()
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
                modifier = Modifier.testTag("spatial-review-reviewers"),
            ) {
                status.reviewers.forEach { option ->
                    SpatialReviewerOptionButton(
                        option = option,
                        isDefault = defaultLauncher.isNotEmpty() && option.launcher.trim() == defaultLauncher,
                        onClick = { onStartReview(SessionReviewRequest(launcher = option.launcher)) },
                    )
                }
            }
        }
    }
}

@Composable
private fun SpatialReviewerOptionButton(
    option: SessionReviewOption,
    isDefault: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalSpatialPalette.current
    val defaultTag = stringResource(R.string.spacepro_review_default_tag)
    val baseLabel = option.label.ifBlank { option.launcher }
    val label = if (isDefault) "$baseLabel · $defaultTag" else baseLabel
    Button(
        onClick = onClick,
        size = ButtonDefaults.Regular,
        modifier = Modifier
            .spatialCompactHitTarget()
            .testTag("spatial-review-option-${option.launcher}"),
        colors = ButtonDefaults.buttonColors(
            containerColor = palette.controlFill,
            contentColor = palette.primaryInk,
        ),
    ) {
        Text(text = label, style = spatialMetaStyle(), maxLines = 1)
    }
}

@Composable
private fun spatialReviewDisabledReason(
    session: Session,
    reviewState: SpatialSessionReviewState,
    sessionPending: List<Interaction>,
): String? {
    val busy = SessionReviewPresentation.isSourceBusy(session, sessionPending, starting = reviewState.starting)
    return when {
        reviewState.starting -> stringResource(R.string.spacepro_review_starting)
        busy -> stringResource(R.string.spacepro_review_busy)
        reviewState.loading -> stringResource(R.string.spacepro_review_checking)
        reviewState.error != null -> stringResource(R.string.spacepro_review_failed, localizedNotice(reviewState.error))
        reviewState.status == null -> stringResource(R.string.spacepro_review_checking)
        reviewState.status.running -> stringResource(R.string.spacepro_review_running)
        !reviewState.status.hasChanges -> stringResource(R.string.spacepro_review_no_change)
        else -> null
    }
}
