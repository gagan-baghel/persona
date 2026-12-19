package persona.feature.agents

import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.moduleapi.SecondaryAction

internal fun agentPlacement(action: SecondaryAction, visibility: UIPlacementVisibility = UIPlacementVisibility.Pinned): UIPlacementEditorState {
    val region = action.surface.region.id
    val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), region, entries = listOf(
        UIPlacementEntry(action.id, UIPlacementBinding(hosts = listOf("android")), action.defaultVisibility),
    )))
    val choice = UIPlacementBucket(UIPlacementScope("android:compact"), region,
        entries = listOf(UIPlacementEntry(action.id, visibility = visibility)))
    return UIPlacementEditorState(
        UIPlacementSnapshot(UIPlacementLayout(baseline = baseline, overrides = listOf(choice)),
            UIPlacementRecommendation("layout", baseline)),
        UIPlacementAccess.Ready,
    )
}
