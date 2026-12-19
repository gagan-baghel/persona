package persona.feature.inbox

import android.content.res.Resources
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicyBaseline
import persona.core.contracts.api.ExternalPreFilter
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSourcesErrorCodes
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.hubCodedFailure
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
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.externalsources.ExternalPolicyDraft
import persona.core.domain.externalsources.ExternalPolicyFilterMode
import persona.core.domain.externalsources.ExternalReferenceDraft
import persona.core.domain.externalsources.ExternalReferenceScope
import persona.core.domain.externalsources.ExternalSourcesDraft
import persona.core.domain.externalsources.SourceChoice
import persona.core.hub.HubFailure
import persona.core.inbox.InboxItemKey
import persona.core.inbox.InboxRecord

@EntryPoint
@InstallIn(SingletonComponent::class)
interface ExternalSourcesInboxEntryPoint {
    fun externalSources(): ExternalSourcesApi
}

@Composable
internal fun rememberInboxExternalSourcesApi(
    override: ExternalSourcesApi? = null,
    manager: String? = null,
): ExternalSourcesApi? {
    val context = LocalContext.current.applicationContext
    val base = remember(override, context) {
        override ?: runCatching {
            EntryPointAccessors.fromApplication(context, ExternalSourcesInboxEntryPoint::class.java).externalSources()
        }.getOrNull()
    } ?: return null
    val effectiveManager = manager.orEmpty()
    return remember(base, override, effectiveManager) {
        if (override != null && manager == null) base else base.forManager(effectiveManager)
    }
}

internal object InboxExternalSourcesText {
    fun providerLabel(res: Resources, provider: String): String = when (ExternalSourcesDraft.providerOf(provider)) {
        "lark" -> res.getString(R.string.inbox_ext_src_provider_lark)
        "github" -> res.getString(R.string.inbox_ext_src_provider_github)
        "mail" -> res.getString(R.string.inbox_ext_src_provider_mail)
        "subscription" -> res.getString(R.string.inbox_ext_src_provider_subscription)
        else -> provider
    }

    fun nodeLabel(res: Resources, kind: String): String = when (kind.trim().lowercase()) {
        "chat" -> res.getString(R.string.inbox_ext_src_node_chat)
        "repository" -> res.getString(R.string.inbox_ext_src_node_repository)
        "mailbox" -> res.getString(R.string.inbox_ext_src_node_mailbox)
        "label" -> res.getString(R.string.inbox_ext_src_node_label)
        "thread" -> res.getString(R.string.inbox_ext_src_node_thread)
        "pull_request" -> res.getString(R.string.inbox_ext_src_node_pull_request)
        "issue" -> res.getString(R.string.inbox_ext_src_node_issue)
        "source" -> res.getString(R.string.inbox_ext_src_node_source)
        "item" -> res.getString(R.string.inbox_ext_src_node_item)
        else -> kind
    }

    fun externalRefLabel(res: Resources, ref: ExternalRef): String {
        val root = listOfNotNull(
            providerLabel(res, ref.provider).takeIf { it.isNotBlank() },
            ref.channel?.takeIf { it.isNotBlank() },
        ).joinToString(" · ")
        if (ref.container == null && ref.item == null) return root
        return listOfNotNull(
            root.takeIf { it.isNotBlank() },
            ref.container?.id?.takeIf { it.isNotBlank() },
            ref.item?.let { "${nodeLabel(res, it.kind)} ${it.id}".trim() }?.takeIf { it.isNotBlank() },
        ).joinToString(" · ")
    }

    fun containerScopeLabel(res: Resources, draft: ExternalReferenceDraft): String = when (draft.container.kind) {
        "chat" -> res.getString(R.string.inbox_ext_src_scope_chat)
        "repository" -> res.getString(R.string.inbox_ext_src_scope_repository)
        "mailbox", "label" -> res.getString(R.string.inbox_ext_src_scope_mailbox)
        else -> res.getString(R.string.inbox_ext_src_scope_container)
    }

