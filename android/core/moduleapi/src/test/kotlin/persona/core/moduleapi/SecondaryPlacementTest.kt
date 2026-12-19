package persona.core.moduleapi

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementAdoptRecommendation
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementID
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementLeaf
import persona.core.contracts.generated.UIPlacementMoveBefore
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRevision
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementSetVisibility
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.contracts.generated.UIPlacementVisibility.More
import persona.core.contracts.generated.UIPlacementVisibility.Pinned

class SecondaryPlacementTest {
    // Android-specific defaults in the Hub's Phase 6-0 recommendation.
    private val defaults = listOf(
        "navigation.sidebar-conversations" to "|| conversation-row-direction-badge",
        "inbox.list-toolbar" to "filters search source-scopes selection-actions || collaboration-groups",
        "inbox.detail-toolbar" to "hand-off detail-status reply-quote",
        "messages.workspace-toolbar" to "|| new-collaboration collaboration-mentions",
        "tasks.board-toolbar" to "board-find open-detail || open-workspace",
        "tasks.detail-toolbar" to "done-check | quiet delete",
        "agents.directory-actions" to """
            directory-filters directory-grouping directory-new-agent directory-new-in-group |
            directory-search directory-sort directory-style directory-terminal-history directory-group-actions | directory-include-hidden
        """,
        "agents.row-menu" to """
            | row-seen row-attach row-pin row-rename row-mute row-hand-off row-link-todo row-unlink-todo
            row-copy-folder row-copy-resume row-archive row-close row-delete | row-share row-fork
        """,
        "agents.worktree-actions" to "| worktree-new-child worktree-rename worktree-copy-name worktree-copy-path worktree-delete",
        "agents.history-actions" to "history-filter history-resume history-refresh history-restore | history-compare-runs",
        "agents.workspace-board-toolbar" to "board-select | board-move board-pin board-rename board-reorder",
        "terminal.history-and-pane-actions" to "new settings | wrap | find line-input shortcuts",
        "files.preview-toolbar" to "| view-mode preview-reload | preview-share",
        "files.browser-toolbar" to "| hidden-files download rename move copy-path delete | open-terminal-here download-folder-zip compress browser-share",
        "files.workspace-tabs" to "workspace-browser workspace-git git-refresh git-history || workspace-review git-branches git-stashes git-push git-stage-all",
        "web-and-document-preview.toolbar" to "| copy-link open-tab | open-app share",
        "message.footer" to "|| select-messages export-image",
        "todos.calendar-options" to "|| device-events",
        "published.card-actions" to "|| manage-data permanent-delete",
        "conversation.delivery-actions" to "|| stop-background-and-send",
    )

    private val host = UIPlacementBinding(hosts = listOf("web", "android"))
    private val catalog = SecondaryPlacementRegion.entries.map { region ->
        val (name, words) = defaults.single { (name, _) -> region.region.id.raw == "core/$name" }
        UIPlacementBucket(UIPlacementScope("global"), region.region.id, entries = buildList {
            words.split('|').forEachIndexed { bucket, actions ->
                actions.trim().split(Regex("\\s+")).filter(String::isNotEmpty).forEach { action ->
                    add(UIPlacementEntry(UIPlacementID("core/${name.substringBefore('.')}.$action"), host,
                        listOf(Pinned, More, Hidden)[bucket]))
                }
            }
        })
    }

    private fun snapshot(
        baseline: List<UIPlacementBucket> = catalog,
        overrides: List<UIPlacementBucket> = emptyList(),
    ) = UIPlacementSnapshot(
        UIPlacementLayout(revision = UIPlacementRevision("preview"), baseline = baseline, overrides = overrides),
        UIPlacementRecommendation("recommendation", catalog),
    )

    private val existingMenuActions = setOf(
        SecondaryAction.AgentShare, SecondaryAction.AgentFork,
        SecondaryAction.FileTerminalHere, SecondaryAction.FileFolderZip, SecondaryAction.FileCompress,
        SecondaryAction.FileBrowserShare, SecondaryAction.FilePreviewShare,
        SecondaryAction.LinkOpenApp, SecondaryAction.LinkShare,
    )

