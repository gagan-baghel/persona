package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.PanelConfig
import persona.core.domain.models.PanelModel
import persona.core.domain.models.PanelNote
import persona.core.domain.models.PanelOverride
import persona.core.domain.models.PanelPrefs
import persona.core.domain.models.PanelProvider
import persona.core.domain.models.PanelReason
import persona.core.domain.models.PanelRow
import persona.core.domain.models.PanelSection
import persona.core.domain.models.PanelState
import persona.core.domain.models.PanelView
import persona.core.domain.models.SessionSpeed
import persona.core.domain.models.SpeedOption
import java.util.UUID

/** The words a chat gives its model panel for what only it knows: why rows are off, the efforts' and engines' names, the note. */
class ModelPanelWords(
    val reason: (PanelReason) -> String,
    val effort: (String) -> String,
    val engine: (String) -> String,
    val note: (PanelNote) -> String,
    val mark: (String) -> AgentMarkSpec?,
    val speed: (SpeedOption) -> String = { it.name.ifEmpty { it.id } },
    val speedNote: (String, SpeedOption) -> String? = { _, option -> option.description },
)

/**
 * The unified model panel (#5055, the web's `ui/model-panel/ModelPanel.tsx` from #5032, after Cindy's model selector;
 * DESIGN_SYSTEM.md 3.8 "Model pill and unified model panel"), as a sheet on the phone: [header] (a Persona chat's strip),
 * the search, the waiting switch's warning line, then a rail (Recent, Favorites, All, one tile per provider) beside the
 * two-line model rows, and "Configure models" at the foot. The model that runs has the selected fill, no check. A row's
 * star saves its setup as a favorite (always shown: there is no hover on a phone); its Customize opens the model's setup
 * page in the same sheet (the web's flyout): the thinking effort and, for the model that runs, [currentExtra]
 * (ultracode). A pick goes to [onPick], which applies it and closes the sheet once it did; while [picking] everything
 * waits. Favorites, Recent and the per-model setups are [prefs], kept by the caller ([onPrefs]).
 * [catalog] is the optional load state of the provider list, separate from each provider's models and [onReload].
 */