    fun itemScopeLabel(res: Resources, draft: ExternalReferenceDraft): String = when (draft.item.kind) {
        "thread" -> res.getString(R.string.inbox_ext_src_scope_thread)
        "pull_request" -> res.getString(R.string.inbox_ext_src_scope_pull_request)
        "issue" -> res.getString(R.string.inbox_ext_src_scope_issue)
        else -> res.getString(R.string.inbox_ext_src_scope_item)
    }

    fun policyOptionLabel(res: Resources, value: String): String = when (value) {
        "off" -> res.getString(R.string.inbox_ext_src_option_off)
        "realtime" -> res.getString(R.string.inbox_ext_src_option_realtime)
        "digest" -> res.getString(R.string.inbox_ext_src_option_digest)
        "on_demand" -> res.getString(R.string.inbox_ext_src_option_on_demand)
        "owner" -> res.getString(R.string.inbox_ext_src_option_owner)
        "fyi" -> res.getString(R.string.inbox_ext_src_option_fyi)
        "ask_owner" -> res.getString(R.string.inbox_ext_src_option_ask_owner)
        "auto_todo" -> res.getString(R.string.inbox_ext_src_option_auto_todo)
        else -> value
    }

    fun policyOriginLabel(res: Resources, source: String): String = when (source) {
        "default" -> res.getString(R.string.inbox_ext_src_from_default)
        "channel" -> res.getString(R.string.inbox_ext_src_from_channel)
        "container" -> res.getString(R.string.inbox_ext_src_from_container)
        "item" -> res.getString(R.string.inbox_ext_src_from_item)
        "binding" -> res.getString(R.string.inbox_ext_src_from_binding)
        else -> source
    }

    fun filterFieldLabel(res: Resources, field: String): String = when (field) {
        "keywords" -> res.getString(R.string.inbox_ext_src_keywords)
        "senders" -> res.getString(R.string.inbox_ext_src_senders)
        "mentions" -> res.getString(R.string.inbox_ext_src_mentions)
        else -> field
    }

    fun writeErrorText(res: Resources, error: Throwable): String {
        when (hubCodedFailure(error)?.code) {
            ExternalSourcesErrorCodes.BINDING_EXISTS -> return res.getString(R.string.inbox_ext_src_duplicate)
            ExternalSourcesErrorCodes.TARGET_NOT_FOUND -> return res.getString(R.string.inbox_ext_src_target_gone)
            ExternalSourcesErrorCodes.BINDING_NOT_FOUND -> return res.getString(R.string.inbox_ext_src_binding_gone)
            ExternalSourcesErrorCodes.INVALID_POLICY -> return res.getString(R.string.inbox_ext_src_invalid_policy)
        }
        val hub = error as? HubFailure
        return hub?.userMessage?.takeIf { it.isNotBlank() }
            ?: hub?.detail?.takeIf { it.isNotBlank() }
            ?: error.message?.takeIf { it.isNotBlank() }
            ?: res.getString(R.string.inbox_ext_src_load_failed)
    }
}

/** Collects deduplicated Inbox external-source choices for [record]'s manager (aligned with `ExternalSourceBindingEditor.tsx`). */
internal fun inboxSourceChoices(
    res: Resources,
    record: InboxRecord,
    allRecords: List<InboxRecord>,
): List<SourceChoice> {
    val choices = LinkedHashMap<String, SourceChoice>()
    val managerKey = InboxItemKey.appId("", record.manager)
    fun offer(item: InboxRecord) {
        val ref = item.event.externalPath.firstOrNull() ?: return
        val key = ExternalSourcesDraft.refKey(ref)
        if (key !in choices) {
            val label = item.event.where?.takeIf { it.isNotBlank() }
                ?: item.item.where?.takeIf { it.isNotBlank() }
                ?: item.item.title.takeIf { it.isNotBlank() }
                ?: InboxExternalSourcesText.externalRefLabel(res, ref)
            choices[key] = SourceChoice(ref = ref, label = label)
        }
    }
    offer(record)
    allRecords.filter { InboxItemKey.appId("", it.manager) == managerKey }.forEach(::offer)
    return choices.values.toList()
}

