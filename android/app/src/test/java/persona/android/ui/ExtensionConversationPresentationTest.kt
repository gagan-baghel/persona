package persona.android.ui

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ExtensionConversationOrigin
import persona.core.contracts.api.ExtensionConversationVisit
import persona.core.contracts.generated.ExtensionConversationIntent
import persona.core.contracts.generated.ExtensionConversationScopeID
import persona.core.contracts.generated.ExtensionWorkspaceContextRef
import persona.core.contracts.generated.ExtensionWorkspaceObjectRef
import persona.core.contracts.generated.ExtensionWorkspacePresentation
import persona.core.contracts.generated.ExtensionWorkspacePromptID

class ExtensionConversationPresentationTest {
    private val defaultOrigin = ExtensionConversationOrigin("owner", "assistant-main", "notes", "home")
    private val defaultIntent = ExtensionConversationIntent(
        scope = ExtensionConversationScopeID("item"),
        objectRef = ExtensionWorkspaceObjectRef("obj_1001"),
        contextRef = ExtensionWorkspaceContextRef("ctx_2002"),
        promptId = ExtensionWorkspacePromptID("starter"),
    )

    /** Mirrors C21 `ExtensionConversationPage` draft retention across same-object reopen and clearing on object/scope/page change. */
    private class SimulatedPage(
        private val presenter: ExtensionConversationPresenter,
        private val origin: ExtensionConversationOrigin = ExtensionConversationOrigin("owner", "assistant-main", "notes", "home"),
        var onOpenBound: suspend (SessionKey) -> Boolean = { true },
    ) {
        private var current: FakeVisit? = null
        private var previousIntent: ExtensionConversationIntent? = null
        private var retainedDraft: String = ""
        val openedSessions = mutableListOf<SessionKey>()

        fun open(intent: ExtensionConversationIntent): FakeVisit {
            current?.let { retire(it) }
            if (previousIntent?.scope != intent.scope || previousIntent?.objectRef != intent.objectRef) {
                retainedDraft = ""
            }
            previousIntent = intent
            val next = FakeVisit(intent)
            current = next
            assertTrue(presenter.host.open(next))
            return next
        }

        fun leavePage() {
            previousIntent = null
            retainedDraft = ""
            current?.let { retire(it) }
        }

        private fun retire(visit: FakeVisit) {
            if (current === visit) current = null
            presenter.host.close(visit)
        }

        inner class FakeVisit(override val intent: ExtensionConversationIntent) : ExtensionConversationVisit {
            override val origin: ExtensionConversationOrigin = this@SimulatedPage.origin
            var forceRetired: Boolean = false

            override fun isCurrent(): Boolean = !forceRetired && current === this

            override var draft: String
                get() = if (isCurrent()) retainedDraft else ""
                set(value) {
                    if (isCurrent()) retainedDraft = value
                }

            override fun dismiss() {
                if (current === this) retire(this)
            }

            override suspend fun openBoundSession(): Boolean {
                if (!isCurrent()) return false
                val key = presenter.host.verifiedSession(this) ?: return false
                if (!isCurrent()) return false
                val ok = onOpenBound(key)
                if (ok) {
                    openedSessions += key
                    dismiss()
                }
                return ok
            }
        }
    }

    @Test
    fun layoutResolvesSheetOnNarrowAndPanelOnWideWithAutomaticFallback() {
        assertEquals(
            ExtensionConversationLayoutMode.Sheet,
            ExtensionConversationLayout.resolve(390f, ExtensionWorkspacePresentation.Panel),
        )
        assertEquals(
            ExtensionConversationLayoutMode.Sheet,
            ExtensionConversationLayout.resolve(839f, ExtensionWorkspacePresentation.Adaptive),
        )
        assertEquals(
            ExtensionConversationLayoutMode.Panel,
            ExtensionConversationLayout.resolve(840f, ExtensionWorkspacePresentation.Adaptive),
        )
        assertEquals(
            ExtensionConversationLayoutMode.Panel,
            ExtensionConversationLayout.resolve(1024f, ExtensionWorkspacePresentation.Panel),
        )
        assertEquals(
            ExtensionConversationLayoutMode.Sheet,
            ExtensionConversationLayout.resolve(1024f, ExtensionWorkspacePresentation.Sheet),
        )
        assertEquals(
            ExtensionConversationLayoutMode.Sheet,
            ExtensionConversationLayout.resolve(1024f, ExtensionWorkspacePresentation.Panel, supportsPanel = false),
        )
        assertEquals(
            ExtensionConversationLayoutMode.Sheet,
            ExtensionConversationLayout.resolve(Float.NaN, ExtensionWorkspacePresentation.Panel),
        )
    }

