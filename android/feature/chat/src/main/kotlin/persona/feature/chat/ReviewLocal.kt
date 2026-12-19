package persona.feature.chat

import androidx.compose.runtime.compositionLocalOf
import persona.core.contracts.api.ReviewApi

/** Hub-scoped [ReviewApi] for session reviews and plan/decision second opinions; null when unpaired or in demo mode. */
val LocalReviewApi = compositionLocalOf<ReviewApi?> { null }

/** Resolves the effective [ReviewApi] for a chat surface; read-only history explicitly suppresses inherited access. */
internal fun resolveChatReviewApi(
    wiringReview: ReviewApi?,
    inheritedReview: ReviewApi?,
    historyReadOnly: Boolean,
): ReviewApi? = if (historyReadOnly) null else wiringReview ?: inheritedReview
