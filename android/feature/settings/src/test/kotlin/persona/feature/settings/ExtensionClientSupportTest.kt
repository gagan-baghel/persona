package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import android.content.res.Resources
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ExtensionUiEvent
import persona.core.contracts.api.CatalogExtension
import persona.core.contracts.api.ExtensionCatalog
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionListing
import persona.core.contracts.api.ExtensionMarket
import persona.core.contracts.api.ExtensionPermission
import persona.core.contracts.api.ExtensionPreview
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.api.ExtensionUiUnsupported
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewAction
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.PreviewManifest
import persona.core.contracts.generated.ExtensionPlatform
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ExtensionClientSupportTest {
    @get:Rule val rule = createComposeRule()

    private fun resourcesFor(locale: Locale): Resources {
        val base = ApplicationProvider.getApplicationContext<Context>()
        val config = Configuration(base.resources.configuration)
        config.setLocale(locale)
        return base.createConfigurationContext(config).resources
    }

    @Test
    fun canonicalOrderingDeduplicatesAndIgnoresBlankOrUnknownEntries() {
        assertEquals(listOf("ios", "mac", "android", "web"), ExtensionPlatform.ALL)

        val ordered = ExtensionClientSupportPresentation.canonicalPlatforms(
            listOf("web", "", "  ", "unknown", "android", "MAC", "ios", "web", " ios ")
        )
        assertEquals(listOf("ios", "mac", "android", "web"), ordered)

        assertTrue(ExtensionClientSupportPresentation.canonicalPlatforms(null).isEmpty())
        assertTrue(ExtensionClientSupportPresentation.canonicalPlatforms(emptyList()).isEmpty())
        assertTrue(ExtensionClientSupportPresentation.canonicalPlatforms(listOf("", "   ", "future-os")).isEmpty())
    }

    @Test
    fun undeclaredAndEmptyClientsShowNeitherBadgesNorNotice() {
        val res = resourcesFor(Locale.US)
        for (raw in listOf(null, emptyList(), listOf("", "   "))) {
            val presentation = ExtensionClientSupportPresentation.of(res, raw)
            assertTrue(presentation.platforms.isEmpty())
            assertTrue(presentation.isSupported)
            assertTrue(presentation.badgeLabels.isEmpty())
            assertNull(presentation.badgeText)
            assertNull(presentation.unsupportedNotice)
            assertFalse(presentation.hasContent)
        }
    }

    @Test
    fun singleKnownPlatformUsesLocalizedOnlyLabelInEnglishChineseAndJapanese() {
        val en = resourcesFor(Locale.US)
        val webOnlyEn = ExtensionClientSupportPresentation.of(en, listOf("web"))
        assertEquals(listOf("web"), webOnlyEn.platforms)
        assertFalse(webOnlyEn.isSupported)
        assertEquals(listOf("Web only"), webOnlyEn.badgeLabels)
        assertEquals("Web only", webOnlyEn.badgeText)
        assertEquals(
            "Open the extension’s pages on a supported device. You can still manage it here.",
            webOnlyEn.unsupportedNotice,
        )
        assertTrue(webOnlyEn.hasContent)

        val androidOnlyEn = ExtensionClientSupportPresentation.of(en, listOf("ANDROID"))
        assertEquals(listOf("android"), androidOnlyEn.platforms)
        assertTrue(androidOnlyEn.isSupported)
        assertEquals(listOf("Android only"), androidOnlyEn.badgeLabels)
        assertNull(androidOnlyEn.unsupportedNotice)

        val zh = resourcesFor(Locale.SIMPLIFIED_CHINESE)
        val webOnlyZh = ExtensionClientSupportPresentation.of(zh, listOf("web"))
        assertEquals(listOf("仅支持网页端"), webOnlyZh.badgeLabels)
        assertEquals("请在支持的设备上打开扩展页面。你仍可在此管理扩展。", webOnlyZh.unsupportedNotice)

        val ja = resourcesFor(Locale.JAPAN)
        val iosOnlyJa = ExtensionClientSupportPresentation.of(ja, listOf("ios"))
        assertEquals(listOf("iPhone と iPad のみ"), iosOnlyJa.badgeLabels)
        assertEquals("拡張機能のページは対応端末で開いてください。拡張機能の管理はここから行えます。", iosOnlyJa.unsupportedNotice)
    }

    @Test
    fun singleKnownWithUnknownDoesNotClaimOnly() {
        val res = resourcesFor(Locale.US)
        val presentation = ExtensionClientSupportPresentation.of(res, listOf("android", "future_device"))
        assertEquals(listOf("android"), presentation.platforms)
        assertTrue(presentation.isSupported)
        assertEquals(listOf("Android"), presentation.badgeLabels)
        assertEquals("Android", presentation.badgeText)
        assertNull(presentation.unsupportedNotice)
    }

    @Test
    fun multiplePlatformsOrderCanonicallyAndDetectAndroidSupport() {
        val res = resourcesFor(Locale.US)

        val unsupported = ExtensionClientSupportPresentation.of(res, listOf("web", "ios", "mac"))
        assertEquals(listOf("ios", "mac", "web"), unsupported.platforms)
        assertFalse(unsupported.isSupported)
        assertEquals(listOf("iPhone and iPad", "Mac", "Web"), unsupported.badgeLabels)
        assertEquals("iPhone and iPad, Mac, Web", unsupported.badgeText)
        assertEquals(
            "Open the extension’s pages on a supported device. You can still manage it here.",
            unsupported.unsupportedNotice,
        )

        val supported = ExtensionClientSupportPresentation.of(res, listOf("web", "android", "mac", "ios"))
        assertEquals(listOf("ios", "mac", "android", "web"), supported.platforms)
        assertTrue(supported.isSupported)
        assertEquals(listOf("iPhone and iPad", "Mac", "Android", "Web"), supported.badgeLabels)
        assertNull(supported.unsupportedNotice)
    }

    @Test
    fun unknownOnlyPlatformHidesBadgesAndShowsUnsupportedNotice() {
        val res = resourcesFor(Locale.US)
        val presentation = ExtensionClientSupportPresentation.of(res, listOf("future_os"))
        assertTrue(presentation.platforms.isEmpty())
        assertFalse(presentation.isSupported)
        assertTrue(presentation.badgeLabels.isEmpty())
        assertNull(presentation.badgeText)
        assertEquals(
            "Open the extension’s pages on a supported device. You can still manage it here.",
            presentation.unsupportedNotice,
        )
        assertTrue(presentation.hasContent)
    }

    @Test
    fun unsupportedClientPreservesCatalogInstallUpgradeAndUninstallActions() {
        val installable = CatalogExtension(market = "official", id = "web-board", name = "Web Board", version = "1.0.0", clients = listOf("web"))
        assertEquals(listOf(CatalogAction.Install), CatalogText.actions(installable))

        val upgradable = installable.copy(installed = "0.9.0", fromThisMarket = true, upgradable = true)
        assertEquals(listOf(CatalogAction.Upgrade, CatalogAction.Uninstall), CatalogText.actions(upgradable))
    }

    @Test
    fun extensionViewModelPreservesUnsupportedClientNoticeAndClearsOnFallbackView() = runBlocking {
        var mode = "unsupported_client"
        val hubMessage = "This extension view isn’t available on this device."
        val api = object : ExtensionApiStub() {
            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView =
                when (mode) {
                    "unsupported_client" -> throw ExtensionUiUnsupported(hubMessage, clientMessage = hubMessage)
                    "gateway" -> throw ExtensionUiUnsupported()
                    else -> ExtensionView(title = "Fallback", sections = listOf(ExtensionViewSection(items = listOf(ExtensionViewItem(type = "text", text = "Ready")))))
                }

            override suspend fun uiAction(
                extension: String, ui: String, action: String, context: ExtensionUiContext?, state: String?, values: Map<String, String>?,
            ): ExtensionUiResult = throw ExtensionUiUnsupported(hubMessage, clientMessage = hubMessage)
        }

        val model = ExtensionViewModel(api, "web-board", "main")
        model.load()
        assertTrue(model.state.value.unsupported)
        assertEquals(hubMessage, model.state.value.unsupportedMessage)
        assertNull(model.state.value.error)

        mode = "ok"
        model.load()
        assertFalse(model.state.value.unsupported)
        assertNull(model.state.value.unsupportedMessage)
        assertEquals("Fallback", model.state.value.view?.title)

        // Action returning unsupported_client clears the stale view and shows the notice.
        model.press(ExtensionViewAction("open"))
        assertTrue(model.state.value.unsupported)
        assertEquals(hubMessage, model.state.value.unsupportedMessage)
        assertNull(model.state.value.view)

        mode = "gateway"
        model.load()
        assertTrue(model.state.value.unsupported)
        assertNull(model.state.value.unsupportedMessage)
    }

    @Test
    fun previewSheetShowsPlatformBadgesAndNoticeWithConfirmEnabled() {
        val preview = ExtensionPreview(
            previewId = "pv-1",
            manifest = PreviewManifest(
                id = "web-board",
                name = "Board Studio",
                version = "1.4.0",
                clients = listOf("web", "mac"),
            ),
            permissions = listOf(ExtensionPermission("storage", "Local storage")),
            permissionsDigest = "sha256:abc",
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                PreviewSheet(extension = null, preview = preview, busy = false, onDismiss = {}, onConfirm = {})
            }
        }
        rule.onNodeWithText("Mac").assertIsDisplayed()
        rule.onNodeWithText("Web").assertIsDisplayed()
        rule.onNodeWithTag("extension-client-support-notice").assertIsDisplayed()
        rule.onNodeWithText("Agree and install").assertIsDisplayed().assertIsEnabled()
    }

    @Test
    fun installedExtensionListShowsPlatformBadgesOnlyWhenDeclared() {
        val installed = listOf(
            HubExtension(
                id = "web-board",
                name = "Board Studio",
                kind = "ui",
                status = "running",
                version = "1.4.0",
                source = "installed",
                enabled = true,
                clients = listOf("web"),
            ),
            HubExtension(
                id = "classic",
                name = "Classic Notes",
                kind = "ui",
                status = "running",
                version = "1.0.0",
                source = "installed",
                enabled = true,
            ),
        )
        val api = object : ExtensionApiStub() {
            override suspend fun listing() = ExtensionListing(installed, canInstall = true, markets = true)
            override suspend fun extensions() = installed
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ExtensionsPage(api, onBack = {}, onExtension = { _, _ -> }, onMarket = {})
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithText("Board Studio").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Web only").assertIsDisplayed()
        assertEquals(1, rule.onAllNodesWithTag("extension-client-support-badges", useUnmergedTree = true).fetchSemanticsNodes().size)
        rule.onNodeWithText("Classic Notes").assertIsDisplayed()
    }

    @Test
    fun extensionViewModelReloadUnsupportedClientClearsRenderedView() = runBlocking {
        var mode = "ok"
        val hubMessage = "This extension view isn’t available on this device."
        val liveView = ExtensionView(
            title = "Live Board",
            sections = listOf(
                ExtensionViewSection(
                    items = listOf(
                        ExtensionViewItem(type = "text", text = "Live board content"),
                        ExtensionViewItem(type = "button", title = "Sync board", action = ExtensionViewAction(id = "sync")),
                    ),
                ),
            ),
        )
        val api = object : ExtensionApiStub() {
            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView =
                when (mode) {
                    "ok" -> liveView
                    "unsupported_client" -> throw ExtensionUiUnsupported(hubMessage, clientMessage = hubMessage)
                    else -> throw ExtensionUiUnsupported()
                }
        }

        val model = ExtensionViewModel(api, "web-board", "board")
        model.load()
        assertNotNull(model.state.value.view)
        assertFalse(model.state.value.unsupported)
        assertNull(model.state.value.unsupportedMessage)

        // Reload (e.g. refresh_after, pull-to-refresh, resume redraw) receiving 404 unsupported_client must clear view.
        mode = "unsupported_client"
        model.load(keepTyped = true)
        assertNull(model.state.value.view)
        assertTrue(model.state.value.unsupported)
        assertEquals(hubMessage, model.state.value.unsupportedMessage)
        assertNull(model.state.value.error)

        // Recovering to a supported view and then invalidating while shown also clears the stale view.
        mode = "ok"
        model.load()
        assertNotNull(model.state.value.view)
        model.shown(true)
        mode = "unsupported_client"
        model.invalidate()
        assertNull(model.state.value.view)
        assertTrue(model.state.value.unsupported)
        assertEquals(hubMessage, model.state.value.unsupportedMessage)

        // Embedded gateway mismatch (clientMessage == null) keeps unsupported = true with unsupportedMessage = null.
        mode = "ok"
        model.load()
        assertNotNull(model.state.value.view)
        mode = "gateway"
        model.load(keepTyped = true)
        assertTrue(model.state.value.unsupported)
        assertNull(model.state.value.unsupportedMessage)
        assertNull(model.state.value.error)
    }

    @Test
    fun directExtensionUiPageReplacesRenderedViewWithUnsupportedNoticeOnReload() {
        val hubNotice = "This extension view isn’t available on this device."
        val events = MutableSharedFlow<ExtensionUiEvent>(extraBufferCapacity = 4)
        var unsupportedNow = false
        val api = object : ExtensionApiStub() {
            override val uiEvents = events
            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView {
                if (unsupportedNow) throw ExtensionUiUnsupported(hubNotice, clientMessage = hubNotice)
                return ExtensionView(
                    title = "Board Studio",
                    sections = listOf(
                        ExtensionViewSection(
                            items = listOf(
                                ExtensionViewItem(type = "text", text = "Live board content"),
                                ExtensionViewItem(type = "button", title = "Sync board", action = ExtensionViewAction(id = "sync")),
                            ),
                        ),
                    ),
                )
            }
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ExtensionUiPage(api, extensionId = "web-board", uiId = "board", title = "Board Studio", onBack = {})
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithText("Live board content").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Live board content").assertIsDisplayed()
        rule.onNodeWithText("Sync board").assertIsDisplayed().assertIsEnabled()

        // Invalidate triggers reload -> 404 unsupported_client replaces the interactive view with the notice.
        unsupportedNow = true
        assertTrue(events.tryEmit(ExtensionUiEvent(extension = "web-board", id = "board", invalidate = true)))

        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("extension-ui-unsupported-client").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText(hubNotice).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Live board content").fetchSemanticsNodes().isEmpty())
        assertTrue(rule.onAllNodesWithText("Sync board").fetchSemanticsNodes().isEmpty())
        assertTrue(rule.onAllNodesWithText("Retry").fetchSemanticsNodes().isEmpty())
    }

    @Test
    fun launcherPageHidesEmbeddedSectionOnUnsupportedGateway() {
        var renderCalls = 0
        val api = object : ExtensionApiStub() {
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?): List<ExtensionUiPlace> =
                listOf(ExtensionUiPlace(extension = "example-gateway", id = "panel", title = "Gateway Panel", placement = "launcher_section"))

            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView {
                renderCalls++
                throw ExtensionUiUnsupported()
            }
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                LauncherPage(machines = null, extensions = api, machineId = "workstation", name = "work", onBack = {})
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) { renderCalls > 0 }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Gateway Panel").fetchSemanticsNodes().isEmpty())
        assertTrue(rule.onAllNodesWithTag("extension-ui-unsupported-client").fetchSemanticsNodes().isEmpty())
    }

    @Test
    fun directExtensionUiPageFallsBackToLocalizedNoticeWhenHubOmitsMessage() {
        val api = object : ExtensionApiStub() {
            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView =
                throw ExtensionUiUnsupported("unsupported_client", clientMessage = "")
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ExtensionUiPage(api, extensionId = "web-board", uiId = "board", title = "Board Studio", onBack = {})
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("extension-ui-unsupported-client").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("This extension view isn’t available on this device.").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Retry").fetchSemanticsNodes().isEmpty())
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test
    fun english360dpScreensVerifyAndExportScreenshots() {
        verifyScreens(
            lang = "en",
            webOnlyLabel = "Web only",
            appleLabel = "iPhone and iPad",
            unavailableNotice = "Open the extension’s pages on a supported device. You can still manage it here.",
            directNotice = "This extension view isn’t available on this device.",
            installLabel = "Install",
            enabledLabel = "Enabled",
            retryLabel = "Retry",
        )
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test
    fun simplifiedChinese360dpScreensVerifyAndExportScreenshots() {
        verifyScreens(
            lang = "zh",
            webOnlyLabel = "仅支持网页端",
            appleLabel = "iPhone 和 iPad",
            unavailableNotice = "请在支持的设备上打开扩展页面。你仍可在此管理扩展。",
            directNotice = "此设备无法打开这个扩展界面。",
            installLabel = "安装",
            enabledLabel = "启用",
            retryLabel = "重试",
        )
    }

    private enum class Scene { MarketList, MarketDetail, InstalledDetail, DirectUi }

    private fun verifyScreens(
        lang: String,
        webOnlyLabel: String,
        appleLabel: String,
        unavailableNotice: String,
        directNotice: String,
        installLabel: String,
        enabledLabel: String,
        retryLabel: String,
    ) {
        val entries = listOf(
            CatalogExtension(
                market = "official",
                marketName = "Official extensions",
                id = "web-board",
                name = "Board Studio",
                version = "1.4.0",
                description = "Interactive board layout on desktop browsers",
                clients = listOf("web"),
                tags = listOf("board"),
                permissions = listOf(ExtensionPermission("network", "Network access", "Connect to example.com")),
            ),
            CatalogExtension(
                market = "official",
                marketName = "Official extensions",
                id = "apple-desk",
                name = "Apple Desk",
                version = "2.1.0",
                description = "Companion views across Apple devices and Web",
                clients = listOf("web", "mac", "ios"),
            ),
            CatalogExtension(
                market = "official",
                marketName = "Official extensions",
                id = "everywhere",
                name = "All Platforms",
                version = "3.0.0",
                description = "Explicitly supports every client platform",
                clients = listOf("web", "android", "mac", "ios"),
            ),
            CatalogExtension(
                market = "official",
                marketName = "Official extensions",
                id = "classic",
                name = "Classic Notes",
                version = "1.0.0",
                description = "Legacy extension without clients field",
            ),
        )
        val installed = HubExtension(
            id = "web-board",
            name = "Board Studio",
            kind = "ui",
            status = "running",
            version = "1.4.0",
            source = "installed",
            enabled = true,
            description = "Interactive board layout on desktop browsers",
            clients = listOf("web"),
        )
        val detail = ExtensionDetail(
            extension = installed,
            origin = "market:official/web-board",
            form = listOf(ExtensionField(name = "endpoint", type = "string", title = "Endpoint")),
        )
        val api = object : ExtensionApiStub() {
            override suspend fun catalog(query: String, market: String?, refresh: Boolean) = ExtensionCatalog(
                markets = listOf(ExtensionMarket("official", "https://extensions.example.com/catalog/", "Official extensions", official = true)),
                extensions = entries,
            )
            override suspend fun listing() = ExtensionListing(listOf(installed), canInstall = true, markets = true)
            override suspend fun extensions() = listOf(installed)
            override suspend fun extension(id: String) = detail
            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView =
                throw ExtensionUiUnsupported(directNotice, clientMessage = directNotice)
        }

        val shotsDir = System.getenv("PERSONA_B2_33_SHOTS_DIR")?.takeIf { it.isNotBlank() }?.let(::File)
        var dark by mutableStateOf(false)
        var scene by mutableStateOf(Scene.MarketList)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    androidx.compose.runtime.key(scene) {
                        when (scene) {
                            Scene.MarketList -> ExtensionMarketPage(api, onBack = {}, onExtension = {}, onMarkets = {})
                            Scene.MarketDetail -> ExtensionCatalogPage(api, marketId = "official", extensionId = "web-board", onBack = {}, onInstalled = {})
                            Scene.InstalledDetail -> ExtensionPage(api, extensionId = "web-board", onBack = {})
                            Scene.DirectUi -> ExtensionUiPage(api, extensionId = "web-board", uiId = "board", title = "Board Studio", onBack = {})
                        }
                    }
                }
            }
        }

        for (target in Scene.entries) {
            for (isDark in listOf(false, true)) {
                scene = target
                dark = isDark
                when (target) {
                    Scene.MarketList -> {
                        rule.waitUntil(timeoutMillis = 5_000) {
                            rule.onAllNodesWithText("Board Studio").fetchSemanticsNodes().isNotEmpty()
                        }
                        rule.onNodeWithText(webOnlyLabel).assertIsDisplayed()
                        assertTrue(rule.onAllNodesWithText(appleLabel).fetchSemanticsNodes().size >= 2)
                        assertEquals(3, rule.onAllNodesWithTag("extension-client-support-badges", useUnmergedTree = true).fetchSemanticsNodes().size)
                    }
                    Scene.MarketDetail -> {
                        rule.waitUntil(timeoutMillis = 5_000) {
                            rule.onAllNodesWithTag("extension-client-support-notice").fetchSemanticsNodes().isNotEmpty()
                        }
                        rule.onNodeWithText(webOnlyLabel).assertIsDisplayed()
                        rule.onNodeWithText(unavailableNotice).assertIsDisplayed()
                        rule.onNodeWithText(installLabel).assertIsDisplayed().assertIsEnabled()
                    }
                    Scene.InstalledDetail -> {
                        rule.waitUntil(timeoutMillis = 5_000) {
                            rule.onAllNodesWithText("Endpoint").fetchSemanticsNodes().isNotEmpty() &&
                                rule.onAllNodesWithTag("extension-client-support-notice").fetchSemanticsNodes().isNotEmpty()
                        }
                        rule.onNode(hasScrollToIndexAction()).performScrollToIndex(0)
                        rule.waitForIdle()
                        rule.onNodeWithText(enabledLabel).assertIsDisplayed().assertIsEnabled()
                        rule.onNodeWithText(webOnlyLabel).assertIsDisplayed()
                        rule.onNodeWithText(unavailableNotice).assertIsDisplayed()
                        rule.onNodeWithText("Endpoint").assertExists()
                    }
                    Scene.DirectUi -> {
                        rule.waitUntil(timeoutMillis = 5_000) {
                            rule.onAllNodesWithTag("extension-ui-unsupported-client").fetchSemanticsNodes().isNotEmpty()
                        }
                        rule.onNodeWithText(directNotice).assertIsDisplayed()
                        assertTrue(rule.onAllNodesWithText(retryLabel).fetchSemanticsNodes().isEmpty())
                    }
                }
                if (shotsDir != null) {
                    val fileName = "${target.name.lowercase()}_${lang}_${if (isDark) "dark" else "light"}.png"
                    rule.waitForIdle()
                    val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                    shotsDir.mkdirs()
                    File(shotsDir, fileName).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
                }
            }
        }
    }
}
