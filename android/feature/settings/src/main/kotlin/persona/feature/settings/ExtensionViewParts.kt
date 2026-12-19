package persona.feature.settings

import androidx.compose.ui.res.stringResource
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import coil3.compose.AsyncImage
import coil3.compose.rememberAsyncImagePainter
import com.mikepenz.markdown.m3.Markdown
import com.mikepenz.markdown.m3.markdownColor
import com.mikepenz.markdown.m3.markdownTypography
import kotlinx.coroutines.delay
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.designsystem.*
import persona.core.designsystem.icons.PhIcon
import persona.core.designsystem.icons.PhIcons

// The UI version 3 parts of an extension's view (docs/extensions/extensions.md "Declarative UI"): markdown, a table, a row's icon /
// avatar / thumbnail, the search box and filter over a list, a section's "Load more". Drawn with the design system only.

/** The fixed icons an extension may name, as this app's; one it does not know is the extension icon. */
internal object ExtensionIcons {
    fun of(name: String?): PhIcon = when (name) {
        "chart" -> PhIcons.ChartBar
        "gauge" -> PhIcons.Gauge
        "list" -> PhIcons.List
        "bell" -> PhIcons.BellSimple
        "doc" -> PhIcons.FileText
        "calendar" -> PhIcons.CalendarBlank
        "money" -> PhIcons.Coins
        "person" -> PhIcons.User
        "chat" -> PhIcons.ChatCircle
        "mail" -> PhIcons.EnvelopeSimple
        "link" -> PhIcons.LinkSimple
        "folder" -> PhIcons.FolderSimple
        "star" -> PhIcons.Star
        "check" -> PhIcons.CheckCircle
        "warning" -> PhIcons.Warning
        "clock" -> PhIcons.Clock
        "tag" -> PhIcons.Hash
        "search" -> PhIcons.MagnifyingGlass
        "settings" -> PhIcons.Gear
        // UI version 4
        "branch", "merge" -> PhIcons.GitBranch
        "commit" -> PhIcons.GitDiff
        "code" -> PhIcons.Code
        "pull_request" -> PhIcons.GitDiff
        "file" -> PhIcons.File
        // UI version 6: smart home and markets (#5464)
        "home" -> PhIcons.House
        "sofa" -> PhIcons.Couch
        "light" -> PhIcons.Lightbulb
        "power" -> PhIcons.Power
        "fan" -> PhIcons.Fan
        "thermometer" -> PhIcons.Thermometer
        "droplet" -> PhIcons.Drop
        "lock" -> PhIcons.LockSimple
        "unlock" -> PhIcons.LockSimpleOpen
        "door" -> PhIcons.Door
        "window" -> PhIcons.AppWindow
        "camera" -> PhIcons.Camera
        "video" -> PhIcons.VideoCamera
        "play" -> PhIcons.Play
        "pause" -> PhIcons.Pause
        "stop" -> PhIcons.Stop
        "speaker" -> PhIcons.SpeakerHigh
        "music" -> PhIcons.MusicNote
        "tv" -> PhIcons.Television
        "plug" -> PhIcons.Plug
        "battery" -> PhIcons.BatteryHigh
        "bolt" -> PhIcons.Lightning
        "sun" -> PhIcons.Sun
        "moon" -> PhIcons.Moon
        "cloud" -> PhIcons.Cloud
        "rain" -> PhIcons.CloudRain
        "snow" -> PhIcons.Snowflake
        "wind" -> PhIcons.Wind
        "leaf" -> PhIcons.Leaf
        "car" -> PhIcons.Car
        "location" -> PhIcons.MapPin
        "robot" -> PhIcons.Robot
        "wifi" -> PhIcons.WifiHigh
        "shield" -> PhIcons.Shield
        "trend_up" -> PhIcons.TrendUp
        "trend_down" -> PhIcons.TrendDown
        "wallet" -> PhIcons.Wallet
        "bank" -> PhIcons.Bank
        "heart" -> PhIcons.Heart
        "plus" -> PhIcons.Plus
        "minus" -> PhIcons.Minus
        "trash" -> PhIcons.Trash
        "edit" -> PhIcons.PencilSimple
        "refresh" -> PhIcons.ArrowClockwise
        "share" -> PhIcons.ShareNetwork
        "info" -> PhIcons.Info
        else -> PhIcons.PuzzlePiece
    }
}

