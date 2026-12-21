package persona.core.designsystem

import android.content.Context
import android.os.Build
import android.os.PowerManager
import androidx.annotation.MainThread
import androidx.annotation.StringRes
import androidx.compose.runtime.Composable
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import persona.core.contracts.api.PersonaManifest

/**
 * The three interface styles (Settings › Interface style). Pages are written once against the components in this module;
 * each style supplies its own tokens, component skins and app chrome. Light and dark follow the system unless
 * Light/dark ([ColorSchemeChoice]) pins one; the accent can be another theme color ([ThemeColor]).
 */
enum class AppStyle(val key: String, @StringRes val labelRes: Int, @StringRes val summaryRes: Int) {
    Glass("glass", R.string.designsystem_style_glass, R.string.designsystem_style_glass_summary),
    Brief("brief", R.string.designsystem_style_brief, R.string.designsystem_style_brief_summary),
    Board("board", R.string.designsystem_style_board, R.string.designsystem_style_board_summary);

    val label: String @Composable get() = stringResource(labelRes)
    val summary: String @Composable get() = stringResource(summaryRes)

    companion object {
        val Default = Glass
        fun fromKey(key: String?): AppStyle = entries.firstOrNull { it.key == key } ?: Default
    }
}

/** What the user asked for in the glass style; the device and the frame monitor can still lower it. */
enum class GlassPreference(val key: String, @StringRes val labelRes: Int) {
    Auto("auto", R.string.designsystem_glass_auto), Reduced("reduced", R.string.designsystem_glass_reduced);

    val label: String @Composable get() = stringResource(labelRes)

    companion object { fun fromKey(key: String?) = entries.firstOrNull { it.key == key } ?: Auto }
}

/** How glass is drawn: refraction (API 33+), plain blur, or opaque tinted panels. */
enum class GlassLevel { Liquid, Frosted, Solid }

/** Retired choices cannot return; unknown package ids keep their intent and draw the default until available. */
internal fun restoredPersonaId(id: String?): String =
    id?.takeUnless { it.isBlank() || it in PersonaManifest.RETIRED_IDS } ?: PersonaDesign.Default.id

enum class SidebarLayout(val key: String) {
    Separate("separate"),
    Merged("merged");

    companion object {
        /** Parses an explicitly saved layout choice, or null when unset/unknown. */
        fun fromKeyOrNull(key: String?): SidebarLayout? = entries.firstOrNull { it.key == key }

        /**
         * Resolves the layout in effect for a window width class (matching iOS `NavigationLayout.effective`):
         * an explicit user choice wins; otherwise regular windows (tablets / unfolded foldables) default to
         * [Merged] and compact screens default to [Separate].
         */
        fun effective(picked: SidebarLayout?, regular: Boolean): SidebarLayout =
            picked ?: if (regular) Merged else Separate

        /** Backward-compatible compact fallback when window size class is unavailable. */
        fun fromKey(key: String?): SidebarLayout = fromKeyOrNull(key) ?: Separate
    }
}

/** Coding Agent avatar backdrop preference: bare colored mark (default) or inside a circular card well. */
enum class AgentIconBackdrop(val key: String) {
    None("none"),
    Circle("circle");

    companion object {
        fun fromKey(key: String?): AgentIconBackdrop = entries.firstOrNull { it.key == key } ?: None
    }
}

/** Settings › Appearance › Sidebar icons (#10822): neutral monochrome ink (default) or per-page named color. */
enum class SidebarIconMode(val key: String) {
    Monochrome("monochrome"),
    Colored("colored");

    companion object {
        val Default = Monochrome
        fun fromKey(key: String?): SidebarIconMode = entries.firstOrNull { it.key == key } ?: Default
    }
}

