package persona.core.designsystem

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.click
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.compose.ui.unit.width
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.icons.PhIcons
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h900dp-mdpi")
class ComposerDensityTest {
    @get:Rule val rule = createComposeRule()

    @After fun reset() {
        LayoutDensity.apply(LayoutDensity.Default)
        HardwareKeyboardActivity.clear()
    }

    @Test fun homeGlassFrameUsesBubbleCornersInCompactOnly() = assertBubbleCornerScale(home = true)

    @Test fun fallbackGlassFrameUsesBubbleCornersInCompactOnly() = assertBubbleCornerScale(home = false)

    @Test fun compactAgentComposerPlacesItsControlsWithoutEmptyAccessorySpace() {
        var expanded by mutableStateOf(false)
        rule.setContent {
            LayoutDensity.apply(LayoutDensity.Standard)
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                ComposerFrame(
                    modifier = Modifier.width(360.dp).testTag("frame"),
                    expanded = expanded,
                    useShellSurface = true,
                    accessory = {},
                    leading = {
                        JIconButton(PhIcons.Plus, null, {}, Modifier.testTag("attach"))
                        if (expanded) JIconButton(PhIcons.Keyboard, null, {}, Modifier.testTag("keyboard"))
                    },
                ) { Box(Modifier.size(40.dp)) }
            }
        }

        val idle = rule.onNodeWithTag("frame").getUnclippedBoundsInRoot()
        val idleAttach = rule.onNodeWithTag("attach").getUnclippedBoundsInRoot()
        assertEquals(64f, (idle.bottom - idle.top).value, 0.5f)
        assertEquals(38f, ((idleAttach.right + idleAttach.left) / 2 - idle.left).value, 0.5f)
        assertEquals(32f, ((idleAttach.top + idleAttach.bottom) / 2 - idle.top).value, 0.5f)

