package persona.feature.assistant.proactive

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.Machine
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.modelName
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JModelSheet
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.models.ModelVariantGroups
import persona.feature.assistant.R

private val AllEffortIds = listOf("low", "medium", "high", "xhigh", "max")
private val CodexEffortIds = setOf("minimal", "low", "medium", "high", "xhigh")

internal enum class TaskExecutionSheet { Machine, Launcher, Model, Effort }

/**
 * Resolved launcher and model discovery state for [TaskExecutionFields].
 * Keys track which machine / launcher produced the loaded catalog so stale results never leak across switches.
 */
@Immutable
internal data class TaskExecutionCatalog(
    val machineKey: String = "",
    val launchers: AssistantLaunchers? = null,
    val launchersLoading: Boolean = false,
    val launchersError: String? = null,
    val modelKey: String = "",
    val models: LauncherModels? = null,
    val modelsLoading: Boolean = false,
    val modelsError: String? = null,
)

/**
 * Effective resolution for one task draft against its machine's launcher and model catalogs.
 * Pure computation so unit tests can verify inheritance, effort capability gating and summaries directly.
 */
@Immutable
internal data class TaskExecutionResolved(
    val defaultMachineId: String,
    val activeMachineId: String,
    val knownLaunchers: List<AgentLauncher>,
    val launchersLoaded: Boolean,
    val inheritedLauncher: String,
    val activeLauncher: String,
    val inheritsAssistant: Boolean,
    val inheritedModel: String,
    val inheritedEffort: String,
    val activeAgent: String,
    val matchedModel: AgentModel?,
    val effortChoices: List<String>,
    val defaultEffort: String,
) {
    val knownLauncher: AgentLauncher? get() = knownLaunchers.firstOrNull { it.name == activeLauncher }
    val showEffort: Boolean get() = effortChoices.isNotEmpty()
}

internal fun taskEffortRule(
    agent: String,
    launcher: AgentLauncher?,
    models: LauncherModels?,
): String {
    models?.effortRule?.takeIf(String::isNotBlank)?.let { return it }
    if (agent == "claude" || agent == "agy") return "any"
    if (agent == "codex" || agent == "traex" || !launcher?.permissionModes.isNullOrEmpty()) return "listed"
    return "none"
}

internal fun taskEffortChoices(
    models: LauncherModels?,
    modelId: String,
    followedModel: String,
    agent: String,
    launcher: AgentLauncher?,
): List<String> {
    val rule = taskEffortRule(agent, launcher, models)
    if (rule == "none") return emptyList()
    val list = models?.models.orEmpty()
    if (list.isEmpty()) return if (rule == "listed") emptyList() else AllEffortIds
    val targetId = modelId.trim().ifEmpty { followedModel.trim() }
    val matched = if (targetId.isNotEmpty()) {
        list.firstOrNull { it.id == targetId || targetId in it.aliases || it.resolved == targetId }
    } else {
        list.firstOrNull { it.isDefault }
    }
    if (matched != null && !matched.custom) {
        matched.effortOptions?.let { return it.map { option -> option.id } }
        val raw = matched.efforts
        return if (agent == "codex" || agent == "traex") raw.filter { it in CodexEffortIds } else raw
    }
    return if (rule == "listed") emptyList() else AllEffortIds
}

