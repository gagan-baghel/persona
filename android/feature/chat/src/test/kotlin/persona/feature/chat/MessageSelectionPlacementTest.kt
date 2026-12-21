package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRevision
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.contracts.generated.UIPlacementVisibility.More
import persona.core.contracts.generated.UIPlacementVisibility.Pinned
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.UIPlacementFormFactor

internal fun selectionLayout(vararg enabled: SecondaryAction): UIPlacementEditorState {
    val region = MessageFooterAction.region.id
    val android = UIPlacementBinding(hosts = listOf("android"))
    val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), region, MessageFooterAction.actions.map {
        UIPlacementEntry(it.id, android, it.defaultVisibility)
    }))
    val overrides = listOf(UIPlacementBucket(UIPlacementScope("android:compact"), region,
        entries = enabled.map { UIPlacementEntry(it.id, visibility = More) }))
    val layout = UIPlacementLayout(revision = UIPlacementRevision("chat"), baseline = baseline, overrides = overrides)
    return UIPlacementEditorState(UIPlacementSnapshot(layout, UIPlacementRecommendation("chat", baseline)), UIPlacementAccess.Ready)
}

class MessageSelectionPlacementTest {
    @Test fun olderHubIgnoresCachedOptInsAndKeepsTheExistingOrder() {
        val select = SecondaryAction.SelectMessages
        val export = SecondaryAction.ExportImage
        val current = requireNotNull(selectionLayout(select, export).snapshot)
        val before = MessageFooterAction.entries
        val previousIds = before.map { it.id }
        assertEquals(before + listOf(select, export), MessageFooterAction.actions)
        val old = current.recommendation.baseline.single().let { bucket ->
            bucket.copy(entries = bucket.entries.orEmpty().filter { it.id in previousIds })
        }
        val forward = MessageFooterAction.Forward
        val copy = MessageFooterAction.Copy
        for (form in UIPlacementFormFactor.entries) {
            val overrides = current.layout.overrides.single().copy(
                scope = UIPlacementScope("android:" + form.name.lowercase()), order = listOf(forward.id, copy.id))
            val legacy = current.copy(layout = current.layout.copy(overrides = listOf(overrides)),
                recommendation = current.recommendation.copy(baseline = listOf(old)))
            val layout = ChatActionPlacement(legacy, form, MessageFooterAction.region)
            assertEquals(Hidden, layout.choice(select))
            assertEquals(Hidden, layout.choice(export))
            assertEquals(More, layout.choice(forward))
            assertEquals(Pinned, layout.choice(copy))
            assertEquals(listOf(forward, copy), layout.order(listOf(copy, forward)) { it.id })
        }
    }
}
