package persona.android.ui

import android.app.Application
import android.content.res.Configuration
import androidx.activity.compose.LocalOnBackPressedDispatcherOwner
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.RuleChain
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.android.R
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ExtensionConversationOrigin
import persona.core.contracts.api.ExtensionConversationVisit
import persona.core.contracts.generated.ExtensionConversationIntent
import persona.core.contracts.generated.ExtensionConversationScopeID
import persona.core.contracts.generated.ExtensionWorkspaceObjectRef
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(application = Application::class, sdk = [35], qualifiers = "en-w960dp-h1000dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ExtensionConversationUiTest {
    private val rule = createComposeRule()

    @get:Rule
    val host: RuleChain = RuleChain.outerRule(ComponentActivityHostRule()).around(rule)

    private class FakeVisit(
        override val origin: ExtensionConversationOrigin = ExtensionConversationOrigin("owner", "assistant-main", "notes", "home"),
        override val intent: ExtensionConversationIntent = ExtensionConversationIntent(
            scope = ExtensionConversationScopeID("item"),
            objectRef = ExtensionWorkspaceObjectRef("obj_1234"),
        ),
        private val onDismiss: () -> Unit,
    ) : ExtensionConversationVisit {
        var current: Boolean = true
        override var draft: String = ""
        override fun isCurrent(): Boolean = current
        override fun dismiss() {
            current = false
            onDismiss()
        }

        override suspend fun openBoundSession(): Boolean = false
    }

    private fun openVisit(
        presenter: ExtensionConversationPresenter,
        binding: ExtensionConversationBinding,
        context: ExtensionConversationContextSummary? = null,
    ): FakeVisit {
        lateinit var visit: FakeVisit
        visit = FakeVisit(onDismiss = { presenter.host.close(visit) })
        assertTrue(presenter.host.open(visit))
        if (context != null) presenter.setContext(context)
        presenter.applyBinding(binding)
        return visit
    }

    @Test
    fun tabletPanelAndPhoneSheetSwitchAutomaticallyAndBackGestureDismissesPanel() {
        val presenter = ExtensionConversationPresenter(initialWidthDp = 960f)
        var containerWidth by mutableStateOf(960.dp)
        var backTrigger: (() -> Unit)? = null

        rule.setContent {
            val backOwner = LocalOnBackPressedDispatcherOwner.current
            backTrigger = { backOwner?.onBackPressedDispatcher?.onBackPressed() }
            PersonaTheme(darkTheme = false) {
                Box(Modifier.size(containerWidth, 800.dp)) {
                    ExtensionConversationHostContainer(presenter = presenter) {
                        val rememberedCounter = remember { "page-state-preserved" }
                        Box(Modifier.fillMaxSize().testTag("underlying_extension_page")) {
                            Text(rememberedCounter)
                        }
                    }
                }
            }
        }

        openVisit(
            presenter,
            ExtensionConversationBinding.Unbound(suggestedPrompt = "List key next steps"),
            ExtensionConversationContextSummary(title = "Trip plan", focus = "Day 2"),
        )
        rule.waitForIdle()

        // Wide window renders side-by-side panel while keeping underlying extension page mounted.
        rule.onNodeWithTag(ExtensionConversationTags.PANEL).assertIsDisplayed()
        rule.onNodeWithText("page-state-preserved").assertIsDisplayed()
        rule.onNodeWithText("Trip plan").assertIsDisplayed()

        // Scope summary starts collapsed and expands on tap to reveal Shared here / Not shared.
        assertEquals(0, rule.onAllNodesWithTag(ExtensionConversationTags.SCOPE_DETAILS).fetchSemanticsNodes().size)
        rule.onNodeWithTag(ExtensionConversationTags.SCOPE_TOGGLE).performClick()
        rule.onNodeWithTag(ExtensionConversationTags.SCOPE_DETAILS).assertIsDisplayed()
        rule.onNodeWithText("Shared here").assertIsDisplayed()
        rule.onNodeWithText("Not shared").assertIsDisplayed()

        // Narrowing below 840dp degrades to Sheet while keeping draft intact.
        presenter.setDraft("Keep this note")
        containerWidth = 390.dp
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.SHEET).assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithTag(ExtensionConversationTags.PANEL).fetchSemanticsNodes().size)
        assertEquals("Keep this note", presenter.uiState.value.draft)

        // Widening back returns to Panel, and system Back dismisses cleanly while keeping underlying page.
        containerWidth = 960.dp
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.PANEL).assertIsDisplayed()

        rule.runOnUiThread { backTrigger?.invoke() }
        rule.waitForIdle()
        assertFalse(presenter.uiState.value.visible)
        assertEquals(0, rule.onAllNodesWithTag(ExtensionConversationTags.PANEL).fetchSemanticsNodes().size)
        rule.onNodeWithText("page-state-preserved").assertIsDisplayed()
    }

    @Test
    fun allFiveStatesRenderPlainLanguageAndPreserveDraftInDarkTheme() {
        val presenter = ExtensionConversationPresenter(initialWidthDp = 960f)
        var embeddedArgs by mutableStateOf<Pair<SessionKey, Boolean>?>(null)

        rule.setContent {
            PersonaTheme(darkTheme = true) {
                Box(Modifier.size(960.dp, 800.dp)) {
                    ExtensionConversationHostContainer(
                        presenter = presenter,
                        renderEmbeddedChat = { key, archived ->
                            embeddedArgs = key to archived
                            Box(Modifier.fillMaxSize().testTag(ExtensionConversationTags.EMBEDDED_CHAT)) {
                                Text(if (archived) "embedded-archived-chat" else "embedded-active-chat")
                            }
                        },
                    ) {
                        Box(Modifier.fillMaxSize())
                    }
                }
            }
        }

        // 1. Unbound state: suggestion populates draft; unwired Send preserves draft and shows notice.
        openVisit(
            presenter,
            ExtensionConversationBinding.Unbound(suggestedPrompt = "Help me refine this outline"),
        )
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.STATE_UNBOUND).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.SUGGESTION_CARD).performClick()
        rule.waitForIdle()
        assertEquals("Help me refine this outline", presenter.uiState.value.draft)
        rule.onNodeWithTag(ExtensionConversationTags.SEND_BUTTON).assertIsEnabled().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.FEEDBACK).assertIsDisplayed()
        assertEquals("Help me refine this outline", presenter.uiState.value.draft)

        // 2. Invalidated state: gentle notice, Reconnect & Start new buttons, draft preserved below.
        presenter.applyBinding(ExtensionConversationBinding.Invalidated(reason = "The item changed recently."))
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.STATE_INVALIDATED).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.RECONNECT_BUTTON).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.START_NEW_BUTTON).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.DRAFT_PRESERVED).assertIsDisplayed()
        assertEquals("Help me refine this outline", presenter.uiState.value.draft)

        // 3. Unsupported / error state: Retry button and draft preserved below.
        presenter.applyBinding(ExtensionConversationBinding.Unsupported())
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.STATE_UNSUPPORTED).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.RETRY_BUTTON).assertIsDisplayed()
        rule.onNode(
            hasSetTextAction() and hasAnyAncestor(hasTestTag(ExtensionConversationTags.DRAFT_INPUT)),
        ).performTextInput(" + more")
        rule.waitForIdle()
        assertTrue(presenter.uiState.value.draft.contains("Help me refine this outline"))

        // 4. Active bound state: embeds native ChatScreen slot (archived = false) and hides composer dock.
        val boundKey = SessionKey("hub-1", "session-9")
        presenter.applyBinding(ExtensionConversationBinding.Active(boundKey, title = "Outline discussion"))
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.STATE_ACTIVE).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.EMBEDDED_CHAT).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.OPEN_FULL_BUTTON).assertIsDisplayed()
        assertEquals(boundKey to false, embeddedArgs)
        assertEquals(0, rule.onAllNodesWithTag(ExtensionConversationTags.COMPOSER_DOCK).fetchSemanticsNodes().size)

        // 5. Archived bound state: shows soft archived banner + Start new button + read-only embedded chat.
        presenter.applyBinding(ExtensionConversationBinding.Archived(boundKey, title = "Outline discussion"))
        rule.waitForIdle()
        rule.onNodeWithTag(ExtensionConversationTags.STATE_ARCHIVED).assertIsDisplayed()
        rule.onNodeWithTag(ExtensionConversationTags.START_NEW_BUTTON).assertIsDisplayed()
        rule.onNodeWithText("embedded-archived-chat").assertIsDisplayed()
        assertEquals(boundKey to true, embeddedArgs)
    }

    @Test
    fun trilingualResourcesContainZeroEngineeringJargonOrExtensionSpecificTerms() {
        val baseContext = ApplicationProvider.getApplicationContext<Application>()
        val resourceIds = listOf(
            R.string.app_ext_collab_title,
            R.string.app_ext_collab_close,
            R.string.app_ext_collab_open_full,
            R.string.app_ext_collab_scope_region,
            R.string.app_ext_collab_scope_selected_only,
            R.string.app_ext_collab_scope_toggle,
            R.string.app_ext_collab_scope_included_label,
            R.string.app_ext_collab_scope_included_default,
            R.string.app_ext_collab_scope_excluded_label,
            R.string.app_ext_collab_scope_excluded_default,
            R.string.app_ext_collab_scope_reassurance,
            R.string.app_ext_collab_unbound_title,
            R.string.app_ext_collab_unbound_body,
            R.string.app_ext_collab_suggestion_label,
            R.string.app_ext_collab_suggestion_use,
            R.string.app_ext_collab_draft_label,
            R.string.app_ext_collab_draft_placeholder,
            R.string.app_ext_collab_draft_ready,
            R.string.app_ext_collab_draft_saved_local,
            R.string.app_ext_collab_draft_preserved,
            R.string.app_ext_collab_send,
            R.string.app_ext_collab_send_not_connected,
            R.string.app_ext_collab_archived_notice,
            R.string.app_ext_collab_start_new,
            R.string.app_ext_collab_invalidated_title,
            R.string.app_ext_collab_invalidated_body,
            R.string.app_ext_collab_reconnect,
            R.string.app_ext_collab_unsupported_title,
            R.string.app_ext_collab_local_draft,
            R.string.app_ext_collab_error_title,
            R.string.app_ext_collab_retry,
            R.string.app_ext_collab_action_unavailable,
            R.string.app_ext_collab_action_failed,
            R.string.app_ext_collab_open_failed,
        )
        val forbiddenTerms = listOf(
            "manager",
            "scope",
            "object_ref",
            "context_ref",
            "prompt_id",
            "rpc",
            "memory_sources",
            "session_id",
            "machine_id",
            "steam",
            "payload",
        )
        val locales = listOf(Locale.ENGLISH, Locale.SIMPLIFIED_CHINESE, Locale.JAPANESE)
        for (locale in locales) {
            val config = Configuration(baseContext.resources.configuration)
            config.setLocale(locale)
            val localizedContext = baseContext.createConfigurationContext(config)
            for (resId in resourceIds) {
                val text = localizedContext.getString(resId)
                assertTrue("Empty string for $locale/$resId", text.isNotBlank())
                val lower = text.lowercase(Locale.ROOT)
                for (term in forbiddenTerms) {
                    assertFalse(
                        "Forbidden jargon '$term' found in $locale string '$text'",
                        lower.contains(term),
                    )
                }
            }
        }
    }
}
