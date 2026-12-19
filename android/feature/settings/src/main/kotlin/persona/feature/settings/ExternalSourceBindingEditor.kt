package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalPolicyBaseline
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.domain.externalsources.ExternalSourcesDraft
import persona.core.domain.externalsources.SourceChoice

/** Pre-selected target handed to [BindingDialog] when launched from a direction or to-do detail screen. */
internal data class ExternalBindingTargetPreset(
    val targetKind: String,
    val targetId: String,
    val title: String,
)

private data class ReferencePreviewState(
    val baseline: ExternalEffectivePolicy,
    val lookup: ExternalBindingLookup,
    val savedEffective: ExternalEffectivePolicy?,
)

private data class BindingTargetChoice(
    val id: String,
    val title: String,
)

/**
 * Sheet for creating or editing an external source binding, complete with `ReferenceFields`,
 * destination picker, live effective-policy & duplicate preview, and `PolicyFields`
 * (aligned with `BindingDialog.tsx` and `ExternalSourceBindingEditor.tsx`).
 */
@Composable
internal fun BindingDialog(
    api: ExternalSourcesApi,
    binding: ExternalBinding? = null,
    target: ExternalBindingTargetPreset? = null,
    source: SourceChoice? = null,
    sources: List<SourceChoice> = emptyList(),
    onClose: () -> Unit,
    onSaved: ((ExternalBinding) -> Unit)? = null,
) {
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()

    var reference by remember(binding, source) {
        mutableStateOf(ExternalSourcesDraft.referenceDraft(binding?.externalRef ?: source?.ref))
    }
    var policy by remember(binding) { mutableStateOf(ExternalSourcesDraft.policyDraft(binding?.policy)) }
    var targetKind by remember(binding, target) {
        mutableStateOf(binding?.targetKind ?: target?.targetKind ?: "direction")
    }
    var targetId by remember(binding, target) {
        mutableStateOf(binding?.targetId ?: target?.targetId ?: "")
    }
    var pickingTarget by remember { mutableStateOf(false) }

    var targetsAttempt by remember { mutableIntStateOf(0) }
    var directionsLoading by remember { mutableStateOf(true) }
    var directionsError by remember { mutableStateOf<String?>(null) }
    var directions by remember { mutableStateOf<List<ExternalDirectionInfo>>(emptyList()) }
    var todosLoading by remember { mutableStateOf(true) }
    var todosError by remember { mutableStateOf<String?>(null) }
    var todos by remember { mutableStateOf<List<ExternalTodoInfo>>(emptyList()) }

    var previewAttempt by remember { mutableIntStateOf(0) }
    var previewLoading by remember { mutableStateOf(false) }
    var previewError by remember { mutableStateOf<String?>(null) }
    var preview by remember { mutableStateOf<ReferencePreviewState?>(null) }

    var busy by remember { mutableStateOf(false) }
    var writeError by remember { mutableStateOf<String?>(null) }

    val sourceChoices = remember(source, sources) {
        val map = LinkedHashMap<String, SourceChoice>()
        source?.let { map[ExternalSourcesDraft.refKey(it.ref)] = it }
        sources.forEach { choice ->
            val key = ExternalSourcesDraft.refKey(choice.ref)
            if (key !in map) map[key] = choice
        }
        map.values.toList()
    }

    LaunchedEffect(api, targetsAttempt) {
        directionsLoading = true
        directionsError = null
        todosLoading = true
        todosError = null
        coroutineScope {
            launch {
                try {
                    directions = api.directions()
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    directionsError = ExternalSourcesText.writeErrorText(res, e)
                } finally {
                    directionsLoading = false
                }
            }
            launch {
                try {
                    todos = api.todos()
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    todosError = ExternalSourcesText.writeErrorText(res, e)
                } finally {
                    todosLoading = false
                }
            }
        }
    }

    val validRef = ExternalSourcesDraft.referenceInput(reference)
    val refWire = validRef?.toWireJson()?.toString()
    val boundRefKey = binding?.let { ExternalSourcesDraft.refKey(it.externalRef) }
    val needsSavedInterval = binding?.policy?.mode == "digest" && binding.policy.digestIntervalMinutes == null

    LaunchedEffect(api, refWire, binding?.id, needsSavedInterval, previewAttempt) {
        if (validRef == null) {
            previewLoading = false
            previewError = null
            preview = null
            return@LaunchedEffect
        }
        previewLoading = true
        previewError = null
        preview = null
        try {
            preview = coroutineScope {
                val baseDeferred = async { api.effectivePolicy(validRef) }
                val lookupDeferred = async { api.lookupBindings(validRef) }
                val savedDeferred = if (needsSavedInterval && ExternalSourcesDraft.refKey(validRef) == boundRefKey) {
                    async { api.effectivePolicy(validRef, binding.id) }
                } else {
                    null
                }
                ReferencePreviewState(
                    baseline = baseDeferred.await(),
                    lookup = lookupDeferred.await(),
                    savedEffective = savedDeferred?.await(),
                )
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            previewError = ExternalSourcesText.writeErrorText(res, e)
        } finally {
            previewLoading = false
        }
    }

    val untitled = stringResource(R.string.settings_ext_src_untitled)
    val targetChoices = remember(targetKind, directions, todos, targetId, binding, target, untitled) {
        val rows = if (targetKind == "todo") {
            todos.map { BindingTargetChoice(it.id, it.title.ifBlank { untitled }) }.toMutableList()
        } else {
            directions
                .filter { !it.ended || it.id == targetId }
                .map { BindingTargetChoice(it.id, it.displayTitle.ifBlank { untitled }) }
                .toMutableList()
        }
        val initialKind = binding?.targetKind ?: target?.targetKind
        val initialId = binding?.targetId ?: target?.targetId
        if (initialKind == targetKind && !initialId.isNullOrBlank() && initialId == targetId && rows.none { it.id == targetId }) {
            rows.add(0, BindingTargetChoice(targetId, target?.title?.takeIf { it.isNotBlank() } ?: untitled))
        }
        rows
    }

    val checkedRef = preview?.baseline?.externalRef
    val basePolicy = preview?.baseline?.asBaseline()
    val savedEffective = preview?.savedEffective
    val inheritedBaseline = if (basePolicy != null && policy.mode == "digest" && savedEffective != null) {
        ExternalPolicyBaseline(
            policy = basePolicy.policy.copy(digestIntervalMinutes = savedEffective.policy.digestIntervalMinutes),
            provenance = basePolicy.provenance.copy(digestIntervalMinutes = savedEffective.provenance.digestIntervalMinutes),
        )
    } else {
        basePolicy
    }

    val exactMatches = if (checkedRef != null) {
        val checkedKey = ExternalSourcesDraft.refKey(checkedRef)
        preview?.lookup?.matches.orEmpty().filter { match ->
            match.targetKind == targetKind && match.targetId == targetId &&
                ExternalSourcesDraft.refKey(match.externalRef) == checkedKey
        }
    } else {
        emptyList()
    }
    val duplicate = exactMatches.any { it.source == "explicit" && it.bindingId != binding?.id }
    val projected = exactMatches.any { it.source == "repository_link" }
    val parsedPolicy = ExternalSourcesDraft.policyInput(policy)
    val canSave = !busy && parsedPolicy != null && targetId.isNotBlank() && checkedRef != null && !duplicate

    val close: () -> Unit = { if (!busy) onClose() }
    val save: () -> Unit = {
        val refToSave = checkedRef
        val policyToSave = parsedPolicy
        if (canSave) {
            busy = true
            writeError = null
            scope.launch {
                try {
                    val saved = api.saveBinding(
                        ExternalBindingInput(
                            externalRef = refToSave!!,
                            targetKind = targetKind,
                            targetId = targetId,
                            policy = policyToSave!!,
                        ),
                        id = binding?.id,
                    )
                    feedback?.notice(res.getString(R.string.settings_ext_src_binding_saved), FeedbackStyle.Success)
                    onSaved?.invoke(saved)
                    onClose()
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    writeError = ExternalSourcesText.writeErrorText(res, e)
                } finally {
                    busy = false
                }
            }
        }
    }

    JSheet(
        onDismiss = close,
        title = stringResource(if (binding != null) R.string.settings_ext_src_edit_binding else R.string.settings_ext_src_add_binding),
        dismissible = !busy,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .padding(bottom = Tokens.Space.m)
                .testTag("binding-editor-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            ReferenceFields(
                value = reference,
                onChange = { reference = it; writeError = null },
                sources = sourceChoices,
                disabled = busy,
            )
            BindingDestinationSection(
                targetKind = targetKind,
                targetId = targetId,
                targetChoices = targetChoices,
                loading = if (targetKind == "direction") directionsLoading else todosLoading,
                error = if (targetKind == "direction") directionsError else todosError,
                disabled = busy,
                onSelectKind = { nextKind ->
                    if (nextKind != targetKind) {
                        targetKind = nextKind
                        targetId = ""
                    }
                },
                onPickTarget = { pickingTarget = true },
                onRetry = { targetsAttempt++ },
            )
            PolicyFields(
                value = policy,
                onChange = { policy = it; writeError = null },
                baseline = inheritedBaseline,
                overrideSource = "binding",
                disabled = busy,
            )
            if (previewLoading) JLoading()
            previewError?.let { err ->
                JNotice(
                    text = err,
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_ext_src_retry),
                    onAction = { previewAttempt++ },
                )
            }
            if (projected) {
                Text(
                    text = stringResource(R.string.settings_ext_src_projected_hint),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    modifier = Modifier.testTag("binding-editor-projected"),
                )
            }
            val alertText = writeError
                ?: if (duplicate) stringResource(R.string.settings_ext_src_duplicate)
                else if (parsedPolicy == null) stringResource(R.string.settings_ext_src_invalid_policy)
                else null
            alertText?.let { err ->
                JInlineStatus(text = err, tone = InlineTone.Failed, modifier = Modifier.testTag("binding-editor-error"))
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JTextButton(
                    text = stringResource(R.string.settings_ext_src_cancel),
                    onClick = close,
                    enabled = !busy,
                )
                JButton(
                    text = stringResource(R.string.settings_ext_src_save),
                    onClick = save,
                    modifier = Modifier.testTag("binding-editor-save"),
                    size = JButtonSize.Medium,
                    enabled = canSave,
                    loading = busy,
                )
            }
        }
    }

    if (pickingTarget) {
        JActionSheet(
            actions = targetChoices.map { choice ->
                JAction(
                    label = choice.title,
                    checked = choice.id == targetId,
                    onClick = { targetId = choice.id },
                )
            },
            onDismiss = { pickingTarget = false },
            title = stringResource(if (targetKind == "direction") R.string.settings_ext_src_direction else R.string.settings_ext_src_todo),
        )
    }
}