        rule.runOnIdle { expanded = true }
        val open = rule.onNodeWithTag("frame").getUnclippedBoundsInRoot()
        val openAttach = rule.onNodeWithTag("attach").getUnclippedBoundsInRoot()
        val keyboard = rule.onNodeWithTag("keyboard").getUnclippedBoundsInRoot()
        assertEquals(116f, (open.bottom - open.top).value, 0.5f)
        assertEquals(42f, ((openAttach.right + openAttach.left) / 2 - open.left).value, 0.5f)
        assertEquals(48f, (keyboard.right - keyboard.left).value, 0.5f)
        assertEquals(0f, (keyboard.left - openAttach.right).value, 0.5f)
        assertEquals(36f, (open.bottom - (keyboard.bottom + keyboard.top) / 2).value, 0.5f)
    }

    @Test fun emptyAccessoryAddsNoExtraHeightInAnyStyle() {
        var style by mutableStateOf(AppStyle.Glass)
        var home by mutableStateOf(false)
        rule.setContent {
            LayoutDensity.apply(LayoutDensity.Standard)
            CompositionLocalProvider(LocalHomeChrome provides if (home) HomeChrome(emptyList(), "chat", {}, {}) else null) {
                PersonaTheme(style = style, reduceMotion = true) {
                    Column(Modifier.width(360.dp)) {
                        ComposerFrame(Modifier.testTag("null-acc"), accessory = null) { Text("Message") }
                        ComposerFrame(Modifier.testTag("empty-acc"), accessory = {}) { Text("Message") }
                    }
                }
            }
        }
        for (s in AppStyle.entries) for (isHome in listOf(false, true)) {
            rule.runOnIdle { style = s; home = isHome }
            val withoutAcc = rule.onNodeWithTag("null-acc").getUnclippedBoundsInRoot().height
            val withEmpty = rule.onNodeWithTag("empty-acc").getUnclippedBoundsInRoot().height
            assertEquals("$s home=$isHome: empty accessory must not add vertical padding", withoutAcc.value, withEmpty.value, 0.5f)
        }
    }

    @Test fun briefAndBoardExpandedComposerKeepCompactVerticalDepthAndTouchTargets() {
        var style by mutableStateOf(AppStyle.Brief)
        var expanded by mutableStateOf(false)
        var addClicks = 0
        var mentionClicks = 0
        rule.setContent {
            LayoutDensity.apply(LayoutDensity.Standard)
            PersonaTheme(style = style, reduceMotion = true) {
                ComposerFrame(
                    modifier = Modifier.width(360.dp).testTag("frame"),
                    expanded = expanded,
                    accessory = {},
                    leading = {
                        JIconButton(PhIcons.Plus, "Add", { addClicks++ }, Modifier.testTag("add"))
                        if (expanded) JIconButton(PhIcons.At, "Mention", { mentionClicks++ }, Modifier.testTag("mention"))
                    },
                    trailing = {
                        JIconButton(PhIcons.Microphone, "Dictate", {}, Modifier.testTag("mic"))
                        SendButton({}, Modifier.testTag("send"))
                    },
                ) {
                    Text("Ask Persona", Modifier.testTag("field"))
                }
            }
        }
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        for (s in listOf(AppStyle.Brief, AppStyle.Board)) {
            rule.runOnIdle { style = s; expanded = false; addClicks = 0; mentionClicks = 0 }
            val idleFrame = rule.onNodeWithTag("frame").getUnclippedBoundsInRoot()
            val idleSend = rule.onNodeWithTag("send").getUnclippedBoundsInRoot()
            assertTrue("$s idle send touch height >= 48dp", idleSend.height >= Tokens.MinTouch.android)
            // Compact idle height: top(4) + 48dp input row + bottom(6) = 58dp (down from 64-72dp).
            assertTrue("$s idle frame height (${idleFrame.height}) <= 60dp", idleFrame.height <= 60.dp)

            rule.runOnIdle { expanded = true }
            val openFrame = rule.onNodeWithTag("frame").getUnclippedBoundsInRoot()
            val openAdd = rule.onNodeWithTag("add").getUnclippedBoundsInRoot()
            val openMention = rule.onNodeWithTag("mention").getUnclippedBoundsInRoot()
            val openSend = rule.onNodeWithTag("send").getUnclippedBoundsInRoot()
            val addTouch = rule.onNodeWithTag("add").fetchSemanticsNode().touchBoundsInRoot
            val mentionTouch = rule.onNodeWithTag("mention").fetchSemanticsNode().touchBoundsInRoot
            // Balanced 36dp vertical layout box with 4dp top/bottom breathing room keeps icons clear of both the
            // input surface and keyboard top while preserving full 48x48dp touch targets.
            assertEquals("$s expanded add layout height", JChipTokens.height.value, openAdd.height.value, 0.5f)
            assertEquals("$s expanded add layout width", Tokens.MinTouch.android.value, openAdd.width.value, 0.5f)
            assertTrue("$s expanded add touch width (${addTouch.width}) >= $minTouchPx", addTouch.width >= minTouchPx - 0.5f)
            assertTrue("$s expanded add touch height (${addTouch.height}) >= $minTouchPx", addTouch.height >= minTouchPx - 0.5f)
            assertTrue("$s expanded mention touch width (${mentionTouch.width}) >= $minTouchPx", mentionTouch.width >= minTouchPx - 0.5f)
            assertTrue("$s expanded mention touch height (${mentionTouch.height}) >= $minTouchPx", mentionTouch.height >= minTouchPx - 0.5f)
            assertEquals("$s expanded toolbar top gap below input row", Tokens.Space.xs.value, (openAdd.top - openSend.bottom).value, 0.5f)
            assertEquals("$s expanded toolbar bottom breathing room", Tokens.Space.xs.value, (openFrame.bottom - openAdd.bottom).value, 0.5f)
            // Balanced expanded height: top(4) + 48dp input + gap(4) + 36dp toolbar + bottom(4) = 96dp (down from 102dp in #14032).
            assertTrue("$s expanded frame height (${openFrame.height}) <= 98dp", openFrame.height <= 98.dp)

            rule.onNodeWithTag("add").performClick()
            rule.onNodeWithTag("mention").performClick()
            rule.runOnIdle {
                assertEquals("$s add button click dispatched", 1, addClicks)
                assertEquals("$s mention button click dispatched", 1, mentionClicks)
            }
        }
    }

    @Test fun stackedTrayAndAccessoryChipsEliminate48dpLayoutBloatWhileKeepingTouchTargets() {
        var style by mutableStateOf(AppStyle.Brief)
        var trayClicks = 0
        var chipClicks = 0
        rule.setContent {
            LayoutDensity.apply(LayoutDensity.Standard)
            PersonaTheme(style = style, reduceMotion = true) {
                Column(Modifier.width(360.dp).padding(top = Tokens.Space.l)) {
                    Row(Modifier.testTag("tray-row")) {
                        AssistantTrayEntry(
                            label = "Needs you",
                            count = 2,
                            tone = AssistantTrayTone.Pending,
                            expanded = false,
                            description = "Collapsed",
                            onClick = { trayClicks++ },
                            modifier = Modifier.testTag("tray-entry"),
                        )
                    }
                    Box(Modifier.size(Tokens.Space.l))
                    ComposerFrame(
                        modifier = Modifier.testTag("composer"),
                        expanded = true,
                        accessory = {
                            JChip("Default: agy", Modifier.testTag("acc-chip"), onClick = { chipClicks++ })
                        },
                        leading = { JIconButton(PhIcons.Plus, "Add", {}, Modifier.testTag("add")) },
                        trailing = { SendButton({}, Modifier.testTag("send")) },
                    ) {
                        Text("Ask Persona", Modifier.testTag("field"))
                    }
                }
            }
        }
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s; trayClicks = 0; chipClicks = 0 }
            val trayRow = rule.onNodeWithTag("tray-row").getUnclippedBoundsInRoot()
            val trayEntry = rule.onNodeWithTag("tray-entry").getUnclippedBoundsInRoot()
            val trayTouch = rule.onNodeWithTag("tray-entry").fetchSemanticsNode().touchBoundsInRoot
            val accChip = rule.onNodeWithTag("acc-chip").getUnclippedBoundsInRoot()
            val accTouch = rule.onNodeWithTag("acc-chip").fetchSemanticsNode().touchBoundsInRoot
            val composer = rule.onNodeWithTag("composer").getUnclippedBoundsInRoot()

            // Tray row matches the visible capsule/chip height rather than inflating to 48dp.
            assertEquals("$s tray row height matches visible entry", trayEntry.height.value, trayRow.height.value, 0.5f)
            assertTrue("$s tray row height (${trayRow.height}) < 48dp", trayRow.height < Tokens.MinTouch.android)
            assertTrue("$s tray entry touch height (${trayTouch.height}) >= $minTouchPx", trayTouch.height >= minTouchPx - 0.5f)

            // Accessory chip sits flush to ComposerFrame's top token padding (4dp in Brief/Board; 4+4+4=12dp inside Glass card).
            assertEquals("$s accessory chip visible height", JChipTokens.height.value, accChip.height.value, 0.5f)
            assertTrue("$s accessory chip touch height (${accTouch.height}) >= $minTouchPx", accTouch.height >= minTouchPx - 0.5f)
            if (s != AppStyle.Glass) {
                val topInset = accChip.top - composer.top
                assertEquals("$s accessory chip starts at ComposerFrame top padding (no +6dp bloat)", Tokens.Space.xs.value, topInset.value, 0.5f)
            }

            // Real taps reach both the visual center and outside-edge 48dp touch floor of compact controls.
            val chipBounds = rule.onNodeWithTag("acc-chip").fetchSemanticsNode().boundsInRoot
            val trayBounds = rule.onNodeWithTag("tray-entry").fetchSemanticsNode().boundsInRoot
            val outsideOffsetPx = with(rule.density) { 4.dp.toPx() }
            rule.onRoot().performTouchInput { click(trayBounds.center) }
            rule.onRoot().performTouchInput { click(Offset(trayBounds.center.x, trayBounds.top - outsideOffsetPx)) }
            rule.onRoot().performTouchInput { click(chipBounds.center) }
            rule.onRoot().performTouchInput { click(Offset(chipBounds.center.x, chipBounds.top - outsideOffsetPx)) }
            rule.runOnIdle {
                assertEquals("$s tray center + outside-edge taps delivered", 2, trayClicks)
                assertEquals("$s accessory chip center + outside-edge taps delivered", 2, chipClicks)
            }
        }
    }

    @Test fun singleItemQueueStripStaysCompactAndInteractiveAcrossStylesAndLargeText() {
        var style by mutableStateOf(AppStyle.Brief)
        var fontScale by mutableStateOf(1f)
        val picked = mutableListOf<Int>()
        rule.setContent {
            LayoutDensity.apply(LayoutDensity.Standard)
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, fontScale = fontScale)) {
                PersonaTheme(style = style, reduceMotion = true) {
                    QueueStrip(
                        title = "排队中 1 条 · Persona 忙完会依次处理",
                        items = listOf("为什么这条排队消息占了这么高"),
                        onItem = { picked += it },
                        modifier = Modifier.width(360.dp).testTag("queue"),
                        initiallyExpanded = true,
                    )
                }
            }
        }
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s; fontScale = 1f }
            val strip = rule.onNodeWithTag("queue").getUnclippedBoundsInRoot()
            val header = rule.onNodeWithContentDescription("排队中 1 条 · Persona 忙完会依次处理，已展开")
            val headerBounds = header.getUnclippedBoundsInRoot()
            assertTrue("$s queue header touch height (${headerBounds.height}) >= 48dp", headerBounds.height >= Tokens.MinTouch.android)
            val row = rule.onNodeWithContentDescription("第 1 条：为什么这条排队消息占了这么高")
            val rowBounds = row.getUnclippedBoundsInRoot()
            val minRow = if (s == AppStyle.Glass) JChipTokens.height else Tokens.Size.slimBar
            assertTrue("$s queue row height (${rowBounds.height}) >= $minRow", rowBounds.height >= minRow)
            // Single-item expanded strip keeps header (48dp) + one row compact across all styles.
            assertTrue("$s single-item expanded queue height (${strip.height}) <= 104dp", strip.height <= 104.dp)
            picked.clear()
            row.performClick()
            rule.waitForIdle()
            assertEquals("$s row click delivers index", listOf(0), picked)

            // 2.0x system font scale stays readable, unclipped, and clickable.
            rule.runOnIdle { fontScale = 2f }
            row.assertIsDisplayed()
            val largeBounds = row.getUnclippedBoundsInRoot()
            assertTrue("$s 2.0x row fits inside strip bounds", largeBounds.top >= strip.top && largeBounds.bottom <= rule.onNodeWithTag("queue").getUnclippedBoundsInRoot().bottom)
        }
    }

    @Test fun writesHomeGlassFramesForInspection() {
        var compact by mutableStateOf(false)
        var dark by mutableStateOf(false)
        var fontScale by mutableStateOf(1f)
        rule.setContent {
            LayoutDensity.apply(if (compact) LayoutDensity.Compact else LayoutDensity.Standard)
            CompositionLocalProvider(LocalHomeChrome provides HomeChrome(emptyList(), "chat", {}, {})) {
                CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, fontScale = fontScale)) {
                    PersonaTheme(darkTheme = dark, style = AppStyle.Glass, reduceMotion = true) {
                        Column(Modifier.testTag("shot").width(360.dp).background(PersonaTheme.palette.background)) {
                            ComposerFrame { Text("Message") }
                        }
                    }
                }
            }
        }
        val out = File(System.getProperty("persona.shots") ?: "build/composer-density-shots").apply { mkdirs() }
        for (isCompact in listOf(false, true)) for (isDark in listOf(false, true)) for (scale in listOf(1f, 2f)) {
            compact = isCompact
            dark = isDark
            fontScale = scale
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            val name = "composer-${if (isCompact) "compact" else "standard"}-${if (isDark) "dark" else "light"}${if (scale == 1f) "" else "-large-text"}.png"
            File(out, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    @Test fun hardwareKeyboardFloatingImeSignalRequiresConnectedKeyboardAndClosedSoftIme() {
        var hardKeyboardHidden by mutableStateOf(Configuration.HARDKEYBOARDHIDDEN_YES)
        var overrideValue by mutableStateOf<Boolean?>(null)
        var defaultSignal = false
        var softImeOpenSignal = false
        var noKeyboardSignal = false
        var undefinedKeyboardSignal = false

        rule.setContent {
            val config = Configuration(LocalConfiguration.current).apply {
                this.hardKeyboardHidden = hardKeyboardHidden
            }
            CompositionLocalProvider(
                LocalConfiguration provides config,
                LocalHardwareKeyboardFloatingIme provides overrideValue,
            ) {
                defaultSignal = isHardwareKeyboardFloatingIme(imeBottomPx = 0, navigationBarBottomPx = 48, density = 1f)
                softImeOpenSignal = isHardwareKeyboardFloatingIme(
                    hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_NO,
                    imeBottomPx = 240,
                    navigationBarBottomPx = 48,
                    density = 1f,
                )
                noKeyboardSignal = isHardwareKeyboardFloatingIme(
                    hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_YES,
                    keyboard = Configuration.KEYBOARD_NOKEYS,
                    connectedAlphabeticKeyboard = false,
                    physicalKeyObserved = false,
                    imeBottomPx = 0,
                    navigationBarBottomPx = 48,
                    density = 1f,
                )
                undefinedKeyboardSignal = isHardwareKeyboardFloatingIme(
                    hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_UNDEFINED,
                    keyboard = Configuration.KEYBOARD_UNDEFINED,
                    connectedAlphabeticKeyboard = false,
                    physicalKeyObserved = false,
                    imeBottomPx = 0,
                    navigationBarBottomPx = 48,
                    density = 1f,
                )
            }
        }

        rule.runOnIdle {
            assertFalse("touch/no external keyboard defaults to false", defaultSignal)
            assertFalse("external keyboard with software IME open must remain false", softImeOpenSignal)
            assertFalse("HARDKEYBOARDHIDDEN_YES must be false", noKeyboardSignal)
            assertFalse("HARDKEYBOARDHIDDEN_UNDEFINED must be false", undefinedKeyboardSignal)
        }

        rule.runOnIdle { hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_NO }
        rule.runOnIdle {
            assertTrue("external keyboard connected with software IME closed enables floating IME layout", defaultSignal)
            assertFalse("software IME open (> 0px) disables floating IME layout even with external keyboard", softImeOpenSignal)
        }

        rule.runOnIdle { overrideValue = false }
        rule.runOnIdle {
            assertFalse("LocalHardwareKeyboardFloatingIme=false overrides Configuration", defaultSignal)
        }

        rule.runOnIdle {
            hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_YES
            overrideValue = true
        }
        rule.runOnIdle {
            assertTrue("LocalHardwareKeyboardFloatingIme=true overrides Configuration", defaultSignal)
        }
    }

    @Test fun hardwareKeyboardFloatingImePlacesExpandedToolbarAboveFieldAndPreservesFieldIdentity() {
        var style by mutableStateOf(AppStyle.Brief)
        var home by mutableStateOf(false)
        var useShellSurface by mutableStateOf(false)
        var expanded by mutableStateOf(false)
        var hardKeyboardHidden by mutableStateOf(Configuration.HARDKEYBOARDHIDDEN_NO)
        var value by mutableStateOf(TextFieldValue("hello world", TextRange(2, 7)))
        var focused by mutableStateOf(false)
        var disposals = 0
        var addClicks = 0
        var mentionClicks = 0
        var modeClicks = 0
        var pillClicks = 0
        var micClicks = 0
        var sendClicks = 0

        rule.setContent {
            LayoutDensity.apply(LayoutDensity.Standard)
            val focusRequester = remember { FocusRequester() }
            val config = Configuration(LocalConfiguration.current).apply {
                this.hardKeyboardHidden = hardKeyboardHidden
            }
            CompositionLocalProvider(
                LocalConfiguration provides config,
                LocalHomeChrome provides if (home) HomeChrome(emptyList(), "chat", {}, {}) else null,
            ) {
                PersonaTheme(style = style, reduceMotion = true) {
                    ComposerFrame(
                        modifier = Modifier.width(360.dp).testTag("frame"),
                        expanded = expanded,
                        useShellSurface = useShellSurface,
                        accessory = {
                            JChip("Default: agy", Modifier.testTag("acc-chip"))
                        },
                        leading = {
                            JIconButton(PhIcons.Plus, "Add", { addClicks++ }, Modifier.testTag("add"))
                            if (expanded) {
                                JIconButton(PhIcons.At, "Mention", { mentionClicks++ }, Modifier.testTag("mention"))
                                JIconButton(PhIcons.SlidersHorizontal, "Mode", { modeClicks++ }, Modifier.testTag("mode"))
                            }
                        },
                        trailing = {
                            if (expanded && style == AppStyle.Glass) {
                                if (useShellSurface) Spacer(Modifier.weight(1f))
                                JChip("Sonnet 4.6", Modifier.testTag("model-pill"), onClick = { pillClicks++ })
                            }
                            JIconButton(PhIcons.Microphone, "Dictate", { micClicks++ }, Modifier.testTag("mic"))
                            SendButton({ sendClicks++ }, Modifier.testTag("send"))
                        },
                    ) {
                        DisposableEffect(Unit) { onDispose { disposals++ } }
                        BasicTextField(
                            value = value,
                            onValueChange = { value = it },
                            modifier = Modifier.fillMaxWidth().testTag("field")
                                .focusRequester(focusRequester)
                                .onFocusChanged { focused = it.isFocused },
                            textStyle = PersonaTheme.type.body.copy(color = PersonaTheme.palette.ink),
                        )
                    }
                }
            }
        }

        data class Case(val style: AppStyle, val home: Boolean, val shell: Boolean)
        val cases = listOf(
            Case(AppStyle.Brief, home = false, shell = false),
            Case(AppStyle.Board, home = false, shell = false),
            Case(AppStyle.Glass, home = false, shell = false),
            Case(AppStyle.Glass, home = true, shell = false),
            Case(AppStyle.Glass, home = false, shell = true),
        )

        for (c in cases) {
            val label = "${c.style}(home=${c.home},shell=${c.shell})"
            rule.runOnIdle {
                style = c.style
                home = c.home
                useShellSurface = c.shell
                expanded = false
                hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_NO
                addClicks = 0; mentionClicks = 0; modeClicks = 0; pillClicks = 0; micClicks = 0; sendClicks = 0
            }
            rule.waitForIdle()
            val disposalsBefore = disposals
            // Focus the field, set a non-collapsed selection, and expand with hardware keyboard connected (toolbar above field).
            rule.onNodeWithTag("field").performClick()
            rule.runOnIdle {
                value = TextFieldValue("hello world", TextRange(2, 7))
                expanded = true
            }
            rule.waitForIdle()

            rule.onNodeWithTag("field").assertIsFocused()
            assertEquals("$label field must not be disposed across focus/expand", disposalsBefore, disposals)
            assertEquals("$label draft text preserved", "hello world", value.text)
            assertEquals("$label selection preserved", TextRange(2, 7), value.selection)
            assertTrue("$label focus callback reports focused", focused)

            val frame = rule.onNodeWithTag("frame").getUnclippedBoundsInRoot()
            val acc = rule.onNodeWithTag("acc-chip").getUnclippedBoundsInRoot()
            val add = rule.onNodeWithTag("add").getUnclippedBoundsInRoot()
            val mention = rule.onNodeWithTag("mention").getUnclippedBoundsInRoot()
            val mode = rule.onNodeWithTag("mode").getUnclippedBoundsInRoot()
            val mic = rule.onNodeWithTag("mic").getUnclippedBoundsInRoot()
            val send = rule.onNodeWithTag("send").getUnclippedBoundsInRoot()
            val field = rule.onNodeWithTag("field").getUnclippedBoundsInRoot()

            // 1. Accessory sits at top, expanded toolbar sits below accessory and ABOVE the input field.
            assertTrue("$label accessory above toolbar (${acc.bottom} <= ${add.top})", acc.bottom <= add.top + 0.5.dp)
            assertTrue("$label add button above field (${add.bottom} <= ${field.top})", add.bottom <= field.top + 0.5.dp)
            assertTrue("$label mention button above field (${mention.bottom} <= ${field.top})", mention.bottom <= field.top + 0.5.dp)
            assertTrue("$label mode button above field (${mode.bottom} <= ${field.top})", mode.bottom <= field.top + 0.5.dp)
            assertTrue("$label toolbar buttons do not overlap horizontally", add.right <= mention.left + 0.5.dp && mention.right <= mode.left + 0.5.dp)

            if (c.style == AppStyle.Glass) {
                val pill = rule.onNodeWithTag("model-pill").getUnclippedBoundsInRoot()
                assertTrue("$label Glass model pill above field (${pill.bottom} <= ${field.top})", pill.bottom <= field.top + 0.5.dp)
                assertTrue("$label Glass mic above field (${mic.bottom} <= ${field.top})", mic.bottom <= field.top + 0.5.dp)
                assertTrue("$label Glass send above field (${send.bottom} <= ${field.top})", send.bottom <= field.top + 0.5.dp)
                assertTrue("$label Glass toolbar controls do not overlap horizontally",
                    mode.right <= pill.left + 0.5.dp && pill.right <= mic.left + 0.5.dp && mic.right <= send.left + 0.5.dp)
            } else {
                // Brief and Board keep mic and send on the input row to the right of the text field.
                assertTrue("$label trailing controls sit beside field without overlap",
                    field.right <= mic.left + 0.5.dp && mic.right <= send.left + 0.5.dp)
            }

            // 2. Field sits at the bottom of ComposerFrame: bottom gap <= 14dp (and + 48dp 3-button nav bar <= 62dp < 81dp WeType flip threshold).
            val fieldToFrameBottom = frame.bottom - field.bottom
            assertTrue("$label field bottom gap to frame bottom ($fieldToFrameBottom) <= 14dp", fieldToFrameBottom <= 14.dp)
            assertTrue("$label field bottom to screen bottom with 48dp nav bar (${fieldToFrameBottom + 48.dp}) <= 62dp",
                fieldToFrameBottom + 48.dp <= 62.dp)

            // 3. Every control is visible and clickable.
            rule.onNodeWithTag("add").assertIsDisplayed().performClick()
            rule.onNodeWithTag("mention").assertIsDisplayed().performClick()
            rule.onNodeWithTag("mode").assertIsDisplayed().performClick()
            if (c.style == AppStyle.Glass) {
                rule.onNodeWithTag("model-pill").assertIsDisplayed().performClick()
            }
            rule.onNodeWithTag("mic").assertIsDisplayed().performClick()
            rule.onNodeWithTag("send").assertIsDisplayed().performClick()
            rule.runOnIdle {
                assertEquals("$label add click", 1, addClicks)
                assertEquals("$label mention click", 1, mentionClicks)
                assertEquals("$label mode click", 1, modeClicks)
                if (c.style == AppStyle.Glass) assertEquals("$label model pill click", 1, pillClicks)
                assertEquals("$label mic click", 1, micClicks)
                assertEquals("$label send click", 1, sendClicks)
            }

            // 4. Disconnecting hardware keyboard (or opening software IME) restores the original bottom toolbar without disposing field.
            rule.runOnIdle { hardKeyboardHidden = Configuration.HARDKEYBOARDHIDDEN_YES }
            val softFrame = rule.onNodeWithTag("frame").getUnclippedBoundsInRoot()
            val softAdd = rule.onNodeWithTag("add").getUnclippedBoundsInRoot()
            val softField = rule.onNodeWithTag("field").getUnclippedBoundsInRoot()
            val softFieldToFrameBottom = softFrame.bottom - softField.bottom
            assertTrue("$label default/soft-IME layout places field above bottom toolbar (${softField.bottom} <= ${softAdd.top})",
                softField.bottom <= softAdd.top + 0.5.dp)
            assertTrue("$label default/soft-IME field bottom gap ($softFieldToFrameBottom) >= 44dp",
                softFieldToFrameBottom >= 44.dp)
            assertEquals("$label switching toolbar position must not dispose field", disposalsBefore, disposals)
            assertEquals("$label draft text still preserved", "hello world", value.text)
            assertEquals("$label selection still preserved", TextRange(2, 7), value.selection)
        }
    }

    private fun assertBubbleCornerScale(home: Boolean) {
        var compact by mutableStateOf(false)
        rule.setContent {
            LayoutDensity.apply(if (compact) LayoutDensity.Compact else LayoutDensity.Standard)
            Column(Modifier.background(Backdrop)) {
                CompositionLocalProvider(
                    LocalHomeChrome provides if (home) HomeChrome(emptyList(), "chat", {}, {}) else null,
                ) {
                    PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                        ComposerFrame(Modifier.testTag("composer").width(320.dp)) { Text("Message") }
                    }
                }
            }
        }
        val standard = cornerPixel()

        compact = true
        rule.waitForIdle()
        assertNotEquals("the Compact frame covers the probe that Standard leaves outside its corner", standard, cornerPixel())

        compact = false
        rule.waitForIdle()
        assertEquals("returning to Standard restores the original corner", standard, cornerPixel())
    }

    private fun cornerPixel(): Int {
        val bitmap = rule.onNodeWithTag("composer").captureToImage().asAndroidBitmap()
        val x = with(rule.density) { (Tokens.Space.m + 4.dp).toPx() }.toInt()
        val y = with(rule.density) { (Tokens.Space.s + 4.dp).toPx() }.toInt()
        return bitmap.getPixel(x, y)
    }

    private companion object {
        val Backdrop = Color(0xFFFF00FF)
    }
}