@Composable
fun JModelPanel(
    providers: List<PanelProvider>,
    state: PanelState,
    prefs: PanelPrefs,
    onPrefs: (PanelPrefs) -> Unit,
    words: ModelPanelWords,
    onPick: (PanelConfig) -> Unit,
    onDismiss: () -> Unit,
    picking: Boolean = false,
    header: (@Composable () -> Unit)? = null,
    /** An effort set on the model that runs, applied at once (the page stays open); null: its effort goes with a pick. */
    onApplyCurrent: ((String) -> Unit)? = null,
    /** Live speed pick on the running model (`session.speed`, #14495); keeps the panel open. */
    onApplySpeed: ((String) -> Unit)? = null,
    speedApplying: Boolean = false,
    currentExtra: (@Composable () -> Unit)? = null,
    onReload: ((String) -> Unit)? = null,
    onConfigure: (() -> Unit)? = null,
    catalog: JLoadable<*>? = null,
    onRetryCatalog: (() -> Unit)? = null,
) {
    var view by remember { mutableStateOf<PanelView>(PanelView.All) }
    var query by remember { mutableStateOf("") }
    var customizing by remember { mutableStateOf<String?>(null) }
    val sections = remember(providers, state, view, query, prefs) { ModelPanel.sections(providers, state, view, query, prefs) }
    val rows = sections.flatMap { it.rows }
    val cached = catalog as? JLoadable.Loaded<*>
    // Keep the retry visible when the lazy list holds its scroll position over the cached rows.
    val refreshFailure = cached?.failure?.takeIf { sections.isNotEmpty() }
    JSheet(onDismiss = onDismiss, showDragHandle = true, contentPadding = Tokens.Space.flush) {
        val open = customizing?.let { key -> rows.firstOrNull { it.key == key } }
        if (open != null) {
            val effortNote = if (state.note == PanelNote.NextStart && onApplyCurrent != null && open.current) {
                words.note(PanelNote.NextStart)
            } else null
            SetupPage(open, state, prefs, onPrefs, words, live = onApplyCurrent != null && open.current,
                picking = picking,
                starting = state.starting,
                effortNote = effortNote,
                onPick = onPick,
                onApplyCurrent = onApplyCurrent,
                onApplySpeed = if (open.current) onApplySpeed else null, speedApplying = speedApplying,
                extra = if (open.current) currentExtra else null, onBack = { customizing = null })
            return@JSheet
        }
        if (header != null) {
            header()
            Spacer(Modifier.height(Tokens.Space.s))
        }
        Column(Modifier.padding(horizontal = pagePadding), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JSearchField(query, { query = it }, stringResource(R.string.designsystem_modelpanel_search))
            state.note?.let { note ->
                if (note is PanelNote.NextStart) {
                    Text(
                        words.note(note),
                        Modifier.testTag("model-panel-next-start"),
                        style = PersonaTheme.type.micro,
                        color = PersonaTheme.palette.ink2,
                    )
                } else {
                    Row(verticalAlignment = Alignment.Top, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm)) {
                        JIcon(PhIcons.Warning, null, size = Tokens.Size.markS, tint = PersonaTheme.palette.cautionText)
                        Text(words.note(note), style = PersonaTheme.type.micro, color = PersonaTheme.palette.cautionText)
                    }
                }
            }
            state.busy?.let { Text(words.reason(it), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink2) }
            if (refreshFailure != null) {
                JNotice(refreshFailure, status = Status.NeedsYou, inlineAction = true, onAction = onRetryCatalog,
                    actionLabel = onRetryCatalog?.let { stringResource(R.string.designsystem_retry) })
            }
        }
        Spacer(Modifier.height(Tokens.Space.s))
        Row(Modifier.fillMaxWidth().weight(1f, fill = false).heightIn(max = Tokens.Size.box150 * 3)) {
            Rail(providers, view, query.isNotBlank(), onView = { view = it; query = "" })
            Box(Modifier.width(Tokens.Size.line).fillMaxHeight().background(PersonaTheme.palette.line))
            ModelList(sections, view, query, state, prefs, onPrefs, words, picking,
                onPick = { row -> onPick(row.setup) },
                onCustomize = { customizing = it.key }, live = onApplyCurrent != null || onApplySpeed != null, onReload = onReload,
                modifier = Modifier.weight(1f), catalog = if (refreshFailure != null) cached?.copy(failure = null) else catalog,
                onRetryCatalog = onRetryCatalog)
        }
        if (onConfigure != null) {
            JDivider()
            Box(Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.xs)) {
                JTextButton(stringResource(R.string.designsystem_modelpanel_configure), { onDismiss(); onConfigure() },
                    icon = PhIcons.GearSix)
            }
        }
    }
}