private data class InboxPreviewData(
    val baseline: ExternalEffectivePolicy,
    val lookup: ExternalBindingLookup,
)

private data class InboxTargetOption(val id: String, val title: String)

/**
 * Sheet launched from an Inbox item's More menu (`Connect source to direction or to-do`),
 * aligned with `InboxDialogs.tsx` -> `BindingDialog`.
 */
@Composable
internal fun InboxExternalSourceBindingSheet(
    api: ExternalSourcesApi,
    record: InboxRecord,
    allRecords: List<InboxRecord>,
    onClose: () -> Unit,
    onSaved: ((ExternalBinding) -> Unit)? = null,
) {
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()

    val primaryRef = record.event.externalPath.firstOrNull() ?: return
    val sourceChoices = remember(res, record, allRecords) { inboxSourceChoices(res, record, allRecords) }

    var reference by remember(record.item.id) { mutableStateOf(ExternalSourcesDraft.referenceDraft(primaryRef)) }
    var policy by remember(record.item.id) { mutableStateOf(ExternalSourcesDraft.EMPTY_POLICY_DRAFT) }
    var targetKind by remember(record.item.id) { mutableStateOf("direction") }
    var targetId by remember(record.item.id) { mutableStateOf("") }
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
    var preview by remember { mutableStateOf<InboxPreviewData?>(null) }

    var busy by remember { mutableStateOf(false) }
    var writeError by remember { mutableStateOf<String?>(null) }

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
                    directionsError = InboxExternalSourcesText.writeErrorText(res, e)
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
                    todosError = InboxExternalSourcesText.writeErrorText(res, e)
                } finally {
                    todosLoading = false
                }
            }
        }
    }

    val validRef = ExternalSourcesDraft.referenceInput(reference)
    val refWire = validRef?.toWireJson()?.toString()

    LaunchedEffect(api, refWire, previewAttempt) {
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
                val base = async { api.effectivePolicy(validRef) }
                val lookup = async { api.lookupBindings(validRef) }
                InboxPreviewData(base.await(), lookup.await())
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            previewError = InboxExternalSourcesText.writeErrorText(res, e)
        } finally {
            previewLoading = false
        }
    }

    val untitled = stringResource(R.string.inbox_ext_src_untitled)
    val targetChoices = remember(targetKind, directions, todos, targetId, untitled) {
        if (targetKind == "todo") {
            todos.map { InboxTargetOption(it.id, it.title.ifBlank { untitled }) }
        } else {
            directions
                .filter { !it.ended || it.id == targetId }
                .map { InboxTargetOption(it.id, it.displayTitle.ifBlank { untitled }) }
        }
    }

    val checkedRef = preview?.baseline?.externalRef
    val exactMatches = if (checkedRef != null) {
        val checkedKey = ExternalSourcesDraft.refKey(checkedRef)
        preview?.lookup?.matches.orEmpty().filter { m ->
            m.targetKind == targetKind && m.targetId == targetId &&
                ExternalSourcesDraft.refKey(m.externalRef) == checkedKey
        }
    } else emptyList()
    val duplicate = exactMatches.any { it.source == "explicit" }
    val projected = exactMatches.any { it.source == "repository_link" }
    val parsedPolicy = ExternalSourcesDraft.policyInput(policy)
    val canSave = !busy && parsedPolicy != null && targetId.isNotBlank() && checkedRef != null && !duplicate
    val close: () -> Unit = { if (!busy) onClose() }

    JSheet(
        onDismiss = close,
        title = stringResource(R.string.inbox_ext_src_add_binding),
        dismissible = !busy,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .padding(bottom = Tokens.Space.m)
                .testTag("inbox-binding-editor"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            InboxReferenceFields(
                value = reference,
                sources = sourceChoices,
                disabled = busy,
                onChange = { reference = it; writeError = null },
            )
            InboxDestinationFields(
                targetKind = targetKind,
                targetId = targetId,
                choices = targetChoices,
                loading = if (targetKind == "direction") directionsLoading else todosLoading,
                error = if (targetKind == "direction") directionsError else todosError,
                disabled = busy,
                onSelectKind = { next ->
                    if (next != targetKind) {
                        targetKind = next
                        targetId = ""
                    }
                },
                onPickTarget = { pickingTarget = true },
                onRetry = { targetsAttempt++ },
            )
            InboxPolicyFields(
                value = policy,
                baseline = preview?.baseline?.asBaseline(),
                disabled = busy,
                onChange = { policy = it; writeError = null },
            )
            if (previewLoading) JLoading()
            previewError?.let { err ->
                JNotice(
                    text = err,
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.inbox_retry),
                    onAction = { previewAttempt++ },
                )
            }
            if (projected) {
                Text(
                    text = stringResource(R.string.inbox_ext_src_projected_hint),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
            }
            val alertText = writeError
                ?: if (duplicate) stringResource(R.string.inbox_ext_src_duplicate)
                else if (parsedPolicy == null) stringResource(R.string.inbox_ext_src_invalid_policy)
                else null
            alertText?.let { err ->
                JInlineStatus(text = err, tone = InlineTone.Failed, modifier = Modifier.testTag("inbox-binding-error"))
            }
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JTextButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = close,
                    enabled = !busy,
                )
                JButton(
                    text = stringResource(R.string.inbox_ext_src_save),
                    onClick = {
                        val refToSave = checkedRef
                        val policyToSave = parsedPolicy
                        if (canSave && refToSave != null && policyToSave != null) {
                            busy = true
                            writeError = null
                            scope.launch {
                                try {
                                    val saved = api.saveBinding(
                                        ExternalBindingInput(
                                            externalRef = refToSave,
                                            targetKind = targetKind,
                                            targetId = targetId,
                                            policy = policyToSave,
                                        ),
                                    )
                                    feedback?.notice(res.getString(R.string.inbox_ext_src_binding_saved), FeedbackStyle.Success)
                                    onSaved?.invoke(saved)
                                    onClose()
                                } catch (e: CancellationException) {
                                    throw e
                                } catch (e: Exception) {
                                    writeError = InboxExternalSourcesText.writeErrorText(res, e)
                                } finally {
                                    busy = false
                                }
                            }
                        }
                    },
                    modifier = Modifier.testTag("inbox-binding-save"),
                    size = JButtonSize.Medium,
                    enabled = canSave,
                    loading = busy,
                )
            }
        }
    }

    if (pickingTarget) {
        JActionSheet(
            actions = targetChoices.map { option ->
                JAction(
                    label = option.title,
                    checked = option.id == targetId,
                    onClick = { targetId = option.id },
                )
            },
            onDismiss = { pickingTarget = false },
            title = stringResource(if (targetKind == "direction") R.string.inbox_ext_src_direction else R.string.inbox_ext_src_todo),
        )
    }
}

