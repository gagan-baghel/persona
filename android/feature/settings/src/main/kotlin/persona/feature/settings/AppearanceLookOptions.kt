package persona.feature.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRadio
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.LocalTurnLoadingStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SurfaceTone
import persona.core.designsystem.TextSize
import persona.core.designsystem.ToneSwatch
import persona.core.designsystem.Tokens
import persona.core.designsystem.TurnLoadingIcon
import persona.core.designsystem.TurnLoadingLine
import persona.core.designsystem.TurnLoadingMark
import persona.core.designsystem.TurnLoadingStyle
import persona.core.designsystem.TurnLoadingSurface
import persona.core.designsystem.appDarkTheme

/**
 * Settings › Appearance › Tone (#32656, the web's Tone): two pickers, one for light and one for dark, each kept apart on
 * this phone. The tab of the appearance in use says so; it opens first. Each row shows the tone over the current style.
 */
@Composable
internal fun ToneOptions(store: AppStyleStore) {
    val tones by store.tones.collectAsState()
    val inUseDark = appDarkTheme()
    var dark by remember(inUseDark) { mutableStateOf(inUseDark) }
    fun label(isDark: Boolean): String = if (isDark) "dark" else "light"
    val lightLabel = stringResource(R.string.settings_tone_light_label)
    val darkLabel = stringResource(R.string.settings_tone_dark_label)
    val segments = listOf(false to lightLabel, true to darkLabel).map { (isDark, text) ->
        JSegment(if (isDark == inUseDark) stringResource(R.string.settings_tone_segment_in_use, text) else text)
    }
    JSectionHeader(stringResource(R.string.settings_tone))
    JSegmented(segments, if (dark) 1 else 0, { dark = it == 1 }, Modifier.testTag("settings-tone-scheme"))
    Spacer(Modifier.height(Tokens.Space.s))
    val chosen = tones.of(dark)
    Column(Modifier.testTag("settings-tone-${label(dark)}")) {
        SurfaceTone.entries.forEachIndexed { index, tone ->
            JGroupItem(GroupPosition.of(index, SurfaceTone.entries.size)) {
                JRow(tone.label, Modifier.testTag("settings-tone-${label(dark)}-${tone.key}"), chevron = false,
                    leading = { ToneSwatch(tone, dark) },
                    onClick = { store.setTone(dark, tone) },
                    selected = tone == chosen,
                    trailing = { JRadio(tone == chosen, null) })
            }
        }
    }
    SettingsCaption(stringResource(R.string.settings_tone_hint), Modifier.padding(vertical = Tokens.Space.s))
}

/** Settings › Appearance › Text size (#32656): Small, Standard (the default), Large; the page itself shows the change at once. */
@Composable
internal fun TextSizeOptions(store: AppStyleStore) {
    val size by store.textSize.collectAsState()
    JSectionHeader(stringResource(R.string.settings_text_size))
    JSegmented(TextSize.entries.map { JSegment(it.label) }, TextSize.entries.indexOf(size), { store.setTextSize(TextSize.entries[it]) },
        Modifier.testTag("settings-text-size"))
    Spacer(Modifier.height(Tokens.Space.s))
    SettingsCaption(stringResource(R.string.settings_text_size_hint))
}

/**
 * Settings › Appearance › Processing & working status (#32656, the web's `TurnLoadingStyleRows`): the loading indicator's
 * six tiles, the capsule background, and a live preview of a Persona chat and an Agent session drawn with both.
 */
@Composable
internal fun TurnLoadingOptions(store: AppStyleStore) {
    val loading by store.turnLoading.collectAsState()
    JSectionHeader(stringResource(R.string.settings_turn_loading))
    Text(stringResource(R.string.settings_turn_loading_icon), style = PersonaTheme.type.headline, color = PersonaTheme.palette.ink)
    Spacer(Modifier.height(Tokens.Space.xxs))
    SettingsCaption(stringResource(R.string.settings_turn_loading_icon_hint))
    Spacer(Modifier.height(Tokens.Space.s))
    Column(Modifier.testTag("settings-turn-loading-icon"), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        TurnLoadingIcon.entries.chunked(IconColumns).forEach { row ->
            Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                row.forEach { icon ->
                    LoadingIconTile(icon, selected = icon == loading.icon, Modifier.weight(1f)) { store.setTurnLoadingIcon(icon) }
                }
            }
        }
    }
    Spacer(Modifier.height(Tokens.Space.m))
    Text(stringResource(R.string.settings_turn_loading_surface), style = PersonaTheme.type.headline, color = PersonaTheme.palette.ink)
    Spacer(Modifier.height(Tokens.Space.xxs))
    SettingsCaption(stringResource(R.string.settings_turn_loading_surface_hint))
    Spacer(Modifier.height(Tokens.Space.s))
    JSegmented(TurnLoadingSurface.entries.map { JSegment(it.label) }, TurnLoadingSurface.entries.indexOf(loading.surface),
        { store.setTurnLoadingSurface(TurnLoadingSurface.entries[it]) }, Modifier.testTag("settings-turn-loading-surface"))
    Spacer(Modifier.height(Tokens.Space.m))
    TurnLoadingPreview(loading)
}

/** One loading indicator: its mark on a card-colored disc and its name, outlined in the accent when chosen. */
@Composable
private fun LoadingIconTile(icon: TurnLoadingIcon, selected: Boolean, modifier: Modifier = Modifier, onClick: () -> Unit) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.cardShape
    Column(
        modifier.clip(shape).background(if (selected) palette.accentSoft.compositeOver(palette.surfaceOpaque) else palette.surface)
            .border(if (selected) Tokens.Size.lineMedium else Tokens.Size.line, if (selected) palette.accent else palette.line, shape)
            .clickable(role = Role.RadioButton, onClick = onClick)
            .semantics(mergeDescendants = true) { this.selected = selected }
            .heightIn(min = Tokens.MinTouch.android)
            .padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.s)
            .testTag("settings-turn-loading-icon-${icon.key}"),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
    ) {
        Box(Modifier.size(Tokens.Size.wellXS).clip(CircleShape).background(palette.surfaceOpaque).clearAndSetSemantics {},
            contentAlignment = Alignment.Center) {
            TurnLoadingMark(icon)
        }
        Text(icon.label, style = PersonaTheme.type.caption, color = if (selected) palette.ink else palette.ink2,
            textAlign = TextAlign.Center, maxLines = 2)
    }
}

/** The web's live preview: a Persona chat's processing line and an Agent session's working line, with the chosen look. */
@Composable
private fun TurnLoadingPreview(loading: TurnLoadingStyle) {
    val palette = PersonaTheme.palette
    Column(
        Modifier.fillMaxWidth().clip(PersonaTheme.shapes.cardShape).background(palette.surface)
            .border(Tokens.Size.line, palette.line, PersonaTheme.shapes.cardShape)
            .padding(Tokens.Space.m).testTag("settings-turn-loading-preview"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        SettingsCaption(stringResource(R.string.settings_turn_loading_preview))
        CompositionLocalProvider(LocalTurnLoadingStyle provides loading) {
            PreviewSample(stringResource(R.string.settings_turn_loading_preview_assistant), stringResource(R.string.settings_turn_loading_preview_assistant_action), loading)
            PreviewSample(stringResource(R.string.settings_turn_loading_preview_agents), stringResource(R.string.settings_turn_loading_preview_agent_action), loading)
        }
    }
}

@Composable
private fun PreviewSample(place: String, action: String, loading: TurnLoadingStyle) {
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        SettingsCaption(place)
        TurnLoadingLine(action, loading)
    }
}

private const val IconColumns = 3