internal fun resolveTaskExecution(
    draft: TaskDraft,
    task: ScheduledTask?,
    assistantMachine: String?,
    catalog: TaskExecutionCatalog,
): TaskExecutionResolved {
    val defaultMachine = assistantMachine?.trim().orEmpty().ifEmpty { task?.execution?.machineId.orEmpty() }
    val activeMachine = draft.executionMachineId.trim().ifEmpty { defaultMachine }
    val launchers = catalog.launchers.takeIf { catalog.machineKey == activeMachine }
    val known = launchers?.launchers.orEmpty()
    val base = launchers?.default
    val inheritedLauncher = base?.provider?.removePrefix("launcher.")?.trim().orEmpty()
        .ifEmpty { task?.execution?.takeIf { it.machineId == activeMachine }?.launcher.orEmpty() }
    val explicitLauncher = draft.launcher.trim()
    val activeLauncher = explicitLauncher.ifEmpty { inheritedLauncher }
    val inheritsAssistant = explicitLauncher.isEmpty() || explicitLauncher == inheritedLauncher
    val inheritedModel = if (inheritsAssistant) base?.model.orEmpty() else ""
    val inheritedEffort = if (inheritsAssistant) base?.effort.orEmpty() else ""
    val modelKey = "$activeMachine|$activeLauncher"
    val models = catalog.models.takeIf { catalog.modelKey == modelKey }
    val knownLauncher = known.firstOrNull { it.name == activeLauncher }
    val activeAgent = knownLauncher?.agentType?.takeIf(String::isNotBlank)
        ?: models?.agent?.takeIf(String::isNotBlank)
        ?: task?.execution?.takeIf { it.launcher == activeLauncher }?.agent.orEmpty()
    val modelList = models?.models.orEmpty()
    val binding = ModelVariantGroups.launcherBindingState(
        models = modelList,
        model = draft.model,
        effort = draft.effort,
        followedModel = inheritedModel,
        followedEffort = inheritedEffort,
        allowed = if (activeAgent == "codex" || activeAgent == "traex") CodexEffortIds.toList() else AllEffortIds,
        effortRule = taskEffortRule(activeAgent, knownLauncher, models),
    )
    val targetModelId = binding.effectiveModel.ifBlank { draft.model.trim().ifEmpty { inheritedModel } }
    val matchedModel = if (targetModelId.isNotEmpty()) {
        modelList.firstOrNull { it.id == targetModelId || targetModelId in it.aliases || it.resolved == targetModelId }
    } else {
        modelList.firstOrNull { it.isDefault }
    }
    val effortChoices = if (binding.folded) binding.choices else taskEffortChoices(models, draft.model, inheritedModel, activeAgent, knownLauncher)
    val defaultEffort = if (binding.folded) binding.defaultEffort.orEmpty() else inheritedEffort.ifEmpty { matchedModel?.defaultEffort.orEmpty() }
    return TaskExecutionResolved(
        defaultMachineId = defaultMachine,
        activeMachineId = activeMachine,
        knownLaunchers = known,
        launchersLoaded = launchers != null,
        inheritedLauncher = inheritedLauncher,
        activeLauncher = activeLauncher,
        inheritsAssistant = inheritsAssistant,
        inheritedModel = inheritedModel,
        inheritedEffort = inheritedEffort,
        activeAgent = activeAgent,
        matchedModel = matchedModel,
        effortChoices = effortChoices,
        defaultEffort = defaultEffort,
    )
}

internal fun applyLauncherPick(draft: TaskDraft, nextLauncher: String): TaskDraft {
    val trimmed = nextLauncher.trim()
    if (trimmed == draft.launcher.trim()) return draft
    return draft.copy(launcher = trimmed, model = "", effort = "")
}

internal fun applyModelPick(
    draft: TaskDraft,
    nextModel: String,
    models: LauncherModels?,
    inheritedModel: String,
    agent: String,
    launcher: AgentLauncher?,
): TaskDraft {
    val trimmed = nextModel.trim()
    if (trimmed.isNotEmpty() && models != null) {
        val binding = ModelVariantGroups.launcherBindingState(
            models = models.models,
            model = draft.model,
            effort = draft.effort,
            followedModel = inheritedModel,
            allowed = if (agent == "codex" || agent == "traex") CodexEffortIds.toList() else AllEffortIds,
            effortRule = taskEffortRule(agent, launcher, models),
        )
        val patch = binding.pickModel(trimmed)
        if (patch.effort != null) {
            return draft.copy(model = patch.model ?: trimmed, effort = patch.effort!!)
        }
    }
    val nextChoices = taskEffortChoices(models, trimmed, inheritedModel, agent, launcher)
    val keptEffort = draft.effort.trim().takeIf { it.isNotEmpty() && it in nextChoices }.orEmpty()
    return draft.copy(model = trimmed, effort = keptEffort)
}