@Composable
private fun InboxReferenceFields(
    value: ExternalReferenceDraft,
    sources: List<SourceChoice>,
    disabled: Boolean,
    onChange: (ExternalReferenceDraft) -> Unit,
) {
    val res = LocalResources.current
    var showDetails by remember { mutableStateOf(false) }
    var pickingSource by remember { mutableStateOf(false) }
    val provider = ExternalSourcesDraft.providerOf(value.provider)
    val currentKey = ExternalSourcesDraft.refKey(
        ExternalRef(
            provider = provider,
            channel = value.channel.takeIf { it.isNotEmpty() },
            container = value.container.takeIf { it.id.isNotEmpty() },
            item = value.item.takeIf { it.id.isNotEmpty() },
        ),
    )
    val current = sources.firstOrNull { ExternalSourcesDraft.refKey(it.ref) == currentKey }
    val changeChannel: (String, String) -> Unit = { nextProvider, nextChannel ->
        if (ExternalSourcesDraft.providerOf(nextProvider) == provider) {
            onChange(value.copy(provider = nextProvider, channel = nextChannel))
        } else {
            val fresh = ExternalSourcesDraft.referenceDraft(ExternalRef(provider = ExternalSourcesDraft.providerOf(nextProvider)))
            onChange(fresh.copy(provider = nextProvider, scope = value.scope))
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSectionHeader(stringResource(R.string.inbox_ext_src_source))
        if (sources.isNotEmpty()) {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.inbox_ext_src_inbox_source),
                    value = current?.label ?: stringResource(R.string.inbox_ext_src_manual_source),
                    enabled = !disabled,
                    onClick = { pickingSource = true },
                )
            }
        }
        Text(text = stringResource(R.string.inbox_ext_src_scope), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            listOf(
                ExternalReferenceScope.Channel to stringResource(R.string.inbox_ext_src_scope_channel),
                ExternalReferenceScope.Container to InboxExternalSourcesText.containerScopeLabel(res, value),
                ExternalReferenceScope.Item to InboxExternalSourcesText.itemScopeLabel(res, value),
            ).forEach { (scope, label) ->
                JChip(
                    text = label,
                    selected = value.scope == scope,
                    onClick = if (disabled) null else ({
                        if (scope != ExternalReferenceScope.Channel) showDetails = true
                        onChange(value.copy(scope = scope))
                    }),
                )
            }
        }
        if (current == null) {
            InboxChannelRefInputs(value.provider, value.channel, disabled, changeChannel)
        }
        if (current != null || value.scope != ExternalReferenceScope.Channel) {
            val configured = current != null || value.container.id.isNotEmpty() || value.item.id.isNotEmpty()
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.inbox_ext_src_advanced_source),
                    trailing = if (configured) ({ JTag(stringResource(R.string.inbox_ext_src_advanced_configured)) }) else null,
                    leadingIcon = if (showDetails) PersonaIcons.collapse else PersonaIcons.expand,
                    chevron = false,
                    enabled = !disabled,
                    onClick = { showDetails = !showDetails },
                )
            }
            if (showDetails) {
                if (current != null) InboxChannelRefInputs(value.provider, value.channel, disabled, changeChannel)
                if (value.scope != ExternalReferenceScope.Channel) {
                    InboxNodeInputs(
                        node = value.container,
                        kinds = ExternalSourcesDraft.containerKinds(provider),
                        isContainer = true,
                        optional = provider == "mail" && value.scope == ExternalReferenceScope.Item,
                        disabled = disabled,
                        onChange = { onChange(value.copy(container = it)) },
                    )
                }
                if (value.scope == ExternalReferenceScope.Item) {
                    InboxNodeInputs(
                        node = value.item,
                        kinds = ExternalSourcesDraft.itemKinds(provider),
                        isContainer = false,
                        optional = false,
                        disabled = disabled,
                        onChange = { onChange(value.copy(item = it)) },
                    )
                }
            }
        }
    }

    if (pickingSource) {
        val actions = buildList {
            add(
                JAction(
                    label = stringResource(R.string.inbox_ext_src_manual_source),
                    checked = current == null,
                    onClick = { showDetails = false; onChange(ExternalSourcesDraft.referenceDraft(null)) },
                ),
            )
            sources.forEach { choice ->
                add(
                    JAction(
                        label = choice.label,
                        checked = current != null && ExternalSourcesDraft.refKey(current.ref) == ExternalSourcesDraft.refKey(choice.ref),
                        onClick = { showDetails = false; onChange(ExternalSourcesDraft.referenceDraft(choice.ref)) },
                    ),
                )
            }
        }
        JActionSheet(actions = actions, onDismiss = { pickingSource = false }, title = stringResource(R.string.inbox_ext_src_inbox_source))
    }
}

