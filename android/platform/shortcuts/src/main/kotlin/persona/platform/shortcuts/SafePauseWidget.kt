package persona.platform.shortcuts

import android.content.Context
import androidx.annotation.DrawableRes
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.text.TextStyle as ComposeTextStyle
import androidx.compose.ui.unit.Dp
import androidx.glance.ColorFilter
import androidx.glance.GlanceId
import androidx.glance.GlanceModifier
import androidx.glance.Image
import androidx.glance.ImageProvider
import androidx.glance.LocalSize
import androidx.glance.action.Action
import androidx.glance.action.ActionParameters
import androidx.glance.action.clickable
import androidx.glance.appwidget.GlanceAppWidget
import androidx.glance.appwidget.GlanceAppWidgetReceiver
import androidx.glance.appwidget.SizeMode
import androidx.glance.appwidget.action.ActionCallback
import androidx.glance.appwidget.action.actionRunCallback
import androidx.glance.appwidget.appWidgetBackground
import androidx.glance.appwidget.cornerRadius
import androidx.glance.appwidget.provideContent
import androidx.glance.appwidget.updateAll
import androidx.glance.background
import androidx.glance.color.ColorProvider
import androidx.glance.layout.Alignment
import androidx.glance.layout.Box
import androidx.glance.layout.Column
import androidx.glance.layout.Row
import androidx.glance.layout.Spacer
import androidx.glance.layout.fillMaxSize
import androidx.glance.layout.fillMaxWidth
import androidx.glance.layout.height
import androidx.glance.layout.padding
import androidx.glance.layout.size
import androidx.glance.layout.width
import androidx.glance.text.FontWeight
import androidx.glance.text.Text
import androidx.glance.text.TextAlign
import androidx.glance.text.TextStyle
import androidx.glance.unit.ColorProvider as GlanceColor
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaType
import persona.core.designsystem.SystemSurfaces
import persona.core.designsystem.Tokens
import persona.platform.phonetools.control.SafePauseController
import persona.platform.phonetools.control.SafePauseStatus
import persona.platform.phonetools.control.SafePauseTapAction

internal enum class SafePauseWidgetVisualState {
    Normal,
    Paused,
}

internal enum class SafePauseWidgetLayoutMode {
    /** One cell: the shield and a short word. */
    Compact1x1,
    /** One row: shield, title and hint, and the action chip when there is room. */
    Wide2x1,
    /** Two rows or more: shield and chip on top, title and hint below. */
    Stacked,
}

internal data class SafePauseWidgetPresentation(
    val visualState: SafePauseWidgetVisualState,
    @param:StringRes val titleRes: Int,
    @param:StringRes val subtitleRes: Int,
    /** The one-cell widget's word, short enough for a single line. */
    @param:StringRes val shortTitleRes: Int,
    /** What a tap does, on the chip. */
    @param:StringRes val actionLabelRes: Int,
    @param:DrawableRes val iconRes: Int,
    val highlighted: Boolean,
    val action: SafePauseTapAction,
)

/**
 * Pure state mapping for [SafePauseWidget]:
 * - Paused -> Paused highlighted ("Safe Paused" / "Tap to restore") -> Restore.
 * - Anything else, Persona's accessibility on or already off -> Normal ("Safe Pause" / "Tap to pause") -> Pause.
 */
internal fun resolveSafePauseWidgetPresentation(status: SafePauseStatus): SafePauseWidgetPresentation =
    when (status.tapAction) {
        SafePauseTapAction.Restore -> SafePauseWidgetPresentation(
            visualState = SafePauseWidgetVisualState.Paused,
            titleRes = R.string.shortcuts_safe_pause_widget_paused_title,
            subtitleRes = if (status.switchesLeftOn.isEmpty()) R.string.shortcuts_safe_pause_widget_paused_subtitle
            else R.string.shortcuts_safe_pause_widget_paused_partial,
            shortTitleRes = R.string.shortcuts_safe_pause_widget_paused_short,
            actionLabelRes = R.string.shortcuts_safe_pause_widget_action_restore,
            iconRes = R.drawable.ic_widget_safe_paused,
            highlighted = true,
            action = SafePauseTapAction.Restore,
        )
        SafePauseTapAction.Pause -> SafePauseWidgetPresentation(
            visualState = SafePauseWidgetVisualState.Normal,
            titleRes = R.string.shortcuts_safe_pause_widget_label,
            subtitleRes = R.string.shortcuts_safe_pause_widget_subtitle_normal,
            shortTitleRes = R.string.shortcuts_safe_pause_widget_normal_short,
            actionLabelRes = R.string.shortcuts_safe_pause_widget_action_pause,
            iconRes = R.drawable.ic_widget_safe_pause,
            highlighted = false,
            action = SafePauseTapAction.Pause,
        )
    }