    @Test fun directionBadgeRequiresAnAcceptedPinInTheCurrentWindow() {
        val badge = SecondaryAction.ConversationDirectionMark
        val region = badge.surface.region
        val compact = UIPlacementFormFactor.Compact
        val pin = UIPlacementBucket(compact.clientScope, region.id, entries = listOf(UIPlacementEntry(badge.id, visibility = Pinned)))
        val enabled = snapshot(overrides = listOf(pin))
        val oldHub = enabled.copy(recommendation = UIPlacementRecommendation("old", emptyList()))
        val webOnly = UIPlacementEntry(badge.id, UIPlacementBinding(hosts = listOf("web")), Pinned)
        val upgrade = snapshot(baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), region.id, entries = listOf(webOnly))))

        for (input in listOf(null, oldHub, upgrade, snapshot())) {
            assertEquals(Hidden, SecondaryPlacement(input, compact, badge.surface).choice(badge))
        }
        assertTrue(SecondaryPlacement(enabled, compact, badge.surface).pinned(badge))
        assertFalse(SecondaryPlacement(enabled, UIPlacementFormFactor.Regular, badge.surface).pinned(badge))
    }

    @Test fun existingMenusKeepNativeOrderUntilTheUserChoosesTheirNewBindings() {
        for (action in existingMenuActions) for (form in UIPlacementFormFactor.entries) {
            val surface = action.surface
            val region = surface.region
            val peer = surface.actions.first()
            val legacy = snapshot(baseline = emptyList())
            val native = SecondaryPlacement(legacy, form, surface)
            val menu = listOf(native.bind(action, "tool"), null to "back", peer to "peer")
            assertEquals(Hidden, action.defaultVisibility)
            assertEquals(listOf("tool", "back", "peer"), native.menu(menu))
            val move = requireNotNull(legacy.moveBefore(region, form, peer.id, action.id)).patch(legacy)
            val keep = move.operations.filterIsInstance<UIPlacementSetVisibility>().single()
            assertEquals(action.id, keep.target.id)
            assertEquals(form.clientScope, keep.target.scope)
            assertEquals(More, keep.visibility)
            val selected = snapshot(overrides = listOf(UIPlacementBucket(form.clientScope, region.id,
                entries = listOf(UIPlacementEntry(action.id, visibility = More)), order = listOf(peer.id, action.id))))
            assertEquals(listOf("peer", "back", "tool"), SecondaryPlacement(selected, form, surface).menu(menu))
            assertEquals(listOf("back", "peer"), SecondaryPlacement(snapshot(), form, surface).menu(menu))
        }
    }

    @Test(expected = IllegalArgumentException::class)
    fun previewCannotBindTheBrowserShareAction() {
        val preview = SecondaryPlacement(snapshot(), UIPlacementFormFactor.Compact, SecondaryPlacementRegion.FilePreview)
        preview.bind(SecondaryAction.FileBrowserShare, "share")
    }

    @Test fun everyRegionKeepsNativeChoicesWithAndWithoutAnAcceptedRecommendation() {
        assertEquals(defaults.size, SecondaryPlacementRegion.entries.size)
        for ((surface, bucket) in SecondaryPlacementRegion.entries.zip(catalog)) {
            val expected = bucket.entries.orEmpty().associate { it.id to it.visibility }
            assertEquals(expected.keys, surface.region.entries)
            for (form in UIPlacementFormFactor.entries) {
                for (input in listOf(null, snapshot(baseline = emptyList()), snapshot())) {
                    val layout = SecondaryPlacement(input, form, surface)
                    val choices = if (input?.layout?.baseline.isNullOrEmpty()) expected + existingMenuActions
                        .filter { it.surface == surface }.associate { it.id to More } else expected
                    assertEquals(surface.region.id.raw, choices, surface.actions.associate { it.id to layout.choice(it) })
                    assertEquals(surface.actions, layout.order(surface.actions))
                }
            }
        }
    }

    @Test fun everyRegionFiltersAndReordersOnlyItsNativeActionsAndOnlyInTheEditedWindow() {
        for (surface in SecondaryPlacementRegion.entries.filter { it.actions.size >= 2 }) {
            val (first, second) = surface.actions
            val native = listOf(first to "first", null to "back or retry", second to "second", second to "another contextual choice")
            val override = UIPlacementBucket(UIPlacementFormFactor.Compact.clientScope, surface.region.id,
                entries = listOf(UIPlacementEntry(first.id, visibility = More), UIPlacementEntry(second.id, visibility = Pinned)),
                order = listOf(second.id, first.id))
            val configured = snapshot(overrides = listOf(override))
            val compact = SecondaryPlacement(configured, UIPlacementFormFactor.Compact, surface)
            assertTrue(compact.more(first))
            assertTrue(compact.pinned(second))
            assertEquals(listOf("second", "back or retry", "another contextual choice", "first"), compact.menu(native))
            val regular = SecondaryPlacement(configured, UIPlacementFormFactor.Regular, surface)
            val expected = native.filter { (action, _) -> action?.defaultVisibility != Hidden }.map { it.second }
            assertEquals(expected, regular.menu(native))
            val hidden = SecondaryPlacement(snapshot(overrides = listOf(override.copy(entries = surface.actions.map {
                UIPlacementEntry(it.id, visibility = Hidden)
            }))), UIPlacementFormFactor.Compact, surface)
            assertFalse(hidden.shown(first))
            assertEquals(listOf("back or retry"), hidden.menu(native))
            assertTrue(hidden.menu(native.filter { it.first != null }).isEmpty())
        }
    }

    @Test fun newAndroidActionsAreOptInForEachWindowEvenWithAnExistingWebLayout() {
        val actions = listOf(
            SecondaryAction.InboxCollaboration, SecondaryAction.NewCollaboration, SecondaryAction.CollaborationMentions,
            SecondaryAction.WorkspaceReview, SecondaryAction.SelectMessages, SecondaryAction.ExportImage,
            SecondaryAction.TaskWorkspace, SecondaryAction.DirectoryIncludeHidden, SecondaryAction.CalendarDeviceEvents,
            SecondaryAction.PageData, SecondaryAction.PageDelete, SecondaryAction.StopBackgroundAndSend,
        )
        for (action in actions) {
            val region = action.surface.region
            val web = UIPlacementBucket(UIPlacementScope("global"), region.id, entries = listOf(
                UIPlacementEntry(action.id, UIPlacementBinding(hosts = listOf("web")), Pinned),
            ))
            for (form in UIPlacementFormFactor.entries) {
                val legacy = snapshot(baseline = listOf(web))
                assertFalse(SecondaryPlacement(legacy, form, action.surface).shown(action))
                val target = requireNotNull(legacy.visibilityTarget(region, form, action.id))
                val edit = target.change(More).patch(legacy)
                val adopt = edit.operations.first() as UIPlacementAdoptRecommendation
                assertEquals(setOf(UIPlacementLeaf.Binding, UIPlacementLeaf.Visibility), adopt.confirmed.map { it.leaf }.toSet())

                val selected = snapshot(overrides = listOf(UIPlacementBucket(form.clientScope, region.id,
                    entries = listOf(UIPlacementEntry(action.id, visibility = More)))))
                for (window in UIPlacementFormFactor.entries) {
                    val placement = SecondaryPlacement(selected, window, action.surface)
                    assertEquals(window == form, placement.more(action))
                    assertEquals(window == form, placement.shown(action))
                }
            }
        }
    }

    @Test fun cachedGitPinsNeedAnAndroidBindingOnTheCurrentHub() {
        val surface = SecondaryPlacementRegion.FileWorkspace
        val oldWorkspace = UIPlacementBucket(UIPlacementScope("global"), surface.region.id, entries = listOf(
            UIPlacementEntry(SecondaryAction.WorkspaceGit.id, host, Pinned),
            UIPlacementEntry(SecondaryAction.WorkspaceReview.id, UIPlacementBinding(hosts = listOf("web", "ios")), Pinned),
        ))
        val actions = listOf(SecondaryAction.WorkspaceReview, SecondaryAction.GitBranches, SecondaryAction.GitStashes,
            SecondaryAction.GitPush, SecondaryAction.GitStageAll)
        for (form in UIPlacementFormFactor.entries) {
            val pins = UIPlacementBucket(form.clientScope, surface.region.id, entries = actions.map { UIPlacementEntry(it.id, visibility = Pinned) })
            val enabled = snapshot(overrides = listOf(pins))
            val older = enabled.copy(recommendation = UIPlacementRecommendation("older", listOf(oldWorkspace)))
            val fallback = SecondaryPlacement(older, form, surface)
            assertTrue(fallback.pinned(SecondaryAction.WorkspaceGit))
            assertTrue(actions.all(SecondaryPlacement(enabled, form, surface)::pinned))
            assertFalse(actions.any(fallback::shown))
        }
    }

    @Test fun terminalLaunchersRequireAndroidSupportAndAnExplicitChoiceInThisWindow() {
        val surface = SecondaryPlacementRegion.Terminal
        val tools = listOf(SecondaryAction.TerminalFind, SecondaryAction.TerminalLineInput, SecondaryAction.TerminalShortcuts)
        // Earlier Hubs pinned saved commands on other clients only.
        val legacy = listOf(UIPlacementBucket(UIPlacementScope("global"), surface.region.id, entries = listOf(
            UIPlacementEntry(SecondaryAction.TerminalShortcuts.id, UIPlacementBinding(hosts = listOf("web", "ios", "harmony")), Pinned),
        )))
        for (form in UIPlacementFormFactor.entries) {
            val selected = snapshot(overrides = listOf(UIPlacementBucket(form.clientScope, surface.region.id,
                entries = tools.map { UIPlacementEntry(it.id, visibility = Pinned) })))
            val oldHub = selected.copy(recommendation = UIPlacementRecommendation("old", legacy))
            for (input in listOf(snapshot(baseline = legacy), oldHub,
                UIPlacementEditorState(selected, UIPlacementAccess.Unsupported).secondaryPlacementSnapshot())) {
                val layout = SecondaryPlacement(input, form, surface)
                assertTrue(tools.none(layout::shown))
                assertTrue(layout.pinned(SecondaryAction.TerminalSettings))
                assertTrue(layout.more(SecondaryAction.TerminalWrap))
            }
            for (window in UIPlacementFormFactor.entries) {
                val layout = SecondaryPlacement(selected, window, surface)
                for (tool in tools) assertEquals(window == form, layout.pinned(tool))
            }
        }
    }

    @Test fun anUnavailableOrOlderHubUsesTheNativeControlsEvenWithCachedPreferences() {
        val surface = SecondaryPlacementRegion.TaskDetail
        val action = SecondaryAction.TaskDoneCheck
        val form = UIPlacementFormFactor.Compact
        val snapshot = snapshot(overrides = listOf(UIPlacementBucket(form.clientScope, surface.region.id,
            entries = listOf(UIPlacementEntry(action.id, visibility = Hidden)))))
        for (access in listOf(UIPlacementAccess.Unsupported, UIPlacementAccess.Unavailable, UIPlacementAccess.ReadOnly)) {
            val source = UIPlacementEditorState(snapshot, access)
            assertNull(source.secondaryPlacementSnapshot())
            assertTrue(SecondaryPlacement(source.secondaryPlacementSnapshot(), form, surface).pinned(action))
        }
    }

    @Test fun firstMoveAcceptsNativePeerDefaultsInTheSameScopedTransaction() {
        val surface = SecondaryPlacementRegion.TaskDetail
        val (done, quiet, delete) = surface.actions
        // An owner who started on an older Web Hub has a different inherited bucket for the done check.
        val legacy = catalog.filter { it.regionId == surface.region.id }.map { bucket ->
            bucket.copy(entries = bucket.entries.orEmpty().map {
                it.copy(binding = UIPlacementBinding(hosts = listOf("web")), visibility = More)
            })
        }
        val preview = snapshot(baseline = legacy)
        val patch = requireNotNull(preview.moveBefore(surface.region, UIPlacementFormFactor.Regular, delete.id, done.id,
            listOf(done.id, quiet.id, delete.id))).patch(preview)
        val adopt = patch.operations.first() as UIPlacementAdoptRecommendation
        assertEquals(preview.layout.revision, adopt.revision)
        assertEquals(preview.recommendation.digest, adopt.recommendationDigest)
        assertEquals(setOf(done.id, quiet.id, delete.id), adopt.confirmed.map { it.target.id }.toSet())
        assertEquals(listOf(done.id), adopt.confirmed.filter { it.leaf == UIPlacementLeaf.Visibility }.map { it.target.id })
        assertTrue(adopt.confirmed.all { it.target.scope == UIPlacementScope("android:regular") })
        val moves = patch.operations.drop(1).map { it as UIPlacementMoveBefore }
        assertEquals(listOf(done.id to quiet.id, delete.id to done.id), moves.map { it.target.id to it.beforeId })

        val edit = requireNotNull(preview.visibilityTarget(surface.region, UIPlacementFormFactor.Compact, done.id)).change(Hidden)
        val firstEdit = edit.patch(preview).operations.first() as UIPlacementAdoptRecommendation
        assertEquals(listOf(UIPlacementLeaf.Binding, UIPlacementLeaf.Visibility), firstEdit.confirmed.map { it.leaf })
    }
}
