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
import kotlinx.coroutines.launch
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.domain.externalsources.ChannelChoice
import persona.core.domain.externalsources.ExternalPolicyDraft
import persona.core.domain.externalsources.ExternalSourcesDraft

/**
 * Sheet for reading and updating channel-level default external source policies
 * (aligned with `web/src/features/external-sources/ChannelDefaultsDialog.tsx`).
 */
@Composable
internal fun ChannelDefaultsDialog(
    api: ExternalSourcesApi,
    fixedProvider: String? = null,
    fixedChannel: String? = null,
    channels: List<ChannelChoice>,
    onClose: () -> Unit,
    onSaved: ((ExternalRef, ExternalPolicy) -> Unit)? = null,
) {
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val scope = rememberCoroutineScope()

    val first = channels.firstOrNull()?.ref
    var provider by remember(fixedProvider, first) { mutableStateOf(fixedProvider ?: first?.provider.orEmpty()) }
    var channel by remember(fixedChannel, first) { mutableStateOf(fixedChannel ?: first?.channel.orEmpty()) }
    var editingScope by remember { mutableStateOf<String?>(null) }
    var editingDraft by remember { mutableStateOf<ExternalPolicyDraft?>(null) }
    var pickingChannel by remember { mutableStateOf(false) }

    var attempt by remember { mutableIntStateOf(0) }
    var loading by remember { mutableStateOf(false) }
    var readError by remember { mutableStateOf<String?>(null) }
    var savedData by remember { mutableStateOf<ExternalScopedPolicy?>(null) }
    var busy by remember { mutableStateOf(false) }
    var writeError by remember { mutableStateOf<String?>(null) }

    val ref = ExternalSourcesDraft.channelInput(provider, channel)
    val refScope = ref?.let { ExternalSourcesDraft.refKey(it) }.orEmpty()
    val refWire = ref?.toWireJson()?.toString().orEmpty()

    LaunchedEffect(api, refWire, attempt) {
        if (ref == null) {
            loading = false
            readError = null
            savedData = null
            return@LaunchedEffect
        }
        loading = true
        readError = null
        savedData = null
        try {
            savedData = api.readPolicy(ref)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            readError = ExternalSourcesText.writeErrorText(res, e)
        } finally {
            loading = false
        }
    }

    val original = ExternalSourcesDraft.policyDraft(savedData?.policy)
    val draft = if (editingScope == refScope && editingDraft != null) editingDraft!! else original
    val setDraft: (ExternalPolicyDraft) -> Unit = { next ->
        editingScope = refScope
        editingDraft = next
    }
    val parsedPolicy = ExternalSourcesDraft.policyInput(draft)
    val dirty = original != draft
    val canSave = !busy && savedData != null && dirty && parsedPolicy != null

    val moveChannel: (String, String) -> Unit = { nextProvider, nextChannel ->
        provider = nextProvider
        channel = nextChannel
        editingScope = null
        editingDraft = null
        writeError = null
    }

    val close: () -> Unit = { if (!busy) onClose() }

    val save: () -> Unit = {
        val kept = savedData
        val policy = parsedPolicy
        if (canSave) {
            busy = true
            writeError = null
            scope.launch {
                try {
                    api.savePolicy(kept!!.externalRef, policy!!)
                    feedback?.notice(res.getString(R.string.settings_ext_src_defaults_saved), FeedbackStyle.Success)
                    onSaved?.invoke(kept.externalRef, policy)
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
        title = stringResource(R.string.settings_ext_src_channel_defaults),
        dismissible = !busy,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .padding(bottom = Tokens.Space.m)
                .testTag("channel-defaults-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Text(
                text = stringResource(R.string.settings_ext_src_channel_hint),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink2,
            )
            if (fixedChannel != null && ref != null) {
                Text(
                    text = ExternalSourcesText.externalRefLabel(res, ref),
                    style = PersonaTheme.type.bodyStrong,
                    color = PersonaTheme.palette.ink,
                )
            } else {
                if (channels.isNotEmpty()) {
                    val matched = channels.firstOrNull { ExternalSourcesDraft.refKey(it.ref) == refScope }
                    JGroupItem(GroupPosition.Single) {
                        JRow(
                            title = stringResource(R.string.settings_ext_src_channel_choice),
                            value = matched?.label ?: stringResource(R.string.settings_ext_src_manual_source),
                            enabled = !busy,
                            onClick = { pickingChannel = true },
                        )
                    }
                }
                ChannelRefFields(
                    provider = provider,
                    channel = channel,
                    onChange = moveChannel,
                    fixedProvider = fixedProvider != null,
                    disabled = busy,
                )
            }
            if (loading) {
                JLoading()
            }
            readError?.let { err ->
                JNotice(
                    text = err,
                    status = Status.NeedsYou,
                    actionLabel = stringResource(R.string.settings_ext_src_retry),
                    onAction = { attempt++ },
                )
            }
            if (savedData != null) {
                PolicyFields(
                    value = draft,
                    onChange = setDraft,
                    baseline = ExternalSourcesDraft.CHANNEL_BASELINE,
                    overrideSource = "channel",
                    disabled = busy,
                )
                if (parsedPolicy != null && !parsedPolicy.isEmpty) {
                    JButton(
                        text = stringResource(R.string.settings_ext_src_reset_defaults),
                        onClick = { setDraft(ExternalSourcesDraft.EMPTY_POLICY_DRAFT) },
                        modifier = Modifier.testTag("channel-defaults-reset"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Medium,
                        enabled = !busy,
                    )
                }
            }
            val alertText = writeError ?: if (parsedPolicy == null) stringResource(R.string.settings_ext_src_invalid_policy) else null
            alertText?.let { err ->
                JInlineStatus(text = err, tone = InlineTone.Failed, modifier = Modifier.testTag("channel-defaults-error"))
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
                    modifier = Modifier.testTag("channel-defaults-save"),
                    size = JButtonSize.Medium,
                    enabled = canSave,
                    loading = busy,
                )
            }
        }
    }

    if (pickingChannel) {
        val actions = buildList {
            channels.forEach { choice ->
                add(
                    JAction(
                        label = choice.label,
                        checked = ExternalSourcesDraft.refKey(choice.ref) == refScope,
                        onClick = { moveChannel(choice.ref.provider, choice.ref.channel.orEmpty()) },
                    ),
                )
            }
            add(
                JAction(
                    label = stringResource(R.string.settings_ext_src_manual_source),
                    checked = channels.none { ExternalSourcesDraft.refKey(it.ref) == refScope },
                    onClick = { moveChannel(fixedProvider.orEmpty(), "") },
                ),
            )
        }
        JActionSheet(
            actions = actions,
            onDismiss = { pickingChannel = false },
            title = stringResource(R.string.settings_ext_src_channel_choice),
        )
    }
}