internal fun resolveSafePauseWidgetLayoutMode(widthDp: Float, heightDp: Float): SafePauseWidgetLayoutMode = when {
    widthDp >= SAFE_PAUSE_STACKED_MIN_DP && heightDp >= SAFE_PAUSE_STACKED_MIN_DP -> SafePauseWidgetLayoutMode.Stacked
    widthDp >= SAFE_PAUSE_WIDE_MIN_WIDTH_DP && widthDp > heightDp * 1.15f -> SafePauseWidgetLayoutMode.Wide2x1
    else -> SafePauseWidgetLayoutMode.Compact1x1
}

/** Whether a one-row widget [widthDp] wide also shows the action chip after the title. */
internal fun safePauseWidgetShowsChip(widthDp: Float, fontScale: Float = 1f): Boolean =
    widthDp >= SAFE_PAUSE_CHIP_MIN_WIDTH_DP * fontScale.coerceAtLeast(1f)

private const val SAFE_PAUSE_WIDE_MIN_WIDTH_DP = 104f
private const val SAFE_PAUSE_STACKED_MIN_DP = 110f
private const val SAFE_PAUSE_CHIP_MIN_WIDTH_DP = 230f
private const val SAFE_PAUSE_COMPACT_LABEL_MIN_DP = 68f

/**
 * Banking Safe Pause home-screen widget, resizable from one cell (1x1) through one row (2x1, 4x1) to a block (2x2).
 *
 * Opt-in widget-only surface designed to sit beside banking apps or inside the same home-screen folder:
 * - Normal state: the app's card with a filled shield-pause badge, "Safe Pause"; a tap turns off every selected switch
 *   ([SafePauseController.pause]).
 * - Paused state: the whole widget filled with the app's accent and a shield-check, "Safe Paused / Tap to restore";
 *   a tap puts the switches back as they were ([SafePauseController.restore]).
 */
class SafePauseWidget : GlanceAppWidget() {
    override val sizeMode: SizeMode = SizeMode.Exact

    override suspend fun provideGlance(context: Context, id: GlanceId) {
        val controller = SurfacesDependencies.of(context).safePause()
        val _ = controller.refresh()
        provideContent {
            val status by controller.status.collectAsState()
            val revision by WidgetLook.revision.collectAsState()
            val look = remember(revision) { WidgetLook.current(context) }
            val presentation = remember(status) { resolveSafePauseWidgetPresentation(status) }
            SafePauseWidgetContent(context, look, presentation)
        }
    }

    companion object {
        private const val TAG = "SafePauseWidget"
        private val refreshScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

        /** Redraws every placed Safe Pause widget asynchronously (no-op when none is placed). */
        fun refreshAsync(context: Context) {
            val appContext = context.applicationContext ?: context
            refreshScope.launch {
                refreshData(appContext)
            }
        }

        /** Redraws placed Safe Pause widgets for state changes. */
        suspend fun refreshData(context: Context) {
            refreshDataInternal(context)
        }

        internal suspend fun refreshDataInternal(
            context: Context,
            hasPlaced: (Context) -> Boolean = { hasPlacedAppWidgets(it, SafePauseWidgetReceiver::class.java) },
            updateAll: suspend (Context) -> Unit = { SafePauseWidget().updateAll(it) },
        ) {
            if (!hasPlaced(context)) return
            val appContext = context.applicationContext ?: context
            runWidgetUpdateSafely(TAG) { updateAll(appContext) }
        }

        /** Invalidates appearance tokens and redraws placed Safe Pause widgets when theme/style changes. */
        suspend fun refreshAppearance(context: Context) {
            refreshAppearanceInternal(context)
        }

        internal suspend fun refreshAppearanceInternal(
            context: Context,
            hasPlaced: (Context) -> Boolean = { hasPlacedAppWidgets(it, SafePauseWidgetReceiver::class.java) },
            updateAll: suspend (Context) -> Unit = { SafePauseWidget().updateAll(it) },
        ) {
            WidgetLook.invalidate()
            if (!hasPlaced(context)) return
            val appContext = context.applicationContext ?: context
            runWidgetUpdateSafely(TAG) { updateAll(appContext) }
        }
    }
}

/**
 * The widget's face for one [presentation] at the current [LocalSize]; [clickAction] is what a tap runs.
 * The whole widget is the tap target; the chip only names what the tap does.
 */
