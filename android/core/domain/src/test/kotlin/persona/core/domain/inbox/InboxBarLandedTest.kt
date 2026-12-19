package persona.core.domain.inbox

import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * A landing keeps the item's own choice. All stays when it shows the item. A move keeps the choice a search set aside.
 */
class InboxBarLandedTest {
    private val done = InboxBar.Landing(InboxBar.DONE)
    private val collapsed = InboxBar.Landing(InboxBar.NOISE)

    @Test fun aListShowingTheItemStays() {
        val all = InboxBar.State(InboxBar.ALL, InboxBar.FYI)
        val onDone = InboxBar.State(InboxBar.DONE)
        val onCollapsed = InboxBar.State(InboxBar.NOISE)
        assertEquals(all, InboxBar.landed(all, done, collapsedOpenOnAll = false))
        assertEquals(onDone, InboxBar.landed(onDone, done, collapsedOpenOnAll = false))
        assertEquals(all, InboxBar.landed(all, collapsed, collapsedOpenOnAll = true))
        assertEquals(onCollapsed, InboxBar.landed(onCollapsed, collapsed, collapsedOpenOnAll = false))
    }

    @Test fun anotherChoiceMovesToTheItems() {
        val onFyi = InboxBar.State(InboxBar.FYI, InboxBar.ACTION)
        val all = InboxBar.State(InboxBar.ALL, InboxBar.FYI)
        assertEquals(InboxBar.State(InboxBar.DONE, InboxBar.ACTION), InboxBar.landed(onFyi, done, collapsedOpenOnAll = false))
        assertEquals(InboxBar.State(InboxBar.NOISE, InboxBar.ACTION), InboxBar.landed(onFyi, collapsed, collapsedOpenOnAll = false))
        assertEquals(InboxBar.State(InboxBar.NOISE, InboxBar.FYI), InboxBar.landed(all, collapsed, collapsedOpenOnAll = false))
    }
}