internal fun applyEffortPick(
    draft: TaskDraft,
    nextEffort: String,
    models: LauncherModels?,
    inheritedModel: String,
    agent: String,
    launcher: AgentLauncher?,
): TaskDraft {
    val trimmed = nextEffort.trim()
    if (models != null) {
        val binding = ModelVariantGroups.launcherBindingState(
            models = models.models,
            model = draft.model,
            effort = draft.effort,
            followedModel = inheritedModel,
            allowed = if (agent == "codex" || agent == "traex") CodexEffortIds.toList() else AllEffortIds,
            effortRule = taskEffortRule(agent, launcher, models),
        )
        if (binding.folded) {
            val patch = binding.pickEffort(trimmed)
            return draft.copy(model = patch.model ?: draft.model, effort = patch.effort ?: trimmed)
        }
    }
    return draft.copy(effort = trimmed)
}

@StringRes
internal fun effortTitleRes(effort: String): Int? = when (effort) {
    "minimal" -> R.string.assistant_proactive_execution_effort_minimal
    "low" -> R.string.assistant_proactive_execution_effort_low
    "medium" -> R.string.assistant_proactive_execution_effort_medium
    "high" -> R.string.assistant_proactive_execution_effort_high
    "xhigh" -> R.string.assistant_proactive_execution_effort_xhigh
    "max" -> R.string.assistant_proactive_execution_effort_max
    else -> null
}

internal fun effortDisplayLabel(say: ProactiveText, effort: String): String =
    effortTitleRes(effort)?.let { say.string(it) } ?: effort

internal fun taskExecutionSummaryText(
    say: ProactiveText,
    draft: TaskDraft,
    resolved: TaskExecutionResolved,
    machines: List<Machine>,
): String {
    val defaultLabel = say.string(
        if (resolved.inheritsAssistant) R.string.assistant_proactive_execution_follow_assistant
        else R.string.assistant_proactive_execution_follow_launcher,
    )
    val machinePart = draft.executionMachineId.trim().takeIf(String::isNotEmpty)?.let { id ->
        machineName(id, machines) ?: id
    }
    val launcherTitle = resolved.knownLauncher?.title
        ?: resolved.activeLauncher.takeIf(String::isNotEmpty)
    val effectiveEffortRaw = draft.effort.trim()
        .ifEmpty {
            resolved.matchedModel?.takeIf {
                ModelVariantGroups.effortVariantBase(it.id, it.defaultEffort) != null
            }?.defaultEffort.orEmpty()
        }
        .ifEmpty { resolved.defaultEffort }
    val effectiveModel = draft.model.trim()
        .ifEmpty { resolved.inheritedModel }
        .ifEmpty { resolved.matchedModel?.takeUnless { it.id == "default" }?.label.orEmpty() }
        .takeIf(String::isNotEmpty)
        ?.let { id ->
            val raw = resolved.matchedModel?.takeIf { it.id == id || id in it.aliases }?.label ?: modelName(id)
            if (effectiveEffortRaw.isNotEmpty()) ModelVariantGroups.withoutEffortQualifier(raw) else raw
        }
    val effectiveEffort = effectiveEffortRaw
        .takeIf(String::isNotEmpty)
        ?.let { effortDisplayLabel(say, it) }
    val cwdPart = draft.cwd.takeIf(String::isNotEmpty)
    val parts = listOfNotNull(machinePart, launcherTitle, effectiveModel, effectiveEffort, cwdPart)
    return if (parts.isEmpty()) defaultLabel else parts.joinToString(" · ")
}

/** Holds expansion, active picker sheet, and live launcher/model catalog reads for [TaskEditorPage]. */
internal class TaskExecutionController(
    val expanded: Boolean,
    val onToggleExpanded: () -> Unit,
    val sheet: TaskExecutionSheet?,
    val onOpenSheet: (TaskExecutionSheet?) -> Unit,
    val catalog: TaskExecutionCatalog,
    val resolved: TaskExecutionResolved,
    val onRetry: () -> Unit,
    val onRefreshModels: () -> Unit,
)