/** Device-wide appearance choices; not tied to a hub, so they survive re-pairing. */
class AppStyleStore(context: Context) {
    private val app = context.applicationContext
    private val preferences = app.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE)
    private val currentStyle = MutableStateFlow(AppStyle.fromKey(preferences.getString(KEY_STYLE, null)))
    private val currentGlass = MutableStateFlow(GlassPreference.fromKey(preferences.getString(KEY_GLASS, null)))
    private val glassBuild by lazy {
        val version = app.packageManager.getPackageInfo(app.packageName, 0).longVersionCode
        val sdk = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.BAKLAVA) Build.VERSION.SDK_INT_FULL else Build.VERSION.SDK_INT
        "$version:$sdk"
    }
    private val glassScope get() = "$glassBuild:${currentGlass.value.key}:"
    val style: StateFlow<AppStyle> = currentStyle.asStateFlow()
    val glass: StateFlow<GlassPreference> = currentGlass.asStateFlow()
    private val currentNativeInboxChats = MutableStateFlow(preferences.getBoolean(KEY_NATIVE_INBOX_CHATS, true))
    val nativeInboxChats: StateFlow<Boolean> = currentNativeInboxChats.asStateFlow()
    fun setNativeInboxChats(enabled: Boolean) {
        preferences.edit().putBoolean(KEY_NATIVE_INBOX_CHATS, enabled).apply()
        currentNativeInboxChats.value = enabled
    }

    /** Settings › Labs: the experimental terminal renderer, off by default on each device. */
    private val currentTerminalNativeVt = MutableStateFlow(preferences.getBoolean(KEY_TERMINAL_NATIVE_VT, false))
    val terminalNativeVt: StateFlow<Boolean> = currentTerminalNativeVt.asStateFlow()
    fun setTerminalNativeVt(enabled: Boolean) {
        preferences.edit().putBoolean(KEY_TERMINAL_NATIVE_VT, enabled).apply()
        currentTerminalNativeVt.value = enabled
    }

    /** Settings › Connectors › Lark: the optional Messages place on this device, independent of the current hub. */
    private val currentLarkHomeMessages = MutableStateFlow(preferences.getBoolean(KEY_LARK_HOME_MESSAGES, false))
    val larkHomeMessages: StateFlow<Boolean> = currentLarkHomeMessages.asStateFlow()
    fun setLarkHomeMessages(enabled: Boolean) {
        preferences.edit().putBoolean(KEY_LARK_HOME_MESSAGES, enabled).apply()
        currentLarkHomeMessages.value = enabled
    }

    /** Settings › Appearance: auto-open the "Needs you" tray on entering Main chat (#17100); off by default. */
    private val currentNeedsYouAutoOpen = MutableStateFlow(readNeedsYouAutoOpen())
    val needsYouAutoOpen: StateFlow<Boolean> = currentNeedsYouAutoOpen.asStateFlow()
    fun setNeedsYouAutoOpen(enabled: Boolean) {
        preferences.edit().apply {
            if (enabled) putBoolean(KEY_NEEDS_YOU_AUTO_OPEN, true) else remove(KEY_NEEDS_YOU_AUTO_OPEN)
        }.apply()
        currentNeedsYouAutoOpen.value = enabled
    }

    private fun readNeedsYouAutoOpen(): Boolean = try {
        preferences.getBoolean(KEY_NEEDS_YOU_AUTO_OPEN, false)
    } catch (_: ClassCastException) {
        false
    }

    /** Settings › Appearance: Return Key Sends in the chat composer (#8178); off by default. */
    private val currentReturnKeySends = MutableStateFlow(readReturnKeySends())
    val returnKeySends: StateFlow<Boolean> = currentReturnKeySends.asStateFlow()
    fun setReturnKeySends(enabled: Boolean) {
        preferences.edit().apply {
            if (enabled) putBoolean(KEY_RETURN_KEY_SENDS, true) else remove(KEY_RETURN_KEY_SENDS)
        }.apply()
        currentReturnKeySends.value = enabled
    }

    private fun readReturnKeySends(): Boolean = try {
        preferences.getBoolean(KEY_RETURN_KEY_SENDS, false)
    } catch (_: ClassCastException) {
        false
    }

    /** Settings › Appearance: show live and latest-turn token speed (TPS) in Assistant chats (#26174); off by default. */
    private val currentAssistantTokenSpeed = MutableStateFlow(readAssistantTokenSpeed())
    val assistantTokenSpeed: StateFlow<Boolean> = currentAssistantTokenSpeed.asStateFlow()
    fun setAssistantTokenSpeed(enabled: Boolean) {
        preferences.edit().apply {
            if (enabled) putBoolean(KEY_ASSISTANT_TOKEN_SPEED, true) else remove(KEY_ASSISTANT_TOKEN_SPEED)
        }.apply()
        currentAssistantTokenSpeed.value = enabled
    }

    private fun readAssistantTokenSpeed(): Boolean = try {
        preferences.getBoolean(KEY_ASSISTANT_TOKEN_SPEED, false)
    } catch (_: ClassCastException) {
        false
    }

    private val currentSidebarChoice = MutableStateFlow(SidebarLayout.fromKeyOrNull(preferences.getString(KEY_SIDEBAR, null)))
    /** Explicit device-local layout choice, or null when automatic (Merged on regular windows, Separate on compact). */
    val sidebarChoice: StateFlow<SidebarLayout?> = currentSidebarChoice.asStateFlow()

    /** Resolves the effective layout for a window with [regular] width class. */
    fun effectiveSidebar(regular: Boolean): SidebarLayout = SidebarLayout.effective(currentSidebarChoice.value, regular)

    private val currentSidebar = MutableStateFlow(SidebarLayout.effective(currentSidebarChoice.value, regular = false))
    val sidebar: StateFlow<SidebarLayout> = currentSidebar.asStateFlow()

    fun setSidebar(layout: SidebarLayout) {
        preferences.edit().putString(KEY_SIDEBAR, layout.key).apply()
        currentSidebarChoice.value = layout
        currentSidebar.value = layout
    }

    fun clearSidebarChoice() {
        preferences.edit().remove(KEY_SIDEBAR).apply()
        currentSidebarChoice.value = null
        currentSidebar.value = SidebarLayout.Separate
    }

    /** Settings › Appearance › Sidebar icons (#10822): Monochrome (default, stores no key) or Colored. */
    private val currentSidebarIconMode = MutableStateFlow(readSidebarIconMode())
    val sidebarIconMode: StateFlow<SidebarIconMode> = currentSidebarIconMode.asStateFlow()

    fun setSidebarIconMode(mode: SidebarIconMode) {
        preferences.edit().apply {
            if (mode == SidebarIconMode.Colored) putString(KEY_SIDEBAR_ICON_MODE, mode.key)
            else remove(KEY_SIDEBAR_ICON_MODE)
        }.apply()
        currentSidebarIconMode.value = mode
    }

    private fun readSidebarIconMode(): SidebarIconMode = try {
        SidebarIconMode.fromKey(preferences.getString(KEY_SIDEBAR_ICON_MODE, null))
    } catch (_: ClassCastException) {
        SidebarIconMode.Default
    }

    /** Settings › Appearance: show conversation task trees on this device, off by default. */
    private val currentSidebarConversationTree = MutableStateFlow(preferences.getBoolean(KEY_SIDEBAR_CONVERSATION_TREE, false))
    val sidebarConversationTreeEnabled: StateFlow<Boolean> = currentSidebarConversationTree.asStateFlow()

    fun setSidebarConversationTreeEnabled(enabled: Boolean) {
        preferences.edit().apply {
            if (enabled) putBoolean(KEY_SIDEBAR_CONVERSATION_TREE, true) else remove(KEY_SIDEBAR_CONVERSATION_TREE)
        }.apply()
        currentSidebarConversationTree.value = enabled
    }

    /**
     * Settings › Appearance: maximum visible Directions in the sidebar before folding overflow on this device
     * (`0` = no limit, default; key omitted from storage when at default).
     */
    private val currentDirectionsMaxVisible = MutableStateFlow(readDirectionsMaxVisible())
    val directionsMaxVisible: StateFlow<Int> = currentDirectionsMaxVisible.asStateFlow()

    fun setDirectionsMaxVisible(limit: Int) {
        val normalized = normalizeDirectionsMaxVisible(limit)
        preferences.edit().apply {
            if (normalized == DIRECTIONS_MAX_VISIBLE_DEFAULT) remove(KEY_SIDEBAR_DIRECTIONS_MAX_VISIBLE)
            else putInt(KEY_SIDEBAR_DIRECTIONS_MAX_VISIBLE, normalized)
        }.apply()
        currentDirectionsMaxVisible.value = normalized
    }

    private fun readDirectionsMaxVisible(): Int = try {
        normalizeDirectionsMaxVisible(preferences.getInt(KEY_SIDEBAR_DIRECTIONS_MAX_VISIBLE, DIRECTIONS_MAX_VISIBLE_DEFAULT))
    } catch (_: ClassCastException) {
        DIRECTIONS_MAX_VISIBLE_DEFAULT
    }

    private val currentTheme = MutableStateFlow(preferences.getString(KEY_THEME, null))
    val themeKey: StateFlow<String?> = currentTheme.asStateFlow()
    fun setTheme(key: String?) {
        preferences.edit().putString(KEY_THEME, key).apply()
        currentTheme.value = key
    }
    private val currentPersona = MutableStateFlow(restoredPersonaId(preferences.getString(KEY_PERSONA, null)))
    /** Settings › Appearance › Persona look: a built-in's id or a hub package's ([PersonaStore]), kept while the package is away. */
    val personaId: StateFlow<String> = currentPersona.asStateFlow()
    private val currentFace = MutableStateFlow(PersonaDesign.fromId(currentPersona.value))
    /** The built-in face to draw: the chosen one, or the default while a package is chosen (it shows over this). */
    val face: StateFlow<PersonaDesign> = currentFace.asStateFlow()

    private val currentScheme = MutableStateFlow(ColorSchemeChoice.fromKey(preferences.getString(KEY_SCHEME, null)))
    /** Settings › Appearance › Light/Dark: the system's (the default), or always light or dark. */
    val scheme: StateFlow<ColorSchemeChoice> = currentScheme.asStateFlow()
    private val currentColor = MutableStateFlow(ThemeColor.fromKey(preferences.getString(KEY_COLOR, null)))
    /** Settings › Appearance › Theme color: the style's own (the default), the persona's, or a fixed accent. */
    val color: StateFlow<ThemeColor> = currentColor.asStateFlow()
    private val currentDensity = MutableStateFlow(LayoutDensity.fromKey(preferences.getString(KEY_DENSITY, null)))
    /** Settings › Appearance › Layout density: Standard (the default) or Compact, on this phone. */
    val density: StateFlow<LayoutDensity> = currentDensity.asStateFlow()

    private val currentAgentIconBackdrop = MutableStateFlow(AgentIconBackdrop.fromKey(preferences.getString(KEY_AGENT_ICON_BACKDROP, null)))
    /** Settings › Appearance › Agent icons: bare mark (None, default) or circular card well (Circle). */
    val agentIconBackdrop: StateFlow<AgentIconBackdrop> = currentAgentIconBackdrop.asStateFlow()

    fun setAgentIconBackdrop(choice: AgentIconBackdrop) {
        preferences.edit().apply {
            if (choice == AgentIconBackdrop.Circle) putString(KEY_AGENT_ICON_BACKDROP, choice.key)
            else remove(KEY_AGENT_ICON_BACKDROP)
        }.apply()
        currentAgentIconBackdrop.value = choice
    }

    private val currentAgentEngineBadge = MutableStateFlow(readAgentEngineBadge())
    /** Settings › Appearance › Hosting engine corner badge: shown by default. */
    val agentEngineBadge: StateFlow<Boolean> = currentAgentEngineBadge.asStateFlow()

    fun setAgentEngineBadge(enabled: Boolean) {
        preferences.edit().apply {
            if (enabled) remove(KEY_AGENT_ENGINE_BADGE) else putBoolean(KEY_AGENT_ENGINE_BADGE, false)
        }.apply()
        currentAgentEngineBadge.value = enabled
    }

    private fun readAgentEngineBadge(): Boolean = try {
        preferences.getBoolean(KEY_AGENT_ENGINE_BADGE, true)
    } catch (_: ClassCastException) {
        true
    }

    /** Settings › Appearance: Persona banner in chat screenshots (#9578); off by default on this device. */
    private val currentScreenshotBannerEnabled = MutableStateFlow(readScreenshotBannerEnabled())
    val screenshotBannerEnabled: StateFlow<Boolean> = currentScreenshotBannerEnabled.asStateFlow()

    fun setScreenshotBannerEnabled(enabled: Boolean) {
        preferences.edit().putBoolean(KEY_SCREENSHOT_BANNER, enabled).apply()
        currentScreenshotBannerEnabled.value = enabled
    }

    private fun readScreenshotBannerEnabled(): Boolean = try {
        preferences.getBoolean(KEY_SCREENSHOT_BANNER, false)
    } catch (_: ClassCastException) {
        false
    }

    /** Settings › Agents: offer "Put in terminal" on shell code blocks in chats; on by default on this device. */
    private val currentPutInTerminal = MutableStateFlow(readPutInTerminalEnabled())
    val putInTerminalEnabled: StateFlow<Boolean> = currentPutInTerminal.asStateFlow()

    fun setPutInTerminalEnabled(enabled: Boolean) {
        preferences.edit().apply {
            if (enabled) remove(KEY_PUT_IN_TERMINAL) else putBoolean(KEY_PUT_IN_TERMINAL, false)
        }.apply()
        currentPutInTerminal.value = enabled
    }

    private fun readPutInTerminalEnabled(): Boolean = try {
        preferences.getBoolean(KEY_PUT_IN_TERMINAL, true)
    } catch (_: ClassCastException) {
        true
    }

    init {
        ActiveStyle.value = currentStyle.value
        AppAppearance.scheme = currentScheme.value
        LayoutDensity.apply(currentDensity.value)
    }

    fun setDensity(choice: LayoutDensity) {
        preferences.edit().putString(KEY_DENSITY, choice.key).apply()
        currentDensity.value = choice
        LayoutDensity.apply(choice)
    }

    fun setScheme(choice: ColorSchemeChoice) {
        preferences.edit().putString(KEY_SCHEME, choice.key).apply()
        currentScheme.value = choice
        AppAppearance.scheme = choice
    }

    fun setColor(choice: ThemeColor) {
        preferences.edit().putString(KEY_COLOR, choice.key).apply()
        currentColor.value = choice
    }

    /**
     * Settings › Appearance › Tone (#32656): light's and dark's, each kept apart on this phone. Default stores no key, so
     * a phone that never chose one reads exactly as before; an unknown or mistyped value reads as Default.
     */
    private val currentTones = MutableStateFlow(ToneChoice(SurfaceTone.fromKey(readString(KEY_TONE_LIGHT)), SurfaceTone.fromKey(readString(KEY_TONE_DARK))))
    val tones: StateFlow<ToneChoice> = currentTones.asStateFlow()

    fun setTone(dark: Boolean, tone: SurfaceTone) {
        saveChoice(if (dark) KEY_TONE_DARK else KEY_TONE_LIGHT, tone.key.takeUnless { tone == SurfaceTone.Default })
        val next = if (dark) currentTones.value.copy(dark = tone) else currentTones.value.copy(light = tone)
        currentTones.value = next
        AppAppearance.tones = next
    }

    /** Settings › Appearance › Text size (#32656): Standard (no key) or a step smaller or larger than the system's. */
    private val currentTextSize = MutableStateFlow(TextSize.fromKey(readString(KEY_TEXT_SIZE)))
    val textSize: StateFlow<TextSize> = currentTextSize.asStateFlow()

    fun setTextSize(size: TextSize) {
        saveChoice(KEY_TEXT_SIZE, size.key.takeUnless { size == TextSize.Default })
        currentTextSize.value = size
        AppAppearance.textSize = size
    }

    /** Settings › Appearance › Processing & working status (#32656): Auto and no capsule store no keys. */
    private val currentTurnLoading = MutableStateFlow(TurnLoadingStyle(
        TurnLoadingIcon.fromKey(readString(KEY_TURN_LOADING_ICON)), TurnLoadingSurface.fromKey(readString(KEY_TURN_LOADING_SURFACE))))
    val turnLoading: StateFlow<TurnLoadingStyle> = currentTurnLoading.asStateFlow()

    fun setTurnLoadingIcon(icon: TurnLoadingIcon) {
        saveChoice(KEY_TURN_LOADING_ICON, icon.key.takeUnless { icon == TurnLoadingIcon.Default })
        updateTurnLoading(currentTurnLoading.value.copy(icon = icon))
    }

    fun setTurnLoadingSurface(surface: TurnLoadingSurface) {
        saveChoice(KEY_TURN_LOADING_SURFACE, surface.key.takeUnless { surface == TurnLoadingSurface.Default })
        updateTurnLoading(currentTurnLoading.value.copy(surface = surface))
    }

    private fun updateTurnLoading(next: TurnLoadingStyle) {
        currentTurnLoading.value = next
        AppAppearance.turnLoading = next
    }

    init {
        AppAppearance.tones = currentTones.value
        AppAppearance.textSize = currentTextSize.value
        AppAppearance.turnLoading = currentTurnLoading.value
    }

    private fun readString(key: String): String? = try {
        preferences.getString(key, null)
    } catch (_: ClassCastException) {
        null
    }

    /** Writes [value], or removes the key for a default (null), so defaults leave nothing behind. */
    private fun saveChoice(key: String, value: String?) {
        preferences.edit().apply { if (value == null) remove(key) else putString(key, value) }.apply()
    }

    fun setStyle(style: AppStyle) {
        preferences.edit().putString(KEY_STYLE, style.key).apply()
        currentStyle.value = style
        ActiveStyle.value = style
    }

    @MainThread
    fun setGlass(preference: GlassPreference) {
        preferences.edit().putString(KEY_GLASS, preference.key).remove(KEY_GLASS_CEILING).apply()
        currentGlass.value = preference
        GlassThrottle.preferenceChanged(this)
    }

    /** Restores the learned level before the main window draws its first frame. */
    @MainThread
    fun restoreGlassThrottle() {
        val saved = try {
            preferences.getString(KEY_GLASS_CEILING, null)
        } catch (_: ClassCastException) {
            null
        }
        val level = saved?.let { record ->
            val scope = glassScope
            GlassLevel.entries.firstOrNull { record == "$scope${it.name}" }
        }
        if (level == null && preferences.contains(KEY_GLASS_CEILING)) {
            preferences.edit().remove(KEY_GLASS_CEILING).apply()
        }
        GlassThrottle.restore(this, level ?: GlassLevel.Liquid)
    }

    internal fun saveGlassCeiling(level: GlassLevel) {
        preferences.edit().putString(KEY_GLASS_CEILING, "$glassScope${level.name}").apply()
    }

    fun setFace(design: PersonaDesign) = setPersonaId(design.id)

    /** Whether this phone chose a look itself (the key is written only by a choice): what moves up to a hub that keeps the choice. */
    val personaChosen: Boolean get() = preferences.contains(KEY_PERSONA)

    fun setPersonaId(id: String) {
        val restored = restoredPersonaId(id)
        preferences.edit().putString(KEY_PERSONA, restored).apply()
        currentPersona.value = restored
        currentFace.value = PersonaDesign.fromId(restored)
    }

    /** The level glass actually renders at, before any runtime downgrade. */
    fun deviceLevel(preference: GlassPreference): GlassLevel {
        val power = app.getSystemService(PowerManager::class.java)
        return when {
            preference == GlassPreference.Reduced || power?.isPowerSaveMode == true -> GlassLevel.Solid
            Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU -> GlassLevel.Liquid
            else -> GlassLevel.Frosted
        }
    }

    private companion object {
        const val KEY_SIDEBAR = "sidebar-layout"
        const val KEY_STYLE = "style"
        const val KEY_GLASS = "glass"
        const val KEY_GLASS_CEILING = "glass-ceiling-v1"
        const val KEY_PERSONA = "persona"
        const val KEY_THEME = "extension-theme"
        const val KEY_SCHEME = "scheme"
        const val KEY_COLOR = "color"
        const val KEY_DENSITY = "layout-density"
        const val KEY_NATIVE_INBOX_CHATS = "native-inbox-chats"
        const val KEY_TERMINAL_NATIVE_VT = "terminal-native-vt"
        const val KEY_LARK_HOME_MESSAGES = "integrations.lark.enabled"
        const val KEY_NEEDS_YOU_AUTO_OPEN = "needs_you_auto_open"
        const val KEY_RETURN_KEY_SENDS = "return_key_sends"
        const val KEY_AGENT_ICON_BACKDROP = "agent_icon_backdrop"
        const val KEY_AGENT_ENGINE_BADGE = "agent_engine_badge"
        const val KEY_SIDEBAR_ICON_MODE = "sidebar_icons"
        const val KEY_SIDEBAR_CONVERSATION_TREE = "sidebar_conversation_tree"
        const val KEY_SIDEBAR_DIRECTIONS_MAX_VISIBLE = "sidebar_directions_max_visible"
        const val KEY_ASSISTANT_TOKEN_SPEED = "assistant_token_speed"
        const val KEY_SCREENSHOT_BANNER = "screenshot_banner"
        const val KEY_PUT_IN_TERMINAL = "chat_put_in_terminal"
        const val KEY_TONE_LIGHT = "tone-light"
        const val KEY_TONE_DARK = "tone-dark"
        const val KEY_TEXT_SIZE = "text-size"
        const val KEY_TURN_LOADING_ICON = "turn-loading-icon"
        const val KEY_TURN_LOADING_SURFACE = "turn-loading-surface"
    }
}

