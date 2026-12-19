package persona.core.navigation

import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Settings › Weekly Review (`docs/assistant/weekly-review.md`, #19128): schedule, sources, Review My Week, and saved
 * reviews. Registered by `:module:weekly-review` when active.
 */
@Serializable
@SerialName("persona.core.navigation.WeeklyReviewSettingsRoute")
data class WeeklyReviewSettingsRoute(val manager: String? = null) : NavKey

/**
 * Full-screen weekly review presenter (`/reviews/<id>`, #19128): one page per screen, meeting slot choice, and
 * preparing polling. Registered by `:module:weekly-review` when active.
 */
@Serializable
@SerialName("persona.core.navigation.WeeklyReviewRoute")
data class WeeklyReviewRoute(val reviewId: String, val manager: String? = null) : NavKey