@Composable
private fun InboxChannelRefInputs(
    provider: String,
    channel: String,
    disabled: Boolean,
    onChange: (String, String) -> Unit,
) {
    val kind = ExternalSourcesDraft.providerOf(provider)
    val channelLabelRes = if (kind == "github") R.string.inbox_ext_src_github_instance else R.string.inbox_ext_src_channel
    JTextField(
        value = provider,
        onValueChange = { onChange(it, channel) },
        modifier = Modifier.fillMaxWidth(),
        label = stringResource(R.string.inbox_ext_src_provider),
        singleLine = true,
        enabled = !disabled,
    )
    JTextField(
        value = channel,
        onValueChange = { onChange(provider, it) },
        modifier = Modifier.fillMaxWidth(),
        label = stringResource(channelLabelRes),
        placeholder = if (kind == "mail") null else stringResource(R.string.inbox_ext_src_default_channel),
        singleLine = true,
        enabled = !disabled,
    )
}

@Composable
private fun InboxNodeInputs(
    node: ExternalNode,
    kinds: List<String>,
    isContainer: Boolean,
    optional: Boolean,
    disabled: Boolean,
    onChange: (ExternalNode) -> Unit,
) {
    val res = LocalResources.current
    val idLabelRes = when {
        node.kind == "repository" -> R.string.inbox_ext_src_repository_path
        node.kind == "issue" || node.kind == "pull_request" -> R.string.inbox_ext_src_number
        isContainer -> R.string.inbox_ext_src_container_id
        else -> R.string.inbox_ext_src_item_id
    }
    val typeLabelRes = if (isContainer) R.string.inbox_ext_src_container_type else R.string.inbox_ext_src_item_type
    if (kinds.size > 1) {
        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            kinds.forEach { k ->
                JChip(
                    text = InboxExternalSourcesText.nodeLabel(res, k),
                    selected = node.kind == k,
                    onClick = if (disabled) null else ({ onChange(node.copy(kind = k)) }),
                )
            }
        }
    } else if (kinds.isEmpty()) {
        JTextField(
            value = node.kind,
            onValueChange = { onChange(node.copy(kind = it)) },
            modifier = Modifier.fillMaxWidth(),
            label = stringResource(typeLabelRes),
            singleLine = true,
            enabled = !disabled,
        )
    }
    JTextField(
        value = node.id,
        onValueChange = { onChange(node.copy(id = it)) },
        modifier = Modifier.fillMaxWidth(),
        label = stringResource(idLabelRes),
        placeholder = if (optional) stringResource(R.string.inbox_ext_src_optional) else null,
        singleLine = true,
        enabled = !disabled,
        keyboardOptions = if (idLabelRes == R.string.inbox_ext_src_number) KeyboardOptions(keyboardType = KeyboardType.Number) else KeyboardOptions.Default,
    )
}