/** The rail (the web's `Rail`): Recent, Favorites, All, one tile per provider (neutral globe for direct API); a search shows All. */
@Composable
private fun Rail(providers: List<PanelProvider>, view: PanelView, searching: Boolean, onView: (PanelView) -> Unit) {
    val palette = PersonaTheme.palette
    val directApiLabel = stringResource(R.string.designsystem_modelpanel_direct_api)
    @Composable
    fun Cell(
        label: String,
        on: Boolean,
        onClick: () -> Unit,
        modifier: Modifier = Modifier,
        content: @Composable () -> Unit,
    ) {
        Box(modifier.size(Tokens.MinTouch.android).padding(Tokens.Space.xs).clip(RoundedCornerShape(Tokens.Radius.control))
            .then(if (on) Modifier.background(palette.surfaceStrong) else Modifier)
            .clickable(role = Role.Tab, onClick = onClick)
            .semantics { contentDescription = label; selected = on },
            contentAlignment = Alignment.Center) { content() }
    }
    val shown = if (searching) PanelView.All else view
    Column(Modifier.width(Tokens.MinTouch.android).fillMaxHeight().verticalScroll(rememberScrollState())) {
        Cell(stringResource(R.string.designsystem_modelpanel_recent), shown == PanelView.Recent, { onView(PanelView.Recent) }) {
            JIcon(PhIcons.Clock, null, size = Tokens.Size.iconXS, tint = palette.ink2)
        }
        Cell(stringResource(R.string.designsystem_modelpanel_favorites), shown == PanelView.Favorites, { onView(PanelView.Favorites) }) {
            JIcon(PhIcons.Star, null, size = Tokens.Size.iconXS, tint = palette.ink2)
        }
        Cell(stringResource(R.string.designsystem_modelpanel_all), shown == PanelView.All, { onView(PanelView.All) }) {
            JIcon(PhIcons.SquaresFour, null, size = Tokens.Size.iconXS, tint = palette.ink2)
        }
        providers.distinctBy { it.id }.forEach { p ->
            val label = if (p.isDirectApi) "${p.name} · $directApiLabel" else p.name
            Cell(label, shown == PanelView.Provider(p.id), { onView(PanelView.Provider(p.id)) }, Modifier.testTag("model-panel-rail-${p.id}")) {
                if (p.isDirectApi) JDirectApiMark(size = Tokens.Size.iconXS)
                else JProviderTile(p.name, size = Tokens.Size.iconXS)
            }
        }
        Spacer(Modifier.height(Tokens.Space.s))
    }
}

@Composable
private fun ModelList(
    sections: List<PanelSection>, view: PanelView, query: String, state: PanelState, prefs: PanelPrefs, onPrefs: (PanelPrefs) -> Unit,
    words: ModelPanelWords, picking: Boolean, onPick: (PanelRow) -> Unit, onCustomize: (PanelRow) -> Unit, live: Boolean,
    onReload: ((String) -> Unit)?, modifier: Modifier, catalog: JLoadable<*>?, onRetryCatalog: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val list = rememberLazyListState()
    // opening on All: the model that runs in view (its group's header with it)
    val current = remember(sections) {
        var at = 0
        sections.firstNotNullOfOrNull { s ->
            val header = at
            at += 1 + s.rows.size
            header.takeIf { s.rows.any { it.current } }
        } ?: -1
    }
    LaunchedEffect(Unit) { if (current > 0) list.scrollToItem(current) }
    val content: LazyListScope.() -> Unit = {
        if (sections.isEmpty()) item("empty") {
            val words = when {
                query.isNotBlank() -> R.string.designsystem_modelpanel_no_match
                view == PanelView.Recent -> R.string.designsystem_modelpanel_recent_empty
                view == PanelView.Favorites -> R.string.designsystem_modelpanel_favorites_empty
                catalog != null -> R.string.designsystem_modelpanel_empty
                else -> R.string.designsystem_modelpanel_loading
            }
            Text(stringResource(words), Modifier.padding(Tokens.Space.l), style = PersonaTheme.type.caption, color = palette.ink2)
        }
        sections.forEach { section ->
            item("h:" + section.key) { GroupHeader(section, words, onReload) }
            items(section.rows, key = { it.key }) { row ->
                val block = ModelPanel.rowBlock(row.provider, state, row.current)
                val customizable = ModelPanel.rowCustomizable(row, state, live)
                val starred = row.favorite != null || row.starredUid != null ||
                    prefs.favorites.any { it.setup.same(row.setup) }
                ModelRow(row, second(row, section, view, words), block, customizable, starred, picking, words,
                    onPick = { if (block == null && !picking) onPick(row) },
                    onStar = {
                        val uid = row.favorite?.uid ?: row.starredUid ?: prefs.favorites.firstOrNull { it.setup.same(row.setup) }?.uid
                        onPrefs(if (uid != null) prefs.removeFavorite(uid) else prefs.addFavorite(row.setup, UUID.randomUUID().toString()))
                    },
                    onCustomize = { onCustomize(row) })
            }
        }
    }
    val loadingText = stringResource(R.string.designsystem_modelpanel_loading)
    LazyColumn(
        modifier.fillMaxHeight().testTag("model-panel-list"),
        list,
        contentPadding = PaddingValues(bottom = Tokens.Space.m),
    ) {
        if (catalog == null) content()
        else jLoadableContent(catalog, onRetryCatalog, loadingText, isEmpty = { sections.isEmpty() }, empty = content) { content() }
    }
}