    @Test
    fun resizingWindowDegradesPanelToSheetWithoutLosingDraft() {
        val presenter = ExtensionConversationPresenter(
            initialWidthDp = 960f,
            initialBinding = { ExtensionConversationBinding.Unbound() },
        )
        val page = SimulatedPage(presenter)
        page.open(defaultIntent)
        presenter.setDraft("Keep this note across window resize")

        assertEquals(ExtensionConversationLayoutMode.Panel, presenter.uiState.value.layoutMode)
        assertEquals("Keep this note across window resize", presenter.uiState.value.draft)

        presenter.syncLayout(600f)
        assertEquals(ExtensionConversationLayoutMode.Sheet, presenter.uiState.value.layoutMode)
        assertTrue(presenter.uiState.value.visible)
        assertEquals("Keep this note across window resize", presenter.uiState.value.draft)

        presenter.syncLayout(960f, allowPanel = false)
        assertEquals(ExtensionConversationLayoutMode.Sheet, presenter.uiState.value.layoutMode)

        presenter.syncLayout(960f, allowPanel = true)
        assertEquals(ExtensionConversationLayoutMode.Panel, presenter.uiState.value.layoutMode)
        assertEquals("Keep this note across window resize", presenter.uiState.value.draft)
    }

    @Test
    fun draftSurvivesFiveStateTransitionsAndSameObjectReopenButClearsOnObjectSwitchOrLeave() {
        val presenter = ExtensionConversationPresenter(
            initialWidthDp = 412f,
            initialBinding = { ExtensionConversationBinding.Unbound(suggestedPrompt = "Summarize the highlights") },
        )
        val page = SimulatedPage(presenter)
        page.open(defaultIntent)

        presenter.useSuggestedStarter("Summarize the highlights")
        assertEquals("Summarize the highlights", presenter.uiState.value.draft)
        presenter.useSuggestedStarter("Add action items")
        assertEquals("Summarize the highlights\nAdd action items", presenter.uiState.value.draft)

        presenter.applyBinding(ExtensionConversationBinding.Invalidated(reason = "This item was updated."))
        assertEquals(ExtensionConversationStatus.Invalidated, presenter.uiState.value.binding.status)
        assertEquals("Summarize the highlights\nAdd action items", presenter.uiState.value.draft)
        assertTrue(presenter.uiState.value.showComposerDock)

        presenter.applyBinding(ExtensionConversationBinding.Unsupported(reason = "Temporarily unavailable."))
        assertEquals(ExtensionConversationStatus.Unsupported, presenter.uiState.value.binding.status)
        assertTrue(presenter.uiState.value.isErrorVariant)
        assertEquals("Summarize the highlights\nAdd action items", presenter.uiState.value.draft)

        // Dismiss and reopen the exact same object: draft is restored cleanly.
        presenter.dismiss()
        assertFalse(presenter.uiState.value.visible)
        page.open(defaultIntent.copy(contextRef = ExtensionWorkspaceContextRef("ctx_next")))
        assertTrue(presenter.uiState.value.visible)
        assertEquals("Summarize the highlights\nAdd action items", presenter.uiState.value.draft)

        // Switching to a different object clears the draft.
        page.open(defaultIntent.copy(objectRef = ExtensionWorkspaceObjectRef("obj_9999")))
        assertEquals("", presenter.uiState.value.draft)

        // Leaving the page clears the draft and closes the UI.
        presenter.setDraft("Transient thought")
        page.leavePage()
        assertFalse(presenter.uiState.value.visible)
        assertEquals("", presenter.uiState.value.draft)
    }

    @Test
    fun unwiredSendAndActionsKeepLocalDraftAndNeverFakeSuccess() = runTest {
        val presenter = ExtensionConversationPresenter(
            initialWidthDp = 412f,
            initialBinding = { ExtensionConversationBinding.Unbound() },
        )
        val page = SimulatedPage(presenter)
        page.open(defaultIntent)
        presenter.setDraft("Question about my trip itinerary")

        assertFalse(presenter.uiState.value.canSendDraft)
        assertFalse(presenter.sendDraft())
        assertEquals("Question about my trip itinerary", presenter.uiState.value.draft)
        assertEquals(ExtensionConversationStatus.Unbound, presenter.uiState.value.binding.status)
        assertEquals(
            ExtensionConversationFeedback(
                ExtensionConversationFeedbackTone.Info,
                ExtensionConversationFeedbackMessage.SendNotConnected,
            ),
            presenter.uiState.value.feedback,
        )

        presenter.applyBinding(ExtensionConversationBinding.Invalidated())
        assertFalse(presenter.reconnect())
        assertEquals(ExtensionConversationFeedbackMessage.ActionUnavailable, presenter.uiState.value.feedback?.message)
        assertEquals("Question about my trip itinerary", presenter.uiState.value.draft)

        assertFalse(presenter.startNew())
        assertEquals(ExtensionConversationFeedbackMessage.ActionUnavailable, presenter.uiState.value.feedback?.message)
        assertEquals("Question about my trip itinerary", presenter.uiState.value.draft)

        presenter.applyBinding(ExtensionConversationBinding.Unsupported())
        assertFalse(presenter.retry())
        assertEquals(ExtensionConversationFeedbackMessage.ActionUnavailable, presenter.uiState.value.feedback?.message)
        assertEquals("Question about my trip itinerary", presenter.uiState.value.draft)
    }

