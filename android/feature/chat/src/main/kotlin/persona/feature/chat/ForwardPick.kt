package persona.feature.chat

import android.content.res.Resources
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.selection.toggleable
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.Item
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.designsystem.JCard
import persona.core.designsystem.JCheckMark
import persona.core.designsystem.JChip
import persona.core.designsystem.JIcon
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.stableAlpha
import persona.core.moduleapi.SecondaryAction

/**
 * Multi-message selection state for a chat (#3901, #9470; iOS `MessagePick`):
 * tracks explicitly picked messages ([selected]), remembered [includeQuestions], turn question mapping
 * ([questions]), the Forward destination sheet ([sheet]), and the Export image preview ([exportOpen]).
 */
@Stable
internal class ForwardPick {
    var selected by mutableStateOf<Map<String, MessageTarget>?>(null)
        private set
    var sheet by mutableStateOf<List<MessageTarget>?>(null)
        private set
    var exportOpen by mutableStateOf(false)
        private set
    var includeQuestions by mutableStateOf(true)
        private set
    var questions by mutableStateOf<Map<String, List<String>>>(emptyMap())
        private set
    var refused by mutableStateOf(false)
        private set

    /** Questions automatically brought along with picked replies (not explicitly picked themselves). */
    val brought: Set<String>
        get() {
            val current = selected ?: return emptySet()
            return if (includeQuestions) PickQuestions.brought(current.keys, questions) else emptySet()
        }

    /** True when at least one picked reply has a preceding user question that is not explicitly picked. */
    val offersQuestions: Boolean
        get() {
            val current = selected ?: return false
            return PickQuestions.offered(current.keys, questions)
        }

    /** All item IDs going to Forward, Copy, and Export image (picked + brought questions when enabled). */
    val goingIds: Set<String>
        get() {
            val current = selected ?: return emptySet()
            return PickQuestions.effectiveIds(current.keys, questions, includeQuestions)
        }

    fun open(target: MessageTarget) { sheet = listOf(target) }
    fun dismiss() { sheet = null }

    fun updateQuestions(map: Map<String, List<String>>) {
        if (questions != map) questions = map
    }

    /** Starts selecting from the long-press menu with [target] already checked. */
    fun start(target: MessageTarget, preferences: ChatExportPreferences? = null) {
        if (!canPickTarget(target)) return
        includeQuestions = preferences?.includeQuestions() ?: includeQuestions
        refused = false
        selected = mapOf(target.id to target)
        dismiss()
        dismissExport()
    }

    /** Starts selecting from the Forward destination sheet's "Select messages…" row. */
    fun start(preferences: ChatExportPreferences? = null) {
        val first = sheet?.singleOrNull() ?: return
        start(first, preferences)
    }

    fun toggle(target: MessageTarget) {
        val current = selected ?: return
        if (!canPickTarget(target)) return
        refused = false
        if (target.id in current) {
            selected = current - target.id
            return
        }
        val nextIds = current.keys + target.id
        val effectiveCount = PickQuestions.effectiveIds(nextIds, questions, includeQuestions).size
        if (effectiveCount <= ForwardMessage.MOST) {
            selected = current + (target.id to target)
        } else {
            refused = true
        }
    }

    /** Toggles Include questions and persists the preference; returns false when turning it on exceeds the limit. */
    fun setIncludeQuestions(enabled: Boolean, preferences: ChatExportPreferences? = null): Boolean {
        val current = selected
        if (enabled && current != null) {
            val effectiveCount = PickQuestions.effectiveIds(current.keys, questions, includeQuestions = true).size
            if (effectiveCount > ForwardMessage.MOST) {
                refused = true
                return false
            }
        }
        refused = false
        includeQuestions = enabled
        preferences?.setIncludeQuestions(enabled)
        return true
    }

    /**
     * Computes the maximum contiguous tail of pickable [candidates] whose effective selection
     * (including brought questions when [includeQuestions] is enabled) stays within [ForwardMessage.MOST].
     */
    internal fun maxSelectableForAll(candidates: List<MessageTarget>): Pair<List<MessageTarget>, Boolean> {
        val pickable = candidates.filter(::canPickTarget).distinctBy { it.id }
        if (pickable.isEmpty()) return emptyList<MessageTarget>() to false
        val allIds = pickable.map { it.id }.toSet()
        if (PickQuestions.effectiveIds(allIds, questions, includeQuestions).size <= ForwardMessage.MOST) {
            return pickable to false
        }
        val chosenIds = LinkedHashSet<String>()
        for (target in pickable.asReversed()) {
            val candidateIds = chosenIds + target.id
            val effectiveCount = PickQuestions.effectiveIds(candidateIds, questions, includeQuestions).size
            if (effectiveCount <= ForwardMessage.MOST) {
                chosenIds += target.id
            } else {
                break
            }
        }
        val ordered = pickable.filter { it.id in chosenIds }
        return ordered to true
    }

