package persona.feature.inbox

import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.navigation3.runtime.NavKey
import persona.core.domain.inbox.InboxBar
import persona.core.inbox.*

/**
 * Where one stack's Inbox list goes when an item is opened from outside it (#9053, docs/assistant/inbox.md "Section
 * bar"): a link, the Persona home's Needs-you line or, beside the list, another item's chain. The shell keeps one per
 * stack, so a list composed in a hidden tab never takes another stack's landing. The item's link sets it once it knows
 * the item; the list takes it, now if it is drawn (beside the item on a wide screen) or when Back shows it. A landing the
 * list never takes is dropped once its stack lets go of the list ([clear]), so a later entry still opens on Needs you.
 * A list moved beside an item it opened goes back to the choice it had when that page closes ([closed]).
 */
/** One explicit request to open the Inbox on its History tab, optionally landing on [focus]. */
data class InboxHistoryRequest(val focus: String?, val token: Long)

@Stable
class InboxLanding {
    var pending by mutableStateOf<InboxBar.Landing?>(null)
        private set

    /** Pending deep-link request to open Inbox › History (and optionally land on a record). */
    var pendingHistory by mutableStateOf<InboxHistoryRequest?>(null)
        private set

    private var historyToken = 0L

    /** The page [pending] was set for beside the list ([landBeside]); null for an opening from outside the Inbox. */
    internal var pendingPage: NavKey? = null
        private set

    /** The choice to put back, once, when a page that moved the list beside it closed ([closed]). */
    var restore by mutableStateOf<InboxBar.State?>(null)
        private set

    /** The pages opened beside the list that moved it, oldest first, each with the bar as it was before. */
    private val returns = mutableListOf<Pair<NavKey, InboxBar.State>>()

    /** How many of this stack's Inbox lists are drawn now: the one beside an item on a wide screen; none on a phone. */
    internal var drawn = 0

    /**
     * The last item [land] was given, including one the live snapshot does not hold (a history or Done item
     * [readInboxItem] found). A sidebar return resolves the kept page against this when the snapshot has no row.
     */
    var lastLanded: InboxRecord? = null
        private set

    /**
     * [land] replaced an [enter] the list has not taken yet. The list applies the landing on top of a fresh entry
     * (Needs you), so a list left on All still moves to the item. iOS builds that fresh page, then lands
     * (`InboxView.swift:209–212`, `land` at 977–981). Otherwise [InboxBar.landed] decides whether the list moves.
     */
    internal var overEntry = false

    /** [record] was opened from outside the list: Done for a done item, otherwise its own section's choice. */
    fun land(record: InboxRecord) {
        lastLanded = record
        land(InboxBar.landing(record.item, working = record.agentWorking))
    }

    /** The list goes [to] a choice the next time it shows. */
    fun land(to: InboxBar.Landing) {
        overEntry = pending == ENTERED
        pending = to
        pendingPage = null
    }

    /**
     * [record] was opened as [page] from an item (its chain, its thread): the list moves only while it is drawn beside
     * that item, and goes back when [page] closes. On a phone the list waits under the item as the user left it, so
     * Back returns to where they were.
     */
    fun landBeside(record: InboxRecord, page: NavKey) {
        if (drawn > 0) { land(record); pendingPage = page }
    }

    /** The list took a landing made beside it for [page]: [before] is the bar to put back when that page closes. */
    internal fun moved(page: NavKey, before: InboxBar.State) { returns += page to before }

    /** The user chose a section: nothing closing later puts an older choice back over theirs. */
    internal fun picked() { returns.clear() }

    /**
     * This stack now holds [stack]: when a page that moved the list beside it is gone (Back, closing it, another item
     * in its place), the list goes back to what it showed before the first of those that left.
     */
    fun closed(stack: List<NavKey>) {
        val gone = returns.indexOfFirst { (page, _) -> page !in stack }
        if (gone < 0) return
        restore = returns[gone].second
        returns.subList(gone, returns.size).clear()
    }

    /**
     * The Inbox entered afresh (a widget, a quick action, a link to it) while a list of it may still sit under other
     * pages: that list opens as on entry, on Needs you, rather than on the choice it was left on (or History).
     */
    fun enter() {
        pending = ENTERED
        pendingHistory = null
        pendingPage = null
        returns.clear()
        restore = null
        overEntry = false
    }

    /** Opens the Inbox on its History tab (`/notifications`, `/notifications/<id>`, `/inbox?view=history[&focus=<id>]`). */
    fun openHistory(focus: String? = null) {
        pending = null
        pendingPage = null
        overEntry = false
        val cleanFocus = focus?.trim()?.takeIf { it.isNotEmpty() }
        pendingHistory = InboxHistoryRequest(cleanFocus, ++historyToken)
    }

    /** The stack no longer holds an Inbox list: nothing will take what is pending or put back. */
    fun clear() {
        pending = null
        pendingHistory = null
        pendingPage = null
        returns.clear()
        restore = null
        overEntry = false
    }

    /** The landing not yet taken, once. The caller reads [overEntry] first; this clears it. */
    fun take(): InboxBar.Landing? {
        val value = pending
        pending = null
        pendingPage = null
        overEntry = false
        return value
    }

    /** The History open request not yet taken, once. */
    fun takeHistory(): InboxHistoryRequest? = pendingHistory.also { pendingHistory = null }

    /** The choice to put back, once. */
    internal fun takeRestore(): InboxBar.State? = restore.also { restore = null }

    companion object {
        /** [enter]'s landing: no choice of its own, the list opens as on entry ("": [InboxBar.entered]). */
        internal val ENTERED = InboxBar.Landing("")
    }
}

/** This stack's [InboxLanding]; none: items open only from the list, which never moves it. */
val LocalInboxLanding = staticCompositionLocalOf<InboxLanding?> { null }

/**
 * Whether this composed list is the one the user will see (#9667). Persona keeps several hosts composed and they
 * share one [InboxLanding]; only the host in front takes it. A hidden host's list must not consume a landing meant
 * for the list under an item on the host in front. True when there is a single list (another tab, a test).
 */
val LocalInboxListActive = staticCompositionLocalOf { true }

/** Whether this list itself is in front, or beside the open item in a two-pane layout. */
val LocalInboxListVisible = staticCompositionLocalOf { false }
