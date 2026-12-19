package persona.core.domain

import persona.core.contracts.Item
import persona.core.domain.ContinuityReducer.Gap

/**
 * Pure request decisions corresponding to iOS AppModel.settle/fill and APIClient.foldedWork.
 * The host serializes calls, executes actions, and reports completion or cancellation. No clocks,
 * coroutines or transport live here. One instance belongs to one session and one active fold fetch.
 */
class ContinuitySync(val reducer: ContinuityReducer) {
    sealed interface Action {
        data class FetchAfter(val afterSeq: Int) : Action
        data class FetchLatest(val foldWork: Boolean = true) : Action
        data class Subscribe(val sinceSeq: Int?, val foldWork: Boolean = true) : Action
        data class FetchOlder(val beforeSeq: Int, val foldWork: Boolean = true) : Action
        data class FetchRange(val fromSeq: Int, val throughSeq: Int) : Action
    }

    data class Result(val gap: Gap, val actions: List<Action>)

    private var filling = false
    private var fillPages = 0
    /** Cursor sent on the active catch-up chain so multi-page fills starting at `committedToSeq` advance without looping. */
    private var fillCursor = 0
    /**
     * Gaps and rev moves heard ([settle] with a fill), and how many of them the newest read covers: a read covers what
     * was heard when it was sent, not when it came back (#3601, the web's RevWatch #3195, iOS #3191). A move heard while
     * a read is on its way is read again once that read ends.
     */
    private var heard = 0L
    private var asked = 0L

    /** A gap or rev move was heard after the newest read was sent: the chat may still miss a line. */
    val behind: Boolean get() = heard > asked
    private var loadingOlder = false
    private var opening: Item? = null
    /** An older page or a fold's range is on its way: its items land below the first item held now. */
    val reachingBack: Boolean get() = loadingOlder || opening != null
    private var rangePages = 0
    private val work = mutableListOf<Item>()

    fun settle(gap: Gap): List<Action> = when (gap) {
        Gap.None -> emptyList()
        Gap.Fill -> {
            heard++
            continueFill()
        }
        Gap.Reload -> listOf(Action.FetchLatest())
    }

    /** iOS fetches at once. An existing fill is not duplicated and anchors on stable (committed) coverage. */
    fun continueFill(): List<Action> {
        if (filling) return emptyList()
        filling = true
        fillPages = 0
        asked = heard
        val cursor = reducer.stableCovered
        fillCursor = cursor
        return listOf(Action.FetchAfter(cursor))
    }

    /** Catch-up pages never supply older-history pagination information to the reducer. */
    fun after(
        items: List<Item>,
        history: String?,
        fromSeq: Int?,
        toSeq: Int?,
        moreAfter: Boolean = false,
        committedToSeq: Int? = null,
    ): Result {
        val before = reducer.covered
        val cursorBefore = if (filling) fillCursor else reducer.stableCovered
        val contiguousMore = moreAfter && fromSeq != null && fromSeq <= before
        val gap = reducer.apply(items, history, fromSeq, toSeq, moreAfter = moreAfter, committedToSeq = committedToSeq)
        fillPages++
        val progressed = reducer.covered > before || toSeq != null && (toSeq > before || toSeq > cursorBefore)
        // A move heard while this page was on its way may be past it: one more page reads it.
        val again = gap == Gap.None && behind
        val nextAfter = if (gap == Gap.Fill && contiguousMore) {
            toSeq?.coerceAtLeast(reducer.stableCovered) ?: reducer.covered
        } else {
            reducer.stableCovered
        }
        val actions = when {
            gap == Gap.Reload || (gap == Gap.Fill || again) && fillPages >= 8 -> listOf(Action.FetchLatest())
            gap == Gap.Fill && progressed || again -> {
                fillCursor = nextAfter
                listOf(Action.FetchAfter(nextAfter))
            }
            else -> {
                finishFill()
                emptyList()
            }
        }
        if (actions.isNotEmpty()) asked = heard
        return Result(gap, actions)
    }

    /** Also call on failed or cancelled catch-up/reload requests to release the in-flight gate. */
    fun finishFill() {
        filling = false
        fillPages = 0
        fillCursor = 0
    }

    fun reload(items: List<Item>, history: String?, toSeq: Int?, hasMore: Boolean, committedToSeq: Int? = null) {
        reducer.replace(items, history, toSeq, hasMore, committedToSeq)
        finishFill()
    }

    fun reconnect(): List<Action> = listOf(Action.Subscribe(reducer.stableCovered.takeIf { it > 0 }))

    fun loadOlder(): List<Action> {
        if (loadingOlder || reducer.hasMore != true) return emptyList()
        val first = reducer.firstSeq ?: return emptyList()
        loadingOlder = true
        return listOf(Action.FetchOlder(first))
    }

    fun older(items: List<Item>, hasMore: Boolean) {
        reducer.older(items, hasMore)
        finishOlder()
    }

    /** Also call when an older-page request fails or is cancelled. */
    fun finishOlder() { loadingOlder = false }

    fun openFold(id: String): List<Action> {
        if (opening != null) return emptyList()
        val item = reducer.items.firstOrNull { it.id == id && it.kind == "fold" } ?: return emptyList()
        val fold = item.fold ?: return emptyList()
        opening = item
        rangePages = 0
        work.clear()
        return listOf(Action.FetchRange(item.seq, fold.throughSeq))
    }

    fun range(items: List<Item>, more: Boolean = false): List<Action> {
        val item = opening ?: error("Range response without an open fold")
        work.addAll(items)
        rangePages++
        val last = items.lastOrNull()
        if (more && last != null && rangePages < 100) {
            return listOf(Action.FetchRange(last.seq + 1, requireNotNull(item.fold).throughSeq))
        }
        reducer.unfold(item, work)
        cancelFold()
        return emptyList()
    }

    /** Discards unpublished range pages on failure or cancellation. */
    fun cancelFold() {
        opening = null
        rangePages = 0
        work.clear()
    }
}