/** A group's header: its name (or Favorites, Recent, Recommended), provider mark / API badge, spinner, and why it is off. */
@Composable
private fun GroupHeader(section: PanelSection, words: ModelPanelWords, onReload: ((String) -> Unit)?) {
    val palette = PersonaTheme.palette
    val title = when (section.kind) {
        PanelSection.Kind.Favorites -> stringResource(R.string.designsystem_modelpanel_favorites)
        PanelSection.Kind.Recent -> stringResource(R.string.designsystem_modelpanel_recent)
        PanelSection.Kind.Recommended -> stringResource(R.string.designsystem_modelpanel_recommended)
        PanelSection.Kind.Provider -> section.provider?.name.orEmpty()
    }
    val provider = section.provider
    val providerSection = provider?.takeIf { section.kind == PanelSection.Kind.Provider }
    val isDirectApi = providerSection?.isDirectApi == true
    val providerMark = if (providerSection != null && !isDirectApi) {
        words.mark(providerSection.engine)?.takeIf { it.kind != null }
    } else null
    Column(
        Modifier
            .fillMaxWidth()
            .then(if (providerSection != null) Modifier.testTag("model-panel-group-${providerSection.id}") else Modifier)
            .padding(start = Tokens.Space.m, end = Tokens.Space.m, top = Tokens.Space.m, bottom = Tokens.Space.xs),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            if (providerSection != null && isDirectApi) {
                JDirectApiMark(
                    modifier = Modifier.testTag("model-panel-direct-api-icon-${providerSection.id}"),
                    size = Tokens.Size.markXS,
                )
            } else if (providerSection != null && providerMark != null) {
                JAgentMark(
                    providerMark,
                    modifier = Modifier.testTag("model-panel-provider-mark-${providerSection.id}"),
                    size = Tokens.Size.markXS,
                )
            }
            Text(title, Modifier.weight(1f, fill = false), style = PersonaTheme.type.micro.copy(fontWeight = FontWeight.SemiBold), color = palette.ink2,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (providerSection != null && isDirectApi) {
                JDirectApiTag(Modifier.testTag("model-panel-direct-api-badge-${providerSection.id}"))
            }
            if (section.loading) JSpinner(Modifier.size(Tokens.Size.markS))
        }
        if (provider != null && section.kind == PanelSection.Kind.Provider) {
            val why = provider.unavailable ?: PanelReason.Locked.takeIf { provider.locked }
            if (why != null) Text(groupUnavailableDetail(words.reason(why), isDirectApi), style = PersonaTheme.type.micro, color = palette.ink3)
            else if (provider.models == null) provider.error?.let { error -> Row(verticalAlignment = Alignment.CenterVertically) {
                Text(error, Modifier.weight(1f), style = PersonaTheme.type.micro, color = palette.ink3, maxLines = 2, overflow = TextOverflow.Ellipsis)
                if (onReload != null) JTextButton(stringResource(R.string.designsystem_modelpanel_retry), { onReload(provider.id) })
            } }
        }
    }
}