@Composable
private fun InboxDestinationFields(
    targetKind: String,
    targetId: String,
    choices: List<InboxTargetOption>,
    loading: Boolean,
    error: String?,
    disabled: Boolean,
    onSelectKind: (String) -> Unit,
    onPickTarget: () -> Unit,
    onRetry: () -> Unit,
) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        JSectionHeader(stringResource(R.string.inbox_ext_src_destination))
        Text(text = stringResource(R.string.inbox_ext_src_target_kind), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            JChip(
                text = stringResource(R.string.inbox_ext_src_direction),
                selected = targetKind == "direction",
                onClick = if (disabled) null else ({ onSelectKind("direction") }),
            )
            JChip(
                text = stringResource(R.string.inbox_ext_src_todo),
                selected = targetKind == "todo",
                onClick = if (disabled) null else ({ onSelectKind("todo") }),
            )
        }
        val selectedLabel = choices.firstOrNull { it.id == targetId }?.title ?: stringResource(R.string.inbox_ext_src_pick_target)
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(if (targetKind == "direction") R.string.inbox_ext_src_direction else R.string.inbox_ext_src_todo),
                value = selectedLabel,
                enabled = !disabled && choices.isNotEmpty(),
                modifier = Modifier.testTag("inbox-binding-target-picker"),
                onClick = onPickTarget,
            )
        }
        if (error != null) {
            JNotice(text = error, status = Status.NeedsYou, actionLabel = stringResource(R.string.inbox_retry), onAction = onRetry)
        } else if (loading) {
            JLoading()
        }
    }
}