@Composable
internal fun SafePauseWidgetContent(
    context: Context,
    look: WidgetLook,
    presentation: SafePauseWidgetPresentation,
    clickAction: Action = actionRunCallback<SafePauseWidgetActionCallback>(),
) {
    val size = LocalSize.current
    val fontScale = context.resources.configuration.fontScale
    val layoutMode = resolveSafePauseWidgetLayoutMode(size.width.value, size.height.value)
    val colors = SafePauseWidgetColors.of(look, presentation.visualState)
    val type = SystemSurfaces.type(look.style)
    val container = GlanceModifier.fillMaxSize()
        .appWidgetBackground()
        .widgetCornerRadius()
        .background(colors.surface)
        .clickable(clickAction)

    when (layoutMode) {
        SafePauseWidgetLayoutMode.Compact1x1 -> SafePauseCompactContent(
            context = context,
            container = container,
            colors = colors,
            type = type,
            presentation = presentation,
            showLabel = size.height.value >= SAFE_PAUSE_COMPACT_LABEL_MIN_DP * fontScale.coerceAtLeast(1f),
        )
        SafePauseWidgetLayoutMode.Wide2x1 -> SafePauseWideContent(
            context = context,
            container = container,
            colors = colors,
            type = type,
            presentation = presentation,
            showChip = safePauseWidgetShowsChip(size.width.value, fontScale),
        )
        SafePauseWidgetLayoutMode.Stacked -> SafePauseStackedContent(
            context = context,
            container = container,
            colors = colors,
            type = type,
            presentation = presentation,
        )
    }
}