    /** True when the current explicit selection already covers every target [selectAll] can pick. */
    fun isAllSelected(candidates: List<MessageTarget>): Boolean {
        val current = selected ?: return false
        val (targetList, _) = maxSelectableForAll(candidates)
        return targetList.isNotEmpty() && targetList.all { it.id in current }
    }

    /** Selects all pickable messages in [candidates] while keeping effective count within [ForwardMessage.MOST]. */
    fun selectAll(candidates: List<MessageTarget>) {
        if (selected == null) return
        val (ordered, capped) = maxSelectableForAll(candidates)
        if (ordered.isEmpty()) {
            if (capped) refused = true
            return
        }
        selected = ordered.associateBy { it.id }
        refused = capped
    }

    /** Clears all selected items while staying in selection mode. */
    fun clearSelection() {
        if (selected == null) return
        selected = emptyMap()
        refused = false
    }

    /** Resolves ordered, deduplicated targets (with brought questions when enabled) for Forward, Copy, and Export. */
    fun resolvedTargets(
        timeline: List<Item>,
        textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
        canonicalIds: Map<String, String> = emptyMap(),
        resources: Resources? = null,
        includeOverride: Boolean = includeQuestions,
    ): List<MessageTarget> {
        val current = selected ?: return emptyList()
        return PickQuestions.orderedTargets(
            picked = current,
            questions = questions,
            includeQuestions = includeOverride,
            timeline = timeline,
            textUpdates = textUpdates,
            canonicalIds = canonicalIds,
            resources = resources,
        )
    }

    fun choose(
        timeline: List<Item>,
        textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
        canonicalIds: Map<String, String> = emptyMap(),
        resources: Resources? = null,
    ) {
        val inOrder = resolvedTargets(timeline, textUpdates, canonicalIds, resources)
        if (inOrder.isNotEmpty()) sheet = inOrder
    }

    fun openExport() {
        if (!selected.isNullOrEmpty()) exportOpen = true
    }

    fun dismissExport() {
        exportOpen = false
    }

    fun end() {
        dismiss()
        dismissExport()
        selected = null
        refused = false
    }
}

/** While selecting, the row owns the tap and TalkBack action, including over links and buttons inside the message. */
@Composable
internal fun PickableMessageColumn(
    target: MessageTarget?,
    modifier: Modifier,
    verticalArrangement: Arrangement.Vertical = Arrangement.Top,
    content: @Composable ColumnScope.() -> Unit,
) {
    val pick = LocalChatRowActions.current?.menu?.forwardPick
    val selected = pick?.selected
    if (pick == null || selected == null || !canPickTarget(target)) {
        Column(modifier, verticalArrangement = verticalArrangement, content = content)
        return
    }
    val resolvedTarget = requireNotNull(target)
    val resources = LocalResources.current
    val checked = resolvedTarget.id in selected
    val broughtOnly = !checked && resolvedTarget.id in pick.brought
    val broughtStateLabel = stringResource(R.string.chat_export_goes_with_answer)
    val label = remember(resolvedTarget.id, resolvedTarget.raw, resolvedTarget.text, resolvedTarget.hasImages, resources) {
        pickAccessibilityLabel(resolvedTarget, resources)
    }
    Box(Modifier.fillMaxWidth()) {
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .clearAndSetSemantics {},
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JCheckMark(
                state = if (checked || broughtOnly) ToggleableState.On else ToggleableState.Off,
                modifier = Modifier.stableAlpha(if (broughtOnly) 0.45f else 1f),
            )
            Column(Modifier.weight(1f).then(modifier), verticalArrangement = verticalArrangement, content = content)
        }
        Box(
            Modifier
                .matchParentSize()
                .testTag("forward-pick-" + resolvedTarget.id)
                .toggleable(checked, role = Role.Checkbox, onValueChange = { pick.toggle(resolvedTarget) })
                .semantics {
                    contentDescription = label
                    if (broughtOnly) stateDescription = broughtStateLabel
                },
        )
    }
}

/**
 * Multi-select bottom bar (#9470; iOS `PickBar`):
 * Cancel · count · Select all / Clear, conditional Include questions switch when replies bring
 * unselected questions, and the Forward · Copy · Export image action strip.
 */