@Composable
private fun InboxPolicyChoice(
    label: String,
    value: String,
    options: List<String>,
    inherited: String?,
    originText: String?,
    disabled: Boolean,
    onChange: (String) -> Unit,
) {
    val res = LocalResources.current
    val hint = when {
        value.isEmpty() && !inherited.isNullOrBlank() && !originText.isNullOrBlank() ->
            "${InboxExternalSourcesText.policyOptionLabel(res, inherited)} · $originText"
        value.isEmpty() && !inherited.isNullOrBlank() ->
            InboxExternalSourcesText.policyOptionLabel(res, inherited)
        else -> originText
    }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(text = label, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JChip(
                text = stringResource(R.string.inbox_ext_src_inherit),
                selected = value.isEmpty(),
                onClick = if (disabled) null else ({ onChange("") }),
            )
            options.forEach { option ->
                JChip(
                    text = InboxExternalSourcesText.policyOptionLabel(res, option),
                    selected = value == option,
                    onClick = if (disabled) null else ({ onChange(option) }),
                )
            }
        }
        hint?.takeIf { it.isNotBlank() }?.let {
            Text(text = it, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
        }
    }
}

@Composable
private fun InboxPolicyFields(
    value: ExternalPolicyDraft,
    baseline: ExternalPolicyBaseline?,
    disabled: Boolean,
    onChange: (ExternalPolicyDraft) -> Unit,
) {
    val res = LocalResources.current
    var showAdvanced by remember { mutableStateOf(false) }

    fun originText(field: String, overridden: Boolean): String? {
        val source = if (overridden) "binding" else baseline?.provenance?.originFor(field)?.source
        return source?.takeIf { it.isNotBlank() }?.let { InboxExternalSourcesText.policyOriginLabel(res, it) }
    }

    val useInterval = ExternalSourcesDraft.allowsInterval(value.mode)
    val hasInheritedFilter = value.filter == ExternalPolicyFilterMode.Inherit &&
        baseline?.policy?.preFilter?.hasTerms() == true

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        JSectionHeader(stringResource(R.string.inbox_ext_src_policy))
        InboxPolicyChoice(
            label = stringResource(R.string.inbox_ext_src_mode),
            value = value.mode,
            options = ExternalSourcesDraft.FORWARD_MODES,
            inherited = baseline?.policy?.mode,
            originText = originText("mode", value.mode.isNotEmpty()),
            disabled = disabled,
            onChange = { onChange(value.copy(mode = it)) },
        )
        JTextField(
            value = if (useInterval) value.interval else "",
            onValueChange = { onChange(value.copy(interval = it)) },
            modifier = Modifier.fillMaxWidth().testTag("inbox-binding-interval"),
            label = stringResource(R.string.inbox_ext_src_interval),
            placeholder = baseline?.policy?.digestIntervalMinutes?.toString()
                ?: stringResource(R.string.inbox_ext_src_inherit),
            supportingText = if (useInterval) {
                originText("digest_interval_minutes", value.interval.isNotEmpty())
                    ?: stringResource(R.string.inbox_ext_src_interval_hint)
            } else {
                stringResource(R.string.inbox_ext_src_interval_hint)
            },
            singleLine = true,
            enabled = !disabled && useInterval,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
        )
        InboxPolicyChoice(
            label = stringResource(R.string.inbox_ext_src_role),
            value = value.role,
            options = ExternalSourcesDraft.ACTION_ROLES,
            inherited = baseline?.policy?.actionRole,
            originText = originText("action_role", value.role.isNotEmpty()),
            disabled = disabled,
            onChange = { onChange(value.copy(role = it)) },
        )
        InboxPolicyChoice(
            label = stringResource(R.string.inbox_ext_src_new_item),
            value = value.newItem,
            options = ExternalSourcesDraft.NEW_ITEM_POLICIES,
            inherited = baseline?.policy?.newItemPolicy,
            originText = originText("new_item_policy", value.newItem.isNotEmpty()),
            disabled = disabled,
            onChange = { onChange(value.copy(newItem = it)) },
        )
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.inbox_ext_src_advanced_filters),
                trailing = if (value.filter == ExternalPolicyFilterMode.Replace || hasInheritedFilter) {
                    { JTag(stringResource(R.string.inbox_ext_src_advanced_configured)) }
                } else null,
                leadingIcon = if (showAdvanced) PersonaIcons.collapse else PersonaIcons.expand,
                chevron = false,
                enabled = !disabled,
                onClick = { showAdvanced = !showAdvanced },
            )
        }
        if (showAdvanced) {
            InboxPolicyFilterEditor(
                value = value,
                inheritedFilter = baseline?.policy?.preFilter,
                origin = originText("pre_filter", value.filter == ExternalPolicyFilterMode.Replace),
                disabled = disabled,
                onChange = onChange,
            )
        }
    }
}