@Composable
internal fun rememberTaskExecutionController(
    enabled: Boolean,
    draft: TaskDraft,
    task: ScheduledTask?,
    assistantMachine: String?,
    store: ProactiveStore,
    say: ProactiveText,
): TaskExecutionController {
    var expanded by rememberSaveable { mutableStateOf(false) }
    var sheet by remember { mutableStateOf<TaskExecutionSheet?>(null) }
    var catalog by remember { mutableStateOf(TaskExecutionCatalog()) }
    var launcherReload by remember { mutableIntStateOf(0) }
    var modelReload by remember { mutableIntStateOf(0) }

    val resolved = remember(draft, task, assistantMachine, catalog) {
        resolveTaskExecution(draft, task, assistantMachine, catalog)
    }
    val activeMachine = resolved.activeMachineId
    val activeLauncher = resolved.activeLauncher

    LaunchedEffect(enabled, activeMachine, launcherReload) {
        if (!enabled || activeMachine.isBlank()) return@LaunchedEffect
        val refresh = launcherReload > 0
        catalog = catalog.copy(machineKey = activeMachine, launchersLoading = true, launchersError = null)
        val result = store.taskLaunchers(activeMachine, refresh = refresh)
        catalog = result.fold(
            onSuccess = { list ->
                catalog.copy(machineKey = activeMachine, launchers = list, launchersLoading = false, launchersError = null)
            },
            onFailure = { error ->
                catalog.copy(
                    machineKey = activeMachine,
                    launchers = null,
                    launchersLoading = false,
                    launchersError = failureReason(say, error),
                )
            },
        )
    }

    val modelKey = "$activeMachine|$activeLauncher"
    LaunchedEffect(enabled, expanded, activeMachine, activeLauncher, modelReload) {
        if (!enabled || !expanded || activeMachine.isBlank() || activeLauncher.isBlank()) return@LaunchedEffect
        val refresh = modelReload > 0
        catalog = catalog.copy(modelKey = modelKey, modelsLoading = true, modelsError = null)
        val result = store.launcherModels(activeMachine, activeLauncher, refresh = refresh)
        catalog = result.fold(
            onSuccess = { list ->
                catalog.copy(modelKey = modelKey, models = list, modelsLoading = false, modelsError = null)
            },
            onFailure = { error ->
                catalog.copy(
                    modelKey = modelKey,
                    models = null,
                    modelsLoading = false,
                    modelsError = failureReason(say, error),
                )
            },
        )
    }

    return TaskExecutionController(
        expanded = expanded,
        onToggleExpanded = { expanded = !expanded },
        sheet = sheet,
        onOpenSheet = { sheet = it },
        catalog = catalog,
        resolved = resolved,
        onRetry = {
            launcherReload++
            modelReload++
        },
        onRefreshModels = { modelReload++ },
    )
}

/**
 * Collapsible per-task execution configuration section gated behind `task_execution`.
 * Uses full-width rows with secondary subtitles so narrow 360dp layouts never truncate labels or crowd values.
 */
