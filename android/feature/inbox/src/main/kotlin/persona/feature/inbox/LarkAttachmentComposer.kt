package persona.feature.inbox

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.ext.SdkExtensions
import android.provider.MediaStore
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContract
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.contracts.api.LarkAttachmentKind
import persona.core.contracts.api.LarkAttachmentLimits
import persona.core.contracts.api.LarkAttachmentRoute
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JChip
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSpinner
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/**
 * Photo picker contract sized to remaining Feishu batch room (up to 4). Uses single-pick when room is 1 because
 * [ActivityResultContracts.PickMultipleVisualMedia] requires `maxItems >= 2`.
 */
internal class LarkPickVisualMedia : ActivityResultContract<Pair<PickVisualMediaRequest, Int>, List<@JvmSuppressWildcards Uri>>() {
    private val single = ActivityResultContracts.PickVisualMedia()
    private val parser = ActivityResultContracts.PickMultipleVisualMedia(2)

    override fun createIntent(context: Context, input: Pair<PickVisualMediaRequest, Int>): Intent {
        val (request, room) = input
        if (room <= 1) return single.createIntent(context, request)
        val maxLimit = runCatching {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU ||
                (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R && SdkExtensions.getExtensionVersion(Build.VERSION_CODES.R) >= 2)
            ) MediaStore.getPickImagesMaxLimit().coerceAtLeast(2)
            else LarkAttachmentLimits.MAX_BATCH
        }.getOrDefault(LarkAttachmentLimits.MAX_BATCH)
        return ActivityResultContracts.PickMultipleVisualMedia(room.coerceIn(2, maxLimit)).createIntent(context, request)
    }

    override fun parseResult(resultCode: Int, intent: Intent?): List<Uri> = parser.parseResult(resultCode, intent)
}

/** Remembers a scoped [LarkAttachmentDraftController] and cleans up any unsubmitted temp files on dispose. */
@Composable
internal fun rememberLarkAttachmentController(scopeKey: Any): LarkAttachmentDraftController {
    val controller = remember(scopeKey) { LarkAttachmentDraftController() }
    DisposableEffect(controller) {
        onDispose { controller.clearAll() }
    }
    return controller
}

/**
 * Leading attachment entry button + picker sheet for the Feishu chat and thread composers.
 * Checks hub feature gates before opening pickers so older Persona servers surface a clear upgrade prompt.
 */
@Composable
internal fun LarkAttachmentPickerButton(
    controller: LarkAttachmentDraftController,
    route: LarkAttachmentRoute,
    enabled: Boolean,
    alternateSender: Boolean,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val hubFeatures = LocalHubFeatures.current
    val scope = rememberCoroutineScope()
    val attachmentState by controller.state.collectAsStateWithLifecycle()
    var showSheet by remember { mutableStateOf(false) }

    val photoLauncher = rememberLauncherForActivityResult(LarkPickVisualMedia()) { uris ->
        if (uris.isNotEmpty()) {
            scope.launch { controller.stageUris(context, uris, preferImage = true, resources = resources) }
        }
    }
    val fileLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        if (uris.isNotEmpty()) {
            scope.launch { controller.stageUris(context, uris, preferImage = false, resources = resources) }
        }
    }

    JIconButton(
        icon = PersonaIcons.add,
        contentDescription = stringResource(R.string.inbox_lark_attach_add),
        onClick = {
            when {
                alternateSender -> controller.showNotice(resources.getString(R.string.inbox_lark_attach_native_only))
                !LarkAttachmentLimits.attachmentsSupported(hubFeatures) ->
                    controller.showNotice(resources.getString(R.string.inbox_lark_attach_upgrade))
                !LarkAttachmentLimits.routeAllowed(route, hubFeatures) ->
                    controller.showNotice(resources.getString(R.string.inbox_lark_attach_quote_unsupported))
                else -> showSheet = true
            }
        },
        modifier = modifier.testTag("lark.attach.button"),
        enabled = enabled && attachmentState.canAddMore && !alternateSender,
    )

    if (showSheet) {
        LarkAttachmentPickerSheet(
            onDismiss = { showSheet = false },
            onPickPhotos = {
                showSheet = false
                val room = attachmentState.roomLeft
                if (room > 0) {
                    try {
                        photoLauncher.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly) to room)
                    } catch (_: Exception) {
                        controller.showNotice(resources.getString(R.string.inbox_lark_attach_picker_unavailable))
                    }
                }
            },
            onPickFiles = {
                showSheet = false
                if (attachmentState.roomLeft > 0) {
                    try {
                        fileLauncher.launch(arrayOf("*/*"))
                    } catch (_: Exception) {
                        controller.showNotice(resources.getString(R.string.inbox_lark_attach_picker_unavailable))
                    }
                }
            },
        )
    }
}