@Composable
private fun InboxPolicyFilterEditor(
    value: ExternalPolicyDraft,
    inheritedFilter: ExternalPreFilter?,
    origin: String?,
    disabled: Boolean,
    onChange: (ExternalPolicyDraft) -> Unit,
) {
    val res = LocalResources.current
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Text(text = stringResource(R.string.inbox_ext_src_filter), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            JChip(
                text = stringResource(R.string.inbox_ext_src_inherit),
                selected = value.filter == ExternalPolicyFilterMode.Inherit,
                onClick = if (disabled) null else ({ onChange(value.copy(filter = ExternalPolicyFilterMode.Inherit)) }),
            )
            JChip(
                text = stringResource(R.string.inbox_ext_src_filter_custom),
                selected = value.filter == ExternalPolicyFilterMode.Replace,
                onClick = if (disabled) null else ({ onChange(value.copy(filter = ExternalPolicyFilterMode.Replace)) }),
            )
        }
        origin?.takeIf { it.isNotBlank() }?.let {
            Text(text = it, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
        }
        if (value.filter == ExternalPolicyFilterMode.Inherit) {
            val active = ExternalSourcesDraft.FILTER_FIELDS.filter { inheritedFilter?.termsFor(it).orEmpty().isNotEmpty() }
            if (inheritedFilter != null && active.isEmpty()) {
                Text(text = stringResource(R.string.inbox_ext_src_no_filter), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
            } else {
                active.forEach { field ->
                    val summary = "${InboxExternalSourcesText.filterFieldLabel(res, field)}: ${inheritedFilter?.termsFor(field).orEmpty().joinToString(" · ")}"
                    Text(text = summary, style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
                }
            }
        } else {
            Text(text = stringResource(R.string.inbox_ext_src_filter_hint), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3)
            ExternalSourcesDraft.FILTER_FIELDS.forEach { field ->
                JTextField(
                    value = value.fieldValue(field),
                    onValueChange = { onChange(value.withField(field, it)) },
                    modifier = Modifier.fillMaxWidth(),
                    label = InboxExternalSourcesText.filterFieldLabel(res, field),
                    singleLine = false,
                    minLines = 2,
                    maxLines = 4,
                    enabled = !disabled,
                )
            }
        }
    }
}
