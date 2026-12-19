package persona.module.weeklyreview

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

/** How often a review in `preparing` is polled until ready or failed (matches web/iOS). */
internal const val PREPARING_POLL_MS = 2_000L

/** How often a review whose call is ringing or active is refreshed (matches web). */
internal const val CALL_POLL_MS = 5_000L

data class WeeklyReviewPresenterState(
    val review: WeeklyReview? = null,
    val loading: Boolean = true,
    val loadError: String? = null,
    val startError: String? = null,
    val pickingKey: String? = null,
    val pickError: String? = null,
    val changingSlot: Boolean = false,
    val startingAgain: Boolean = false,
)

/**
 * Presenter state machine for a single weekly review: loads it, polls while `preparing` (when the module is active),
 * refreshes while a review call is ringing or answered via [pollCall], and submits meeting slot/document/skip/call
 * picks with stale-slot recovery.
 */
class WeeklyReviewPresenterModel(
    private val api: WeeklyReviewApi,
    private val manager: String? = null,
    private val preparingPollMs: Long = PREPARING_POLL_MS,
    private val callPollMs: Long = CALL_POLL_MS,
    private val errorMessage: (Throwable) -> String = { it.message ?: it.javaClass.simpleName },
) {
    private val mutableState = MutableStateFlow(WeeklyReviewPresenterState())
    val state: StateFlow<WeeklyReviewPresenterState> = mutableState.asStateFlow()

    /**
     * Loads review [id] and, while the review is `preparing` and [pollPreparing] is true, polls every
     * [preparingPollMs] until ready, failed, or cancelled.
     */
    suspend fun follow(id: String, pollPreparing: Boolean) {
        mutableState.update { it.copy(loading = it.review?.id != id, loadError = null, startError = null) }
        while (true) {
            val loaded = try {
                api.getReview(id, manager)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                mutableState.update { it.copy(loading = false, loadError = errorMessage(error)) }
                return
            }
            mutableState.update { current ->
                val sameReview = current.review?.id == loaded.id
                current.copy(
                    review = loaded,
                    loading = false,
                    loadError = null,
                    changingSlot = if (sameReview && current.review.meeting == loaded.meeting) current.changingSlot else false,
                )
            }
            if (!pollPreparing || loaded.state != WeeklyReviewState.Preparing) return
            delay(preparingPollMs)
        }
    }

    /**
     * Silently refreshes review [id] every [callPollMs] while its booked call is `ringing` or `answered`
     * (matching web `Meeting.tsx`). Single network errors keep the current review on screen without setting [loadError].
     */
    suspend fun pollCall(id: String) {
        while (true) {
            delay(callPollMs)
            val loaded = try {
                api.getReview(id, manager)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            } ?: continue
            mutableState.update { current ->
                val sameReview = current.review?.id == loaded.id
                current.copy(
                    review = loaded,
                    loading = false,
                    changingSlot = if (sameReview && current.review.meeting == loaded.meeting) current.changingSlot else false,
                )
            }
            val call = loaded.meeting?.call
            if (call != WeeklyReviewMeetingCall.Ringing && call != WeeklyReviewMeetingCall.Answered) return
        }
    }

    /** Submits a meeting choice (slot, document, skip, or call). On failure, reloads the review for fresh slots. */
    suspend fun pickMeeting(pick: WeeklyReviewMeetingPick, key: String) {
        val current = mutableState.value
        val id = current.review?.id ?: return
        if (current.pickingKey != null) return
        mutableState.update { it.copy(pickingKey = key, pickError = null) }
        try {
            val updated = api.pickMeeting(id, pick, manager)
            mutableState.update { it.copy(review = updated, pickingKey = null, pickError = null, changingSlot = false) }
        } catch (cancelled: CancellationException) {
            mutableState.update { it.copy(pickingKey = null) }
            throw cancelled
        } catch (error: Exception) {
            mutableState.update { it.copy(pickingKey = null, pickError = errorMessage(error)) }
            // A time taken meanwhile (409) or server error: refresh offered slots.
            val refreshed = try {
                api.getReview(id, manager)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
            if (refreshed != null) {
                mutableState.update { it.copy(review = refreshed) }
            }
        }
    }

    fun setChangingSlot(changing: Boolean) {
        mutableState.update { it.copy(changingSlot = changing, pickError = null) }
    }

    /** Starts a fresh preparation for the current week (used from the failed state's "Try again"). */
    suspend fun tryAgain(): WeeklyReview? {
        if (mutableState.value.startingAgain) return null
        mutableState.update { it.copy(startingAgain = true, startError = null) }
        return try {
            val started = api.startReview(manager)
            mutableState.update { it.copy(review = started, loading = false, startingAgain = false, startError = null) }
            started
        } catch (cancelled: CancellationException) {
            mutableState.update { it.copy(startingAgain = false) }
            throw cancelled
        } catch (error: Exception) {
            mutableState.update { it.copy(startingAgain = false, startError = errorMessage(error)) }
            null
        }
    }
}

data class WeeklyReviewSettingsState(
    val settings: WeeklyReviewSettings? = null,
    val reviews: List<WeeklyReviewSummary>? = null,
    val loading: Boolean = true,
    val loadError: String? = null,
    val saving: Boolean = false,
    val saveError: String? = null,
    val starting: Boolean = false,
    val startError: String? = null,
)

/**
 * State machine for Settings › Weekly Review: loads settings (when active) and retained review history in parallel,
 * applies optimistic updates with rollback on failure, and starts on-demand weekly reviews.
 */
class WeeklyReviewSettingsModel(
    private val api: WeeklyReviewApi,
    private val manager: String? = null,
    private val errorMessage: (Throwable) -> String = { it.message ?: it.javaClass.simpleName },
) {
    private val mutableState = MutableStateFlow(WeeklyReviewSettingsState())
    val state: StateFlow<WeeklyReviewSettingsState> = mutableState.asStateFlow()

    suspend fun load(active: Boolean) {
        mutableState.update { it.copy(loading = true, loadError = null) }
        coroutineScope {
            val listDeferred = async {
                try {
                    api.listReviews(manager) to null
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    null to errorMessage(error)
                }
            }
            val settingsDeferred = if (active) {
                async {
                    try {
                        api.getSettings(manager) to null
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        null to errorMessage(error)
                    }
                }
            } else {
                null
            }
            val (list, listError) = listDeferred.await()
            val settingsPair = settingsDeferred?.await()
            val settings = settingsPair?.first
            val settingsError = settingsPair?.second
            mutableState.update { current ->
                current.copy(
                    settings = if (active) settings ?: current.settings else null,
                    reviews = list?.reviews ?: current.reviews,
                    loading = false,
                    loadError = listError ?: settingsError,
                )
            }
        }
    }

    /** Optimistically displays [next] immediately and reconciles with the hub; rolls back on error. */
    suspend fun save(next: WeeklyReviewSettings) {
        val current = mutableState.value
        val before = current.settings ?: return
        if (current.saving || next == before) return
        mutableState.update { it.copy(settings = next, saving = true, saveError = null) }
        try {
            val saved = api.putSettings(next, manager)
            mutableState.update { it.copy(settings = saved, saving = false, saveError = null) }
        } catch (cancelled: CancellationException) {
            mutableState.update { it.copy(settings = before, saving = false) }
            throw cancelled
        } catch (error: Exception) {
            mutableState.update { it.copy(settings = before, saving = false, saveError = errorMessage(error)) }
        }
    }

    /** Starts a review for the last seven days and returns its id so the caller can open the presenter. */
    suspend fun startReview(): String? {
        if (mutableState.value.starting) return null
        mutableState.update { it.copy(starting = true, startError = null) }
        return try {
            val started = api.startReview(manager)
            val summary = WeeklyReviewSummary(
                id = started.id,
                rawState = started.rawState,
                from = started.from,
                to = started.to,
                version = started.version,
                title = started.title,
                updatedAt = started.updatedAt,
            )
            mutableState.update { current ->
                val merged = listOf(summary) + current.reviews.orEmpty().filterNot { it.id == summary.id }
                current.copy(reviews = merged, starting = false, startError = null)
            }
            started.id
        } catch (cancelled: CancellationException) {
            mutableState.update { it.copy(starting = false) }
            throw cancelled
        } catch (error: Exception) {
            mutableState.update { it.copy(starting = false, startError = errorMessage(error)) }
            null
        }
    }
}

/** Helper to launch a follow loop cleanly from a Composable coroutine scope. */
internal fun CoroutineScope.followReview(
    model: WeeklyReviewPresenterModel,
    id: String,
    pollPreparing: Boolean,
): Job = launch {
    if (isActive) model.follow(id, pollPreparing)
}