@Composable
internal fun ForwardPickFooter(
    pick: ForwardPick,
    timeline: List<Item>,
    modifier: Modifier = Modifier,
    textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
    canonicalIds: Map<String, String> = emptyMap(),
    canForward: Boolean = true,
    onCopy: ((List<MessageTarget>) -> Unit)? = null,
    onExportImage: (() -> Unit)? = null,
    preferences: ChatExportPreferences? = null,
) {
    val selected = pick.selected ?: return
    val count = selected.size
    val context = LocalContext.current
    val resources = LocalResources.current
    val resolvedPrefs = remember(context, preferences) {
        preferences ?: SharedPreferencesChatExportPreferences(context)
    }
    val allPickable = remember(timeline, textUpdates, canonicalIds, resources) {
        PickQuestions.pickableTargets(timeline, textUpdates, canonicalIds, resources)
    }
    val allSelected = pick.isAllSelected(allPickable)

    BackHandler(enabled = pick.sheet == null && !pick.exportOpen, onBack = pick::end)

    Column(
        modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (pick.refused) {
            Text(
                text = stringResource(R.string.chat_export_select_limit, ForwardMessage.MOST),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.testTag("pick-limit-notice"),
            )
        }
        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JTextButton(
                text = stringResource(R.string.chat_dialog_cancel),
                onClick = pick::end,
                modifier = Modifier.testTag("pick-cancel"),
            )
            Text(
                text = stringResource(R.string.chat_forward_selected, count),
                modifier = Modifier.weight(1f).testTag("pick-count"),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink,
                textAlign = TextAlign.Center,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            JTextButton(
                text = stringResource(if (allSelected) R.string.chat_export_deselect_all else R.string.chat_export_select_all),
                onClick = { if (allSelected) pick.clearSelection() else pick.selectAll(allPickable) },
                enabled = allPickable.isNotEmpty(),
                modifier = Modifier.testTag("pick-select-all"),
            )
        }
        if (pick.offersQuestions) {
            val stateLabel = stringResource(if (pick.includeQuestions) R.string.chat_export_on else R.string.chat_export_off)
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.Center,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JChip(
                    text = stringResource(R.string.chat_export_include_questions),
                    selected = pick.includeQuestions,
                    accent = pick.includeQuestions,
                    icon = if (pick.includeQuestions) PersonaIcons.successFilled else null,
                    onClick = { pick.setIncludeQuestions(!pick.includeQuestions, resolvedPrefs) },
                    modifier = Modifier
                        .testTag("pick-include-questions")
                        .semantics { stateDescription = stateLabel },
                )
            }
        }
        JCard(padding = Tokens.Space.xs) {
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                PickActionTile(
                    label = stringResource(R.string.chat_export_forward),
                    icon = PersonaIcons.forwardMessage,
                    enabled = count > 0 && canForward,
                    onClick = { pick.choose(timeline, textUpdates, canonicalIds, resources) },
                    modifier = Modifier.weight(1f).testTag("forward-picked"),
                )
                PickActionTile(
                    label = stringResource(R.string.chat_export_copy),
                    icon = PersonaIcons.copy,
                    enabled = count > 0 && onCopy != null,
                    onClick = {
                        val targets = pick.resolvedTargets(timeline, textUpdates, canonicalIds, resources)
                        if (targets.isNotEmpty()) onCopy?.invoke(targets)
                    },
                    modifier = Modifier.weight(1f).testTag("pick-copy"),
                )
                if (messageFooterPlacement().choice(SecondaryAction.ExportImage) != UIPlacementVisibility.Hidden) {
                    PickActionTile(
                        label = stringResource(R.string.chat_export_image),
                        icon = PersonaIcons.photo,
                        enabled = count > 0 && onExportImage != null,
                        onClick = { onExportImage?.invoke() },
                        modifier = Modifier.weight(1f).testTag("pick-export-image"),
                    )
                }
            }
        }
    }
}

@Composable
private fun PickActionTile(
    label: String,
    icon: PhIcon,
    enabled: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val tint = if (enabled) palette.accent else palette.ink3
    Column(
        modifier = modifier
            .heightIn(min = Tokens.MinTouch.android)
            .clip(RoundedCornerShape(Tokens.Radius.control))
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .stableAlpha(if (enabled) 1f else 0.45f)
            .padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.xs),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs, Alignment.CenterVertically),
    ) {
        JIcon(icon, null, size = Tokens.Size.iconXS, tint = tint)
        Text(
            text = label,
            style = PersonaTheme.type.micro,
            color = tint,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            textAlign = TextAlign.Center,
        )
    }
}
