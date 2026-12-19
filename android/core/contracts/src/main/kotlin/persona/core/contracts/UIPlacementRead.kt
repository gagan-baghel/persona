package persona.core.contracts

import kotlinx.serialization.Serializable
import kotlinx.serialization.Transient
import persona.core.contracts.generated.UIPlacementInvalidation
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation

const val UIPlacementsFeature = "ui_placements_v1"
const val UIPlacementEntryPresentationFeature = "ui_placements_entry_presentation_v1"

data class UIPlacementsChangedEvent(val invalidation: UIPlacementInvalidation) : ServerEvent

/** The accepted layout defines preferences. The recommendation describes current availability and adoption choices. */
@Serializable
data class UIPlacementSnapshot(
    val layout: UIPlacementLayout,
    val recommendation: UIPlacementRecommendation,
    @Transient val entryPresentation: Boolean = false,
)