@Composable
internal fun RowAvatar(item: ExtensionViewItem, handle: ExtensionViewHandle) {
    val avatar = item.avatar
    val model = remember(avatar) { ExtensionViewText.pictureModel(avatar?.url, avatar?.path) }
    val painter = model?.let { if (it is ExtensionHubPicture && handle.pictures != null) rememberAsyncImagePainter(it, handle.pictures) else if (it is String) rememberAsyncImagePainter(it) else null }
    // The letters stand in until the picture has loaded, and when it never does.
    val loaded = painter?.state?.collectAsState()?.value is coil3.compose.AsyncImagePainter.State.Success
    JAvatar(ExtensionViewText.initials(item), size = Tokens.Space.xxl, image = painter?.takeIf { loaded })
}

@Composable
internal fun RowThumbnail(item: ExtensionViewItem, handle: ExtensionViewHandle) {
    val thumbnail = item.thumbnail ?: return
    val shape = RoundedCornerShape(Tokens.Radius.badge)
    val wide = thumbnail.aspect == "wide"
    // The well shows while it loads and when it never does.
    Box(Modifier.height(Tokens.MinTouch.android).aspectRatio(if (wide) 16f / 9f else 1f).clip(shape)
        .background(PersonaTheme.palette.sunken), contentAlignment = Alignment.Center) {
        when (val model = remember(thumbnail) { ExtensionViewText.pictureModel(thumbnail.url, thumbnail.path) }) {
            is ExtensionHubPicture -> handle.pictures?.let { AsyncImage(model, item.title, it, Modifier.matchParentSize(), contentScale = ContentScale.Crop) }
            is String -> AsyncImage(model, item.title, Modifier.matchParentSize(), contentScale = ContentScale.Crop)
        }
    }
}

/** Markdown an extension wrote, in this app's type and colours; only https links open (in the app). */
@Composable
internal fun ExtensionMarkdown(text: String, modifier: Modifier = Modifier, allowLinks: Boolean = true) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val outer = LocalUriHandler.current
    val links = remember(outer, allowLinks) {
        object : UriHandler {
            override fun openUri(uri: String) { if (allowLinks && ExtensionViewText.isHttps(uri)) outer.openUri(uri) }
        }
    }
    val source = remember(text, allowLinks) { ExtensionViewText.safeMarkdown(text, allowLinks) }
    CompositionLocalProvider(LocalUriHandler provides links) {
        Markdown(source, modifier = modifier.fillMaxWidth(),
            flavour = remember { PersonaGfmFlavourDescriptor() },
            colors = markdownColor(text = palette.ink, codeBackground = palette.sunken, inlineCodeBackground = palette.sunken,
                dividerColor = palette.line, tableBackground = palette.surface, darkTheme = palette.dark),
            typography = markdownTypography(h1 = type.title, h2 = type.headline, h3 = type.bodyStrong, h4 = type.bodyStrong,
                h5 = type.callout, h6 = type.caption, text = type.body, paragraph = type.body, code = type.code,
                inlineCode = type.code, quote = type.callout.copy(color = palette.ink2), ordered = type.body, bullet = type.body,
                list = type.body, table = type.body, alertTitle = type.bodyStrong,
                textLink = TextLinkStyles(SpanStyle(color = palette.accent, textDecoration = TextDecoration.Underline))))
    }
}

/**
 * The search box over a list and the filter beside it (UI version 3). Typing waits 0.3 s before asking the extension;
 * what is typed stays while the answer comes (the view's value is only where it starts).
 */