internal fun LazyListScope.taskExecutionSection(
    draft: TaskDraft,
    task: ScheduledTask?,
    machines: List<Machine>,
    busy: Boolean,
    incompatibleOrigin: Boolean,
    say: ProactiveText,
    controller: TaskExecutionController,
    onCwdChange: (String) -> Unit,
    onRestoreDefaults: () -> Unit,
) {
    val resolved = controller.resolved
    val catalog = controller.catalog
    val showEffort = resolved.showEffort || draft.effort.isNotBlank()
    val showRestore = draft.hasExecutionOverrides
    val expandedRows = 1 + 3 + (if (showEffort) 1 else 0) + (if (showRestore) 1 else 0)
    val totalRows = if (controller.expanded) expandedRows else 1
    val modelsLoading = catalog.modelsLoading && catalog.modelKey == "${resolved.activeMachineId}|${resolved.activeLauncher}"

    item("execution-header") {
        JSectionHeader(stringResource(R.string.assistant_proactive_execution_title))
    }
    item("execution-toggle") {
        val summary = taskExecutionSummaryText(say, draft, resolved, machines)
        JGroupItem(GroupPosition.of(0, totalRows)) {
            JRow(
                title = stringResource(R.string.assistant_proactive_execution_options),
                modifier = Modifier.testTag("task-execution-toggle"),
                subtitle = summary,
                subtitleLines = 2,
                leadingIcon = PersonaIcons.options,
                chevron = false,
                onClick = controller.onToggleExpanded,
                trailing = {
                    JIcon(
                        icon = if (controller.expanded) PersonaIcons.collapse else PersonaIcons.expand,
                        contentDescription = null,
                        size = Tokens.Space.l,
                        tint = PersonaTheme.palette.ink3,
                        decorative = true,
                    )
                },
            )
        }
        if (!controller.expanded && incompatibleOrigin) {
            JInlineStatus(
                stringResource(R.string.assistant_proactive_execution_own_chat),
                Modifier.padding(top = Tokens.Space.s),
                tone = InlineTone.Failed,
            )
        }
    }
    if (!controller.expanded) return

    var rowIndex = 1
    val computerRowIndex = rowIndex++
    item("execution-computer") {
        val chosen = draft.executionMachineId.trim()
        val subtitle = if (chosen.isEmpty()) {
            val defaultName = machineName(resolved.defaultMachineId, machines)
            if (defaultName != null) stringResource(R.string.assistant_proactive_execution_computer_default, defaultName)
            else stringResource(R.string.assistant_proactive_execution_computer_follow)
        } else {
            val match = machines.firstOrNull { it.id == chosen }
            val name = match?.displayName ?: chosen
            if (match != null && !match.online) "$name · ${stringResource(R.string.assistant_proactive_execution_computer_offline)}"
            else name
        }
        JGroupItem(GroupPosition.of(computerRowIndex, totalRows)) {
            JRow(
                title = stringResource(R.string.assistant_proactive_execution_computer),
                modifier = Modifier.testTag("task-execution-machine"),
                subtitle = subtitle,
                subtitleLines = 2,
                leadingIcon = PersonaIcons.machine,
                onClick = { controller.onOpenSheet(TaskExecutionSheet.Machine) },
                enabled = !busy,
            )
        }
    }

    val launcherRowIndex = rowIndex++
    item("execution-launcher") {
        val chosen = draft.launcher.trim()
        val subtitle = if (chosen.isEmpty()) {
            val inheritedTitle = resolved.knownLaunchers.firstOrNull { it.name == resolved.inheritedLauncher }?.title
                ?: resolved.inheritedLauncher.takeIf(String::isNotEmpty)
            if (inheritedTitle != null) stringResource(R.string.assistant_proactive_execution_launcher_default, inheritedTitle)
            else stringResource(R.string.assistant_proactive_execution_follow_assistant)
        } else {
            val known = resolved.knownLaunchers.firstOrNull { it.name == chosen }
            when {
                known != null -> known.title
                resolved.launchersLoaded -> "$chosen · ${stringResource(R.string.assistant_proactive_execution_unavailable)}"
                else -> chosen
            }
        }
        JGroupItem(GroupPosition.of(launcherRowIndex, totalRows)) {
            JRow(
                title = stringResource(R.string.assistant_proactive_execution_launcher),
                modifier = Modifier.testTag("task-execution-launcher"),
                subtitle = subtitle,
                subtitleLines = 2,
                leadingIcon = PersonaIcons.agents,
                onClick = { controller.onOpenSheet(TaskExecutionSheet.Launcher) },
                enabled = !busy,
            )
        }
    }

    val modelRowIndex = rowIndex++
    item("execution-model") {
        val defaultLabel = stringResource(
            if (resolved.inheritsAssistant) R.string.assistant_proactive_execution_follow_assistant
            else R.string.assistant_proactive_execution_follow_launcher,
        )
        val chosen = draft.model.trim()
        val currentModelRows = catalog.models.takeIf { catalog.modelKey == "${resolved.activeMachineId}|${resolved.activeLauncher}" }?.models.orEmpty()
        val subtitle = when {
            modelsLoading -> stringResource(R.string.assistant_proactive_execution_loading_models)
            chosen.isNotEmpty() -> ModelVariantGroups.foldedDisplayName(currentModelRows, chosen)
                ?: resolved.matchedModel?.takeIf { it.id == chosen || chosen in it.aliases }?.label
                ?: modelName(chosen)
            else -> {
                val inheritedName = resolved.inheritedModel.takeIf(String::isNotEmpty)?.let(::modelName)
                    ?: resolved.matchedModel?.takeUnless { it.id == "default" }?.label
                if (inheritedName != null) "$defaultLabel · $inheritedName" else defaultLabel
            }
        }
        JGroupItem(GroupPosition.of(modelRowIndex, totalRows)) {
            JRow(
                title = stringResource(R.string.assistant_proactive_execution_model),
                modifier = Modifier.testTag("task-execution-model"),
                subtitle = subtitle,
                subtitleLines = 2,
                leadingIcon = PersonaIcons.model,
                onClick = { controller.onOpenSheet(TaskExecutionSheet.Model) },
                enabled = !busy && !modelsLoading,
                trailing = if (modelsLoading) ({ JSpinner(Modifier.size(Tokens.Space.Standard.xl)) }) else null,
            )
        }
    }

    if (showEffort) {
        val effortRowIndex = rowIndex++
        item("execution-effort") {
            val defaultLabel = stringResource(
                if (resolved.inheritsAssistant) R.string.assistant_proactive_execution_follow_assistant
                else R.string.assistant_proactive_execution_follow_launcher,
            )
            val currentModelRows = catalog.models.takeIf { catalog.modelKey == "${resolved.activeMachineId}|${resolved.activeLauncher}" }?.models.orEmpty()
            val effortBinding = ModelVariantGroups.launcherBindingState(
                models = currentModelRows,
                model = draft.model,
                effort = draft.effort,
                followedModel = resolved.inheritedModel,
                followedEffort = resolved.inheritedEffort,
                allowed = if (resolved.activeAgent == "codex" || resolved.activeAgent == "traex") CodexEffortIds.toList() else AllEffortIds,
                effortRule = taskEffortRule(resolved.activeAgent, resolved.knownLauncher, catalog.models),
            )
            val chosen = effortBinding.value.trim()
            val subtitle = if (chosen.isNotEmpty()) {
                effortDisplayLabel(say, chosen)
            } else {
                val defaultEffortLabel = resolved.defaultEffort.takeIf(String::isNotEmpty)?.let { effortDisplayLabel(say, it) }
                if (defaultEffortLabel != null) "$defaultLabel · $defaultEffortLabel" else defaultLabel
            }
            JGroupItem(GroupPosition.of(effortRowIndex, totalRows)) {
                JRow(
                    title = stringResource(R.string.assistant_proactive_execution_effort),
                    modifier = Modifier.testTag("task-execution-effort"),
                    subtitle = subtitle,
                    subtitleLines = 2,
                    leadingIcon = PersonaIcons.effort,
                    onClick = { controller.onOpenSheet(TaskExecutionSheet.Effort) },
                    enabled = !busy && !modelsLoading,
                )
            }
        }
    }

    if (showRestore) {
        val restoreRowIndex = rowIndex
        item("execution-restore") {
            JGroupItem(GroupPosition.of(restoreRowIndex, totalRows)) {
                JRow(
                    title = stringResource(R.string.assistant_proactive_execution_restore_defaults),
                    modifier = Modifier.testTag("task-execution-restore"),
                    leadingIcon = PersonaIcons.undo,
                    chevron = false,
                    onClick = onRestoreDefaults,
                    enabled = !busy,
                )
            }
        }
    }

    item("execution-cwd") {
        Spacer(Modifier.height(Tokens.Space.m))
        JTextField(
            value = draft.cwd,
            onValueChange = onCwdChange,
            modifier = Modifier.fillMaxWidth().testTag("task-execution-cwd"),
            label = stringResource(R.string.assistant_proactive_execution_directory),
            placeholder = stringResource(R.string.assistant_proactive_execution_directory_follow),
            supportingText = stringResource(R.string.assistant_proactive_execution_directory_hint),
            singleLine = true,
            enabled = !busy,
            leading = PersonaIcons.folder,
            autofill = false,
            monospace = draft.cwd.isNotEmpty(),
            trailing = if (draft.cwd.isNotEmpty() && !busy) ({
                JIconButton(
                    icon = PersonaIcons.clear,
                    contentDescription = stringResource(R.string.assistant_proactive_execution_clear_directory),
                    onClick = { onCwdChange("") },
                    modifier = Modifier.testTag("task-execution-cwd-clear"),
                )
            }) else null,
        )
    }

    item("execution-notes") {
        if (incompatibleOrigin) {
            JInlineStatus(
                stringResource(R.string.assistant_proactive_execution_own_chat),
                Modifier.padding(top = Tokens.Space.s),
                tone = InlineTone.Failed,
            )
        }
        val catalogProblem = catalog.launchersError?.takeIf { catalog.machineKey == resolved.activeMachineId }
            ?: catalog.modelsError?.takeIf { catalog.modelKey == "${resolved.activeMachineId}|${resolved.activeLauncher}" }
            ?: task?.executionError?.takeIf(String::isNotBlank)
        if (catalogProblem != null) {
            JNotice(
                text = catalogProblem,
                modifier = Modifier.padding(top = Tokens.Space.s),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.assistant_proactive_retry),
                onAction = controller.onRetry,
            )
        }
        SectionNote(
            stringResource(R.string.assistant_proactive_execution_inheritance) + "\n" +
                stringResource(R.string.assistant_proactive_execution_sessions),
        )
    }
}