@Composable
private fun SafePauseCompactContent(
    context: Context,
    container: GlanceModifier,
    colors: SafePauseWidgetColors,
    type: PersonaType,
    presentation: SafePauseWidgetPresentation,
    showLabel: Boolean,
) {
    val title = context.getString(presentation.titleRes)
    Column(
        modifier = container.padding(Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        ShieldBadge(colors, presentation.iconRes, Tokens.Size.slimBar, Tokens.Size.iconXS, title)
        if (showLabel) {
            Spacer(GlanceModifier.height(Tokens.Space.xs))
            Text(
                text = context.getString(presentation.shortTitleRes),
                style = widgetText(type.caption, colors.title, bold = true).copy(textAlign = TextAlign.Center),
                maxLines = 1,
            )
        }
    }
}

@Composable
private fun SafePauseWideContent(
    context: Context,
    container: GlanceModifier,
    colors: SafePauseWidgetColors,
    type: PersonaType,
    presentation: SafePauseWidgetPresentation,
    showChip: Boolean,
) {
    val title = context.getString(presentation.titleRes)
    val subtitle = context.getString(presentation.subtitleRes)
    val gap = if (showChip) Tokens.Space.m else Tokens.Space.s
    Row(
        modifier = container.padding(horizontal = gap, vertical = Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        ShieldBadge(colors, presentation.iconRes, Tokens.Size.slimBar, Tokens.Size.iconXS, title)
        Spacer(GlanceModifier.width(gap))
        Column(GlanceModifier.defaultWeight()) {
            Text(text = title, style = widgetText(type.callout, colors.title, bold = true), maxLines = 1)
            Spacer(GlanceModifier.height(Tokens.Space.xxs))
            Text(text = subtitle, style = widgetText(type.caption, colors.subtitle), maxLines = if (showChip) 1 else 2)
        }
        if (showChip) {
            Spacer(GlanceModifier.width(Tokens.Space.s))
            ActionChip(colors, context.getString(presentation.actionLabelRes), type)
        }
    }
}

@Composable
private fun SafePauseStackedContent(
    context: Context,
    container: GlanceModifier,
    colors: SafePauseWidgetColors,
    type: PersonaType,
    presentation: SafePauseWidgetPresentation,
) {
    val title = context.getString(presentation.titleRes)
    val subtitle = context.getString(presentation.subtitleRes)
    Column(modifier = container.padding(Tokens.Space.m)) {
        Row(GlanceModifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            ShieldBadge(colors, presentation.iconRes, Tokens.Size.slimBar, Tokens.Size.iconXS, title)
            Spacer(GlanceModifier.defaultWeight())
            ActionChip(colors, context.getString(presentation.actionLabelRes), type)
        }
        Spacer(GlanceModifier.defaultWeight())
        Text(text = title, style = widgetText(type.headline, colors.title, bold = true), maxLines = 2)
        Spacer(GlanceModifier.height(Tokens.Space.xxs))
        Text(text = subtitle, style = widgetText(type.caption, colors.subtitle), maxLines = 2)
    }
}

@Composable
private fun ShieldBadge(
    colors: SafePauseWidgetColors,
    @DrawableRes iconRes: Int,
    boxSize: Dp,
    iconSize: Dp,
    contentDescription: String,
) {
    Box(
        modifier = GlanceModifier.size(boxSize)
            .cornerRadius(boxSize / 2)
            .background(colors.badge),
        contentAlignment = Alignment.Center,
    ) {
        Image(
            provider = ImageProvider(iconRes),
            contentDescription = contentDescription,
            modifier = GlanceModifier.size(iconSize),
            colorFilter = ColorFilter.tint(colors.icon),
        )
    }
}

/** A pill naming what a tap does ("Pause", "Restore"); not a separate target. */
@Composable
private fun ActionChip(colors: SafePauseWidgetColors, label: String, type: PersonaType) {
    Box(
        modifier = GlanceModifier
            .cornerRadius(Tokens.Size.wellXS / 2)
            .background(colors.chip)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.sm),
        contentAlignment = Alignment.Center,
    ) {
        Text(text = label, style = widgetText(type.caption, colors.chipText, bold = true), maxLines = 1)
    }
}

private fun widgetText(style: ComposeTextStyle, color: GlanceColor, bold: Boolean = false) = TextStyle(
    color = color,
    fontSize = style.fontSize,
    fontWeight = if (bold) FontWeight.Medium else FontWeight.Normal,
)

/**
 * The Safe Pause widget's colours for one state, day and night, from the same palettes as [WidgetLook]:
 * - Normal sits on the app's card like the other Persona widgets, its shield and chip in the accent.
 * - Paused fills the whole widget with the accent, words and shield in the accent's own on-colour, so "on" reads at a
 *   glance in light and dark alike.
 */
internal class SafePauseWidgetColors private constructor(
    val surface: GlanceColor,
    val badge: GlanceColor,
    val icon: GlanceColor,
    val title: GlanceColor,
    val subtitle: GlanceColor,
    val chip: GlanceColor,
    val chipText: GlanceColor,
) {
    companion object {
        fun of(look: WidgetLook, state: SafePauseWidgetVisualState): SafePauseWidgetColors {
            fun pair(pick: (PersonaPalette) -> Color): GlanceColor =
                ColorProvider(day = pick(look.lightPalette), night = pick(look.darkPalette))
            return when (state) {
                SafePauseWidgetVisualState.Normal -> SafePauseWidgetColors(
                    surface = pair { it.surfaceOpaque },
                    badge = pair { it.accentSoft.compositeOver(it.surfaceOpaque) },
                    icon = pair { it.accent },
                    title = pair { it.ink },
                    subtitle = pair { it.ink2 },
                    chip = pair { it.accent },
                    chipText = pair { it.onAccent },
                )
                SafePauseWidgetVisualState.Paused -> SafePauseWidgetColors(
                    surface = pair { it.accent },
                    badge = pair { it.onAccent.copy(alpha = PAUSED_WELL_ALPHA).compositeOver(it.accent) },
                    icon = pair { it.onAccent },
                    title = pair { it.onAccent },
                    subtitle = pair { it.onAccent.copy(alpha = PAUSED_HINT_ALPHA).compositeOver(it.accent) },
                    chip = pair { it.surfaceOpaque },
                    chipText = pair { it.accent.compositeOver(it.surfaceOpaque) },
                )
            }
        }

        /** The paused shield's well: the on-colour faintly over the accent. */
        private const val PAUSED_WELL_ALPHA = 0.22f
        /** The paused hint under the title: the on-colour, softened, still readable on the accent. */
        private const val PAUSED_HINT_ALPHA = 0.82f
    }
}

class SafePauseWidgetReceiver : GlanceAppWidgetReceiver() {
    override val glanceAppWidget: GlanceAppWidget = SafePauseWidget()
}

class SafePauseWidgetActionCallback : ActionCallback {
    override suspend fun onAction(
        context: Context,
        glanceId: GlanceId,
        parameters: ActionParameters,
    ) {
        val controller = SurfacesDependencies.of(context).safePause()
        val _ = handleSafePauseWidgetTap(
            controller = controller,
            refreshWidget = { SafePauseWidget.refreshData(context) },
        )
    }
}

internal suspend fun handleSafePauseWidgetTap(
    controller: SafePauseController,
    refreshWidget: suspend () -> Unit,
): SafePauseTapAction {
    val action = controller.refresh().tapAction
    val _ = controller.tap()
    refreshWidget()
    return action
}
