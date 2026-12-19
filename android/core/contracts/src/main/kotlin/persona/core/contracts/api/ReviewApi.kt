package persona.core.contracts.api

import persona.core.contracts.SecondOpinionQuota
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SecondOpinionResponse
import persona.core.contracts.SecondOpinionStatus
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.SessionReviewStartResponse
import persona.core.contracts.SessionReviewStateResponse
import java.io.IOException

/**
 * Typed failure returned by `/api/v1/modules/second-opinion/{status,review}` with structured server error code and optional quota.
 * Kept top-level so R8 preserves its simple name cleanly.
 */
class SecondOpinionApiException(
    val code: String?,
    val serverMessage: String?,
    val httpStatus: Int,
    val quota: SecondOpinionQuota? = null,
    cause: Throwable? = null,
) : IOException(serverMessage?.takeIf(String::isNotBlank) ?: code ?: "HTTP $httpStatus", cause)

/** Hub HTTP API for explicit independent session review and plan/decision second opinions. */
interface ReviewApi {
    /** `GET /api/v1/sessions/{mid}/{sid}/review` */
    suspend fun getSessionReviewState(machine: String, session: String): SessionReviewStateResponse

    /** `POST /api/v1/sessions/{mid}/{sid}/review` */
    suspend fun startSessionReview(
        machine: String,
        session: String,
        request: SessionReviewRequest = SessionReviewRequest(),
    ): SessionReviewStartResponse

    /** `GET /api/v1/modules/second-opinion/status`; `manager == null` targets the default manager. */
    suspend fun getSecondOpinionStatus(manager: String? = null): SecondOpinionStatus

    /** `POST /api/v1/modules/second-opinion/review`; `manager == null` targets the default manager. */
    suspend fun requestSecondOpinion(
        request: SecondOpinionRequest,
        manager: String? = null,
    ): SecondOpinionResponse
}