/** Bottom sheets for choosing per-task computer, launcher, model and thinking effort. */
@Composable
internal fun TaskExecutionSheets(
    draft: TaskDraft,
    machines: List<Machine>,
    say: ProactiveText,
    controller: TaskExecutionController,
    onChange: (TaskDraft) -> Unit,
) {
    val sheet = controller.sheet ?: return
    val resolved = controller.resolved
    val catalog = controller.catalog
    val dismiss = { controller.onOpenSheet(null) }

    when (sheet) {
        TaskExecutionSheet.Machine -> {
            val defaultName = machineName(resolved.defaultMachineId, machines)
            val defaultLabel = if (defaultName != null) {
                stringResource(R.string.assistant_proactive_execution_computer_default, defaultName)
            } else {
                stringResource(R.string.assistant_proactive_execution_computer_follow)
            }
            val chosen = draft.executionMachineId.trim()
            val offlineLabel = stringResource(R.string.assistant_proactive_execution_computer_offline)
            val actions = buildList {
                add(JAction(defaultLabel, icon = PersonaIcons.machine, checked = chosen.isEmpty()) {
                    onChange(draft.copy(executionMachineId = ""))
                })
                if (chosen.isNotEmpty() && machines.none { it.id == chosen }) {
                    add(JAction(chosen, icon = PersonaIcons.machine, checked = true) {
                        onChange(draft.copy(executionMachineId = chosen))
                    })
                }
                machines.forEach { machine ->
                    add(JAction(
                        label = machine.displayName,
                        icon = PersonaIcons.machine,
                        checked = chosen == machine.id,
                        subtitle = if (machine.online) null else offlineLabel,
                    ) {
                        onChange(draft.copy(executionMachineId = machine.id))
                    })
                }
            }
            JActionSheet(
                title = stringResource(R.string.assistant_proactive_execution_computer),
                onDismiss = dismiss,
                actions = actions,
            )
        }
        TaskExecutionSheet.Launcher -> {
            val inheritedTitle = resolved.knownLaunchers.firstOrNull { it.name == resolved.inheritedLauncher }?.title
                ?: resolved.inheritedLauncher.takeIf(String::isNotEmpty)
            val defaultLabel = if (inheritedTitle != null) {
                stringResource(R.string.assistant_proactive_execution_launcher_default, inheritedTitle)
            } else {
                stringResource(R.string.assistant_proactive_execution_follow_assistant)
            }
            val chosen = draft.launcher.trim()
            val unavailableLabel = stringResource(R.string.assistant_proactive_execution_unavailable)
            val actions = buildList {
                add(JAction(defaultLabel, icon = PersonaIcons.agents, checked = chosen.isEmpty()) {
                    onChange(applyLauncherPick(draft, ""))
                })
                if (chosen.isNotEmpty() && resolved.knownLaunchers.none { it.name == chosen }) {
                    add(JAction(
                        label = chosen,
                        icon = PersonaIcons.agents,
                        checked = true,
                        subtitle = if (resolved.launchersLoaded) unavailableLabel else null,
                    ) {
                        onChange(applyLauncherPick(draft, chosen))
                    })
                }
                resolved.knownLaunchers.forEach { launcher ->
                    val agentSubtitle = launcher.agentType.takeIf {
                        it.isNotBlank() && !launcher.title.contains(it, ignoreCase = true)
                    }
                    add(JAction(
                        label = launcher.title,
                        icon = PersonaIcons.agents,
                        checked = chosen == launcher.name,
                        subtitle = agentSubtitle,
                    ) {
                        onChange(applyLauncherPick(draft, launcher.name))
                    })
                }
            }
            JActionSheet(
                title = stringResource(R.string.assistant_proactive_execution_launcher),
                onDismiss = dismiss,
                actions = actions,
            )
        }
        TaskExecutionSheet.Model -> {
            val modelKey = "${resolved.activeMachineId}|${resolved.activeLauncher}"
            val currentModels = catalog.models.takeIf { catalog.modelKey == modelKey }
            val defaultDetail = resolved.inheritedModel.takeIf(String::isNotEmpty)
                ?: currentModels?.models?.firstOrNull { it.isDefault }?.let { it.resolved ?: it.id.takeUnless { id -> id == "default" } }
            val owner = resolved.knownLauncher?.title ?: resolved.activeLauncher.takeIf(String::isNotEmpty)
            JModelSheet(
                note = stringResource(R.string.assistant_proactive_execution_model_note),
                models = currentModels?.models.orEmpty(),
                selected = draft.model.trim(),
                defaultDetail = defaultDetail,
                loading = catalog.modelsLoading && catalog.modelKey == modelKey,
                error = catalog.modelsError?.takeIf { catalog.modelKey == modelKey },
                onPick = { picked ->
                    onChange(applyModelPick(draft, picked, currentModels, resolved.inheritedModel, resolved.activeAgent, resolved.knownLauncher))
                },
                onRefresh = controller.onRefreshModels,
                onDismiss = dismiss,
                custom = true,
                owner = owner,
                foldVariants = true,
            )
        }
        TaskExecutionSheet.Effort -> {
            val modelKey = "${resolved.activeMachineId}|${resolved.activeLauncher}"
            val currentModels = catalog.models.takeIf { catalog.modelKey == modelKey }
            val effortBinding = ModelVariantGroups.launcherBindingState(
                models = currentModels?.models.orEmpty(),
                model = draft.model,
                effort = draft.effort,
                followedModel = resolved.inheritedModel,
                followedEffort = resolved.inheritedEffort,
                allowed = if (resolved.activeAgent == "codex" || resolved.activeAgent == "traex") CodexEffortIds.toList() else AllEffortIds,
                effortRule = taskEffortRule(resolved.activeAgent, resolved.knownLauncher, currentModels),
            )
            val defaultLabel = stringResource(
                if (resolved.inheritsAssistant) R.string.assistant_proactive_execution_follow_assistant
                else R.string.assistant_proactive_execution_follow_launcher,
            )
            val chosen = effortBinding.value.trim()
            val defaultSubtitle = resolved.defaultEffort.takeIf(String::isNotEmpty)?.let { effortDisplayLabel(say, it) }
            val options = buildList {
                addAll(resolved.effortChoices)
                if (chosen.isNotEmpty() && chosen !in this) add(chosen)
            }
            val actions = buildList {
                add(JAction(
                    label = defaultLabel,
                    icon = PersonaIcons.effort,
                    checked = chosen.isEmpty(),
                    subtitle = defaultSubtitle,
                ) {
                    onChange(applyEffortPick(draft, "", currentModels, resolved.inheritedModel, resolved.activeAgent, resolved.knownLauncher))
                })
                options.forEach { level ->
                    add(JAction(
                        label = effortDisplayLabel(say, level),
                        icon = PersonaIcons.effort,
                        checked = chosen == level,
                    ) {
                        onChange(applyEffortPick(draft, level, currentModels, resolved.inheritedModel, resolved.activeAgent, resolved.knownLauncher))
                    })
                }
            }
            JActionSheet(
                title = stringResource(R.string.assistant_proactive_execution_effort),
                onDismiss = dismiss,
                actions = actions,
            )
        }
    }
}