@Composable
private fun groupUnavailableDetail(reason: String, isDirectApi: Boolean): String {
    val trimmed = reason.trim()
    if (!isDirectApi) return trimmed
    val directApiLabel = stringResource(R.string.designsystem_modelpanel_direct_api)
    return when {
        trimmed.isEmpty() -> directApiLabel
        trimmed.contains(directApiLabel, ignoreCase = true) -> trimmed
        else -> "$directApiLabel · $trimmed"
    }
}

/** A row's single-line description (#26575 #2): localized list description minus "From gateway", else context window, else effort range. */
@Composable
private fun second(row: PanelRow, section: PanelSection, view: PanelView, words: ModelPanelWords): String? {
    val res = LocalResources.current
    if (row.kind == PanelRow.Kind.Typed) {
        return listOf(row.provider.name, stringResource(R.string.designsystem_modelpanel_use_typed_note)).joinToString(" · ")
    }
    val desc = ModelCopy.rowDescription(row.model, words.effort, res)
    return when {
        view is PanelView.Provider || section.kind == PanelSection.Kind.Provider || section.kind == PanelSection.Kind.Recommended -> desc
        else -> listOfNotNull(row.provider.name, desc).joinToString(" · ").ifEmpty { null }
    }
}

/** One row (#26575 #2): friendly name, single-line description, real model ID in small monospace, and explicit checkmark when current. */
@Composable
private fun ModelRow(
    row: PanelRow, second: String?, block: PanelReason?, customizable: Boolean, starred: Boolean, picking: Boolean,
    words: ModelPanelWords, onPick: () -> Unit, onStar: () -> Unit, onCustomize: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val res = LocalResources.current
    val off = block != null || picking
    val isDefaultEntry = row.model.providerDefault && row.model.id == LauncherDefaultModelId && !row.model.custom
    val name = when {
        row.kind == PanelRow.Kind.Typed -> stringResource(R.string.designsystem_modelpanel_use_typed, row.model.id)
        isDefaultEntry -> stringResource(R.string.designsystem_modelpanel_default_row)
        else -> ModelCopy.localizeModelName(row.model.name, row.model.id, res)
    }
    val rawId = when {
        row.kind == PanelRow.Kind.Typed -> null
        isDefaultEntry -> row.model.resolved?.takeIf(String::isNotBlank)
        else -> row.model.resolved?.takeIf { it.isNotBlank() && it != row.model.id } ?: row.model.id.takeIf(String::isNotBlank)
    }
    val normalizedEffort = ModelPanel.normalizeEffort(row.shownEffort)
    val effort = when {
        row.reportsSessionEffort && normalizedEffort == null -> stringResource(R.string.designsystem_status_unknown)
        row.reportsSessionEffort || row.model.efforts.isNotEmpty() -> normalizedEffort?.let(words.effort)
        else -> null
    }
    val rowSpeed = row.setup.effectiveSpeed?.takeUnless { it == SessionSpeed.STANDARD }
    val speedWord = rowSpeed?.let { speed ->
        val option = row.model.speeds.firstOrNull { it.id == speed } ?: SpeedOption(speed)
        words.speed(option)
    }
    val isDirectApi = row.provider.isDirectApi
    val directApiLabel = stringResource(R.string.designsystem_modelpanel_direct_api)
    val engineWord = if (isDirectApi) directApiLabel else words.engine(row.provider.engine)
    val setupWords = listOfNotNull(engineWord, effort, speedWord).joinToString(" · ")
    Row(Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.xs).clip(RoundedCornerShape(Tokens.Radius.control))
        .then(if (row.current) Modifier.background(palette.surfaceStrong) else Modifier)
        .clickable(enabled = !off, role = Role.Button, onClick = onPick)
        .semantics { selected = row.current }
        .stableAlpha(if (block != null && !(row.current && customizable)) DIMMED else 1f)
        .padding(start = Tokens.Space.s, top = Tokens.Space.xs, bottom = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically) {
        if (isDirectApi) {
            JDirectApiMark(size = Tokens.Size.markS)
        } else {
            JProviderTile(row.provider.name)
        }
        Spacer(Modifier.width(Tokens.Space.s))
        val subtitle = second?.takeIf(String::isNotBlank)
        val mark = if (isDirectApi) null else words.mark(row.provider.engine)
        val hasMeta = isDirectApi || mark != null || effort != null || rowSpeed != null
        Column(
            Modifier.weight(1f).padding(end = Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    name,
                    Modifier.weight(1f, fill = false),
                    style = PersonaTheme.type.callout.copy(fontWeight = FontWeight.Medium),
                    color = palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (row.current) {
                    JIcon(PhIcons.Check, stringResource(R.string.designsystem_selected), size = Tokens.Size.markS, tint = palette.ink)
                }
            }
            if (subtitle != null) {
                Text(
                    subtitle,
                    style = PersonaTheme.type.micro,
                    color = palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (rawId != null || hasMeta) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (rawId != null) {
                        Text(
                            rawId,
                            Modifier.weight(1f, fill = false),
                            style = PersonaTheme.type.codeSmall,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (hasMeta) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            modifier = Modifier.semantics { contentDescription = setupWords },
                        ) {
                            if (isDirectApi) {
                                JDirectApiTag()
                            } else {
                                mark?.let { JAgentMark(it, size = Tokens.Size.markXS) }
                            }
                            effort?.let { Text(it, style = PersonaTheme.type.micro, color = palette.ink3, maxLines = 1, softWrap = false) }
                            rowSpeed?.let { JSpeedMark(it, size = Tokens.Size.markXS, tint = palette.ink2) }
                        }
                    }
                }
            }
        }
        if (row.kind != PanelRow.Kind.Typed) JIconButton(PhIcons.Star,
            stringResource(if (starred) R.string.designsystem_modelpanel_remove_favorite else R.string.designsystem_modelpanel_save_favorite),
            onStar, enabled = !picking && (block == null || starred), tint = if (starred) palette.cautionText else palette.ink3, selected = starred)
        if (customizable) JIconButton(PhIcons.SlidersHorizontal, stringResource(R.string.designsystem_modelpanel_customize), onCustomize,
            enabled = !picking, tint = palette.ink3)
        else Spacer(Modifier.width(Tokens.Space.s))
    }
}