@Composable
private fun BindingDestinationSection(
    targetKind: String,
    targetId: String,
    targetChoices: List<BindingTargetChoice>,
    loading: Boolean,
    error: String?,
    disabled: Boolean,
    onSelectKind: (String) -> Unit,
    onPickTarget: () -> Unit,
    onRetry: () -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSectionHeader(stringResource(R.string.settings_ext_src_destination))
        Text(
            text = stringResource(R.string.settings_ext_src_target_kind),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            JChip(
                text = stringResource(R.string.settings_ext_src_direction),
                selected = targetKind == "direction",
                onClick = if (disabled) null else ({ onSelectKind("direction") }),
            )
            JChip(
                text = stringResource(R.string.settings_ext_src_todo),
                selected = targetKind == "todo",
                onClick = if (disabled) null else ({ onSelectKind("todo") }),
            )
        }
        val selectedLabel = targetChoices.firstOrNull { it.id == targetId }?.title
            ?: stringResource(R.string.settings_ext_src_pick_target)
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(if (targetKind == "direction") R.string.settings_ext_src_direction else R.string.settings_ext_src_todo),
                value = selectedLabel,
                enabled = !disabled && targetChoices.isNotEmpty(),
                modifier = Modifier.testTag("binding-editor-target-picker"),
                onClick = onPickTarget,
            )
        }
        if (error != null) {
            JNotice(
                text = error,
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_ext_src_retry),
                onAction = onRetry,
            )
        } else if (loading) {
            JLoading()
        }
    }
}