/** Bottom action sheet offering Photos and Files selection using design-system tokens and icons. */
@Composable
internal fun LarkAttachmentPickerSheet(
    onDismiss: () -> Unit,
    onPickPhotos: () -> Unit,
    onPickFiles: () -> Unit,
) {
    JActionSheet(
        title = stringResource(R.string.inbox_lark_attach_sheet_title),
        onDismiss = onDismiss,
        actions = listOf(
            JAction(
                label = stringResource(R.string.inbox_lark_attach_photos),
                icon = PersonaIcons.photo,
                subtitle = stringResource(R.string.inbox_lark_attach_photos_hint),
                onClick = onPickPhotos,
            ),
            JAction(
                label = stringResource(R.string.inbox_lark_attach_files),
                icon = PersonaIcons.file,
                subtitle = stringResource(R.string.inbox_lark_attach_files_hint),
                onClick = onPickFiles,
            ),
        ),
    )
}

/**
 * Accessory tray rendered above the Feishu input field when attachments are staged, preparing, sending, or in error.
 */
@Composable
internal fun LarkAttachmentAccessory(
    state: LarkAttachmentDraftState,
    alternateSender: Boolean,
    onRemove: (String) -> Unit,
    onDismissNotice: () -> Unit,
    onCheckChat: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val hasContent = state.items.isNotEmpty() || state.stagingCount > 0 || state.sending || state.notice != null
    if (!hasContent) return
    Column(
        modifier = modifier.fillMaxWidth().padding(bottom = Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (state.items.isNotEmpty()) {
            LarkAttachmentPreviewTray(
                items = state.items,
                locked = state.sending,
                onRemove = onRemove,
            )
        }
        if (state.stagingCount > 0) {
            JChip(stringResource(R.string.inbox_lark_attach_preparing), status = Status.Working)
        }
        if (state.sending) {
            JChip(stringResource(R.string.inbox_lark_attach_sending), status = Status.Working)
        }
        if (alternateSender && state.items.isNotEmpty()) {
            JNotice(stringResource(R.string.inbox_lark_attach_native_only), status = Status.NeedsYou)
        } else {
            state.notice?.let { message ->
                JNotice(
                    text = message,
                    status = Status.NeedsYou,
                    actionLabel = stringResource(
                        if (state.hasUnknownFile) R.string.inbox_lark_attach_check else R.string.inbox_lark_attach_dismiss,
                    ),
                    onAction = if (state.hasUnknownFile) onCheckChat else onDismissNotice,
                )
            }
        }
    }
}

/** Horizontal preview strip of staged images and files, fitting cleanly on 360dp narrow screens. */
@Composable
internal fun LarkAttachmentPreviewTray(
    items: List<LarkStagedAttachment>,
    locked: Boolean,
    onRemove: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    Row(
        modifier = modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .testTag("lark.attach.tray"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        items.forEach { item ->
            when (item.kind) {
                LarkAttachmentKind.Image -> LarkStagedImageCard(item = item, locked = locked, onRemove = { onRemove(item.id) })
                LarkAttachmentKind.File -> LarkStagedFileCard(item = item, locked = locked, onRemove = { onRemove(item.id) })
            }
        }
    }
}

@Composable
private fun LarkStagedImageCard(
    item: LarkStagedAttachment,
    locked: Boolean,
    onRemove: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = RoundedCornerShape(Tokens.Radius.control)
    val borderColor = if (item.error != null) palette.danger.dot else palette.line
    val removeLabel = stringResource(R.string.inbox_lark_attach_remove, item.name)
    Box(
        modifier = Modifier
            .size(Tokens.Size.box64)
            .clip(shape)
            .background(palette.surfaceStrong)
            .border(Tokens.Size.line, borderColor, shape)
            .testTag("lark.attach.item.${item.id}"),
        contentAlignment = Alignment.Center,
    ) {
        if (item.thumbnail != null) {
            Image(
                bitmap = item.thumbnail,
                contentDescription = item.name,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize(),
            )
        } else {
            JIcon(
                icon = PersonaIcons.photo,
                contentDescription = item.name,
                size = Tokens.Size.icon,
                tint = palette.ink2,
            )
        }
        if (item.sending) {
            Box(
                modifier = Modifier.fillMaxSize().background(palette.scrim),
                contentAlignment = Alignment.Center,
            ) {
                JSpinner(
                    Modifier.size(Tokens.Size.iconXS),
                    color = Tokens.Common.Dark.onCountBadge,
                    stroke = Tokens.Android.Size.spinnerStroke,
                )
            }
        } else if (!locked) {
            Box(
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(Tokens.Space.xs)
                    .size(Tokens.Size.iconXS)
                    .clip(CircleShape)
                    .background(palette.surfaceOpaque)
                    .border(Tokens.Size.hairline, palette.line, CircleShape)
                    .clickable(role = Role.Button, onClick = onRemove)
                    .semantics { contentDescription = removeLabel }
                    .testTag("lark.attach.remove.${item.id}"),
                contentAlignment = Alignment.Center,
            ) {
                JIcon(icon = PersonaIcons.close, contentDescription = null, size = Tokens.Size.markXS, tint = palette.ink)
            }
        }
    }
}

@Composable
private fun LarkStagedFileCard(
    item: LarkStagedAttachment,
    locked: Boolean,
    onRemove: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shape = RoundedCornerShape(Tokens.Radius.control)
    val borderColor = if (item.error != null) palette.danger.dot else palette.line
    val removeLabel = stringResource(R.string.inbox_lark_attach_remove, item.name)
    Row(
        modifier = Modifier
            .height(Tokens.Size.box64)
            .widthIn(min = Tokens.Size.box120, max = Tokens.Size.box150)
            .clip(shape)
            .background(palette.surfaceStrong)
            .border(Tokens.Size.line, borderColor, shape)
            .padding(horizontal = Tokens.Space.sm, vertical = Tokens.Space.xs)
            .testTag("lark.attach.item.${item.id}"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
    ) {
        JIcon(
            icon = if (item.error != null) PersonaIcons.error else PersonaIcons.file,
            contentDescription = null,
            size = Tokens.Size.iconXS,
            tint = if (item.error != null) palette.danger.dot else palette.ink2,
        )
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = item.name,
                style = PersonaTheme.type.caption,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Text(
                text = formatLarkAttachmentSize(item.size),
                style = PersonaTheme.type.micro,
                color = palette.ink3,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (item.sending) {
            JSpinner(Modifier.size(Tokens.Size.markS), stroke = Tokens.Android.Size.spinnerStroke)
        } else if (!locked) {
            Box(
                modifier = Modifier
                    .size(Tokens.Size.iconXS)
                    .clip(CircleShape)
                    .clickable(role = Role.Button, onClick = onRemove)
                    .semantics { contentDescription = removeLabel }
                    .testTag("lark.attach.remove.${item.id}"),
                contentAlignment = Alignment.Center,
            ) {
                JIcon(icon = PersonaIcons.close, contentDescription = null, size = Tokens.Size.markS, tint = palette.ink2)
            }
        }
    }
}