/** Minimum Android API level supporting `Activity.ScreenCaptureCallback` for chat screenshot banners (#9578). */
const val SCREENSHOT_BANNER_MIN_API = Build.VERSION_CODES.UPSIDE_DOWN_CAKE

/** Whether the current Android version supports `Activity.ScreenCaptureCallback` (#9578). */
fun isScreenshotBannerSupported(sdkInt: Int = Build.VERSION.SDK_INT): Boolean =
    sdkInt >= SCREENSHOT_BANNER_MIN_API

/** Default maximum visible Directions in the sidebar (`0` = no limit, no automatic overflow folding). */
const val DIRECTIONS_MAX_VISIBLE_DEFAULT = 0

/** Standard presets for Settings › Appearance › Directions in the sidebar. */
val DIRECTIONS_MAX_VISIBLE_PRESETS: List<Int> = listOf(0, 3, 5, 8, 10)

/** Normalizes any non-positive limit to [DIRECTIONS_MAX_VISIBLE_DEFAULT] (`0` = no limit). */
fun normalizeDirectionsMaxVisible(value: Int): Int = if (value > 0) value else DIRECTIONS_MAX_VISIBLE_DEFAULT

val LocalAppStyleStore = staticCompositionLocalOf<AppStyleStore?> { null }

/** Lowers glass for sustained missed frames and remembers the result for the current build, SDK, and preference. */
object GlassThrottle {
    val ceiling = mutableStateOf(GlassLevel.Liquid)

    @Volatile
    var evaluation = 0L
        private set

    private var store: AppStyleStore? = null

    @MainThread
    internal fun restore(store: AppStyleStore, level: GlassLevel) {
        this.store = store
        ceiling.value = level
        evaluation++
    }

    @MainThread
    internal fun preferenceChanged(store: AppStyleStore) {
        if (this.store === store) restore(store, GlassLevel.Liquid)
    }

    @MainThread
    fun lower(deviceLevel: GlassLevel = GlassLevel.Liquid) {
        val level = when (maxOf(deviceLevel, ceiling.value)) {
            GlassLevel.Liquid -> GlassLevel.Frosted
            GlassLevel.Frosted -> GlassLevel.Solid
            GlassLevel.Solid -> return
        }
        store?.saveGlassCeiling(level)
        ceiling.value = level
    }
}

/**
 * The style of the root theme, for the legacy helpers ([PersonaTypography], [statusTone]) that are not composable.
 * Reading it inside composition still subscribes, so a style switch recomposes their callers.
 */
internal val ActiveStyle = mutableStateOf(AppStyle.Default)