private const val DIMMED = 0.5f

/**
 * A model's setup (the web's flyout, a page of the sheet on the phone): the thinking effort, the chat's [extra] for the
 * model that runs, and whether the setup is the recommended one, customized or saved. The model that runs applies its
 * effort at once when the chat can ([live]); any other keeps it as that model's own setup, which picking its row sends.
 */
@Composable
private fun SetupPage(
    row: PanelRow, state: PanelState, prefs: PanelPrefs, onPrefs: (PanelPrefs) -> Unit, words: ModelPanelWords,
    live: Boolean, picking: Boolean, starting: Boolean,
    effortNote: String? = null,
    onPick: (PanelConfig) -> Unit,
    onApplyCurrent: ((String) -> Unit)?, onApplySpeed: ((String) -> Unit)?, speedApplying: Boolean,
    extra: (@Composable () -> Unit)?, onBack: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val model: PanelModel = row.model
    val variants = model.variants
    val overrideModelId = model.overrideId
    val shown = row.shownEffort
    val edit = row.effortEdit(live)
    val shownSpeed = row.setup.effectiveSpeed ?: SessionSpeed.STANDARD
    Column(Modifier.padding(horizontal = pagePadding).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            JIconButton(PhIcons.CaretLeft, stringResource(R.string.designsystem_back), onBack)
            Text(stringResource(R.string.designsystem_modelpanel_setup_of, model.name), Modifier.weight(1f), style = PersonaTheme.type.title,
                color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        val isDirectApi = row.provider.isDirectApi
        val engineLabel = if (isDirectApi) stringResource(R.string.designsystem_modelpanel_direct_api) else words.engine(row.provider.engine)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            if (isDirectApi) {
                JDirectApiMark(size = Tokens.Size.markS)
            } else {
                JProviderTile(row.provider.name)
            }
            Text(
                listOf(row.provider.name, engineLabel).joinToString(" · "),
                Modifier.weight(1f, fill = false),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (isDirectApi) {
                JDirectApiTag()
            }
        }
        if (edit == PanelRow.EffortEdit.ReadOnly && variants == null) {
            val label = shown.takeIf(String::isNotEmpty)?.let(words.effort) ?: stringResource(R.string.designsystem_status_unknown)
            Text(stringResource(R.string.designsystem_modelpanel_effort) + " · " + label,
                style = PersonaTheme.type.callout, color = palette.ink)
            if (model.speeds.isNotEmpty() && onApplySpeed != null) {
                SpeedSection(row.provider.engine, model.speeds, shownSpeed, !speedApplying, words, onApplySpeed)
            }
            extra?.invoke()
            return@Column
        }
        if (model.efforts.isNotEmpty()) {
            val nowEffort = ModelPanel.normalizeEffort(shown).orEmpty()
            val showDefaultOption = variants == null && model.defaultEffort.isNullOrBlank()
            val recommendedEffort = variants?.first ?: model.defaultEffort
            val defaultWord = stringResource(R.string.designsystem_modelpanel_effort_default)
            val currentWord = nowEffort.takeIf(String::isNotEmpty)?.let(words.effort) ?: defaultWord
            Text(
                stringResource(R.string.designsystem_modelpanel_effort) + " · " + currentWord,
                style = PersonaTheme.type.callout,
                color = palette.ink,
            )
            Column(modifier = Modifier.fillMaxWidth()) {
                val options = buildList {
                    if (showDefaultOption) add("")
                    addAll(model.efforts)
                }
                val blockedCurrentVariant = variants != null && row.current && row.kind == PanelRow.Kind.Model &&
                    (picking || ModelPanel.rowBlock(row.provider, state, current = true) != null)
                options.forEachIndexed { idx, level ->
                    val checked = level == nowEffort
                    val label = if (level.isEmpty()) defaultWord else words.effort(level)
                    val rec = level.isNotEmpty() && level == recommendedEffort
                    JGroupItem(GroupPosition.of(idx, options.size)) {
                        JRow(
                            title = label,
                            modifier = Modifier.semantics { selected = checked },
                            enabled = !blockedCurrentVariant,
                            chevron = false,
                            titleAccessory = if (rec) ({
                                JTag(stringResource(R.string.designsystem_modelpanel_recommended))
                            }) else null,
                            trailing = if (checked) ({
                                JIcon(PhIcons.Check, stringResource(R.string.designsystem_selected), tint = palette.ink)
                            }) else null,
                            onClick = {
                                if (checked) return@JRow
                                val favorite = row.favorite
                                if (row.kind == PanelRow.Kind.Favorite && favorite != null) {
                                    val nextSetup = if (variants != null) {
                                        ModelPanel.levelSetup(row, level)
                                    } else {
                                        favorite.setup.copy(effort = level.ifEmpty { null }).clean()
                                    }
                                    if (nextSetup != null) onPrefs(prefs.updateFavorite(favorite.uid, nextSetup))
                                } else if (variants != null) {
                                    val nextPrefs = if (level == variants.first) {
                                        prefs.resetOverride(row.provider.id, variants.base)
                                    } else {
                                        prefs.setOverride(row.provider.id, variants.base, PanelOverride(effort = level))
                                    }
                                    if (row.current && row.kind == PanelRow.Kind.Model) {
                                        val nextSetup = ModelPanel.levelSetup(row, level)
                                        if (nextSetup != null && !blockedCurrentVariant) {
                                            onPrefs(nextPrefs)
                                            if (nextSetup.model != model.id || state.pending != null) {
                                                onPick(nextSetup)
                                            }
                                        }
                                    } else {
                                        onPrefs(nextPrefs)
                                    }
                                } else if (edit == PanelRow.EffortEdit.Live) {
                                    onApplyCurrent?.invoke(level)
                                } else if (level.isEmpty()) {
                                    onPrefs(prefs.resetOverride(row.provider.id, overrideModelId))
                                } else {
                                    onPrefs(prefs.setOverride(row.provider.id, overrideModelId, PanelOverride(effort = level)))
                                }
                            },
                        )
                    }
                }
            }
            effortNote?.takeIf(String::isNotBlank)?.let {
                Text(it, style = PersonaTheme.type.micro, color = palette.ink3)
            }
        }
        val speedAction: ((String) -> Unit)? = when {
            model.speeds.isEmpty() -> null
            onApplySpeed != null -> onApplySpeed
            starting -> { chosen -> onPrefs(prefs.setOverride(row.provider.id, overrideModelId, PanelOverride(speed = chosen))) }
            else -> null
        }
        if (speedAction != null) {
            SpeedSection(row.provider.engine, model.speeds, shownSpeed, onApplySpeed == null || !speedApplying, words, speedAction)
        }
        extra?.invoke()
        JDivider()
        val override = prefs.overrides[PanelPrefs.overrideKey(row.provider.id, overrideModelId)]
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(stringResource(when {
                row.kind == PanelRow.Kind.Favorite -> R.string.designsystem_modelpanel_setup_saved
                override != null -> R.string.designsystem_modelpanel_setup_customized
                else -> R.string.designsystem_modelpanel_setup_recommended
            }), Modifier.weight(1f), style = PersonaTheme.type.caption, color = palette.ink2)
            if (row.kind != PanelRow.Kind.Favorite && override != null && (edit == PanelRow.EffortEdit.Preference || variants != null)) JTextButton(stringResource(R.string.designsystem_modelpanel_reset),
                { onPrefs(prefs.resetOverride(row.provider.id, overrideModelId)) })
        }
        Spacer(Modifier.height(Tokens.Space.s))
    }
}