@Composable
internal fun ExtensionSearchBar(view: ExtensionView, state: ExtensionViewState, handle: ExtensionViewHandle, modifier: Modifier = Modifier,
                                submit: SearchSubmit? = null) {
    val search = view.search
    val filter = view.filter?.takeIf { it.choices.size >= 2 && it.name.isNotEmpty() }
    val queryState: MutableState<String> = handle.nativeLocal?.slot(handle.nodeKey, "search-query") { state.query ?: search?.value.orEmpty() }
        ?: remember { mutableStateOf(state.query ?: search?.value.orEmpty()) }
    var query by queryState
    var typed by remember { mutableStateOf(false) }
    var choosing by remember { mutableStateOf(false) }
    if (search != null && typed) LaunchedEffect(query) {
        delay(ExtensionViewText.SearchPauseMillis)
        handle.search(query)
    }
    Row(modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (search != null) {
            JSearchField(query, { query = it; typed = true; handle.nativeLocal?.query = it }, search.placeholder?.takeIf { it.isNotBlank() } ?: stringResource(R.string.settings_ext_search), Modifier.weight(1f).nativeInputFocus(handle.nativeLocal, handle.nodeKey, "search"))
            submit?.let { JButton(it.label, { it.send(query) }, kind = JButtonKind.Secondary, size = JButtonSize.Small,
                enabled = query.isNotBlank() && !state.busy, loading = it.sending) }
        }
        if (filter != null) {
            val current = state.values[filter.name] ?: filter.value
            val label = filter.choices.firstOrNull { it.value == current }?.label ?: filter.title?.takeIf { it.isNotBlank() } ?: stringResource(R.string.settings_ext_filter)
            JChip(label, selected = current != null && current != filter.choices.first().value, icon = PhIcons.FunnelSimple,
                onClick = { choosing = true })
        }
    }
    if (choosing && filter != null) {
        val current = state.values[filter.name] ?: filter.value
        JActionSheet(filter.choices.map { choice ->
            JAction(choice.label, checked = current == choice.value, onClick = { handle.filter(choice.value) })
        }, { choosing = false }, title = filter.title?.takeIf { it.isNotBlank() })
    }
}

/**
 * A search box that sends only when tapped (an assistant's card, which is answered once): [label] on a button beside
 * the box, [send] with what it holds. Without one the box searches as an extension's does, after a pause in typing.
 */
internal class SearchSubmit(val label: String, val sending: Boolean, val send: (String) -> Unit)

/**
 * A section's "Load more": coming on screen asks for more once (the list composes it as it nears the end), tapping asks
 * again after a failure; it spins while the answer is on its way.
 */
@Composable
internal fun ExtensionMore(index: Int, section: ExtensionViewSection, state: ExtensionViewState, handle: ExtensionViewHandle) {
    val more = section.more ?: return
    if (more.action.copy == null && handle.nativeLocal == null) LaunchedEffect(section) { handle.more(index, section) }
    else if (more.action.copy == null && handle.nativeLocal != null) {
        // Content progress, not an unrelated replacement or remount, permits another automatic page.
        val marker = more to section.items.map { it.key }
        val seen = handle.nativeLocal.slot<Pair<persona.core.contracts.api.ExtensionViewMore, List<String?>>?>(handle.nodeKey, "more-seen") { null }
        LaunchedEffect(marker) { if (seen.value != marker) { seen.value = marker; handle.more(index, section) } }
    }
    JRow(more.title?.takeIf { it.isNotBlank() } ?: stringResource(R.string.settings_ext_load_more),

        trailing = if (state.loadingMore == index) ({ JSpinner() }) else null, chevron = false,
        enabled = state.loadingMore == null, onClick = { handle.more(index, section) })
}

/**
 * A view's tabs (UI version 4): a row of them on top, the chosen one bold and underlined, a short count beside a
 * title; sideways when they do not fit.
 */
