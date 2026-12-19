package persona.core.navigation

import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Published pages management screen (`/published`). */
@Serializable
@SerialName("persona.core.navigation.PublishedPagesRoute")
data object PublishedPagesRoute : NavKey