    @Test
    fun verifiedSessionOnlyAllowsValidActiveOrArchivedBindingsAndRespectsCurrentVisit() = runTest {
        val presenter = ExtensionConversationPresenter(initialWidthDp = 960f)
        val page = SimulatedPage(presenter)
        val visit = page.open(defaultIntent)

        // Default unsupported binding never exposes a verified session.
        assertNull(presenter.host.verifiedSession(visit))
        assertNull(presenter.uiState.value.boundSession)

        // Blank machine or session normalizes safely to Unsupported.
        presenter.applyBinding(ExtensionConversationBinding.Active(SessionKey("", "sess-1")))
        assertEquals(ExtensionConversationStatus.Unsupported, presenter.uiState.value.binding.status)
        assertNull(presenter.host.verifiedSession(visit))

        // Valid Active binding exposes bound session and hides draft composer dock.
        val key = SessionKey("hub-machine", "sess-42")
        presenter.applyBinding(ExtensionConversationBinding.Active(key, title = "Trip discussion"))
        assertEquals(key, presenter.uiState.value.boundSession)
        assertEquals(key, presenter.host.verifiedSession(visit))
        assertFalse(presenter.uiState.value.showComposerDock)
        assertEquals("Trip discussion", presenter.uiState.value.headerTitle)

        // Archived binding keeps verified session for read-only embedded chat + open full action.
        presenter.applyBinding(ExtensionConversationBinding.Archived(key, title = "Archived trip"))
        assertTrue(presenter.uiState.value.isArchived)
        assertEquals(key, presenter.host.verifiedSession(visit))
        assertTrue(presenter.openBoundSession())
        assertEquals(listOf(key), page.openedSessions)
        assertFalse(presenter.uiState.value.visible)
    }

    @Test
    fun staleAsyncResolutionAndSendNeverMutateRetiredVisits() = runTest {
        val pendingResolve = CompletableDeferred<ExtensionConversationBinding>()
        val presenter = ExtensionConversationPresenter(
            initialWidthDp = 412f,
            initialBinding = { ExtensionConversationBinding.Unsupported() },
            resolveBinding = { pendingResolve.await() },
            scope = this,
        )
        val page = SimulatedPage(presenter)
        val first = page.open(defaultIntent)
        first.forceRetired = true

        pendingResolve.complete(ExtensionConversationBinding.Active(SessionKey("m1", "s1")))
        advanceUntilIdle()
        assertFalse(presenter.uiState.value.visible)
        assertNull(presenter.uiState.value.boundSession)

        // Also verify concurrent draft edit while sendDraft is in flight preserves newer user text.
        val sendGate = CompletableDeferred<ExtensionConversationBinding>()
        val activePresenter = ExtensionConversationPresenter(
            initialWidthDp = 412f,
            initialBinding = { ExtensionConversationBinding.Unbound() },
            actions = ExtensionConversationActions(sendDraft = { _, _ -> sendGate.await() }),
        )
        val activePage = SimulatedPage(activePresenter)
        activePage.open(defaultIntent)
        activePresenter.setDraft("First question")
        val sending = async(start = CoroutineStart.UNDISPATCHED) { activePresenter.sendDraft() }
        activePresenter.setDraft("First question with extra follow-up")
        sendGate.complete(ExtensionConversationBinding.Active(SessionKey("m1", "s2")))
        assertTrue(sending.await())
        assertEquals(SessionKey("m1", "s2"), activePresenter.uiState.value.boundSession)
        assertEquals("First question with extra follow-up", activePresenter.uiState.value.draft)
    }

    @Test
    fun contextSummarySanitizesAndNeverSynthesizesInternalIdentifiers() {
        val presenter = ExtensionConversationPresenter(
            initialWidthDp = 412f,
            resolveContext = {
                ExtensionConversationContextSummary(
                    title = "  Weekend itinerary  ",
                    focus = "  Saturday afternoon  ",
                    included = listOf("  Selected schedule  ", "   ", "Hotel notes"),
                    excluded = listOf("Other trips", ""),
                )
            },
        )
        val page = SimulatedPage(presenter)
        page.open(defaultIntent)

        val state = presenter.uiState.value
        assertEquals("Weekend itinerary", state.headerTitle)
        assertEquals("Saturday afternoon", state.subtitle)
        assertEquals(listOf("Selected schedule", "Hotel notes"), state.includedItems)
        assertEquals(listOf("Other trips"), state.excludedItems)
        assertFalse(state.scopeExpanded)

        presenter.toggleScopeDetails()
        assertTrue(presenter.uiState.value.scopeExpanded)

        // When no context summary is provided, headerTitle stays null rather than leaking objectRef/scope/manager.
        val plainPresenter = ExtensionConversationPresenter(initialWidthDp = 412f)
        SimulatedPage(plainPresenter, defaultOrigin).open(defaultIntent)
        assertNull(plainPresenter.uiState.value.headerTitle)
        assertNull(plainPresenter.uiState.value.subtitle)
        assertTrue(plainPresenter.uiState.value.includedItems.isEmpty())
        assertTrue(plainPresenter.uiState.value.excludedItems.isEmpty())
    }
}