/** Live speed tier selector inside a model's setup page (web `SpeedSwitch`, #14495). */
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun SpeedSection(
    engine: String,
    speeds: List<SpeedOption>,
    selected: String,
    enabled: Boolean,
    words: ModelPanelWords,
    onSelect: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s), modifier = Modifier.testTag("model-panel-speed")) {
        Text(stringResource(R.string.designsystem_modelpanel_speed), style = PersonaTheme.type.callout, color = palette.ink)
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            speeds.forEach { option ->
                val active = selected == option.id
                val label = words.speed(option)
                Row(
                    Modifier.testTag("speed-option-${option.id}")
                        .heightIn(min = Tokens.MinTouch.android)
                        .clip(RoundedCornerShape(Tokens.Radius.control))
                        .background(if (active) palette.surfaceStrong else palette.surface)
                        .clickable(enabled = enabled, role = Role.RadioButton) {
                            if (!active) onSelect(option.id)
                        }
                        .semantics { this.selected = active; contentDescription = label }
                        .stableAlpha(if (enabled) 1f else DIMMED)
                        .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    JSpeedMark(option.id, size = Tokens.Size.markXS, tint = if (active) palette.ink else palette.ink2)
                    Text(label, style = PersonaTheme.type.caption.copy(fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal),
                        color = if (active) palette.ink else palette.ink2, maxLines = 1, softWrap = false)
                }
            }
        }
        val activeOption = speeds.firstOrNull { it.id == selected }
        val note = activeOption?.let { words.speedNote(engine, it) }
            ?: speeds.firstNotNullOfOrNull { words.speedNote(engine, it) }
        note?.takeIf(String::isNotBlank)?.let {
            Text(it, style = PersonaTheme.type.micro, color = palette.ink3)
        }
    }
}