@Composable
internal fun ExtensionTabs(tabs: persona.core.contracts.api.ExtensionViewTabs, value: String, state: ExtensionViewState, handle: ExtensionViewHandle, modifier: Modifier = Modifier) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(modifier.fillMaxWidth()) {
        Row(Modifier.fillMaxWidth().horizontalScroll(handle.nativeLocal?.scroll(handle.nodeKey, "tabs-horizontal") ?: rememberScrollState()), verticalAlignment = Alignment.CenterVertically) {
            tabs.items.filter { it.value.isNotEmpty() }.forEach { tab ->
                val on = tab.value == value
                Column(Modifier.clickable(enabled = !state.busy || on, role = androidx.compose.ui.semantics.Role.Tab) { handle.tab(tab.value) }
                    .semantics { selected = on }.padding(horizontal = Tokens.Space.m), horizontalAlignment = Alignment.CenterHorizontally) {
                    Row(Modifier.padding(vertical = Tokens.Space.s), verticalAlignment = Alignment.CenterVertically) {
                        Text(tab.label, style = if (on) type.callout.copy(fontWeight = FontWeight.SemiBold) else type.callout, color = if (on) palette.ink else palette.ink3, maxLines = 1)
                        tab.badge?.takeIf { it.isNotBlank() }?.let { Spacer(Modifier.width(Tokens.Space.xs)); JTag(it) }
                        if (on && state.acting == tabs.action.id) { Spacer(Modifier.width(Tokens.Space.xs)); JSpinner() }
                    }
                    Box(Modifier.width(Tokens.Space.xl).height(Tokens.Space.xxs).clip(RoundedCornerShape(Tokens.Space.xxs)).then(if (on) Modifier.background(palette.accent) else Modifier))
                }
            }
        }
        JDivider()
    }
}

/**
 * A split view's side pane on a phone (UI version 4): a bar on top ("Files · 12") that opens in place, the pane's
 * sections in it; picking a file closes it.
 */
@Composable
internal fun SidePane(sections: List<persona.core.contracts.api.ExtensionViewSection>, state: ExtensionViewState, handle: ExtensionViewHandle) {
    val palette = PersonaTheme.palette
    var open by rememberSaveable { mutableStateOf(false) }
    val title = sections.firstNotNullOfOrNull { it.title?.takeIf(String::isNotBlank) } ?: stringResource(R.string.settings_ext_code_files)
    val files = sections.flatMap(state::visibleItems).filter { it.type == "file_tree" }.sumOf { ExtensionCodeText.files(it.entries.orEmpty()) }
    Column(Modifier.fillMaxWidth().padding(bottom = Tokens.Space.s)) {
        JGroupItem(GroupPosition.Single) {
            JRow(if (files > 0) "$title · $files" else title, leadingIcon = PhIcons.TreeStructure, chevron = false,
                trailing = { JIcon(if (open) PhIcons.CaretUp else PhIcons.CaretDown, null, size = Tokens.Space.l, tint = palette.ink3) },
                onClick = { open = !open })
        }
        if (open) sections.forEach { section ->
            // UI version 8: a side section's icon and link, which the bar's title leaves out
            val fold = rememberFold(section)
            if (ExtensionColumns.head(section)) SectionHead(section, state, section.key?.let { handle.forNode?.invoke(it) } ?: handle, fold)
            if (fold?.value == true) return@forEach
            state.visibleItems(section).filter { handle.nativeItem != null || ExtensionViewText.drawable(it) }.forEach { item ->
                val itemHandle = handle.forNode?.invoke(item.key.orEmpty()) ?: handle
                val content: @Composable () -> Unit = {
                    if (item.type == "file_tree") CodeFileTree(item, state, itemHandle, Modifier.padding(top = Tokens.Space.s), onPicked = { open = false })
                    else StandaloneItem(item, state, itemHandle, first = false)
                }
                if (handle.forNode != null) key(item.key) { content() } else content()
            }
        }
    }
}
