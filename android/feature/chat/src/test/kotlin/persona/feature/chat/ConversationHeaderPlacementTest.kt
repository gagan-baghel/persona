package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRegionID
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.moduleapi.UIPlacementFormFactor
import persona.feature.chat.ConversationHeaderAction as Action

class ConversationHeaderPlacementTest {
    private val region = UIPlacementRegionID("core/conversation.header")
    private val all = Action.entries.toSet()
    private val defaults = setOf(Action.NewChat, Action.Topics)

    @Test fun phaseThreeAndLegacyLayoutsKeepTheNativeDefaultsOnBothWindows() {
        val baseline = listOf(
            bucket("global", all.map {
                bound(it, if (it in setOf(Action.Overview, Action.Files, Action.NewChat)) UIPlacementVisibility.Pinned
                    else UIPlacementVisibility.More)
            }),
            bucket("compact", listOf(Action.Overview, Action.Files, Action.NewChat).map { entry(it, UIPlacementVisibility.More) }),
            bucket("android:compact", defaults.map { entry(it, UIPlacementVisibility.Pinned) }),
            bucket("android:regular", listOf(entry(Action.Overview, UIPlacementVisibility.More),
                entry(Action.Files, UIPlacementVisibility.More), entry(Action.Topics, UIPlacementVisibility.Pinned))),
        )
        val hub = UIPlacementSnapshot(UIPlacementLayout(baseline = baseline), UIPlacementRecommendation(baseline = baseline))
        for (form in UIPlacementFormFactor.entries) for (snapshot in listOf(null, hub, hub.copy(layout = UIPlacementLayout()))) {
            val projection = ConversationHeaderPlacement(snapshot, form)
            val pinned = projection.pinned(all)
            assertEquals(defaults, pinned)
            assertEquals(
                setOf(Action.Overview, Action.Files, Action.Share, Action.Find, Action.Knowledge, Action.Rename, Action.Terminal),
                all.filter { projection.inMore(it, pinned) }.toSet(),
            )
        }
    }

    @Test fun compactOverridesAreIndependentAndUnavailableActionsUseNoToolbarSpace() {
        val rec = listOf(bucket("global", all.map { bound(it, UIPlacementVisibility.More) }, limit = 1))
        val layout = UIPlacementSnapshot(
            UIPlacementLayout(baseline = rec, overrides = listOf(bucket("android:compact", listOf(
                entry(Action.Overview, UIPlacementVisibility.Pinned),
                entry(Action.Files, UIPlacementVisibility.Pinned),
                entry(Action.Find, UIPlacementVisibility.Pinned),
                entry(Action.Share, UIPlacementVisibility.Hidden),
            )))),
            UIPlacementRecommendation("recommendation", rec),
        )
        val phone = ConversationHeaderPlacement(layout, UIPlacementFormFactor.Compact)
        val available = all - Action.Overview
        val pinned = phone.pinned(available)
        assertEquals(setOf(Action.Files), pinned)
        assertTrue(phone.inMore(Action.Find, pinned))
        assertFalse(phone.inMore(Action.Share, pinned))
        assertTrue(phone.target(Action.Files)?.hasOverride == true)
        val tablet = ConversationHeaderPlacement(layout, UIPlacementFormFactor.Regular)
        assertEquals(emptySet<Action>(), tablet.pinned(available))
        assertTrue(tablet.inMore(Action.Share, tablet.pinned(available)))
        assertFalse(tablet.target(Action.Files)?.hasOverride == true)
    }

    private fun bucket(scope: String, entries: List<UIPlacementEntry>, limit: Int? = null) =
        UIPlacementBucket(UIPlacementScope(scope), region, entries, limit = limit)

    private fun entry(action: Action, visibility: UIPlacementVisibility) = UIPlacementEntry(action.id, visibility = visibility)

    private fun bound(action: Action, visibility: UIPlacementVisibility) =
        entry(action, visibility).copy(binding = UIPlacementBinding(hosts = listOf("android")))
}
